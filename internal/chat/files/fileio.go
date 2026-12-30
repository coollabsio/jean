package files

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// maxPreviewSize caps read_file_content, read_file_base64 and write_file_content.
const maxPreviewSize = 10 * 1024 * 1024

// FileBase64Content is a binary file for UI preview.
type FileBase64Content struct {
	Data     string `json:"data"`
	MimeType string `json:"mimeType"`
}

// readPreview reads a file for read_file_content/read_file_base64. These
// commands take any path.
func readPreview(path string) ([]byte, error) {
	if !platform.Exists(path) {
		return nil, fmt.Errorf("File not found: %s", path)
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("Failed to read file metadata: %w", err)
	}
	tooLarge := func(size int64) error {
		return fmt.Errorf("File too large: %d bytes (max %d bytes)", size, maxPreviewSize)
	}
	if info.Size() > maxPreviewSize {
		return nil, tooLarge(info.Size())
	}
	data, over, err := readCapped(path, maxPreviewSize)
	if err != nil {
		return nil, fmt.Errorf("Failed to read file: %w", err)
	}
	if over > 0 {
		return nil, tooLarge(over)
	}
	return data, nil
}

// fileExistsCmd lets a client hide a link to a file that was deleted.
func fileExistsCmd(_ context.Context, _ *core.Runtime, a pathArgs) (bool, error) {
	info, err := os.Stat(a.Path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("Failed to read file metadata: %w", err)
	}
	return info.Mode().IsRegular(), nil
}

func readFileContentCmd(_ context.Context, _ *core.Runtime, a pathArgs) (string, error) {
	data, err := readPreview(a.Path)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) {
		return "", errors.New("Binary file cannot be previewed")
	}
	return string(data), nil
}

func readFileBase64Cmd(_ context.Context, _ *core.Runtime, a pathArgs) (*FileBase64Content, error) {
	data, err := readPreview(a.Path)
	if err != nil {
		return nil, err
	}
	return &FileBase64Content{Data: base64.StdEncoding.EncodeToString(data), MimeType: mimeTypeFromPath(a.Path)}, nil
}

var mimeByExt = map[string]string{
	"jpg": "image/jpeg", "jpeg": "image/jpeg",
	"png":  "image/png",
	"gif":  "image/gif",
	"webp": "image/webp",
	"svg":  "image/svg+xml",
	"bmp":  "image/bmp",
	"ico":  "image/x-icon",
	"avif": "image/avif",
}

func mimeTypeFromPath(path string) string {
	if mime, ok := mimeByExt[strings.ToLower(pathExtension(path))]; ok {
		return mime
	}
	if media := platform.MediaType(path); media != "" {
		return media
	}
	return "application/octet-stream"
}

type writeFileArgs struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// writeFileContentCmd writes the file: create or truncate, follow symlinks,
// no parent creation. Any path is accepted.
func writeFileContentCmd(_ context.Context, _ *core.Runtime, a writeFileArgs) (any, error) {
	if len(a.Content) > maxPreviewSize {
		return nil, fmt.Errorf("Content too large: %d bytes (max %d bytes)", len(a.Content), maxPreviewSize)
	}
	if err := os.WriteFile(a.Path, []byte(a.Content), 0o666); err != nil {
		return nil, fmt.Errorf("Failed to write file: %w", err)
	}
	return nil, nil
}

// readPlanFileCmd reads a Claude plan. It only checks that the raw path
// contains "/.claude/plans/" and ends in ".md".
func readPlanFileCmd(_ context.Context, _ *core.Runtime, a pathArgs) (string, error) {
	if !strings.Contains(a.Path, "/.claude/plans/") && !strings.Contains(a.Path, `\.claude\plans\`) {
		return "", errors.New("Invalid path: must be within ~/.claude/plans/ directory")
	}
	if !strings.HasSuffix(a.Path, ".md") {
		return "", errors.New("Invalid path: must be a .md file")
	}
	data, over, err := readCapped(a.Path, maxPreviewSize)
	if err != nil {
		return "", fmt.Errorf("Failed to read plan file: %w", err)
	}
	if over > 0 {
		return "", fmt.Errorf("Plan file too large (max %d bytes)", maxPreviewSize)
	}
	if !utf8.Valid(data) {
		return "", fmt.Errorf("Failed to read plan file: %w", errNotUTF8)
	}
	return string(data), nil
}
