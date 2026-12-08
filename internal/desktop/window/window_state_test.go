package window

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
)

// A Retina laptop (2x) with an external 1x display on its right, as macOS
// and MyGo report them in points.
var (
	retina = mygo.Display{
		Bounds: mygo.Rectangle{Width: 1512, Height: 982}, WorkArea: mygo.Rectangle{Y: 38, Width: 1512, Height: 944},
		ScaleFactor: 2, Primary: true,
	}
	external = mygo.Display{
		Bounds: mygo.Rectangle{X: 1512, Width: 1920, Height: 1080}, WorkArea: mygo.Rectangle{X: 1512, Width: 1920, Height: 1080},
		ScaleFactor: 1,
	}
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// readStates reads the MyGo state file as MyGo does (stateFile.LoadWindowStates).
func readStates(t *testing.T, path string) map[string]mygo.WindowState {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var states map[string]mygo.WindowState
	if err := json.Unmarshal(data, &states); err != nil {
		t.Fatalf("MyGo cannot read %s: %v", data, err)
	}
	return states
}

// The Rust app's file, as tauri-plugin-window-state 2.x writes it.
const tauriFile = `{
  "main": {
    "width": 2400, "height": 1600, "x": 200, "y": 100, "prev_x": 0, "prev_y": 0,
    "maximized": false, "visible": true, "decorated": true, "fullscreen": false
  },
  "other": {
    "width": 900, "height": 900, "x": 0, "y": 0, "prev_x": 0, "prev_y": 0,
    "maximized": false, "visible": true, "decorated": true, "fullscreen": false
  }
}`

func TestMigrateWritesMainStateWhenMyGoHasNone(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, ".window-state.json"), filepath.Join(dir, "userData", "window-state.json")
	writeFile(t, from, tauriFile)

	migrated, err := migrateWindowState(from, to, []mygo.Display{retina, external}, "darwin")
	if err != nil || !migrated {
		t.Fatalf("migrated=%v err=%v", migrated, err)
	}
	states := readStates(t, to)
	want := mygo.WindowState{X: 100, Y: 50, Width: 1200, Height: 800}
	if len(states) != 1 || states["main"] != want {
		t.Fatalf("states = %+v, want only main %+v", states, want)
	}
	if _, err := os.Stat(from); err != nil {
		t.Fatalf("the Tauri file is gone: %v", err)
	}

	// Once: the next run finds MyGo's state.
	if migrated, err := migrateWindowState(from, to, []mygo.Display{retina}, "darwin"); err != nil || migrated {
		t.Fatalf("second run migrated=%v err=%v", migrated, err)
	}
}

func TestMigrateKeepsExistingMyGoState(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, ".window-state.json"), filepath.Join(dir, "window-state.json")
	writeFile(t, from, tauriFile)
	existing := `{"main": {"x": 1, "y": 2, "width": 1100, "height": 750}}`
	writeFile(t, to, existing)

	migrated, err := migrateWindowState(from, to, []mygo.Display{retina}, "darwin")
	if err != nil || migrated {
		t.Fatalf("migrated=%v err=%v", migrated, err)
	}
	if data, _ := os.ReadFile(to); string(data) != existing {
		t.Fatalf("MyGo state changed to %s", data)
	}
}

func TestMigrateAddsMainNextToOtherMyGoStates(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, ".window-state.json"), filepath.Join(dir, "window-state.json")
	writeFile(t, from, tauriFile)
	writeFile(t, to, `{"settings": {"x": 5, "y": 6, "width": 600, "height": 400, "maximized": true}}`)

	if migrated, err := migrateWindowState(from, to, []mygo.Display{retina}, "darwin"); err != nil || !migrated {
		t.Fatalf("migrated=%v err=%v", migrated, err)
	}
	states := readStates(t, to)
	if states["settings"] != (mygo.WindowState{X: 5, Y: 6, Width: 600, Height: 400, Maximized: true}) {
		t.Fatalf("other state changed: %+v", states["settings"])
	}
	if states["main"].Width != 1200 {
		t.Fatalf("main = %+v", states["main"])
	}
}

func TestMigrateWritesNothingWithoutAUsableTauriState(t *testing.T) {
	cases := map[string]string{
		"missing":   "",
		"corrupt":   `{"main": {"width": `,
		"no main":   `{"settings": {"width": 1200, "height": 800, "x": 0, "y": 0}}`,
		"zero size": `{"main": {"width": 0, "height": 0, "x": 0, "y": 0, "visible": true, "decorated": true}}`,
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			from, to := filepath.Join(dir, ".window-state.json"), filepath.Join(dir, "window-state.json")
			if content != "" {
				writeFile(t, from, content)
			}
			migrated, err := migrateWindowState(from, to, []mygo.Display{retina}, "darwin")
			if migrated || (name == "corrupt") != (err != nil) {
				t.Fatalf("migrated=%v err=%v", migrated, err)
			}
			if _, err := os.Stat(to); !os.IsNotExist(err) {
				t.Fatalf("MyGo state written: %v", err)
			}
		})
	}
}

