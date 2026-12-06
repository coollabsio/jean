package files

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

const (
	maxImageSize = 10 * 1024 * 1024
	maxTextSize  = 10 * 1024 * 1024
	// MaxFileSize caps one uploaded attachment (save_pasted_file and the
	// web upload endpoint).
	MaxFileSize = 50 * 1024 * 1024
)

var allowedMIMETypes = []string{"image/png", "image/jpeg", "image/gif", "image/webp"}

var imageExtByMIME = map[string]string{
	"image/png":  "png",
	"image/jpeg": "jpg",
	"image/gif":  "gif",
	"image/webp": "webp",
}

var errOutsideAllowedDirs = errors.New("Invalid path: must be within allowed directories")

// inPastedLocation is Rust's location check for pasted images and texts: a
// substring test on the raw path for the legacy ".jean/<legacy>/" folder or
// "<app data>/<dir>/". It does not normalize "..": see the security findings
// in the port report.
func inPastedLocation(rt *core.Runtime, path, legacy, dir string) bool {
	return strings.Contains(path, ".jean/"+legacy+"/") ||
		strings.Contains(path, `.jean\`+legacy+`\`) ||
		strings.Contains(path, rt.DataDir+"/"+dir+"/") ||
		strings.Contains(path, rt.DataDir+`\`+dir+`\`)
}

type savePastedImageArgs struct {
	Data     string `json:"data"`
	MimeType string `json:"mimeType"`
}

func savePastedImageCmd(_ context.Context, rt *core.Runtime, a savePastedImageArgs) (*model.SaveImageResponse, error) {
	if !slices.Contains(allowedMIMETypes, a.MimeType) {
		return nil, fmt.Errorf("Invalid image type: %s. Allowed types: %s", a.MimeType, strings.Join(allowedMIMETypes, ", "))
	}
	data, err := base64.StdEncoding.Strict().DecodeString(a.Data)
	if err != nil {
		return nil, fmt.Errorf("Failed to decode base64 image data: %w", err)
	}
	if len(data) > maxImageSize {
		return nil, fmt.Errorf("Image too large: %d bytes. Maximum size: %d bytes (10MB)", len(data), maxImageSize)
	}
	dir, err := ImagesDir(rt)
	if err != nil {
		return nil, err
	}
	processed, ext, err := processImage(data, imageExtByMIME[a.MimeType])
	if err != nil {
		return nil, err
	}
	filename := fmt.Sprintf("image-%d-%s.%s", core.NowSecs(), core.NewUUID()[:8], ext)
	path := filepath.Join(dir, filename)
	if err := platform.WriteFileAtomically(path, processed); err != nil {
		return nil, err
	}
	return &model.SaveImageResponse{ID: core.NewUUID(), Filename: filename, Path: path}, nil
}

func deletePastedImageCmd(_ context.Context, rt *core.Runtime, a pathArgs) (any, error) {
	if !platform.Exists(a.Path) {
		return nil, nil // a missing image is not an error
	}
	if !inPastedLocation(rt, a.Path, "images", "pasted-images") {
		return nil, errOutsideAllowedDirs
	}
	if err := removeFile(a.Path); err != nil {
		return nil, fmt.Errorf("Failed to delete image: %w", err)
	}
	return nil, nil
}

type savePastedFileArgs struct {
	Data     string `json:"data"`
	Filename string `json:"filename"`
}

func savePastedFileCmd(_ context.Context, rt *core.Runtime, a savePastedFileArgs) (*model.SaveTextResponse, error) {
	data, err := base64.StdEncoding.Strict().DecodeString(a.Data)
	if err != nil {
		return nil, fmt.Errorf("Invalid base64 data: %w", err)
	}
	return SavePastedFileBytes(rt, data, a.Filename)
}

// SavePastedFileBytes saves an uploaded attachment as
// <app data>/pasted-texts/<8 hex>/<sanitized name> and keeps the original
// base name in the response. The web upload endpoint (POST
// /api/pasted-files) calls it with raw bytes, like Rust's save_pasted_file_bytes.
func SavePastedFileBytes(rt *core.Runtime, data []byte, filename string) (*model.SaveTextResponse, error) {
	if len(data) > MaxFileSize {
		return nil, fmt.Errorf("File too large: %d bytes. Maximum size: %d bytes (50MB)", len(data), MaxFileSize)
	}
	original, ok := rustFileName(filename)
	if !ok {
		original = "attachment"
	}
	var safe strings.Builder
	n := 0
	for _, r := range original {
		if n == 160 {
			break
		}
		n++
		if r < utf8.RuneSelf && (isASCIIAlnum(byte(r)) || r == '.' || r == '-' || r == '_') {
			safe.WriteRune(r)
		} else {
			safe.WriteByte('-')
		}
	}
	pastes, err := PastesDir(rt)
	if err != nil {
		return nil, err
	}
	// A unique folder per upload keeps the original filename visible in badges.
	uploadDir := filepath.Join(pastes, core.NewUUID()[:8])
	if err := os.MkdirAll(uploadDir, 0o755); err != nil {
		return nil, fmt.Errorf("Failed to create upload directory: %w", err)
	}
	path := filepath.Join(uploadDir, safe.String())
	if err := platform.WriteFileAtomically(path, data); err != nil {
		return nil, err
	}
	return &model.SaveTextResponse{ID: core.NewUUID(), Filename: original, Path: path, Size: uint64(len(data))}, nil
}

func isASCIIAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

type savePastedTextArgs struct {
	Content  string  `json:"content"`
	Filename *string `json:"filename"`
}

func savePastedTextCmd(_ context.Context, rt *core.Runtime, a savePastedTextArgs) (*model.SaveTextResponse, error) {
	size := len(a.Content)
	if size > maxTextSize {
		return nil, fmt.Errorf("Text too large: %d bytes. Maximum size: %d bytes (10MB)", size, maxTextSize)
	}
	dir, err := PastesDir(rt)
	if err != nil {
		return nil, err
	}
	preferred := ""
	if a.Filename != nil {
		preferred = *a.Filename
	}
	filename := pastedTextFilename(preferred)
	path := filepath.Join(dir, filename)
	if err := platform.WriteFileAtomically(path, []byte(a.Content)); err != nil {
		return nil, err
	}
	return &model.SaveTextResponse{ID: core.NewUUID(), Filename: filename, Path: path, Size: uint64(size)}, nil
}

// pastedTextFilename builds "<slug>-<unix>-<8 hex>.txt" from the last path
// segment of the preferred name, or "paste-..." when nothing usable is left.
func pastedTextFilename(preferred string) string {
	base := preferred
	if i := strings.LastIndexAny(base, `/\`); i >= 0 {
		base = base[i+1:]
	}
	base = strings.TrimSpace(base)
	for strings.HasSuffix(base, ".txt") {
		base = strings.TrimSuffix(base, ".txt")
	}
	base = strings.ToLower(base)

	var sanitized []byte
	lastWasDash := false
	for _, r := range base {
		if r < utf8.RuneSelf && isASCIIAlnum(byte(r)) {
			sanitized = append(sanitized, byte(r))
			lastWasDash = false
		} else if !lastWasDash {
			sanitized = append(sanitized, '-')
			lastWasDash = true
		}
		if len(sanitized) >= 80 {
			break
		}
	}
	prefix := strings.Trim(string(sanitized), "-")
	if prefix == "" {
		prefix = "paste"
	}
	return fmt.Sprintf("%s-%d-%s.txt", prefix, core.NowSecs(), core.NewUUID()[:8])
}

type updatePastedTextArgs struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func updatePastedTextCmd(_ context.Context, rt *core.Runtime, a updatePastedTextArgs) (int, error) {
	size := len(a.Content)
	if size > maxTextSize {
		return 0, fmt.Errorf("Text too large: %d bytes. Maximum size: %d bytes (10MB)", size, maxTextSize)
	}
	if !platform.Exists(a.Path) {
		return 0, fmt.Errorf("Text file not found: %s", a.Path)
	}
	if !inPastedLocation(rt, a.Path, "pastes", "pasted-texts") {
		return 0, errOutsideAllowedDirs
	}
	if err := platform.WriteFileAtomically(a.Path, []byte(a.Content)); err != nil {
		return 0, err
	}
	return size, nil
}

func deletePastedTextCmd(_ context.Context, rt *core.Runtime, a pathArgs) (any, error) {
	if !platform.Exists(a.Path) {
		return nil, nil // a missing file is not an error
	}
	if !inPastedLocation(rt, a.Path, "pastes", "pasted-texts") {
		return nil, errOutsideAllowedDirs
	}
	if err := removeFile(a.Path); err != nil {
		return nil, fmt.Errorf("Failed to delete text file: %w", err)
	}
	return nil, nil
}

func readPastedTextCmd(_ context.Context, rt *core.Runtime, a pathArgs) (*model.ReadTextResponse, error) {
	if !platform.Exists(a.Path) {
		return nil, fmt.Errorf("Text file not found: %s", a.Path)
	}
	if !inPastedLocation(rt, a.Path, "pastes", "pasted-texts") {
		return nil, errOutsideAllowedDirs
	}
	info, err := os.Stat(a.Path)
	if err != nil {
		return nil, fmt.Errorf("Failed to read file metadata: %w", err)
	}
	tooLarge := func(size int64) error {
		return fmt.Errorf("Text file too large: %d bytes. Maximum size: %d bytes (10MB)", size, maxTextSize)
	}
	if info.Size() > maxTextSize {
		return nil, tooLarge(info.Size())
	}
	data, over, err := readCapped(a.Path, maxTextSize)
	switch {
	case err != nil:
		return nil, fmt.Errorf("Failed to read text file: %w", err)
	case over > 0:
		return nil, tooLarge(over)
	case !utf8.Valid(data):
		return nil, fmt.Errorf("Failed to read text file: %w", errNotUTF8)
	}
	return &model.ReadTextResponse{Content: string(data), Size: uint64(info.Size())}, nil
}
