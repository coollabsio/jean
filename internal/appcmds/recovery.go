package appcmds

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

const (
	maxEmergencyDataBytes = 10_485_760
	recoveryMaxAge        = 7 * 24 * time.Hour
)

var filenamePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]+(\.[a-zA-Z0-9]+)?$`)

// validateFilename accepts 1-100 characters of letters, digits, '_' and '-',
// with an optional alphanumeric extension.
func validateFilename(filename string) error {
	switch {
	case filename == "":
		return errors.New("Filename cannot be empty")
	case len(filename) > 100:
		return errors.New("Filename too long (max 100 characters)")
	case !filenamePattern.MatchString(filename):
		return errors.New("Invalid filename: only alphanumeric characters, dashes, underscores, and dots allowed")
	}
	return nil
}

// recoveryDir returns <data dir>/recovery, creating it.
func recoveryDir(rt *core.Runtime) (string, error) {
	dir := filepath.Join(rt.DataDir, "recovery")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("Failed to create recovery directory: %v", err)
	}
	return dir, nil
}

// encodeValue re-encodes JSON with object keys sorted at every depth, numbers
// kept as written and no HTML escaping. pretty uses a two-space indent.
func encodeValue(raw json.RawMessage, pretty bool) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if pretty {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// SaveEmergencyData writes data to <data dir>/recovery/<filename>.json. It
// backs the save_emergency_data command.
func SaveEmergencyData(rt *core.Runtime, filename string, data json.RawMessage) error {
	if err := validateFilename(filename); err != nil {
		return err
	}
	compact, err := encodeValue(data, false)
	if err != nil {
		return fmt.Errorf("Failed to serialize data for size check: %v", err)
	}
	if len(compact) > maxEmergencyDataBytes {
		return errors.New("Data too large (max 10MB)")
	}
	dir, err := recoveryDir(rt)
	if err != nil {
		return err
	}
	content, err := encodeValue(data, true)
	if err != nil {
		return fmt.Errorf("Failed to serialize data: %v", err)
	}
	if err := platform.WriteFileAtomically(filepath.Join(dir, filename+".json"), content); err != nil {
		log.Printf("Failed to save emergency data file: %v", err)
		return err
	}
	return nil
}

// LoadEmergencyData reads <data dir>/recovery/<filename>.json. It backs the
// load_emergency_data command.
func LoadEmergencyData(rt *core.Runtime, filename string) (json.RawMessage, error) {
	if err := validateFilename(filename); err != nil {
		return nil, err
	}
	dir, err := recoveryDir(rt)
	if err != nil {
		return nil, err
	}
	contents, err := os.ReadFile(filepath.Join(dir, filename+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("File not found")
	}
	if err != nil {
		return nil, fmt.Errorf("Failed to read file: %v", err)
	}
	data, err := encodeValue(contents, false)
	if err != nil {
		return nil, fmt.Errorf("Failed to parse data: %v", err)
	}
	return data, nil
}

// CleanupOldRecoveryFiles removes recovery *.json files last modified more
// than seven days ago and returns how many it removed. It backs the
// cleanup_old_recovery_files command.
func CleanupOldRecoveryFiles(rt *core.Runtime) (uint32, error) {
	dir, err := recoveryDir(rt)
	if err != nil {
		return 0, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, fmt.Errorf("Failed to read directory: %v", err)
	}
	cutoff := time.Now().Add(-recoveryMaxAge)
	var removed uint32
	for _, entry := range entries {
		// A file named just ".json" has no extension.
		if name := entry.Name(); filepath.Ext(name) != ".json" || name == ".json" {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		info, err := os.Stat(path)
		if err != nil {
			log.Printf("Failed to get file metadata: %v", err)
			continue
		}
		// Skip directories: os.Remove would delete an empty one.
		if info.IsDir() || info.ModTime().Unix() >= cutoff.Unix() {
			continue
		}
		if err := os.Remove(path); err != nil {
			log.Printf("Failed to remove old recovery file: %v", err)
			continue
		}
		removed++
	}
	return removed, nil
}