func TestMigrateKeepsAMyGoFileItCannotRead(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, ".window-state.json"), filepath.Join(dir, "window-state.json")
	writeFile(t, from, tauriFile)
	writeFile(t, to, "{")

	if migrated, err := migrateWindowState(from, to, []mygo.Display{retina}, "darwin"); migrated || err == nil {
		t.Fatalf("migrated=%v err=%v", migrated, err)
	}
	if data, _ := os.ReadFile(to); string(data) != "{" {
		t.Fatalf("MyGo file changed to %s", data)
	}
}

func TestFromTauriConvertsPixelsInTheSavedDisplaysScale(t *testing.T) {
	// Windows: 1.5x primary, 1x display on its right at pixel 2880. MyGo's
	// DIPs put that one at 2880 / 1 (the smallest scale).
	winPrimary := mygo.Display{
		Bounds: mygo.Rectangle{Width: 1920, Height: 1080}, WorkArea: mygo.Rectangle{Width: 1920, Height: 1032},
		ScaleFactor: 1.5, Primary: true,
	}
	winSecond := mygo.Display{
		Bounds: mygo.Rectangle{X: 2880, Width: 1920, Height: 1080}, WorkArea: mygo.Rectangle{X: 2880, Width: 1920, Height: 1040},
		ScaleFactor: 1,
	}
	tests := []struct {
		name     string
		saved    tauriWindowState
		displays []mygo.Display
		goos     string
		want     mygo.WindowState
	}{
		{
			name:     "macOS Retina",
			saved:    tauriWindowState{X: 200, Y: 100, Width: 2400, Height: 1600},
			displays: []mygo.Display{retina, external},
			goos:     "darwin",
			want:     mygo.WindowState{X: 100, Y: 50, Width: 1200, Height: 800},
		},
		{
			// Its pixels are on the Retina display's too, where it would be
			// 600x400, smaller than the window can be.
			name:     "macOS external display",
			saved:    tauriWindowState{X: 1600, Y: 100, Width: 1200, Height: 800},
			displays: []mygo.Display{retina, external},
			goos:     "darwin",
			want:     mygo.WindowState{X: 1600, Y: 100, Width: 1200, Height: 800},
		},
		{
			name:     "maximized keeps the position before",
			saved:    tauriWindowState{X: 0, Y: 76, PrevX: 300, PrevY: 200, Width: 2200, Height: 1500, Maximized: true},
			displays: []mygo.Display{retina},
			goos:     "darwin",
			want:     mygo.WindowState{X: 150, Y: 100, Width: 1100, Height: 750, Maximized: true},
		},
		{
			name:     "full screen",
			saved:    tauriWindowState{Width: 3024, Height: 1964, Fullscreen: true},
			displays: []mygo.Display{retina},
			goos:     "darwin",
			want:     mygo.WindowState{Width: 1512, Height: 982, FullScreen: true},
		},
		{
			name:     "off every display keeps the size, centered",
			saved:    tauriWindowState{X: 9000, Y: 9000, Width: 2400, Height: 1600},
			displays: []mygo.Display{retina, external},
			goos:     "darwin",
			want:     mygo.WindowState{X: 156, Y: 110, Width: 1200, Height: 800},
		},
		{
			name:     "Linux 1x",
			saved:    tauriWindowState{X: 40, Y: 30, Width: 1300, Height: 900},
			displays: []mygo.Display{{Bounds: mygo.Rectangle{Width: 2560, Height: 1440}, ScaleFactor: 1, Primary: true}},
			goos:     "linux",
			want:     mygo.WindowState{X: 40, Y: 30, Width: 1300, Height: 900},
		},
		{
			name:     "Windows 1.5x adds the frame and keeps the pixels",
			saved:    tauriWindowState{X: 150, Y: 90, Width: 1800, Height: 1200},
			displays: []mygo.Display{winPrimary, winSecond},
			goos:     "windows",
			want: mygo.WindowState{
				X: 100, Y: 60, Width: 1216, Height: 839,
				PixelX: 150, PixelY: 90, PixelWidth: 1824, PixelHeight: 1259,
			},
		},
		{
			name:     "Windows second display",
			saved:    tauriWindowState{X: 3000, Y: 20, Width: 1200, Height: 800},
			displays: []mygo.Display{winPrimary, winSecond},
			goos:     "windows",
			want: mygo.WindowState{
				X: 3000, Y: 20, Width: 1216, Height: 839,
				PixelX: 3000, PixelY: 20, PixelWidth: 1216, PixelHeight: 839,
			},
		},
		{
			name:     "Windows off every display drops the pixels",
			saved:    tauriWindowState{X: -5000, Y: 0, Width: 1800, Height: 1200},
			displays: []mygo.Display{winPrimary, winSecond},
			goos:     "windows",
			want:     mygo.WindowState{X: 352, Y: 96, Width: 1216, Height: 839},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fromTauri(tt.saved, tt.displays, tt.goos); got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}
