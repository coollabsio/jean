package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/jeanmcp"
	"github.com/coollabsio/jean/internal/platform"
)

// fakeShell records what the commands asked MyGo to do.
type fakeShell struct {
	mu        sync.Mutex
	openPaths []string
	savePath  string
	button    int
	opened    []string
	revealed  []string
	clipboard map[transfer.Format][]byte
	notified  []string
	messages  []mygo.MessageOptions
	openOpts  []mygo.OpenDialogOptions
	update    *UpdateInfo
	installed bool
}

func (f *fakeShell) OpenDialog(o mygo.OpenDialogOptions) ([]string, error) {
	f.openOpts = append(f.openOpts, o)
	return f.openPaths, nil
}
func (f *fakeShell) SaveDialog(mygo.SaveDialogOptions) (string, error) { return f.savePath, nil }
func (f *fakeShell) MessageDialog(o mygo.MessageOptions) (mygo.MessageResult, error) {
	f.messages = append(f.messages, o)
	return mygo.MessageResult{Button: f.button}, nil
}
func (f *fakeShell) OpenExternal(url string) error { f.opened = append(f.opened, url); return nil }
func (f *fakeShell) OpenPath(path string) error    { f.opened = append(f.opened, path); return nil }
func (f *fakeShell) ShowItemInFolder(path string)  { f.revealed = append(f.revealed, path) }
func (f *fakeShell) ReadClipboard(format transfer.Format) ([]byte, error) {
	if data, ok := f.clipboard[format]; ok {
		return data, nil
	}
	return nil, transfer.ErrFormat
}
func (f *fakeShell) WriteClipboard(format transfer.Format, data []byte) error {
	f.clipboard = map[transfer.Format][]byte{format: data}
	return nil
}
func (f *fakeShell) Notify(title, body string) error {
	f.notified = append(f.notified, title+"|"+body)
	return nil
}
func (f *fakeShell) Version() string { return "9.9.9" }
func (f *fakeShell) Relaunch()       {}
func (f *fakeShell) Exit(int)        {}
func (f *fakeShell) CheckUpdate(context.Context) (*UpdateInfo, error) {
	return f.update, nil
}
func (f *fakeShell) InstallUpdate(_ context.Context, progress func(int64, int64)) error {
	progress(50, 100)
	progress(100, 100)
	f.installed = true
	return nil
}

func useFakeShell(t *testing.T) *fakeShell {
	t.Helper()
	fake := &fakeShell{}
	prev := native
	native = fake
	t.Cleanup(func() { native = prev })
	return fake
}

func newRuntime(t *testing.T) *core.Runtime {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

// invoke runs a command as the desktop window (local) or a WebSocket client.
func invoke(t *testing.T, rt *core.Runtime, local bool, command string, args any) (json.RawMessage, error) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if local {
		ctx = core.WithLocal(ctx)
	}
	return core.Dispatch(ctx, rt, command, raw)
}

func mustInvoke(t *testing.T, rt *core.Runtime, command string, args any) string {
	t.Helper()
	out, err := invoke(t, rt, true, command, args)
	if err != nil {
		t.Fatalf("%s: %v", command, err)
	}
	return string(out)
}

func TestLocalCommandsAreUnknownOverWebSocket(t *testing.T) {
	rt := newRuntime(t)
	for _, command := range []string{
		"dialog_open", "dialog_save", "dialog_ask", "dialog_message",
		"opener_open_url", "opener_open_path", "opener_reveal_path",
		"clipboard_write_image", "fs_read_file_base64",
		"app_get_version", "app_relaunch", "app_exit", "path_home_dir",
		"updater_check", "updater_install",
		"read_clipboard_text", "write_clipboard_text", "read_clipboard_image",
		"save_file_as", "install_remote_jean_server", "list_ssh_config_hosts", "test_ssh_connection",
	} {
		_, err := invoke(t, rt, false, command, map[string]any{"path": "/etc/passwd", "url": "https://x"})
		if err == nil || err.Error() != "Unknown command: "+command {
			t.Errorf("%s over WebSocket: got %v, want Unknown command", command, err)
		}
	}
}

