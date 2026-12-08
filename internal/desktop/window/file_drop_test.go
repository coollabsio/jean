package window

import (
	"encoding/json"
	"slices"
	"testing"
)

// The page reads {paths, x, y} with x, y in CSS pixels (useLinuxFileDrop.ts).
func TestFileDropPayloadIsInCSSPixels(t *testing.T) {
	for _, tc := range []struct {
		name string
		zoom float64
		want string
	}{
		{"unzoomed", 1, `{"paths":["/tmp/a b.png"],"x":300,"y":151}`},
		{"zoomed in", 1.5, `{"paths":["/tmp/a b.png"],"x":200,"y":101}`},
		{"no zoom reported", 0, `{"paths":["/tmp/a b.png"],"x":300,"y":151}`},
	} {
		got, err := json.Marshal(newFileDrop([]string{"/tmp/a b.png"}, 300, 151, tc.zoom))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestPathsFromURIListKeepsLocalFiles(t *testing.T) {
	list := "# from a file manager\r\n" +
		"file:///home/me/My%20Shot.png\r\n" +
		"file://localhost/home/me/notes.md\r\n" +
		"https://example.com/page\r\n" +
		"file://other-host/share/x.txt\r\n" +
		"\r\n"
	want := []string{"/home/me/My Shot.png", "/home/me/notes.md"}
	if got := pathsFromURIList(list); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := pathsFromURIList("https://example.com\n"); got != nil {
		t.Errorf("a URL drag gave paths %q", got)
	}
}
