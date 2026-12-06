package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

// Ports of src-tauri/src/desktop_commands.rs. Several of these names also had
// a WebSocket arm in jean-core's dispatch (an error, or a native open gated by
// --allow-native-open); desktopCommand and nativeOpenCommand keep that.

// desktopCommand registers a command that runs only for the desktop window.
// Over WebSocket it fails with webError, as its jean-core dispatch arm did.
func desktopCommand[A, R any](name, webError string, fn func(context.Context, *core.Runtime, A) (R, error)) {
	core.Command(name, func(ctx context.Context, rt *core.Runtime, a A) (R, error) {
		if !core.IsLocal(ctx) {
			var zero R
			return zero, errors.New(webError)
		}
		return fn(ctx, rt, a)
	})
}

// nativeOpenCommand registers a command that opens a local app. The desktop
// window may always call it; WebSocket clients only when native opens are
// allowed (WSL, --allow-native-open, or Web Access hosted by the desktop app).
func nativeOpenCommand[A any](name, action string, fn func(ctx context.Context, rt *core.Runtime, a A, local bool) error) {
	core.Command(name, func(ctx context.Context, rt *core.Runtime, a A) (any, error) {
		local := core.IsLocal(ctx)
		if !local {
			if err := platform.EnsureNativeOpenAllowed(action); err != nil {
				return nil, err
			}
		}
		return nil, fn(ctx, rt, a, local)
	})
}

type notificationArgs struct {
	Title string  `json:"title"`
	Body  *string `json:"body"`
}

type textArgs struct {
	Text string `json:"text"`
}

type clipboardImage struct {
	Data     string `json:"data"`
	MimeType string `json:"mimeType"`
}

type sourcePathArgs struct {
	SourcePath string `json:"sourcePath"`
}

type openFileArgs struct {
	Path   string  `json:"path"`
	Editor string  `json:"editor"`
	Line   *uint32 `json:"line"`
	Column *uint32 `json:"column"`
}

type worktreePathArgs struct {
	WorktreePath string `json:"worktreePath"`
}

type editorArgs struct {
	WorktreePath string `json:"worktreePath"`
	Editor       string `json:"editor"`
}

type terminalArgs struct {
	WorktreePath    string  `json:"worktreePath"`
	Terminal        string  `json:"terminal"`
	SSHUser         string  `json:"sshUser"`
	SSHHost         *string `json:"sshHost"`
	SSHPort         uint16  `json:"sshPort"`
	SSHIdentityFile string  `json:"sshIdentityFile"`
	SSHForwardAgent bool    `json:"sshForwardAgent"`
}

type projectIDArgs struct {
	ProjectID string `json:"projectId"`
}

type branchArgs struct {
	RepoPath string `json:"repoPath"`
	Branch   string `json:"branch"`
}

// maxClipboardPixels matches the Rust limit on pasted clipboard images.
const maxClipboardPixels = 50_000_000

// maxImageSize is chat's limit for pasted and dropped images (10 MB).
const maxImageSize = 10 * 1024 * 1024

func init() {
	desktopCommand("send_native_notification", "Native notifications are only available in the desktop app",
		func(_ context.Context, _ *core.Runtime, a notificationArgs) (any, error) {
			body := ""
			if a.Body != nil {
				body = *a.Body
			}
			return nil, native.Notify(a.Title, body)
		})

	core.CommandLocal("write_clipboard_text", func(_ context.Context, _ *core.Runtime, a textArgs) (any, error) {
		return nil, native.WriteClipboard(transfer.Text, []byte(a.Text))
	})

	core.CommandLocal("read_clipboard_text", func(context.Context, *core.Runtime, struct{}) (string, error) {
		data, err := native.ReadClipboard(transfer.Text)
		if errors.Is(err, transfer.ErrFormat) {
			return "", nil
		}
		return string(data), err
	})

	core.CommandLocal("read_clipboard_image", func(context.Context, *core.Runtime, struct{}) (*clipboardImage, error) {
		data, err := native.ReadClipboard(transfer.PNG)
		if errors.Is(err, transfer.ErrFormat) || (err == nil && len(data) == 0) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return clipboardPNG(data)
	})

	desktopCommand("save_dropped_image", "Native file drops are only available in the desktop app", saveDroppedImage)

	desktopCommand("open_file_in_default_app", "Opening native applications is only available in the desktop app",
		func(_ context.Context, _ *core.Runtime, a openFileArgs) (any, error) {
			return nil, openFileInEditor(a.Path, a.Editor, a.Line, a.Column)
		})

	nativeOpenCommand("open_worktree_in_finder", "a file manager",
		func(_ context.Context, _ *core.Runtime, a worktreePathArgs, _ bool) error {
			return openInFileManager(a.WorktreePath)
		})

	nativeOpenCommand("open_log_directory", "a file manager",
		func(_ context.Context, rt *core.Runtime, _ struct{}, _ bool) error {
			dir := rt.LogDir()
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return fmt.Errorf("Failed to create log directory: %w", err)
			}
			return openInFileManager(dir)
		})

	nativeOpenCommand("open_project_worktrees_folder", "a file manager",
		func(_ context.Context, rt *core.Runtime, a projectIDArgs, _ bool) error {
			project, err := findProject(rt, a.ProjectID)
			if err != nil {
				return err
			}
			custom := ""
			if project.WorktreesDir != nil {
				custom = *project.WorktreesDir
			}
			dir, err := projects.ProjectWorktreesDir(project.Name, custom)
			if err != nil {
				return err
			}
			return openInFileManager(dir)
		})

	nativeOpenCommand("open_worktree_in_terminal", "a terminal",
		func(_ context.Context, _ *core.Runtime, a terminalArgs, local bool) error {
			// Remote (SSH) terminals are a desktop feature: jean-core's
			// WebSocket arm only read the path and the terminal.
			var ssh *sshTarget
			if local && a.SSHHost != nil {
				ssh = &sshTarget{
					User:         a.SSHUser,
					Host:         *a.SSHHost,
					Port:         a.SSHPort,
					IdentityFile: a.SSHIdentityFile,
					ForwardAgent: a.SSHForwardAgent,
				}
			}
			return openInTerminal(a.WorktreePath, a.Terminal, ssh)
		})

	nativeOpenCommand("open_worktree_in_editor", "an editor",
		func(_ context.Context, _ *core.Runtime, a editorArgs, _ bool) error {
			return openWorktreeInEditor(a.WorktreePath, a.Editor)
		})

	desktopCommand("open_project_on_github", "Opening a browser is only available in the desktop app",
		func(ctx context.Context, rt *core.Runtime, a projectIDArgs) (any, error) {
			project, err := findProject(rt, a.ProjectID)
			if err != nil {
				return nil, err
			}
			return nil, openCommandURL(ctx, rt, "get_github_repo_url", map[string]string{"repoPath": project.Path})
		})

	desktopCommand("open_branch_on_github", "Opening a browser is only available in the desktop app",
		func(ctx context.Context, rt *core.Runtime, a branchArgs) (any, error) {
			return nil, openCommandURL(ctx, rt, "get_github_branch_url", map[string]string{"repoPath": a.RepoPath, "branch": a.Branch})
		})

	core.CommandLocal("save_file_as", func(_ context.Context, _ *core.Runtime, a sourcePathArgs) (bool, error) {
		return saveFileAs(a.SourcePath)
	})
}

