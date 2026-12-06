package secrets

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func age(t *testing.T, path string, by time.Duration) {
	t.Helper()
	at := time.Now().Add(-by)
	must(t, os.Chtimes(path, at, at))
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	must(t, err)
	return info.Mode().Perm()
}

// The stem must match Rust's uuid::Uuid::new_v5(NAMESPACE_OID, ...).simple()
// so files saved by the Rust app are found again. Golden from Python's
// uuid.uuid5(uuid.NAMESPACE_OID, "s1\x00t1").hex.
func TestFileStemMatchesRustUUIDv5(t *testing.T) {
	if got := fileStem("s1", "t1"); got != "eb215c9ee9255198887c6a9303e14331" {
		t.Fatalf("stem = %s", got)
	}
}

// Ports of the Rust unit tests.

func TestWritesTrimmedValueToOwnerOnlyFilePerRequest(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "secrets")
	first, err := writeSecretFile(dir, fileStem("s1", "t1"), "  tskey-abc \n", RetentionForever)
	must(t, err)
	second, err := writeSecretFile(dir, fileStem("s1", "t2"), "tskey-abc", RetentionDay)
	must(t, err)

	if first.Path == second.Path || !strings.HasSuffix(second.Path, daySuffix) {
		t.Fatalf("paths %s %s", first.Path, second.Path)
	}
	if data, _ := os.ReadFile(first.Path); string(data) != "tskey-abc" {
		t.Fatalf("value = %q", data)
	}
	if runtime.GOOS != "windows" {
		if m := mode(t, first.Path); m != 0o600 {
			t.Fatalf("file mode %o", m)
		}
		if m := mode(t, dir); m != 0o700 {
			t.Fatalf("dir mode %o", m)
		}
	}
	if files, _ := os.ReadDir(dir); len(files) != 2 {
		t.Fatalf("no .partial files remain: %d files", len(files))
	}
}

func TestOwnerOnlyModesHoldUnderAPermissiveUmaskAndAnOpenDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no unix modes")
	}
	dir := filepath.Join(t.TempDir(), "secrets")
	must(t, os.Mkdir(dir, 0o777))
	must(t, os.Chmod(dir, 0o777))
	saved, err := writeSecretFile(dir, fileStem("s", "t"), "v", RetentionForever)
	must(t, err)
	entry := SecretEntry{Label: "l", Retention: RetentionForever}
	must(t, writeMeta(dir, fileStem("s", "t"), &entry))
	if mode(t, dir) != 0o700 || mode(t, saved.Path) != 0o600 || mode(t, metaPath(dir, fileStem("s", "t"))) != 0o600 {
		t.Fatalf("modes dir %o file %o meta %o", mode(t, dir), mode(t, saved.Path), mode(t, metaPath(dir, fileStem("s", "t"))))
	}
}

func TestRejectsEmptyOversizedAndDuplicateValues(t *testing.T) {
	dir := t.TempDir()
	stem := fileStem("s1", "t1")
	save := func(v string, r Retention) error { _, err := writeSecretFile(dir, stem, v, r); return err }
	if err := save("  \n", RetentionDay); err == nil || err.Error() != "The secret is empty" {
		t.Fatalf("empty: %v", err)
	}
	if err := save(strings.Repeat("x", maxSecretBytes+1), RetentionDay); err == nil || err.Error() != "The secret is too long (max 16384 bytes)" {
		t.Fatalf("oversized: %v", err)
	}
	must(t, save(strings.Repeat("x", maxSecretBytes), RetentionDay))
	for _, r := range []Retention{RetentionDay, RetentionForever} {
		if err := save("two", r); err == nil || err.Error() != "This secret is already saved. Forget it first." {
			t.Fatalf("duplicate %s: %v", r, err)
		}
	}
}

func TestForgetDeletesTheRequestFileSoItCanBeSavedAgain(t *testing.T) {
	dir := t.TempDir()
	stem := fileStem("s1", "t1")
	saved, err := writeSecretFile(dir, stem, "one", RetentionForever)
	must(t, err)
	if got := findSaved(dir, stem); got == nil || got.Path != saved.Path {
		t.Fatalf("found %v", got)
	}
	must(t, forget(dir, stem))
	if findSaved(dir, stem) != nil {
		t.Fatal("still saved")
	}
	must(t, forget(dir, stem))
	_, err = writeSecretFile(dir, stem, "two", RetentionDay)
	must(t, err)
}

func entry(stem, label string, savedAt uint64) SecretEntry {
	return SecretEntry{ID: stem, Label: label, SessionID: "s1", ToolCallID: "t", OwnerID: "project:p1", Retention: RetentionForever, SavedAt: savedAt}
}

