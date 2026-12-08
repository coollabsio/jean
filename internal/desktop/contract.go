package desktop

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/jeanmcp"
	"github.com/coollabsio/jean/internal/serverupdate"
)

// The desktop command contract (docs/developer/architecture-guide.md, Go
// Backend): native dialogs, opening URLs and paths, clipboard images, app
// version, relaunch and exit, the home directory, and updates. All are local:
// over WebSocket they answer "Unknown command".

type fileFilter struct {
	Name       string   `json:"name"`
	Extensions []string `json:"extensions"`
}

func toMygoFilters(filters []fileFilter) []mygo.FileFilter {
	out := make([]mygo.FileFilter, len(filters))
	for i, f := range filters {
		out[i] = mygo.FileFilter{Name: f.Name, Extensions: f.Extensions}
	}
	return out
}

type dialogOpenArgs struct {
	Title       string       `json:"title"`
	Directory   bool         `json:"directory"`
	Multiple    bool         `json:"multiple"`
	DefaultPath string       `json:"defaultPath"`
	Filters     []fileFilter `json:"filters"`
}

type dialogSaveArgs struct {
	Title       string       `json:"title"`
	DefaultPath string       `json:"defaultPath"`
	Filters     []fileFilter `json:"filters"`
}

type dialogAskArgs struct {
	Title       string `json:"title"`
	Message     string `json:"message"`
	Kind        string `json:"kind"`
	OKLabel     string `json:"okLabel"`
	CancelLabel string `json:"cancelLabel"`
}

type dialogMessageArgs struct {
	Title   string `json:"title"`
	Message string `json:"message"`
	Kind    string `json:"kind"`
}

type urlArgs struct {
	URL string `json:"url"`
}

type pathArgs struct {
	Path string `json:"path"`
}

type writeImageArgs struct {
	PNGBase64 string `json:"pngBase64"`
}

type exitArgs struct {
	Code int `json:"code"`
}

type updaterProgress struct {
	Downloaded int64 `json:"downloaded"`
	Total      int64 `json:"total"`
}

// maxReadFileBytes bounds fs_read_file_base64, which returns the whole file
// through the bridge. Dropped attachments are far below it.
const maxReadFileBytes = 32 << 20

