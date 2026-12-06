package sshtunnel

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Explicit SSH host-key fingerprints and a Jean-owned known_hosts file. The
// first connection never uses StrictHostKeyChecking=accept-new: the desktop
// shows the fingerprint, and only a confirm action writes the pin.

type scannedKey struct {
	keyType     string
	publicKey   string
	fingerprint string
}

// fingerprintSHA256 matches OpenSSH's "SHA256:<unpadded base64>".
func fingerprintSHA256(publicKey string) (string, error) {
	trimmed := strings.TrimSpace(publicKey)
	// Go's decoder skips \r and \n; Rust's rejects them. A newline in a key
	// would also split the known_hosts line it is written to.
	if strings.ContainsAny(trimmed, "\r\n") {
		return "", errors.New("Host key is not valid base64.")
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(trimmed)
	if err != nil {
		return "", errors.New("Host key is not valid base64.")
	}
	digest := sha256.Sum256(raw)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(digest[:]), nil
}

func knownHostsMarker(host string, port uint16) string {
	if port != 22 {
		return fmt.Sprintf("[%s]:%d", host, port)
	}
	if strings.Contains(host, ":") {
		return "[" + host + "]"
	}
	return host
}

// parseKeyscan picks ed25519, then ecdsa, then rsa. Comment and hashed lines
// are ignored.
func parseKeyscan(output string) (scannedKey, bool) {
	var best scannedKey
	bestRank, found := 0, false
	for _, line := range splitLines(output) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "|") {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) < 3 {
			continue
		}
		keyType, publicKey := parts[1], parts[2]
		rank := 3
		switch keyType {
		case "ssh-ed25519":
			rank = 0
		case "ecdsa-sha2-nistp256", "ecdsa-sha2-nistp384", "ecdsa-sha2-nistp521":
			rank = 1
		case "ssh-rsa":
			rank = 2
		}
		fingerprint, err := fingerprintSHA256(publicKey)
		if err != nil {
			continue
		}
		if !found || rank < bestRank {
			best = scannedKey{keyType: keyType, publicKey: publicKey, fingerprint: fingerprint}
			bestRank, found = rank, true
		}
	}
	return best, found
}

// parseSSHG reads hostname and port from `ssh -G` output. Zero values mean
// not present.
func parseSSHG(output string) (hostname string, port uint16) {
	for _, line := range splitLines(output) {
		parts := strings.Fields(line)
		if len(parts) < 2 {
			continue
		}
		key, value := parts[0], parts[1]
		switch {
		case strings.EqualFold(key, "hostname"):
			hostname = value
		case strings.EqualFold(key, "port"):
			if parsed, err := strconv.ParseUint(value, 10, 16); err == nil && parsed > 0 {
				port = uint16(parsed)
			}
		}
	}
	return hostname, port
}

type hostPort struct {
	host string
	port uint16
}

func upsertTrustedKey(file string, hosts []hostPort, keyType, publicKey, expectedFingerprint string) error {
	fingerprint, err := fingerprintSHA256(publicKey)
	if err != nil {
		return err
	}
	if fingerprint != expectedFingerprint {
		return errors.New("Host key does not match the confirmed fingerprint. Trust it again.")
	}
	if len(hosts) == 0 {
		return errors.New("SSH host is required.")
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return fmt.Errorf("Could not create the SSH known_hosts directory: %v", err)
	}

	markers := make(map[string]bool, len(hosts))
	ordered := make([]string, 0, len(hosts))
	for _, h := range hosts {
		marker := knownHostsMarker(h.host, h.port)
		markers[marker] = true
		ordered = append(ordered, marker)
	}
	existing, _ := os.ReadFile(file)
	var kept []string
	for _, line := range splitLines(string(existing)) {
		if fields := strings.Fields(line); len(fields) > 0 && markers[fields[0]] {
			continue
		}
		if strings.TrimSpace(line) != "" {
			kept = append(kept, line)
		}
	}
	for _, marker := range ordered {
		kept = append(kept, marker+" "+keyType+" "+publicKey)
	}
	return writePrivateFile(file, strings.Join(kept, "\n")+"\n")
}

func trustedFingerprintMatches(file, host string, port uint16, fingerprint string) bool {
	text, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	marker := knownHostsMarker(host, port)
	for _, line := range splitLines(string(text)) {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[0] != marker {
			continue
		}
		if got, err := fingerprintSHA256(fields[2]); err == nil && got == fingerprint {
			return true
		}
	}
	return false
}

// writePrivateFile writes body through a temp sibling and a rename, with the
// directory 0700 and the file 0600 on Unix.
func writePrivateFile(path, body string) error {
	parent := filepath.Dir(path)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return fmt.Errorf("Could not create %q: %v", parent, err)
	}
	_ = os.Chmod(parent, 0o700)
	tmp := filepath.Join(parent, "."+filepath.Base(path)+".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("Could not write %s: %v", path, err)
	}
	_, werr := f.WriteString(body)
	cerr := f.Close()
	if werr != nil || cerr != nil {
		return fmt.Errorf("Could not write %s: %v", path, errors.Join(werr, cerr))
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("Could not save %s: %v", path, err)
	}
	return nil
}
