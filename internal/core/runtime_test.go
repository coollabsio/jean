package core

import (
	"path/filepath"
	"runtime"
	"testing"
)

func TestAppLogDirFollowsDataDirName(t *testing.T) {
	cases := []struct {
		goos, name, want string
	}{
		{"darwin", "com.jean.desktop", filepath.Join("/home/u", "Library", "Logs", "com.jean.desktop")},
		{"darwin", "com.jean.desktop.go", filepath.Join("/home/u", "Library", "Logs", "com.jean.desktop.go")},
		{"linux", "com.jean.desktop", filepath.Join("/local", "com.jean.desktop", "logs")},
		{"windows", "com.jean.desktop.go", filepath.Join("/local", "com.jean.desktop.go", "logs")},
	}
	for _, c := range cases {
		if got := appLogDir(c.goos, "/home/u", "/local", c.name); got != c.want {
			t.Errorf("appLogDir(%s, %s) = %s, want %s", c.goos, c.name, got, c.want)
		}
	}
}

func TestRuntimeFromEnvironmentLogDir(t *testing.T) {
	t.Run("JEAN_DATA_DIR keeps logs under the data dir", func(t *testing.T) {
		data := t.TempDir()
		t.Setenv("JEAN_DATA_DIR", data)
		rt, err := RuntimeFromEnvironment()
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(data, "logs"); rt.LogDir != want {
			t.Fatalf("LogDir = %s, want %s", rt.LogDir, want)
		}
	})
	t.Run("default follows DataDirName", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("XDG_DATA_HOME applies on Linux only")
		}
		xdg := t.TempDir()
		t.Setenv("JEAN_DATA_DIR", "")
		t.Setenv("XDG_DATA_HOME", xdg)
		prev := DataDirName
		DataDirName = "com.jean.desktop.go"
		t.Cleanup(func() { DataDirName = prev })
		rt, err := RuntimeFromEnvironment()
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(xdg, "com.jean.desktop.go", "logs"); rt.LogDir != want {
			t.Fatalf("LogDir = %s, want %s", rt.LogDir, want)
		}
	})
}
