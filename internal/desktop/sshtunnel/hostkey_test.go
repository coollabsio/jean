package sshtunnel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	sampleKey         = "amVhbi1zc2gtdHVubmVsLXRlc3Qta2V5LW1hdGVyaWFsLTAx"
	sampleFingerprint = "SHA256:VXOwYc8SlaNTtvwWXHbY2czg60R6TkMijEdRlhI8wtM"
)

func TestFingerprintMatchesOpenSSHSHA256(t *testing.T) {
	got, err := fingerprintSHA256(sampleKey)
	if err != nil || got != sampleFingerprint {
		t.Fatalf("fingerprint = %q, %v", got, err)
	}
	for _, bad := range []string{"not base64!", "amVh\nbi1z", "amVhbg"} {
		if _, err := fingerprintSHA256(bad); err == nil {
			t.Errorf("fingerprintSHA256(%q) accepted", bad)
		}
	}
}

func TestKeyscanPrefersEd25519(t *testing.T) {
	output := "# comment\n" +
		"10.0.0.5 ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABgQC7example\n" +
		"10.0.0.5 ssh-ed25519 " + sampleKey + "\n"
	parsed, ok := parseKeyscan(output)
	if !ok || parsed.keyType != "ssh-ed25519" || parsed.fingerprint != sampleFingerprint {
		t.Fatalf("parsed = %+v, %v", parsed, ok)
	}
	if _, ok := parseKeyscan("|1|hashed ssh-ed25519 " + sampleKey + "\n"); ok {
		t.Error("hashed line should be ignored")
	}
}

func TestKnownHostsMarker(t *testing.T) {
	cases := []struct {
		host string
		port uint16
		want string
	}{
		{"build.example", 22, "build.example"},
		{"build.example", 2222, "[build.example]:2222"},
		{"::1", 22, "[::1]"},
		{"::1", 2200, "[::1]:2200"},
	}
	for _, c := range cases {
		if got := knownHostsMarker(c.host, c.port); got != c.want {
			t.Errorf("knownHostsMarker(%q, %d) = %q, want %q", c.host, c.port, got, c.want)
		}
	}
}

func TestKnownHostsRoundTripReplacesChangedKeys(t *testing.T) {
	file := filepath.Join(t.TempDir(), "known_hosts")
	if err := upsertTrustedKey(file, []hostPort{{"build.example", 22}, {"10.0.0.5", 2222}}, "ssh-ed25519", sampleKey, sampleFingerprint); err != nil {
		t.Fatal(err)
	}
	if !trustedFingerprintMatches(file, "build.example", 22, sampleFingerprint) ||
		!trustedFingerprintMatches(file, "10.0.0.5", 2222, sampleFingerprint) {
		t.Fatal("pinned keys not found")
	}
	if trustedFingerprintMatches(file, "build.example", 22, "SHA256:different") {
		t.Fatal("different fingerprint matched")
	}

	other := "amVhbi1zc2gtdHVubmVsLXRlc3Qta2V5LW1hdGVyaWFsLTAy"
	otherFP, _ := fingerprintSHA256(other)
	if err := upsertTrustedKey(file, []hostPort{{"build.example", 22}}, "ssh-ed25519", other, otherFP); err != nil {
		t.Fatal(err)
	}
	text, _ := os.ReadFile(file)
	n := 0
	for _, line := range splitLines(string(text)) {
		if strings.HasPrefix(line, "build.example ") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("build.example lines = %d:\n%s", n, text)
	}
	if !strings.Contains(string(text), other) || trustedFingerprintMatches(file, "build.example", 22, sampleFingerprint) {
		t.Errorf("old key kept:\n%s", text)
	}
	if !trustedFingerprintMatches(file, "10.0.0.5", 2222, sampleFingerprint) {
		t.Error("other host's pin was dropped")
	}
	if info, err := os.Stat(file); err == nil && info.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("known_hosts mode = %v", info.Mode())
	}
}

func TestRefusesFingerprintMismatch(t *testing.T) {
	err := upsertTrustedKey(filepath.Join(t.TempDir(), "known_hosts"), []hostPort{{"host", 22}}, "ssh-ed25519", sampleKey, "SHA256:nope")
	if err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("err = %v", err)
	}
}

func TestParsesSSHGHostnameAndPort(t *testing.T) {
	host, port := parseSSHG("user ubuntu\nhostname 10.0.0.5\nport 2222\n")
	if host != "10.0.0.5" || port != 2222 {
		t.Fatalf("host=%q port=%d", host, port)
	}
	if _, port := parseSSHG("port 0\n"); port != 0 {
		t.Errorf("port 0 accepted")
	}
}