func init() {
	core.CommandLocal("dialog_open", func(_ context.Context, _ *core.Runtime, a dialogOpenArgs) (any, error) {
		paths, err := native.OpenDialog(mygo.OpenDialogOptions{
			Title:             a.Title,
			DefaultPath:       a.DefaultPath,
			Filters:           toMygoFilters(a.Filters),
			Directory:         a.Directory,
			Multiple:          a.Multiple,
			CreateDirectories: true,
		})
		if err != nil || len(paths) == 0 {
			return nil, err
		}
		if a.Multiple {
			return paths, nil
		}
		return paths[0], nil
	})

	core.CommandLocal("dialog_save", func(_ context.Context, _ *core.Runtime, a dialogSaveArgs) (*string, error) {
		path, err := native.SaveDialog(mygo.SaveDialogOptions{
			Title:             a.Title,
			DefaultPath:       a.DefaultPath,
			Filters:           toMygoFilters(a.Filters),
			CreateDirectories: true,
		})
		if err != nil || path == "" {
			return nil, err
		}
		return &path, nil
	})

	core.CommandLocal("dialog_ask", func(_ context.Context, _ *core.Runtime, a dialogAskArgs) (bool, error) {
		kind, err := messageType(a.Kind)
		if err != nil {
			return false, err
		}
		buttons := []string{orDefault(a.OKLabel, "OK"), orDefault(a.CancelLabel, "Cancel")}
		res, err := native.MessageDialog(mygo.MessageOptions{
			Type:          kind,
			Title:         a.Title,
			Message:       a.Message,
			Buttons:       buttons,
			DefaultButton: 0,
			CancelButton:  1,
		})
		return err == nil && res.Button == 0, err
	})

	core.CommandLocal("dialog_message", func(_ context.Context, _ *core.Runtime, a dialogMessageArgs) (any, error) {
		kind, err := messageType(a.Kind)
		if err != nil {
			return nil, err
		}
		_, err = native.MessageDialog(mygo.MessageOptions{Type: kind, Title: a.Title, Message: a.Message})
		return nil, err
	})

	core.CommandLocal("opener_open_url", func(_ context.Context, _ *core.Runtime, a urlArgs) (any, error) {
		return nil, openURL(a.URL)
	})

	core.CommandLocal("opener_open_path", func(_ context.Context, _ *core.Runtime, a pathArgs) (any, error) {
		path, err := existingAbsPath(a.Path)
		if err != nil {
			return nil, err
		}
		return nil, native.OpenPath(path)
	})

	core.CommandLocal("opener_reveal_path", func(_ context.Context, _ *core.Runtime, a pathArgs) (any, error) {
		path, err := existingAbsPath(a.Path)
		if err != nil {
			return nil, err
		}
		native.ShowItemInFolder(path)
		return nil, nil
	})

	core.CommandLocal("clipboard_write_image", func(_ context.Context, _ *core.Runtime, a writeImageArgs) (any, error) {
		png, err := base64.StdEncoding.DecodeString(a.PNGBase64)
		if err != nil {
			return nil, fmt.Errorf("Invalid image data: %w", err)
		}
		if !isPNG(png) {
			return nil, errors.New("Invalid image data: not a PNG")
		}
		return nil, native.WriteClipboard(transfer.PNG, png)
	})

	core.CommandLocal("fs_read_file_base64", func(_ context.Context, _ *core.Runtime, a pathArgs) (string, error) {
		return readFileBase64(a.Path)
	})

	core.CommandLocal("app_get_version", func(context.Context, *core.Runtime, struct{}) (string, error) {
		return native.Version(), nil
	})

	core.CommandLocal("app_relaunch", func(context.Context, *core.Runtime, struct{}) (any, error) {
		native.Relaunch()
		return nil, nil
	})

	core.CommandLocal("app_exit", func(_ context.Context, _ *core.Runtime, a exitArgs) (any, error) {
		native.Exit(a.Code)
		return nil, nil
	})

	core.CommandLocal("path_home_dir", func(context.Context, *core.Runtime, struct{}) (string, error) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("Failed to resolve the home directory: %w", err)
		}
		return home, nil
	})

	// A dev build (dev BuildMode, e.g. `bun run mygo:dev`) never updates
	// itself: the update would replace the build from source with a release.
	core.CommandLocal("updater_check", func(ctx context.Context, _ *core.Runtime, _ struct{}) (*UpdateInfo, error) {
		if jeanmcp.CurrentMode() != jeanmcp.ModeProd {
			return nil, nil
		}
		return native.CheckUpdate(ctx)
	})

	// Web Access clients see the same update as the native shell.
	serverupdate.CheckDesktopUpdate = func(ctx context.Context) (*serverupdate.DesktopUpdate, error) {
		info, err := native.CheckUpdate(ctx)
		if err != nil || info == nil {
			return nil, err
		}
		return &serverupdate.DesktopUpdate{Version: info.Version, Notes: info.Notes, Manual: info.Manual}, nil
	}

	core.CommandLocal("updater_install", func(ctx context.Context, rt *core.Runtime, _ struct{}) (any, error) {
		if jeanmcp.CurrentMode() != jeanmcp.ModeProd {
			return nil, errors.New("This Jean is a development build, not a release, so it does not update itself. Rebuild it from source to update it.")
		}
		return nil, native.InstallUpdate(ctx, func(downloaded, total int64) {
			_ = rt.Emit("updater:progress", updaterProgress{Downloaded: downloaded, Total: total})
		})
	})
}

func orDefault(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// messageType maps a message dialog's `kind`. An absent kind shows info.
func messageType(kind string) (mygo.MessageType, error) {
	switch kind {
	case "", "info":
		return mygo.MessageInfo, nil
	case "warning":
		return mygo.MessageWarning, nil
	case "error":
		return mygo.MessageError, nil
	}
	return "", fmt.Errorf("Invalid dialog kind: %s", kind)
}

// openURL opens a web or mail link. Only http, https and mailto are allowed;
// anything else (file:, javascript:, custom schemes) is refused.
func openURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("Invalid URL: %s", raw)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if u.Host == "" {
			return fmt.Errorf("Invalid URL: %s", raw)
		}
	case "mailto":
	default:
		return fmt.Errorf("Opening %q URLs is not allowed", u.Scheme)
	}
	return native.OpenExternal(u.String())
}

func existingAbsPath(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("Path must be absolute: %s", path)
	}
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("Path not found: %s", path)
	}
	return filepath.Clean(path), nil
}

func readFileBase64(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("Path must be absolute: %s", path)
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("File not found: %s", path)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("Not a file: %s", path)
	}
	if info.Size() > maxReadFileBytes {
		return "", fmt.Errorf("File too large: %d bytes. Maximum size: %d bytes", info.Size(), maxReadFileBytes)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("Failed to read file: %w", err)
	}
	return base64.StdEncoding.EncodeToString(data), nil
}

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

func isPNG(data []byte) bool {
	return len(data) >= len(pngSignature) && string(data[:len(pngSignature)]) == string(pngSignature)
}
