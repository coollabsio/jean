package appcmds

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/coollabsio/jean/internal/platform"
)

// slugifyProfileName mirrors slugify_profile_name: lowercase, every
// non-alphanumeric rune becomes '-', then leading/trailing '-' are trimmed.
func slugifyProfileName(name string) string {
	slug := strings.Map(func(r rune) rune {
		// Rust char::is_alphanumeric: Alphabetic or Numeric.
		if unicode.In(r, unicode.L, unicode.Nl, unicode.Other_Alphabetic, unicode.Nd, unicode.No) {
			return r
		}
		return '-'
	}, strings.ToLower(name))
	return strings.Trim(slug, "-")
}

// CLIProfilePath returns ~/.claude/settings.jean.<slug>.json. Mirrors
// get_cli_profile_path (the Claude chat backend reads it for --settings).
func CLIProfilePath(name string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", errors.New("No home directory found")
	}
	slug := slugifyProfileName(name)
	if slug == "" {
		return "", errors.New("Profile name is empty")
	}
	return filepath.Join(home, ".claude", "settings.jean."+slug+".json"), nil
}

// SaveCLIProfile validates settingsJSON and writes it to the profile path,
// returning that path. Mirrors save_cli_profile.
func SaveCLIProfile(name, settingsJSON string) (string, error) {
	var v any
	if err := json.Unmarshal([]byte(settingsJSON), &v); err != nil {
		return "", fmt.Errorf("Invalid JSON: %v", err)
	}
	path, err := CLIProfilePath(name)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", fmt.Errorf("Failed to create directory: %v", err)
	}
	if err := platform.WriteFileAtomically(path, []byte(settingsJSON)); err != nil {
		return "", err
	}
	return path, nil
}

// DeleteCLIProfile removes the profile file if it exists. Mirrors
// delete_cli_profile.
func DeleteCLIProfile(name string) error {
	path, err := CLIProfilePath(name)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("Failed to delete: %v", err)
	}
	return nil
}