func TestWebSocketArmsErrors(t *testing.T) {
	rt := newRuntime(t)
	for command, want := range map[string]string{
		"send_native_notification": "Native notifications are only available in the desktop app",
		"save_dropped_image":       "Native file drops are only available in the desktop app",
		"open_file_in_default_app": "Opening native applications is only available in the desktop app",
		"open_project_on_github":   "Opening a browser is only available in the desktop app",
		"open_branch_on_github":    "Opening a browser is only available in the desktop app",
		"stop_http_server":         "Cannot stop HTTP server from a WebSocket connection",
	} {
		_, err := invoke(t, rt, false, command, map[string]any{"title": "x", "path": "/tmp/a"})
		if err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %q", command, err, want)
		}
	}
}

func TestDialogOpenReturnsStringOrListOrNull(t *testing.T) {
	rt := newRuntime(t)
	fake := useFakeShell(t)

	fake.openPaths = []string{"/a", "/b"}
	if got := mustInvoke(t, rt, "dialog_open", map[string]any{"directory": true}); got != `"/a"` {
		t.Errorf("single = %s", got)
	}
	got := mustInvoke(t, rt, "dialog_open", map[string]any{
		"multiple": true,
		"filters":  []map[string]any{{"name": "Images", "extensions": []string{"png"}}},
	})
	if got != `["/a","/b"]` {
		t.Errorf("multiple = %s", got)
	}
	if f := fake.openOpts[1].Filters; len(f) != 1 || f[0].Name != "Images" || f[0].Extensions[0] != "png" {
		t.Errorf("filters = %+v", f)
	}
	fake.openPaths = nil
	if got := mustInvoke(t, rt, "dialog_open", map[string]any{"multiple": true}); got != "null" {
		t.Errorf("cancel = %s", got)
	}
	if got := mustInvoke(t, rt, "dialog_save", map[string]any{"defaultPath": "x"}); got != "null" {
		t.Errorf("save cancel = %s", got)
	}
	fake.savePath = "/tmp/new"
	if got := mustInvoke(t, rt, "dialog_save", nil); got != `"/tmp/new"` {
		t.Errorf("save = %s", got)
	}
}

func TestDialogAskReportsTheOKButton(t *testing.T) {
	rt := newRuntime(t)
	fake := useFakeShell(t)

	if got := mustInvoke(t, rt, "dialog_ask", map[string]any{"message": "Quit?", "kind": "warning"}); got != "true" {
		t.Errorf("ok = %s", got)
	}
	if m := fake.messages[0]; m.Type != mygo.MessageWarning || m.Buttons[0] != "OK" || m.Buttons[1] != "Cancel" || m.CancelButton != 1 {
		t.Errorf("options = %+v", m)
	}
	fake.button = 1
	if got := mustInvoke(t, rt, "dialog_ask", map[string]any{"message": "Quit?", "okLabel": "Quit", "cancelLabel": "Stay"}); got != "false" {
		t.Errorf("cancel = %s", got)
	}
	if b := fake.messages[1].Buttons; b[0] != "Quit" || b[1] != "Stay" {
		t.Errorf("labels = %v", b)
	}
	if _, err := invoke(t, rt, true, "dialog_message", map[string]any{"message": "x", "kind": "fatal"}); err == nil {
		t.Error("unknown kind accepted")
	}
}

