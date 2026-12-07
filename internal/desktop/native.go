package desktop

import (
	"context"
	"errors"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
)

// shell is the part of MyGo the desktop commands use. Every MyGo call needs a
// running app with a display, so tests replace it with a fake.
type shell interface {
	OpenDialog(mygo.OpenDialogOptions) ([]string, error)
	SaveDialog(mygo.SaveDialogOptions) (string, error)
	MessageDialog(mygo.MessageOptions) (mygo.MessageResult, error)
	OpenExternal(url string) error
	OpenPath(path string) error
	ShowItemInFolder(path string)
	// ReadClipboard returns transfer.ErrFormat when the clipboard has no
	// representation in format.
	ReadClipboard(format transfer.Format) ([]byte, error)
	WriteClipboard(format transfer.Format, data []byte) error
	Notify(title, body string) error
	Version() string
	Relaunch()
	Exit(code int)
	// CheckUpdate returns nil when the app is up to date. InstallUpdate
	// installs the update the last CheckUpdate found.
	CheckUpdate(ctx context.Context) (*UpdateInfo, error)
	InstallUpdate(ctx context.Context, progress func(downloaded, total int64)) error
}

// UpdateInfo is the result of updater_check.
type UpdateInfo struct {
	Version string `json:"version"`
	Notes   string `json:"notes"`
	Date    string `json:"date"`
}

var native shell = &mygoShell{}

type mygoShell struct {
	mu      sync.Mutex
	pending *mygo.Update
}

func (*mygoShell) OpenDialog(o mygo.OpenDialogOptions) ([]string, error) {
	o.Parent = mygo.FocusedWindow()
	return mygo.Dialog.Open(o)
}

func (*mygoShell) SaveDialog(o mygo.SaveDialogOptions) (string, error) {
	o.Parent = mygo.FocusedWindow()
	return mygo.Dialog.Save(o)
}

func (*mygoShell) MessageDialog(o mygo.MessageOptions) (mygo.MessageResult, error) {
	o.Parent = mygo.FocusedWindow()
	return mygo.Dialog.Message(o)
}

func (*mygoShell) OpenExternal(url string) error { return mygo.Shell.OpenExternal(url) }
func (*mygoShell) OpenPath(path string) error    { return mygo.Shell.OpenPath(path) }
func (*mygoShell) ShowItemInFolder(path string)  { mygo.Shell.ShowItemInFolder(path) }
func (*mygoShell) Version() string               { return mygo.App.Version() }
func (*mygoShell) Relaunch()                     { mygo.App.Relaunch() }
func (*mygoShell) Exit(code int)                 { mygo.App.Exit(code) }
func (*mygoShell) ReadClipboard(f transfer.Format) ([]byte, error) {
	return mygo.Clipboard.ReadFormat(f)
}

func (*mygoShell) WriteClipboard(f transfer.Format, data []byte) error {
	return mygo.Clipboard.Write(transfer.New(transfer.NewItem(transfer.Bytes(f, data))))
}

// Notify shows a notification. A click brings Jean's window to the front
// (macOS and Linux activate the app themselves).
func (*mygoShell) Notify(title, body string) error {
	n := mygo.NewNotification(mygo.NotificationOptions{Title: title, Body: body})
	n.OnClick(func() {
		for _, w := range mygo.Windows() {
			w.Restore()
			w.Show()
			w.Focus()
		}
	})
	if err := n.Show(); errors.Is(err, mygo.ErrNotificationsDenied) {
		return errNotificationsDenied
	} else {
		return err
	}
}

var errNotificationsDenied = errors.New("Notifications are turned off for Jean. Turn them on in System Settings > Notifications > Jean.")

func (s *mygoShell) CheckUpdate(ctx context.Context) (*UpdateInfo, error) {
	up, err := mygo.Updater.Check(ctx)
	if errors.Is(err, mygo.ErrUpdatesDisabled) {
		// Development builds and package-manager installs never update
		// themselves: report "up to date".
		up, err = nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.pending = up
	s.mu.Unlock()
	if up == nil {
		return nil, nil
	}
	info := &UpdateInfo{Version: up.Version, Notes: up.Notes}
	if !up.Date.IsZero() {
		info.Date = up.Date.UTC().Format("2006-01-02T15:04:05Z")
	}
	return info, nil
}

func (s *mygoShell) InstallUpdate(ctx context.Context, progress func(downloaded, total int64)) error {
	s.mu.Lock()
	up := s.pending
	s.mu.Unlock()
	if up == nil {
		return errors.New("No update to install. Check for updates first.")
	}
	return up.Install(ctx, progress)
}
