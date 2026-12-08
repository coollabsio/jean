package window

import (
	"log"
	"os"
	"path/filepath"
	"runtime"

	"github.com/coollabsio/jean/internal/core"
)

// webKitStorageDirs hold the page's storage in a WebKitGTK data directory:
// localStorage (remote hosts, themes, client settings), and the origin
// storage of newer WebKitGTK versions.
var webKitStorageDirs = []string{"localstorage", "storage"}

// MigrateLinuxWebKitData copies the page's storage from where Jean 1.0
// (Tauri) kept it, $XDG_DATA_HOME/<DataDirName>, to where WebKitGTK keeps it
// for the Go app, $XDG_DATA_HOME/<executable name> (MyGo names the program
// after its executable). It runs once: when the Go app has storage of its
// own, it does nothing. Call it before the first window.
func MigrateLinuxWebKitData() {
	if runtime.GOOS != "linux" {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return
		}
		dataHome = filepath.Join(home, ".local", "share")
	}
	from := filepath.Join(dataHome, core.DataDirName)
	to := filepath.Join(dataHome, filepath.Base(exe))
	if err := migrateWebKitData(from, to); err != nil {
		log.Printf("Copying Jean 1.0 web storage from %s: %v", from, err)
	}
}

func migrateWebKitData(from, to string) error {
	if from == to {
		return nil
	}
	for _, dir := range webKitStorageDirs {
		if _, err := os.Stat(filepath.Join(to, dir)); err == nil {
			return nil
		}
	}
	for _, dir := range webKitStorageDirs {
		src := filepath.Join(from, dir)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		if err := os.CopyFS(filepath.Join(to, dir), os.DirFS(src)); err != nil && !os.IsExist(err) {
			return err
		}
	}
	return nil
}