func TestOpenURLAllowsOnlyWebAndMailLinks(t *testing.T) {
	rt := newRuntime(t)
	fake := useFakeShell(t)
	for _, ok := range []string{"https://github.com/coollabsio/jean", "http://localhost:3456", "mailto:hi@example.com"} {
		mustInvoke(t, rt, "opener_open_url", map[string]any{"url": ok})
	}
	for _, bad := range []string{"file:///etc/passwd", "javascript:alert(1)", "smb://host/share", "https://", "", "/tmp/x"} {
		if _, err := invoke(t, rt, true, "opener_open_url", map[string]any{"url": bad}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if len(fake.opened) != 3 {
		t.Errorf("opened = %v", fake.opened)
	}
}

func TestOpenAndRevealPathNeedAnExistingAbsolutePath(t *testing.T) {
	rt := newRuntime(t)
	fake := useFakeShell(t)
	dir := t.TempDir()
	mustInvoke(t, rt, "opener_open_path", map[string]any{"path": dir})
	mustInvoke(t, rt, "opener_reveal_path", map[string]any{"path": dir})
	for _, bad := range []string{"relative/path", filepath.Join(dir, "missing")} {
		if _, err := invoke(t, rt, true, "opener_open_path", map[string]any{"path": bad}); err == nil {
			t.Errorf("open %q accepted", bad)
		}
	}
	if len(fake.opened) != 1 || len(fake.revealed) != 1 {
		t.Errorf("opened=%v revealed=%v", fake.opened, fake.revealed)
	}
}

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestClipboardCommands(t *testing.T) {
	rt := newRuntime(t)
	fake := useFakeShell(t)

	if got := mustInvoke(t, rt, "read_clipboard_text", nil); got != `""` {
		t.Errorf("empty clipboard text = %s", got)
	}
	if got := mustInvoke(t, rt, "read_clipboard_image", nil); got != "null" {
		t.Errorf("empty clipboard image = %s", got)
	}
	mustInvoke(t, rt, "write_clipboard_text", map[string]any{"text": "héllo"})
	if got := mustInvoke(t, rt, "read_clipboard_text", nil); got != `"héllo"` {
		t.Errorf("text = %s", got)
	}

	img := pngBytes(t, 2, 1)
	mustInvoke(t, rt, "clipboard_write_image", map[string]any{"pngBase64": base64.StdEncoding.EncodeToString(img)})
	if !bytes.Equal(fake.clipboard[transfer.PNG], img) {
		t.Fatal("PNG not written")
	}
	var got platform.ClipboardImage
	if err := json.Unmarshal([]byte(mustInvoke(t, rt, "read_clipboard_image", nil)), &got); err != nil {
		t.Fatal(err)
	}
	if got.MimeType != "image/png" || got.Data != base64.StdEncoding.EncodeToString(img) {
		t.Errorf("image = %+v", got)
	}
	if _, err := invoke(t, rt, true, "clipboard_write_image", map[string]any{"pngBase64": base64.StdEncoding.EncodeToString([]byte("GIF89a"))}); err == nil {
		t.Error("non-PNG accepted")
	}
}

func TestReadFileBase64(t *testing.T) {
	rt := newRuntime(t)
	path := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(path, []byte("hi\x00there"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := mustInvoke(t, rt, "fs_read_file_base64", map[string]any{"path": path}); got != `"`+base64.StdEncoding.EncodeToString([]byte("hi\x00there"))+`"` {
		t.Errorf("got %s", got)
	}
	for _, bad := range []string{"note.txt", filepath.Dir(path), filepath.Join(filepath.Dir(path), "missing")} {
		if _, err := invoke(t, rt, true, "fs_read_file_base64", map[string]any{"path": bad}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func releaseBuild(t *testing.T) {
	t.Helper()
	prev := jeanmcp.BuildMode
	jeanmcp.BuildMode = "prod"
	t.Cleanup(func() { jeanmcp.BuildMode = prev })
}

func TestUpdaterCheckAndInstallEmitsProgress(t *testing.T) {
	rt := newRuntime(t)
	fake := useFakeShell(t)
	releaseBuild(t)
	if got := mustInvoke(t, rt, "updater_check", nil); got != "null" {
		t.Errorf("up to date = %s", got)
	}
	fake.update = &UpdateInfo{Version: "2.0.0", Notes: "new", Date: "2026-12-01T00:00:00Z"}
	if got := mustInvoke(t, rt, "updater_check", nil); got != `{"version":"2.0.0","notes":"new","date":"2026-12-01T00:00:00Z","manual":false}` {
		t.Errorf("check = %s", got)
	}
	var events []string
	unsub := rt.Subscribe(func(event string, payload json.RawMessage) { events = append(events, event+" "+string(payload)) })
	defer unsub()
	mustInvoke(t, rt, "updater_install", nil)
	want := []string{`updater:progress {"downloaded":50,"total":100}`, `updater:progress {"downloaded":100,"total":100}`}
	if !fake.installed || strings.Join(events, ";") != strings.Join(want, ";") {
		t.Errorf("events = %v", events)
	}
	if got := mustInvoke(t, rt, "app_get_version", nil); got != `"9.9.9"` {
		t.Errorf("version = %s", got)
	}
}

// A local build never offers or installs a release update.
func TestUpdaterIgnoresUpdatesInDevBuilds(t *testing.T) {
	rt := newRuntime(t)
	fake := useFakeShell(t)
	fake.update = &UpdateInfo{Version: "2.0.0"}
	if got := mustInvoke(t, rt, "updater_check", nil); got != "null" {
		t.Errorf("dev build check = %s", got)
	}
	if _, err := invoke(t, rt, true, "updater_install", nil); err == nil || fake.installed {
		t.Errorf("dev build installed an update: %v", err)
	}
}

func TestNotificationAndSaveFileAs(t *testing.T) {
	rt := newRuntime(t)
	fake := useFakeShell(t)
	mustInvoke(t, rt, "send_native_notification", map[string]any{"title": "Done", "body": "Session finished"})
	mustInvoke(t, rt, "send_native_notification", map[string]any{"title": "Only title"})
	if strings.Join(fake.notified, ";") != "Done|Session finished;Only title|" {
		t.Errorf("notified = %v", fake.notified)
	}

	src := filepath.Join(t.TempDir(), "report.md")
	if err := os.WriteFile(src, []byte("# hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := mustInvoke(t, rt, "save_file_as", map[string]any{"sourcePath": src}); got != "false" {
		t.Errorf("cancel = %s", got)
	}
	fake.savePath = src
	if got := mustInvoke(t, rt, "save_file_as", map[string]any{"sourcePath": src}); got != "true" {
		t.Errorf("same file = %s", got)
	}
	fake.savePath = filepath.Join(t.TempDir(), "copy.md")
	if got := mustInvoke(t, rt, "save_file_as", map[string]any{"sourcePath": src}); got != "true" {
		t.Errorf("save = %s", got)
	}
	if b, _ := os.ReadFile(fake.savePath); string(b) != "# hi" {
		t.Errorf("copy = %q", b)
	}
	if _, err := invoke(t, rt, true, "save_file_as", map[string]any{"sourcePath": src + ".missing"}); err == nil {
		t.Error("missing source accepted")
	}
}

func TestSaveDroppedImageHandsTheFileToSavePastedImage(t *testing.T) {
	rt := newRuntime(t)
	dir := t.TempDir()
	photo := filepath.Join(dir, "Photo.JPEG")
	if err := os.WriteFile(photo, []byte("jpeg-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := mustInvoke(t, rt, "save_dropped_image", map[string]any{"sourcePath": photo, "sessionId": "s1"})
	var saved struct{ Path string }
	if err := json.Unmarshal([]byte(out), &saved); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(saved.Path)
	if err != nil || filepath.Ext(saved.Path) != ".jpg" || string(data) != "jpeg-bytes" {
		t.Fatalf("unexpected saved image %q: %v", saved.Path, err)
	}
	doc := filepath.Join(dir, "notes.pdf")
	_ = os.WriteFile(doc, []byte("pdf"), 0o644)
	if _, err := invoke(t, rt, true, "save_dropped_image", map[string]any{"sourcePath": doc}); err == nil ||
		err.Error() != "Invalid image type: .pdf. Allowed types: png, jpg, jpeg, gif, webp" {
		t.Errorf("pdf: %v", err)
	}
}

func TestNativeOpenOverWebSocketNeedsPermission(t *testing.T) {
	rt := newRuntime(t)
	var launched []launch
	prevStart := startLaunch
	startLaunch = func(l launch) error { launched = append(launched, l); return nil }
	prevAllow := platform.AllowNativeOpenEnabled()
	t.Cleanup(func() {
		startLaunch = prevStart
		platform.SetAllowNativeOpen(prevAllow)
	})
	dir := t.TempDir()

	platform.SetAllowNativeOpen(false)
	if !platform.IsRunningInWSL() {
		_, err := invoke(t, rt, false, "open_worktree_in_finder", map[string]any{"worktree_path": dir})
		if err == nil || !strings.Contains(err.Error(), "only available in the desktop app") {
			t.Errorf("gated open: %v", err)
		}
		if len(launched) != 0 {
			t.Fatal("launched without permission")
		}
	}
	// The desktop window never needs the flag.
	mustInvoke(t, rt, "open_worktree_in_editor", map[string]any{"worktreePath": dir, "editor": "zed"})
	platform.SetAllowNativeOpen(true)
	if _, err := invoke(t, rt, false, "open_worktree_in_finder", map[string]any{"worktreePath": dir}); err != nil {
		t.Errorf("allowed open: %v", err)
	}
	if len(launched) != 2 {
		t.Errorf("launched = %+v", launched)
	}
}

func TestOpenWorktreeInEditorSeedsJeanJSON(t *testing.T) {
	rt := newRuntime(t)
	prev := startLaunch
	startLaunch = func(launch) error { return nil }
	t.Cleanup(func() { startLaunch = prev })
	path := filepath.Join(t.TempDir(), "jean.json")
	mustInvoke(t, rt, "open_worktree_in_editor", map[string]any{"worktreePath": path})
	if b, _ := os.ReadFile(path); string(b) != jeanJSONTemplate {
		t.Errorf("jean.json = %q", b)
	}
}

func TestEditorNotFoundMessage(t *testing.T) {
	prev := startLaunch
	startLaunch = func(launch) error { return &os.PathError{Op: "exec", Path: "code", Err: os.ErrNotExist} }
	t.Cleanup(func() { startLaunch = prev })
	err := openFileInEditor("/tmp/a.go", "vscode", nil, nil)
	if err == nil || err.Error() != "VS Code ('code') not found. Make sure it is installed and available in your PATH." {
		t.Errorf("err = %v", err)
	}
}

func TestAttachmentChunks(t *testing.T) {
	rt := newRuntime(t)
	const command = "upload_attachment_chunk"
	args := map[string]any{"filename": "../demo.bin", "size": 6, "data": "YWJj"}
	if _, err := invoke(t, rt, false, command, args); err == nil {
		t.Fatal("web client accepted")
	}
	var start struct{ UploadID string }
	if err := json.Unmarshal([]byte(mustInvoke(t, rt, command, args)), &start); err != nil || start.UploadID == "" {
		t.Fatal("missing transfer ID", err)
	}
	args["id"] = start.UploadID
	if _, err := invoke(t, rt, true, command, args); err == nil {
		t.Fatal("duplicate chunk accepted")
	}
	args["offset"] = 3
	args["data"] = "ZGVm"
	if _, err := invoke(t, newRuntime(t), true, command, args); err == nil {
		t.Fatal("other runtime continued upload")
	}
	var saved struct {
		Path string
		Size int
	}
	if err := json.Unmarshal([]byte(mustInvoke(t, rt, command, args)), &saved); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(saved.Path)
	if err != nil || string(data) != "abcdef" || saved.Size != 6 || filepath.Base(saved.Path) != "demo.bin" {
		t.Fatal(saved, err)
	}
	if _, err := invoke(t, rt, true, command, args); err == nil {
		t.Fatal("completed upload reopened")
	}
}
