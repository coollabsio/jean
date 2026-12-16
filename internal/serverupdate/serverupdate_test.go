package serverupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/coollabsio/jean/internal/appcmds"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/jeanmcp"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

// The update flows below are those of release builds; `go test` builds dev.
func TestMain(m *testing.M) {
	jeanmcp.BuildMode = "prod"
	os.Exit(m.Run())
}

func TestCompareVersions(t *testing.T) {
	for _, c := range []struct {
		a, b  string
		newer bool
	}{
		{"0.1.68", "0.1.67", true},
		{"v0.2.0", "0.1.99", true},
		{"0.1.67", "0.1.67", false},
		{"0.1.66", "0.1.67", false},
		{"1.0.21-beta", "1.0.20", true},
		{"1.0", "1.0.0", false},
		{"1.0.99999999999", "1.0.1", false}, // overflowing part counts as 0
	} {
		if got := isNewerVersion(c.a, c.b); got != c.newer {
			t.Errorf("isNewerVersion(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestVerifySHA256AcceptsShasumLines(t *testing.T) {
	data := []byte("hello")
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	if err := verifySHA256(hash, hash); err != nil {
		t.Fatal(err)
	}
	if err := verifySHA256(hash, strings.ToUpper(hash)+"  jean-server.tar.gz\n"); err != nil {
		t.Fatal(err)
	}
	if err := verifySHA256(hash, "deadbeef"); err == nil || err.Error() != "Server update checksum mismatch (expected deadbeef, got "+hash+")" {
		t.Fatalf("mismatch: %v", err)
	}
}

type tarEntry struct {
	name string
	body string
	dir  bool
}

func tarGz(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Mode: 0o755, Size: int64(len(e.body)), Typeflag: tar.TypeReg}
		if e.dir {
			hdr = &tar.Header{Name: e.name, Mode: 0o755, Typeflag: tar.TypeDir}
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExtractServerBinary(t *testing.T) {
	dir := t.TempDir()
	extractServerBinary := func(archive []byte) (string, error) {
		spooled, err := platform.SpoolToTemp(dir, bytes.NewReader(archive))
		if err != nil {
			t.Fatal(err)
		}
		defer spooled.Close()
		binary, err := extractServerBinary(spooled, dir)
		if err != nil {
			return "", err
		}
		defer binary.Close()
		data, err := io.ReadAll(binary)
		if err != nil {
			t.Fatal(err)
		}
		return string(data), nil
	}
	payload := "#!/bin/sh\necho jean-server\n"
	got, err := extractServerBinary(tarGz(t,
		tarEntry{name: "dist/", dir: true},
		tarEntry{name: "dist/README", body: "readme"},
		tarEntry{name: "dist/jean-server-linux-amd64", body: payload},
	))
	if err != nil || got != payload {
		t.Fatalf("got %q, %v", got, err)
	}
	if got, err := extractServerBinary(tarGz(t, tarEntry{name: "jean-server", body: "x"})); err != nil || got != "x" {
		t.Fatalf("plain name: %q, %v", got, err)
	}
	if _, err := extractServerBinary(tarGz(t, tarEntry{name: "other", body: "x"})); err == nil || err.Error() != "jean-server binary not found inside update archive" {
		t.Fatalf("not found: %v", err)
	}
	if _, err := extractServerBinary(tarGz(t, tarEntry{name: "jean-server", body: ""})); err == nil || err.Error() != "Extracted jean-server binary is empty" {
		t.Fatalf("empty: %v", err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("temp files left: %v", left)
	}
}

func TestHeadlessEnvDetection(t *testing.T) {
	for value, want := range map[string]bool{"1": true, " TRUE ": true, "yes": true, "false": false, "0": false, "": false} {
		t.Setenv("JEAN_HEADLESS", value)
		if got := isHeadlessHost(); got != want {
			t.Errorf("JEAN_HEADLESS=%q: %v", value, got)
		}
	}
}

func TestPlatformKeyShape(t *testing.T) {
	if key, err := currentPlatformKey(); err == nil && key != "linux-amd64" && key != "linux-arm64" {
		t.Fatalf("key = %q", key)
	}
}

// fakeRelease serves server-latest.json and the tarball, and points the
// package at it for the test.
type fakeRelease struct {
	serverManifest string
	archive        []byte
}

func (f *fakeRelease) start(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != userAgent {
			http.Error(w, "bad agent", http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/server-latest.json":
			_, _ = w.Write([]byte(strings.ReplaceAll(f.serverManifest, "{{base}}", "http://"+r.Host)))
		case "/jean-server.tar.gz":
			_, _ = w.Write(f.archive)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	setVar(t, &manifestURL, srv.URL+"/server-latest.json")
}

func setVar[T any](t *testing.T, p *T, v T) {
	old := *p
	*p = v
	t.Cleanup(func() { *p = old })
}

func setAppVersion(t *testing.T, v string) {
	old := appcmds.AppVersion()
	preferences.SetAppVersion(v)
	t.Cleanup(func() { preferences.SetAppVersion(old) })
}

func recordEvents(t *testing.T) (*core.Runtime, func() []string) {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var events []string
	rt.Subscribe(func(event string, payload json.RawMessage) {
		mu.Lock()
		events = append(events, event+" "+string(payload))
		mu.Unlock()
	})
	return rt, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), events...)
	}
}

func dispatchJSON(t *testing.T, rt *core.Runtime, cmd string) (string, error) {
	t.Helper()
	out, err := core.Dispatch(context.Background(), rt, cmd, nil)
	return string(out), err
}

func TestDesktopHostCheckAndApply(t *testing.T) {
	t.Setenv("JEAN_HEADLESS", "")
	setAppVersion(t, "0.1.0")
	update := &DesktopUpdate{Version: "v0.1.70", Notes: " "}
	setVar(t, &CheckDesktopUpdate, func(context.Context) (*DesktopUpdate, error) { return update, nil })
	rt, events := recordEvents(t)

	got, err := dispatchJSON(t, rt, "check_server_update")
	want := `{"updateAvailable":true,"currentVersion":"0.1.0","latestVersion":"0.1.70","notes":null,"canUpdate":true,"reason":"Install runs on the host Jean desktop app (native updater)","channel":"desktop"}`
	if err != nil || got != want {
		t.Fatalf("check = %s, %v", got, err)
	}

	got, err = dispatchJSON(t, rt, "apply_server_update")
	want = `{"success":true,"version":"0.1.70","message":"Update 0.1.70 requested on the host desktop app; it downloads, installs, and restarts there","restartScheduled":true}`
	if err != nil || got != want {
		t.Fatalf("apply = %s, %v", got, err)
	}
	if ev := events(); len(ev) != 1 || ev[0] != `host:install-desktop-update {"version":"0.1.70"}` {
		t.Fatalf("events = %v", ev)
	}

	// The MyGo updater reports no update once Jean is current.
	setAppVersion(t, "0.1.70")
	update = nil
	got, err = dispatchJSON(t, rt, "check_server_update")
	if err != nil || got != `{"updateAvailable":false,"currentVersion":"0.1.70","latestVersion":"0.1.70","notes":null,"canUpdate":false,"reason":null,"channel":"desktop"}` {
		t.Fatalf("check when current = %s, %v", got, err)
	}
	got, err = dispatchJSON(t, rt, "apply_server_update")
	if err != nil || got != `{"success":true,"version":"0.1.70","message":"Already running the latest version","restartScheduled":false}` {
		t.Fatalf("apply when current = %s, %v", got, err)
	}
}

func TestApplyRefusesWhileSessionsRun(t *testing.T) {
	if _, ok := registry.TryAcquireSendClaim("serverupdate-s1"); !ok {
		t.Fatal("claim")
	}
	defer registry.ReleaseActiveSend("serverupdate-s1")
	rt, _ := recordEvents(t)

	t.Setenv("JEAN_HEADLESS", "")
	if _, err := ApplyServerUpdate(context.Background(), rt); err == nil || err.Error() != "Cannot update Jean while 1 session is running. Stop active sessions first." {
		t.Fatalf("desktop: %v", err)
	}
	t.Setenv("JEAN_HEADLESS", "1")
	setVar(t, &eligibility, func() updateEligibilityResult { return updateEligibilityResult{canUpdate: true} })
	if _, err := ApplyServerUpdate(context.Background(), rt); err == nil || err.Error() != "Cannot update jean-server while 1 session is running. Stop active sessions first." {
		t.Fatalf("headless: %v", err)
	}
}

func TestHeadlessCheckReportsBlocksAndMissingAssets(t *testing.T) {
	t.Setenv("JEAN_HEADLESS", "1")
	setAppVersion(t, "0.1.0")
	rt, _ := recordEvents(t)

	setVar(t, &eligibility, func() updateEligibilityResult {
		return updateEligibilityResult{hardBlock: true, blockReason: core.Ptr("Running in a container; update the jean-server image instead")}
	})
	got, err := dispatchJSON(t, rt, "check_server_update")
	if err != nil || got != `{"updateAvailable":false,"currentVersion":"0.1.0","latestVersion":null,"notes":null,"canUpdate":false,"reason":"Running in a container; update the jean-server image instead","channel":"server"}` {
		t.Fatalf("hard block = %s, %v", got, err)
	}
	if _, err := dispatchJSON(t, rt, "apply_server_update"); err == nil || err.Error() != "Running in a container; update the jean-server image instead" {
		t.Fatalf("apply hard block: %v", err)
	}

	setVar(t, &eligibility, func() updateEligibilityResult { return updateEligibilityResult{canUpdate: true} })
	(&fakeRelease{serverManifest: `{"version":"0.2.0","notes":"fixes","platforms":{"linux-riscv64":{"url":"x","sha256":"y"}}}`}).start(t)
	key, err := currentPlatformKey()
	if err != nil {
		t.Skip(err)
	}
	got, err = dispatchJSON(t, rt, "check_server_update")
	want := fmt.Sprintf(`{"updateAvailable":true,"currentVersion":"0.1.0","latestVersion":"0.2.0","notes":"fixes","canUpdate":false,"reason":"No update asset for platform '%s' in server-latest.json","channel":"server"}`, key)
	if err != nil || got != want {
		t.Fatalf("missing asset = %s, %v", got, err)
	}

	(&fakeRelease{serverManifest: `{"platforms":{}}`}).start(t)
	if _, err := dispatchJSON(t, rt, "check_server_update"); err == nil || err.Error() != "Invalid server update manifest: missing field `version`" {
		t.Fatalf("bad manifest: %v", err)
	}
	setVar(t, &manifestURL, manifestURL+".missing")
	if _, err := dispatchJSON(t, rt, "check_server_update"); err == nil || err.Error() != "Failed to fetch server update manifest: HTTP 404 Not Found" {
		t.Fatalf("404: %v", err)
	}
}

func TestHeadlessApplyInstallsVerifiedBinary(t *testing.T) {
	key, err := currentPlatformKey()
	if err != nil {
		t.Skip(err)
	}
	t.Setenv("JEAN_HEADLESS", "1")
	setAppVersion(t, "0.1.0")
	setVar(t, &eligibility, func() updateEligibilityResult { return updateEligibilityResult{canUpdate: true} })
	exe := filepath.Join(t.TempDir(), "jean-server")
	if err := os.WriteFile(exe, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	setVar(t, &executablePath, func() (string, error) { return exe, nil })
	restarts := 0
	setVar(t, &scheduleRestart, func() { restarts++ })

	archive := tarGz(t, tarEntry{name: "jean-server-" + key, body: "new binary"})
	sum := sha256.Sum256(archive)
	release := &fakeRelease{
		serverManifest: `{"version":"v0.2.0","platforms":{"` + key + `":{"url":"{{base}}/jean-server.tar.gz","sha256":"deadbeef"}}}`,
		archive:        archive,
	}
	release.start(t)
	rt, events := recordEvents(t)

	// A bad checksum must leave the binary alone.
	if _, err := dispatchJSON(t, rt, "apply_server_update"); err == nil || !strings.HasPrefix(err.Error(), "Server update checksum mismatch (expected deadbeef, got ") {
		t.Fatalf("checksum: %v", err)
	}
	if data, _ := os.ReadFile(exe); string(data) != "old" || restarts != 0 {
		t.Fatalf("binary replaced despite bad checksum: %q, restarts %d", data, restarts)
	}

	release.serverManifest = strings.Replace(release.serverManifest, "deadbeef", hex.EncodeToString(sum[:])+"  jean-server.tar.gz", 1)
	got, err := dispatchJSON(t, rt, "apply_server_update")
	if err != nil || got != `{"success":true,"version":"0.2.0","message":"Installed jean-server 0.2.0; restart scheduled","restartScheduled":true}` {
		t.Fatalf("apply = %s, %v", got, err)
	}
	data, _ := os.ReadFile(exe)
	info, _ := os.Stat(exe)
	if string(data) != "new binary" || info.Mode().Perm() != 0o755 || restarts != 1 {
		t.Fatalf("installed %q mode %v restarts %d", data, info.Mode().Perm(), restarts)
	}
	wantEvents := []string{
		`server:update-progress {"stage":"downloading","version":"0.2.0"}`, // first, failed attempt
		`server:update-progress {"stage":"downloading","version":"0.2.0"}`,
		`server:update-progress {"stage":"installing","version":"0.2.0"}`,
		`server:update-progress {"stage":"restarting","version":"0.2.0"}`,
	}
	if ev := events(); strings.Join(ev, "\n") != strings.Join(wantEvents, "\n") {
		t.Fatalf("events = %v", ev)
	}
	if entries, _ := os.ReadDir(filepath.Dir(exe)); len(entries) != 1 {
		t.Fatalf("temp files left: %v", entries)
	}

	setAppVersion(t, "0.2.0")
	got, err = dispatchJSON(t, rt, "apply_server_update")
	if err != nil || got != `{"success":true,"version":"0.2.0","message":"Already running the latest version","restartScheduled":false}` {
		t.Fatalf("apply when current = %s, %v", got, err)
	}
}

// A local build (dev BuildMode) reads the same manifests as a release, but
// must never replace itself with a release binary.
func TestDevBuildsRefuseToUpdate(t *testing.T) {
	setVar(t, &jeanmcp.BuildMode, "dev")
	setAppVersion(t, "0.1.0")
	setVar(t, &eligibility, func() updateEligibilityResult { return updateEligibilityResult{canUpdate: true} })
	exe := filepath.Join(t.TempDir(), "jean-server")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	setVar(t, &executablePath, func() (string, error) { return exe, nil })
	setVar(t, &scheduleRestart, func() { t.Error("restart scheduled") })
	archive := tarGz(t, tarEntry{name: "jean-server", body: "release binary"})
	sum := sha256.Sum256(archive)
	platforms := `"linux-amd64":{"url":"{{base}}/jean-server.tar.gz","sha256":"` + hex.EncodeToString(sum[:]) + `"},"linux-arm64":{"url":"{{base}}/jean-server.tar.gz","sha256":"` + hex.EncodeToString(sum[:]) + `"}`
	(&fakeRelease{
		serverManifest: `{"version":"9.0.0","platforms":{` + platforms + `}}`,
		archive:        archive,
	}).start(t)
	rt, events := recordEvents(t)

	for _, host := range []struct{ headless, channel, product string }{
		{"1", "server", "This jean-server"},
		{"", "desktop", "This Jean"},
	} {
		t.Setenv("JEAN_HEADLESS", host.headless)
		reason := host.product + " is a development build, not a release, so it does not update itself. Rebuild it from source to update it."
		got, err := dispatchJSON(t, rt, "check_server_update")
		want := `{"updateAvailable":false,"currentVersion":"0.1.0","latestVersion":null,"notes":null,"canUpdate":false,"reason":"` + reason + `","channel":"` + host.channel + `"}`
		if err != nil || got != want {
			t.Errorf("check on %s host = %s, %v", host.channel, got, err)
		}
		if _, err := dispatchJSON(t, rt, "apply_server_update"); err == nil || err.Error() != reason {
			t.Errorf("apply on %s host: %v", host.channel, err)
		}
	}
	if data, _ := os.ReadFile(exe); string(data) != "old" {
		t.Fatalf("dev build replaced its binary: %q", data)
	}
	if ev := events(); len(ev) != 0 {
		t.Fatalf("events = %v", ev)
	}
}

// A host that cannot update itself (deb/rpm install) reports the update but
// refuses to apply it: the user downloads it on the host.
func TestDesktopHostManualUpdate(t *testing.T) {
	t.Setenv("JEAN_HEADLESS", "")
	setAppVersion(t, "0.1.0")
	setVar(t, &CheckDesktopUpdate, func(context.Context) (*DesktopUpdate, error) {
		return &DesktopUpdate{Version: "0.2.0", Manual: true}, nil
	})
	rt, events := recordEvents(t)

	got, err := dispatchJSON(t, rt, "check_server_update")
	want := `{"updateAvailable":true,"currentVersion":"0.1.0","latestVersion":"0.2.0","notes":null,"canUpdate":false,"reason":"The host Jean desktop app cannot update itself. Download the new version from https://jean.build on the host.","channel":"desktop"}`
	if err != nil || got != want {
		t.Fatalf("check = %s, %v", got, err)
	}
	if _, err := dispatchJSON(t, rt, "apply_server_update"); err == nil || err.Error() != "The host Jean desktop app cannot update itself. Download the new version from https://jean.build on the host." {
		t.Fatalf("apply: %v", err)
	}
	if ev := events(); len(ev) != 0 {
		t.Fatalf("events = %v", ev)
	}
}

func TestNewerRelease(t *testing.T) {
	(&fakeRelease{serverManifest: `{"version":"v1.2.0","notes":"new","platforms":{}}`}).start(t)
	for _, tc := range []struct {
		current string
		want    *DesktopUpdate
	}{
		{"1.1.0", &DesktopUpdate{Version: "1.2.0", Notes: "new", Manual: true}},
		{"1.2.0", nil},
		{"1.3.0", nil},
	} {
		got, err := NewerRelease(context.Background(), tc.current)
		if err != nil {
			t.Fatalf("%s: %v", tc.current, err)
		}
		if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
			t.Errorf("%s: got %+v, want %+v", tc.current, got, tc.want)
		}
	}
}