func findProject(rt *core.Runtime, id string) (*projects.Project, error) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	project := data.FindProject(id)
	if project == nil {
		return nil, fmt.Errorf("Project not found: %s", id)
	}
	return project, nil
}

// openCommandURL asks a core command for a web URL and opens it, as Rust's
// open_branch_on_github did through core_command.
func openCommandURL(ctx context.Context, rt *core.Runtime, command string, args map[string]string) error {
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	result, err := core.Dispatch(ctx, rt, command, raw)
	if err != nil {
		return err
	}
	var u string
	if err := json.Unmarshal(result, &u); err != nil || u == "" {
		return errors.New("Invalid GitHub URL")
	}
	return openURL(u)
}

// clipboardPNG checks the image size before sending it to the page.
func clipboardPNG(data []byte) (*clipboardImage, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("Invalid clipboard image data: %w", err)
	}
	if cfg.Width*cfg.Height > maxClipboardPixels {
		return nil, fmt.Errorf("Clipboard image too large: %dx%d", cfg.Width, cfg.Height)
	}
	return &clipboardImage{Data: base64.StdEncoding.EncodeToString(data), MimeType: "image/png"}, nil
}

var droppedImageMIME = map[string]string{
	"png":  "image/png",
	"jpg":  "image/jpeg",
	"jpeg": "image/jpeg",
	"gif":  "image/gif",
	"webp": "image/webp",
}

// saveDroppedImage validates a dropped file and saves it like a pasted image:
// chat's save_pasted_image runs the same resize/compress pipeline Rust's
// save_dropped_image did.
func saveDroppedImage(ctx context.Context, rt *core.Runtime, a sourcePathArgs) (json.RawMessage, error) {
	info, err := os.Stat(a.SourcePath)
	if err != nil {
		return nil, fmt.Errorf("Source file not found: %s", a.SourcePath)
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(a.SourcePath), "."))
	if ext == "" {
		return nil, errors.New("File has no extension")
	}
	mime, ok := droppedImageMIME[ext]
	if !ok {
		return nil, fmt.Errorf("Invalid image type: .%s. Allowed types: png, jpg, jpeg, gif, webp", ext)
	}
	if info.Size() > maxImageSize {
		return nil, fmt.Errorf("Image too large: %d bytes. Maximum size: %d bytes (10MB)", info.Size(), maxImageSize)
	}
	data, err := os.ReadFile(a.SourcePath)
	if err != nil {
		return nil, fmt.Errorf("Failed to read source file: %w", err)
	}
	args, err := json.Marshal(map[string]string{"data": base64.StdEncoding.EncodeToString(data), "mimeType": mime})
	if err != nil {
		return nil, err
	}
	return core.Dispatch(ctx, rt, "save_pasted_image", args)
}

// saveFileAs asks where to save a copy of a local file. It reports false
// when the user cancels the dialog.
func saveFileAs(sourcePath string) (bool, error) {
	info, err := os.Stat(sourcePath)
	if err != nil || !info.Mode().IsRegular() {
		return false, fmt.Errorf("File not found: %s", sourcePath)
	}
	dest, err := native.SaveDialog(mygo.SaveDialogOptions{Title: "Save File", DefaultPath: filepath.Base(sourcePath)})
	if err != nil || dest == "" {
		return false, err
	}
	if err := copyFile(sourcePath, dest); err != nil {
		return false, fmt.Errorf("Failed to save file: %w", err)
	}
	return true, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