func TestListsSavedSecretsNewestFirstWithoutValues(t *testing.T) {
	dir := t.TempDir()
	old, newer, orphan := fileStem("s1", "a"), fileStem("s1", "b"), fileStem("s1", "c")
	for _, c := range []struct {
		stem, label string
		at          uint64
	}{{old, "Old key", 10}, {newer, "New key", 20}} {
		_, err := writeSecretFile(dir, c.stem, "secret-value", RetentionForever)
		must(t, err)
		e := entry(c.stem, c.label, c.at)
		must(t, writeMeta(dir, c.stem, &e))
	}
	o := entry(orphan, "Gone", 30)
	must(t, writeMeta(dir, orphan, &o))

	listed := listEntries(dir)
	if !reflect.DeepEqual(listed, []SecretEntry{entry(newer, "New key", 20), entry(old, "Old key", 10)}) {
		t.Fatalf("listed = %+v", listed)
	}
	data, _ := json.Marshal(listed)
	if bytes.Contains(data, []byte("secret-value")) {
		t.Fatal("value listed")
	}
	if _, err := os.Stat(metaPath(dir, orphan)); !os.IsNotExist(err) {
		t.Fatal("orphan info not removed")
	}
	must(t, forget(dir, newer))
	if listed := listEntries(dir); !reflect.DeepEqual(listed, []SecretEntry{entry(old, "Old key", 10)}) {
		t.Fatalf("after forget = %+v", listed)
	}
}

func TestFindsSecretByLabelOnlyForItsOwner(t *testing.T) {
	dir := t.TempDir()
	mine, other := fileStem("s1", "a"), fileStem("s2", "b")
	saved, err := writeSecretFile(dir, mine, "v1", RetentionForever)
	must(t, err)
	e := entry(mine, "Deploy token", 10)
	must(t, writeMeta(dir, mine, &e))
	_, err = writeSecretFile(dir, other, "v2", RetentionForever)
	must(t, err)
	foreign := entry(other, "Other token", 20)
	foreign.OwnerID = "project:p2"
	must(t, writeMeta(dir, other, &foreign))

	found, err := findByLabel(dir, "project:p1", "  deploy TOKEN ")
	if err != nil || found.Path != saved.Path {
		t.Fatalf("found %+v %v", found, err)
	}
	_, err = findByLabel(dir, "project:p1", "Other token")
	if err == nil || !strings.Contains(err.Error(), "Saved labels: Deploy token") || strings.Contains(err.Error(), "Other token") {
		t.Fatalf("err = %v", err)
	}
	if _, err := findByLabel(dir, "project:p2", "Other token"); err != nil {
		t.Fatal(err)
	}
	if _, err := findByLabel(dir, "project:p3", "Deploy token"); err == nil || !strings.Contains(err.Error(), "No saved secrets") {
		t.Fatalf("err = %v", err)
	}
}

func TestReadsInfoFilesFromBeforeOwnerScope(t *testing.T) {
	dir := t.TempDir()
	stem := fileStem("s1", "a")
	_, err := writeSecretFile(dir, stem, "v", RetentionForever)
	must(t, err)
	must(t, os.WriteFile(metaPath(dir, stem), []byte(`{"label":"Old","sessionId":"s1","toolCallId":"a","projectId":"p1","projectName":"Jean","retention":"forever","savedAt":1}`), 0o600))
	listed := listEntries(dir)
	if len(listed) != 1 || listed[0].OwnerID != "project:p1" || listed[0].OwnerName != "Jean" || listed[0].ID != stem {
		t.Fatalf("listed = %+v", listed)
	}
	// An info file missing a required field is skipped, as serde fails it.
	must(t, os.WriteFile(metaPath(dir, stem), []byte(`{"label":"Old","sessionId":"s1","retention":"forever","savedAt":1}`), 0o600))
	if listed := listEntries(dir); len(listed) != 0 {
		t.Fatalf("listed = %+v", listed)
	}
}

func TestSweepDeletesOnlyExpiredDaySecrets(t *testing.T) {
	dir := t.TempDir()
	save := func(tool string, r Retention) string {
		saved, err := writeSecretFile(dir, fileStem("s1", tool), "v", r)
		must(t, err)
		return saved.Path
	}
	freshDay := save("t1", RetentionDay)
	oldDay := save("t2", RetentionDay)
	oldForever := save("t3", RetentionForever)
	oldDayMeta := metaPath(dir, fileStem("s1", "t2"))
	must(t, os.WriteFile(oldDayMeta, []byte("{}"), 0o600))
	partial := filepath.Join(dir, "leftover"+partialExt)
	must(t, os.WriteFile(partial, []byte("v"), 0o600))
	age(t, oldDay, day+time.Minute)
	age(t, oldForever, 30*day)
	age(t, partial, day+time.Minute)

	sweepExpired(dir)

	for path, want := range map[string]bool{freshDay: true, oldDay: false, oldForever: true, oldDayMeta: false, partial: false} {
		if _, err := os.Stat(path); (err == nil) != want {
			t.Errorf("%s exists=%v want %v", filepath.Base(path), err == nil, want)
		}
	}
}

