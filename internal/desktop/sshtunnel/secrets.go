package sshtunnel

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"

	"github.com/egoist/mygo"
)

// SSH profile tokens live outside browser localStorage: in the OS credential
// store (Keychain, Secret Service, Credential Manager), with a user-only
// secrets.json under the tunnel directory as the fallback. Earlier Jean
// versions kept Linux tokens in that file only, so reads check the file
// after the OS store.
// Tokens are never logged.

// keychainService and account() match the keychain entries of earlier Jean
// versions, so macOS finds the tokens they stored.
const keychainService = "coollabs.jean"

func account(profileID string) string { return "ssh-tunnel-" + profileID }

// osSecrets is the OS credential store. mygo.SecretsModule implements it.
// Get fails with mygo.ErrSecretNotFound for a missing key.
type osSecrets interface {
	Set(key string, value []byte) error
	Get(key string) ([]byte, error)
	Delete(key string) error
}

var fileLock sync.Mutex

type secretStore struct {
	dir string
	os  osSecrets // nil: file only (tests)
}

func newSecretStore(dir string) *secretStore {
	return &secretStore{dir: dir, os: mygo.Secrets.Service(keychainService)}
}

type secretFile struct {
	Profiles *map[string]string `json:"profiles"`
}

func (s *secretStore) set(profileID, token string) error {
	if err := validateProfileID(profileID); err != nil {
		return err
	}
	if err := validateToken(token); err != nil {
		return err
	}
	if s.os != nil {
		err := s.os.Set(account(profileID), []byte(token))
		if err == nil {
			_ = s.fileDelete(profileID)
			legacyKeyringDelete(profileID)
			return nil
		}
		warnOSStore("OS credential store unavailable for SSH tunnel token; using the app data file.", err)
	}
	return s.fileSet(profileID, token)
}

func (s *secretStore) get(profileID string) (string, bool, error) {
	if err := validateProfileID(profileID); err != nil {
		return "", false, err
	}
	if s.os != nil {
		value, err := s.os.Get(account(profileID))
		switch {
		case err == nil:
			return string(value), true, nil
		case errors.Is(err, mygo.ErrSecretNotFound):
			if token, ok := s.migrateLegacy(profileID); ok {
				return token, true, nil
			}
		default:
			warnOSStore("OS credential store unavailable while reading an SSH tunnel token.", err)
		}
	}
	return s.fileGet(profileID)
}

// migrateLegacy moves a token that an earlier Jean version stored under the
// old Windows target name into the OS store. Elsewhere it finds nothing.
func (s *secretStore) migrateLegacy(profileID string) (string, bool) {
	token, ok := legacyKeyringGet(profileID)
	if !ok {
		return "", false
	}
	if s.os.Set(account(profileID), []byte(token)) == nil {
		legacyKeyringDelete(profileID)
	}
	return token, true
}

func (s *secretStore) delete(profileID string) error {
	if err := validateProfileID(profileID); err != nil {
		return err
	}
	if s.os != nil {
		_ = s.os.Delete(account(profileID))
		legacyKeyringDelete(profileID)
	}
	return s.fileDelete(profileID)
}

func warnOSStore(message string, err error) {
	// No credential store (Linux without a Secret Service) is the normal case
	// for the file fallback.
	if !errors.Is(err, errors.ErrUnsupported) {
		log.Printf("%s %v", message, err)
	}
}

func (s *secretStore) filePath() string { return filepath.Join(s.dir, "secrets.json") }

func (s *secretStore) fileSet(profileID, token string) error {
	fileLock.Lock()
	defer fileLock.Unlock()
	profiles, err := s.readFile()
	if err != nil {
		return err
	}
	profiles[profileID] = token
	return s.writeFile(profiles)
}

func (s *secretStore) fileGet(profileID string) (string, bool, error) {
	fileLock.Lock()
	defer fileLock.Unlock()
	profiles, err := s.readFile()
	if err != nil {
		return "", false, err
	}
	token, ok := profiles[profileID]
	return token, ok, nil
}

func (s *secretStore) fileDelete(profileID string) error {
	fileLock.Lock()
	defer fileLock.Unlock()
	profiles, err := s.readFile()
	if err != nil {
		return err
	}
	if _, ok := profiles[profileID]; !ok {
		return nil
	}
	delete(profiles, profileID)
	return s.writeFile(profiles)
}

func (s *secretStore) readFile() (map[string]string, error) {
	text, err := os.ReadFile(s.filePath())
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("Could not read SSH token store: %v", err)
	}
	var file secretFile
	if json.Unmarshal(text, &file) != nil || file.Profiles == nil || *file.Profiles == nil {
		return nil, errors.New("SSH token store is unreadable.")
	}
	return *file.Profiles, nil
}

func (s *secretStore) writeFile(profiles map[string]string) error {
	body, err := json.Marshal(secretFile{Profiles: &profiles})
	if err != nil {
		return errors.New("Could not encode the SSH token store.")
	}
	return writePrivateFile(s.filePath(), string(body))
}

func validateProfileID(id string) error {
	if len(id) < 8 || len(id) > 80 {
		return errors.New("Invalid SSH profile id.")
	}
	for _, c := range id {
		if !isASCIIAlnum(c) && c != '-' && c != '_' {
			return errors.New("Invalid SSH profile id.")
		}
	}
	return nil
}

func validateToken(token string) error {
	if strings.TrimSpace(token) == "" {
		return errors.New("Access token is required.")
	}
	if len(token) > 4096 {
		return errors.New("Access token is too long.")
	}
	if strings.ContainsFunc(token, unicode.IsControl) {
		return errors.New("Access token contains invalid characters.")
	}
	return nil
}

func isASCIIAlnum(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// identityFilePath trims the user's input (Windows "Copy as path" wraps it in
// double quotes) and checks that the file exists. "" means no identity file.
func identityFilePath(raw *string) (string, error) {
	if raw == nil {
		return "", nil
	}
	path := strings.TrimSpace(strings.Trim(strings.TrimSpace(*raw), `"`))
	if path == "" {
		return "", nil
	}
	if strings.ContainsAny(path, "\n\r\x00") {
		return "", errors.New("Identity file path is invalid.")
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return "", errors.New("Identity file does not exist.")
	}
	return path, nil
}
