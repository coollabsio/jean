package projects

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"hash"
	"hash/fnv"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/platform"
)

// Diff size limits. A diff viewer gets at most diffMaxTotalPatchBytes of
// patch text; a file over diffMaxFilePatchBytes keeps only its header and
// counts (DiffFile.TooLarge). Without them a 1M-line diff runs Jean and the
// web view out of memory.
const (
	diffMaxFilePatchBytes  = 1 << 20
	diffMaxTotalPatchBytes = 10 << 20
	diffReadChunkBytes     = 64 << 10
)

// diffBuilder parses a unified diff one line chunk at a time and keeps
// bounded patch text. Counts stay exact for files whose hunks are dropped.
// With filesOnly it keeps no patch text and sets DiffFile.Hash instead.
type diffBuilder struct {
	files     []DiffFile
	raw       bytes.Buffer
	filesOnly bool
	hash      hash.Hash64 // cur's patch text, filesOnly only

	cur     *DiffFile
	header  []byte // cur's lines before its first hunk
	body    []byte // cur's hunk lines
	inHunk  bool
	toBody  bool // the line being continued goes to body, else header
	discard bool // the line being continued is outside any file
}

// write takes one chunk of git's output. start is true when the chunk begins
// a line; a line longer than the read buffer comes in several chunks.
func (b *diffBuilder) write(chunk []byte, start bool) {
	if start {
		b.classify(chunk)
	}
	switch {
	case b.discard:
	case b.filesOnly:
		_, _ = b.hash.Write(chunk)
	case b.toBody:
		b.appendBody(chunk)
	default:
		b.header = append(b.header, chunk...)
	}
}

func (b *diffBuilder) classify(chunk []byte) {
	line := strings.TrimRight(string(chunk[:min(len(chunk), 4096)]), "\r\n")
	if strings.HasPrefix(line, "diff --git") {
		b.flush()
		// The path can be longer than the 4 KiB peek; parse the whole chunk.
		full := strings.TrimRight(string(chunk), "\r\n")
		b.cur = &DiffFile{Path: gsParseDiffGitNewPath(full), Status: "modified"}
		b.toBody, b.discard = false, false
		if b.filesOnly {
			b.hash = fnv.New64a()
		}
		return
	}
	b.discard = b.cur == nil
	if b.discard {
		return // e.g. the commit id diff-tree prints first
	}
	if b.inHunk {
		b.toBody = true
		switch line[:min(len(line), 1)] {
		case "+":
			b.cur.Additions++
		case "-":
			b.cur.Deletions++
		}
		return
	}
	switch {
	case strings.HasPrefix(line, "@@"):
		b.inHunk, b.toBody = true, true
	case strings.HasPrefix(line, "new file mode"):
		b.cur.Status = "added"
	case strings.HasPrefix(line, "deleted file mode"):
		b.cur.Status = "deleted"
	case strings.HasPrefix(line, "rename from "):
		old := gsUnquotePath(strings.TrimPrefix(line, "rename from "))
		b.cur.OldPath = &old
		b.cur.Status = "renamed"
	case strings.HasPrefix(line, "rename to "):
		b.cur.Path = gsUnquotePath(strings.TrimPrefix(line, "rename to "))
	case strings.HasPrefix(line, "Binary files"):
		b.cur.IsBinary = true
	}
}

func (b *diffBuilder) appendBody(chunk []byte) {
	if b.cur.TooLarge {
		return
	}
	size := len(b.body) + len(chunk)
	if size > diffMaxFilePatchBytes || b.raw.Len()+len(b.header)+size > diffMaxTotalPatchBytes {
		b.cur.TooLarge = true
		b.body = nil
		return
	}
	b.body = append(b.body, chunk...)
}

// flush ends the current file. Its header always goes into the patch while
// the total allows it, so patch parsers still list a file without hunks.
func (b *diffBuilder) flush() {
	if b.cur == nil {
		return
	}
	if b.filesOnly {
		if b.cur.Hash == "" && b.hash != nil {
			b.cur.Hash = fmt.Sprintf("%016x", b.hash.Sum64())
		}
	} else if b.raw.Len()+len(b.header) <= diffMaxTotalPatchBytes {
		b.raw.Write(b.header)
		if len(b.header) > 0 && b.header[len(b.header)-1] != '\n' {
			b.raw.WriteByte('\n')
		}
		b.raw.Write(b.body)
		if len(b.body) > 0 && b.body[len(b.body)-1] != '\n' {
			b.raw.WriteByte('\n')
		}
	} else if len(b.body) > 0 {
		b.cur.TooLarge = true
	}
	b.files = append(b.files, *b.cur)
	b.cur, b.header, b.body, b.inHunk, b.hash = nil, b.header[:0], nil, false, nil
}