func TestConcurrentSavesOfOneCardKeepOneWholeValue(t *testing.T) {
	dir := t.TempDir()
	stem := fileStem("s", "t")
	value := strings.Repeat("v", maxSecretBytes)
	var wg sync.WaitGroup
	var okCount int32
	var mu sync.Mutex
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fileMu.Lock()
			_, err := writeSecretFile(dir, stem, value, RetentionForever)
			fileMu.Unlock()
			if err == nil {
				mu.Lock()
				okCount++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	data, err := os.ReadFile(filePath(dir, stem, RetentionForever))
	if okCount != 1 || err != nil || string(data) != value {
		t.Fatalf("ok=%d len=%d err=%v", okCount, len(data), err)
	}
}

// End to end through the command dispatcher.

type fixture struct {
	t       *testing.T
	rt      *core.Runtime
	session string
	events  *bytes.Buffer
	logs    *bytes.Buffer
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), "")
	must(t, err)
	dir := t.TempDir()
	projects := `{"projects":[{"id":"p1","name":"Proj","path":"` + dir + `","default_branch":"main","added_at":1,"order":0},` +
		`{"id":"p2","name":"Other","path":"` + dir + `","default_branch":"main","added_at":1,"order":1}],` +
		`"worktrees":[{"id":"wt1","project_id":"p1","name":"w","path":"` + dir + `","branch":"b","created_at":1,"order":0},` +
		`{"id":"wt2","project_id":"p2","name":"w2","path":"` + dir + `","branch":"b","created_at":1,"order":0}]}`
	must(t, os.WriteFile(filepath.Join(rt.DataDir, "projects.json"), []byte(projects), 0o644))
	index, err := store.LoadIndex(rt, "wt1")
	must(t, err)

	f := &fixture{t: t, rt: rt, session: index.Sessions[0].ID, events: &bytes.Buffer{}, logs: &bytes.Buffer{}}
	var mu sync.Mutex
	unsubscribe := rt.Subscribe(func(event string, payload json.RawMessage) {
		mu.Lock()
		defer mu.Unlock()
		f.events.WriteString(event + " " + string(payload) + "\n")
	})
	t.Cleanup(unsubscribe)
	prev := log.Writer()
	log.SetOutput(f.logs)
	t.Cleanup(func() { log.SetOutput(prev) })
	return f
}

func (f *fixture) otherSession() string {
	f.t.Helper()
	index, err := store.LoadIndex(f.rt, "wt2")
	must(f.t, err)
	return index.Sessions[0].ID
}

func (f *fixture) call(name string, args any) (string, error) {
	f.t.Helper()
	data, err := json.Marshal(args)
	must(f.t, err)
	raw, err := core.Dispatch(context.Background(), f.rt, name, data)
	return string(raw), err
}

func (f *fixture) mustCall(name string, args any) string {
	f.t.Helper()
	raw, err := f.call(name, args)
	must(f.t, err)
	return raw
}

const value = "sk-live-TOP-SECRET-0123456789"

