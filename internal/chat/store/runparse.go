package store

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/model"
)

// A run that streams for hours has a log of hundreds of MB, and every open,
// reconnect and refresh loads it. claudeParses keeps the parser of such a
// run, so that a load reads only the lines added since the last one.
//
// Only a log over claudeParseMinBytes is kept. A smaller one parses fast,
// and only a run at its start can be cut back to its header and written
// again (TruncateRunOutputToHeader).
const (
	claudeParseMinBytes   = 1 << 20
	claudeParseMaxEntries = 8
)

type claudeParse struct {
	mu     sync.Mutex
	parser *claudeRunParser
	offset int64 // bytes of the log that parser has

	used time.Time // guarded by claudeParsesMu
}

var (
	claudeParsesMu sync.Mutex
	claudeParses   = map[string]*claudeParse{} // by run log path
)

func claudeParseFor(path string) *claudeParse {
	claudeParsesMu.Lock()
	defer claudeParsesMu.Unlock()
	c := claudeParses[path]
	if c == nil {
		if len(claudeParses) >= claudeParseMaxEntries {
			oldest := ""
			for p, e := range claudeParses {
				if oldest == "" || e.used.Before(claudeParses[oldest].used) {
					oldest = p
				}
			}
			delete(claudeParses, oldest)
		}
		c = &claudeParse{}
		claudeParses[path] = c
	}
	c.used = time.Now()
	return c
}

func dropClaudeParse(path string, c *claudeParse) {
	claudeParsesMu.Lock()
	if claudeParses[path] == c {
		delete(claudeParses, path)
	}
	claudeParsesMu.Unlock()
}

// parseClaudeRunLog is ReadRunLog and ParseRunToMessage in one pass, and
// continues the parse of the last load of the run. A missing log has no
// lines. A line that is not valid UTF-8 fails the read.
func parseClaudeRunLog(path string, run *model.RunEntry) (model.ChatMessage, error) {
	c := claudeParseFor(path)
	c.mu.Lock()
	defer c.mu.Unlock()
	err := c.read(path, run)
	if err != nil || !unfinished(run) || c.offset < claudeParseMinBytes {
		dropClaudeParse(path, c)
		// A load that waits for this one starts again.
		defer func() { c.parser, c.offset = nil, 0 }()
	}
	if err != nil {
		return model.ChatMessage{}, err
	}
	return c.parser.message(run), nil
}

func (c *claudeParse) read(path string, run *model.RunEntry) error {
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		c.parser, c.offset = newClaudeRunParser(run), 0
		return nil
	}
	if err != nil {
		return fmt.Errorf("Failed to open run log: %v", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("Failed to read run log: %v", err)
	}
	if c.parser == nil || info.Size() < c.offset {
		c.parser, c.offset = newClaudeRunParser(run), 0
	}
	if _, err := file.Seek(c.offset, io.SeekStart); err != nil {
		return fmt.Errorf("Failed to read run log: %v", err)
	}
	br := bufio.NewReaderSize(file, 64*1024)
	for {
		b, err := br.ReadBytes('\n')
		if err != nil && err != io.EOF {
			return fmt.Errorf("Failed to read run log: %v", err)
		}
		// The run can be writing its last line now: the next load reads it.
		if err == io.EOF && !json.Valid(b) {
			return nil
		}
		c.offset += int64(len(b))
		b = bytes.TrimSuffix(b, []byte("\n"))
		if !utf8.Valid(b) {
			return errors.New("Failed to read run log: stream did not contain valid UTF-8")
		}
		c.parser.line(string(b))
		if err == io.EOF {
			return nil
		}
	}
}