// addFile adds a file given as its header and hunk text.
func (b *diffBuilder) addFile(f DiffFile, header, body string) {
	b.flush()
	b.cur = &f
	b.header = append(b.header, header...)
	if !f.TooLarge {
		b.appendBody([]byte(body))
	}
	b.flush()
}

// addUntracked adds an untracked file as an added file. A file over the
// per-file limit is counted by streaming it, never read whole.
func (b *diffBuilder) addUntracked(repoPath, file, status string) {
	header := fmt.Sprintf("diff --git a/%s b/%s\nnew file mode 100644\n--- /dev/null\n+++ b/%s\n", file, file, file)
	full := filepath.Join(repoPath, file)
	f := DiffFile{Path: file, Status: status}
	if info, err := os.Stat(full); err == nil && info.Size() > diffMaxFilePatchBytes {
		lines, binary, hash := diffCountLines(full)
		f.Additions, f.IsBinary, f.TooLarge = lines, binary, !binary
		if b.filesOnly {
			f.Hash = hash
		}
		b.addFile(f, header, "")
		return
	}
	data, err := os.ReadFile(full)
	if b.filesOnly {
		f.Hash = diffHash(data)
	}
	if err != nil || !utf8.Valid(data) {
		f.IsBinary = true
		b.addFile(f, "", "")
		return
	}
	lines := gsLines(string(data))
	f.Additions = uint32(len(lines))
	if b.filesOnly {
		b.addFile(f, header, "")
		return
	}
	var body strings.Builder
	fmt.Fprintf(&body, "@@ -0,0 +1,%d @@\n", len(lines))
	for _, l := range lines {
		body.WriteString("+" + l + "\n")
	}
	b.addFile(f, header, body.String())
}

// diffHash is DiffFile.Hash of a file's content.
func diffHash(data []byte) string {
	h := fnv.New64a()
	_, _ = h.Write(data)
	return fmt.Sprintf("%016x", h.Sum64())
}

// diffCountLines counts a file's lines as gsLines does, reports a NUL byte
// in its first chunk as binary, and hashes the content as diffHash does.
func diffCountLines(path string) (lines uint32, binary bool, hash string) {
	f, err := os.Open(path)
	if err != nil {
		return 0, true, ""
	}
	defer f.Close()
	h := fnv.New64a()
	buf := make([]byte, diffReadChunkBytes)
	var last byte = '\n'
	for first := true; ; first = false {
		n, err := f.Read(buf)
		if first && bytes.IndexByte(buf[:n], 0) >= 0 {
			binary = true
		}
		_, _ = h.Write(buf[:n])
		lines += uint32(bytes.Count(buf[:n], []byte{'\n'}))
		if n > 0 {
			last = buf[n-1]
		}
		if err != nil {
			break
		}
	}
	hash = fmt.Sprintf("%016x", h.Sum64())
	if binary {
		return 0, true, hash
	}
	if last != '\n' {
		lines++
	}
	return lines, false, hash
}

func (b *diffBuilder) finish() ([]DiffFile, string) {
	b.flush()
	files := b.files
	if files == nil {
		files = []DiffFile{}
	}
	return files, platform.Lossy(b.raw.Bytes())
}

// feed reads a whole diff from r into b, in bounded chunks.
func (b *diffBuilder) feed(r io.Reader) error {
	br := bufio.NewReaderSize(r, diffReadChunkBytes)
	start := true
	for {
		chunk, err := br.ReadSlice('\n')
		if len(chunk) > 0 {
			b.write(chunk, start)
			start = chunk[len(chunk)-1] == '\n'
		}
		switch {
		case err == nil, errors.Is(err, bufio.ErrBufferFull):
		case errors.Is(err, io.EOF):
			return nil
		default:
			return err
		}
	}
}

// ParseUnifiedDiff parses a whole unified diff with the same limits as a
// streamed git diff.
func ParseUnifiedDiff(raw string) ([]DiffFile, string) {
	var b diffBuilder
	_ = b.feed(strings.NewReader(raw))
	return b.finish()
}

// streamGitDiff runs a git diff command and parses its stdout into b as it
// arrives, so a huge diff never sits in memory whole. env, when set, replaces
// the command's environment. code is git's exit code.
func streamGitDiff(b *diffBuilder, dir string, env []string, args ...string) (stderr string, code int, err error) {
	cmd := platform.SilentCommand("git", args...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", -1, err
	}
	if err := cmd.Start(); err != nil {
		return "", -1, err
	}
	readErr := b.feed(stdout)
	if readErr != nil {
		_, _ = io.Copy(io.Discard, stdout)
	}
	waitErr := cmd.Wait()
	var exitErr *exec.ExitError
	switch {
	case waitErr == nil:
	case errors.As(waitErr, &exitErr):
		code = exitErr.ExitCode()
	default:
		return "", -1, waitErr
	}
	if readErr != nil {
		return "", -1, readErr
	}
	return platform.Lossy(errOut.Bytes()), code, nil
}