func TestCommandsRoundTripAndNeverExposeTheValue(t *testing.T) {
	f := newFixture(t)
	var results []string
	keep := func(s string) string { results = append(results, s); return s }

	saved := keep(f.mustCall("save_secret_request", map[string]any{
		"session_id": f.session, "toolCallId": "call-1", "label": "  Deploy token  ", "secret": "  " + value + "\n", "retention": "forever",
	}))
	var got SavedSecret
	must(t, json.Unmarshal([]byte(saved), &got))
	want := filepath.Join(f.rt.DataDir, "secrets", fileStem(f.session, "call-1"))
	if got.Path != want || got.Retention != RetentionForever || saved != `{"path":`+mustJSON(t, want)+`,"retention":"forever"}` {
		t.Fatalf("saved = %s", saved)
	}
	if data, _ := os.ReadFile(got.Path); string(data) != value {
		t.Fatalf("file = %q", data)
	}

	status := keep(f.mustCall("secret_request_status", map[string]any{"sessionId": f.session, "toolCallId": "call-1"}))
	if status != saved {
		t.Fatalf("status = %s", status)
	}
	if missing := f.mustCall("secret_request_status", map[string]any{"sessionId": f.session, "toolCallId": "nope"}); missing != "null" {
		t.Fatalf("missing status = %s", missing)
	}

	listed := keep(f.mustCall("list_secrets", map[string]any{"sessionId": f.session}))
	var entries []SecretEntry
	must(t, json.Unmarshal([]byte(listed), &entries))
	if len(entries) != 1 || entries[0].Label != "Deploy token" || entries[0].OwnerID != "project:p1" || entries[0].OwnerName != "Proj" || entries[0].ID != fileStem(f.session, "call-1") {
		t.Fatalf("listed = %s", listed)
	}
	if strings.Contains(listed, got.Path) || strings.Contains(listed, `"path"`) {
		t.Fatalf("list exposes the path: %s", listed)
	}

	// A session of another project sees nothing unless allOwners.
	other := f.otherSession()
	if l := keep(f.mustCall("list_secrets", map[string]any{"sessionId": other})); l != "[]" {
		t.Fatalf("other project list = %s", l)
	}
	if l := keep(f.mustCall("list_secrets", map[string]any{"sessionId": other, "all_owners": true})); !strings.Contains(l, "Deploy token") {
		t.Fatalf("all owners = %s", l)
	}
	if found, err := GetSecret(f.rt, f.session, "deploy token"); err != nil || found.Path != got.Path {
		t.Fatalf("get_secret = %+v %v", found, err)
	}
	if _, err := GetSecret(f.rt, other, "deploy token"); err == nil || strings.Contains(err.Error(), "Deploy token") {
		t.Fatalf("foreign get_secret err = %v", err)
	}

	// Saving the same card twice fails and keeps the first value.
	if _, err := f.call("save_secret_request", map[string]any{"sessionId": f.session, "toolCallId": "call-1", "label": "x", "secret": "other", "retention": "day"}); err == nil || err.Error() != "This secret is already saved. Forget it first." {
		t.Fatalf("resave err = %v", err)
	}

	keep(f.mustCall("forget_secret_request", map[string]any{"sessionId": f.session, "toolCallId": "call-1"}))
	if _, err := os.Stat(got.Path); !os.IsNotExist(err) {
		t.Fatal("forget left the file")
	}

	saved2 := keep(f.mustCall("save_secret_request", map[string]any{"sessionId": f.session, "toolCallId": "call-2", "label": "Day key", "secret": value, "retention": "day"}))
	if !strings.HasSuffix(strings.TrimSuffix(saved2, `","retention":"day"}`), daySuffix) {
		t.Fatalf("day save = %s", saved2)
	}
	del := keep(f.mustCall("delete_secret", map[string]any{"id": fileStem(f.session, "call-2")}))
	if del != "null" {
		t.Fatalf("delete = %s", del)
	}
	if files, _ := os.ReadDir(Dir(f.rt)); len(files) != 0 {
		t.Fatalf("files left: %d", len(files))
	}

	events := f.events.String()
	if strings.Count(events, `cache:invalidate {"keys":["secret-request"]}`) != 4 || strings.Count(events, "\n") != 4 {
		t.Fatalf("events = %s", events)
	}
	for name, text := range map[string]string{"events": events, "logs": f.logs.String(), "results": strings.Join(results, "\n")} {
		if strings.Contains(text, value) || strings.Contains(text, "TOP-SECRET") {
			t.Fatalf("%s contain the secret value: %s", name, text)
		}
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	must(t, err)
	return string(data)
}

func TestErrorsNeverEchoTheValue(t *testing.T) {
	f := newFixture(t)
	cases := []map[string]any{
		{"sessionId": f.session, "toolCallId": "c", "label": "l", "secret": value, "retention": "weekly"},
		{"sessionId": f.session, "toolCallId": "c", "label": 5, "secret": value, "retention": "day"},
		{"sessionId": "unknown-session", "toolCallId": "c", "label": "l", "secret": value, "retention": "day"},
		{"sessionId": f.session, "toolCallId": "c", "label": "l", "secret": value + strings.Repeat("x", maxSecretBytes), "retention": "day"},
		{"sessionId": f.session, "toolCallId": "c", "label": "l", "retention": "day"},
	}
	for i, args := range cases {
		_, err := f.call("save_secret_request", args)
		if err == nil || strings.Contains(err.Error(), "TOP-SECRET") {
			t.Fatalf("case %d: err = %v", i, err)
		}
	}
	if _, err := f.call("save_secret_request", cases[2]); err.Error() != "Unknown session: unknown-session" {
		t.Fatalf("unknown session err = %v", err)
	}
	if _, err := f.call("save_secret_request", cases[4]); err.Error() != "Missing field: secret" {
		t.Fatalf("missing err = %v", err)
	}
	if _, err := f.call("save_secret_request", cases[0]); !strings.Contains(err.Error(), "unknown variant `weekly`, expected `forever` or `day`") {
		t.Fatalf("variant err = %v", err)
	}
	if f.events.Len() != 0 || strings.Contains(f.logs.String(), "TOP-SECRET") {
		t.Fatalf("events %q logs %q", f.events.String(), f.logs.String())
	}
	if files, _ := os.ReadDir(Dir(f.rt)); len(files) != 0 {
		t.Fatalf("failed saves left %d files", len(files))
	}
}

func TestIDsCannotEscapeTheSecretsDir(t *testing.T) {
	f := newFixture(t)
	outside := filepath.Join(f.rt.DataDir, "victim")
	must(t, os.WriteFile(outside, []byte("keep"), 0o600))
	must(t, os.WriteFile(outside+metaExt, []byte("keep"), 0o600))

	for _, id := range []string{"../victim", "..", "", "/etc/passwd", strings.Repeat("a", 31), strings.Repeat("a", 33), strings.Repeat("g", 32), "../" + strings.Repeat("a", 29), strings.Repeat("a", 30) + "\x00a"} {
		if _, err := f.call("delete_secret", map[string]any{"id": id}); err == nil || err.Error() != "Invalid secret id" {
			t.Fatalf("delete %q: err = %v", id, err)
		}
	}
	if _, err := f.call("delete_secret", map[string]any{}); err == nil || err.Error() != "Missing field: id" {
		t.Fatalf("missing id: %v", err)
	}

	// Hostile session and tool call ids only feed the hash.
	for _, ids := range [][2]string{{f.session, "../../victim"}, {f.session, "/etc/passwd"}, {f.session, "..\\..\\victim"}} {
		raw := f.mustCall("save_secret_request", map[string]any{"sessionId": ids[0], "toolCallId": ids[1], "label": "l", "secret": "v", "retention": "forever"})
		var saved SavedSecret
		must(t, json.Unmarshal([]byte(raw), &saved))
		if filepath.Dir(saved.Path) != Dir(f.rt) || len(filepath.Base(saved.Path)) != 32 {
			t.Fatalf("path escaped: %s", saved.Path)
		}
		f.mustCall("forget_secret_request", map[string]any{"sessionId": ids[0], "toolCallId": ids[1]})
		if s := f.mustCall("secret_request_status", map[string]any{"sessionId": "../../", "toolCallId": ids[1]}); s != "null" {
			t.Fatalf("status = %s", s)
		}
	}
	for _, p := range []string{outside, outside + metaExt} {
		if data, err := os.ReadFile(p); err != nil || string(data) != "keep" {
			t.Fatalf("%s touched: %q %v", p, data, err)
		}
	}
}

func TestSaveDoesNotFollowAPlantedPartialSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges")
	}
	f := newFixture(t)
	dir := Dir(f.rt)
	must(t, os.MkdirAll(dir, 0o700))
	target := filepath.Join(t.TempDir(), "target")
	must(t, os.WriteFile(target, []byte("keep"), 0o644))
	stem := fileStem(f.session, "c")
	must(t, os.Symlink(target, filepath.Join(dir, stem+partialExt)))

	f.mustCall("save_secret_request", map[string]any{"sessionId": f.session, "toolCallId": "c", "label": "l", "secret": value, "retention": "forever"})
	if data, _ := os.ReadFile(target); string(data) != "keep" {
		t.Fatalf("symlink target written: %q", data)
	}
	if info, err := os.Lstat(filepath.Join(dir, stem)); err != nil || !info.Mode().IsRegular() || mode(t, filepath.Join(dir, stem)) != 0o600 {
		t.Fatalf("saved file: %v %v", info, err)
	}
}

func TestSweepExpiredSecretsDropsTheSecretFromTheList(t *testing.T) {
	f := newFixture(t)
	saved, err := SaveSecretRequest(f.rt, f.session, "c", "l", "v", RetentionDay)
	must(t, err)
	age(t, saved.Path, day+time.Minute)
	SweepExpiredSecrets(f.rt)
	if _, err := os.Stat(saved.Path); !os.IsNotExist(err) {
		t.Fatal("expired secret kept")
	}
	if l := f.mustCall("list_secrets", map[string]any{"sessionId": f.session}); l != "[]" {
		t.Fatalf("list after sweep = %s", l)
	}
}
