package files

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/platform"
)

// noise fills an image with random pixels so PNGs stay above minProcessSize.
func noise(w, h int, alpha bool) image.Image {
	r := rand.New(rand.NewPCG(1, 2))
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = uint8(r.Uint32()), uint8(r.Uint32()), uint8(r.Uint32()), 255
	}
	if alpha {
		img.Pix[3] = 0 // one transparent pixel: the encoder writes color type 6
	}
	return img
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodeJPEG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// decoded returns the format and size of encoded image bytes.
func decoded(t *testing.T, data []byte) (string, int, int) {
	t.Helper()
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return format, cfg.Width, cfg.Height
}

func TestProcessImage(t *testing.T) {
	cases := []struct {
		name          string
		data          []byte
		ext           string
		wantExt       string
		wantFormat    string
		wantW, wantH  int
		wantUnchanged bool
	}{
		{name: "small png is kept", data: encodePNG(t, noise(20, 20, false)), ext: "png", wantExt: "png", wantUnchanged: true},
		{name: "opaque png becomes jpeg", data: encodePNG(t, noise(600, 400, false)), ext: "png", wantExt: "jpg", wantFormat: "jpeg", wantW: 600, wantH: 400},
		{name: "large opaque png is resized jpeg", data: encodePNG(t, noise(4000, 3000, false)), ext: "png", wantExt: "jpg", wantFormat: "jpeg", wantW: 1568, wantH: 1176},
		{name: "png with alpha stays png", data: encodePNG(t, noise(600, 400, true)), ext: "png", wantExt: "png", wantUnchanged: true},
		{name: "large png with alpha is resized png", data: encodePNG(t, noise(1000, 3136, true)), ext: "png", wantExt: "png", wantFormat: "png", wantW: 500, wantH: 1568},
		{name: "jpeg within limit is kept", data: encodeJPEG(t, noise(800, 600, false)), ext: "jpg", wantExt: "jpg", wantUnchanged: true},
		{name: "large jpeg is resized", data: encodeJPEG(t, noise(3136, 2000, false)), ext: "jpg", wantExt: "jpg", wantFormat: "jpeg", wantW: 1568, wantH: 1000},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, ext, err := processImage(c.data, c.ext)
			if err != nil {
				t.Fatal(err)
			}
			if ext != c.wantExt {
				t.Fatalf("ext %q, want %q", ext, c.wantExt)
			}
			if c.wantUnchanged {
				if !bytes.Equal(out, c.data) {
					t.Fatal("bytes were re-encoded")
				}
				return
			}
			format, w, h := decoded(t, out)
			if format != c.wantFormat || w != c.wantW || h != c.wantH {
				t.Fatalf("got %s %dx%d, want %s %dx%d", format, w, h, c.wantFormat, c.wantW, c.wantH)
			}
		})
	}
}

func TestProcessImageSkipsGIFs(t *testing.T) {
	var buf bytes.Buffer
	pal := image.NewPaletted(image.Rect(0, 0, 3000, 3000), color.Palette{color.Black, color.White})
	for i := range pal.Pix {
		pal.Pix[i] = uint8(i % 2)
	}
	if err := gif.Encode(&buf, pal, nil); err != nil {
		t.Fatal(err)
	}
	out, ext, err := processImage(buf.Bytes(), "gif")
	if err != nil || ext != "gif" || !bytes.Equal(out, buf.Bytes()) {
		t.Fatalf("gif must pass through: %q %v", ext, err)
	}
}

func TestPNGAlphaFollowsColorTypeAndTRNS(t *testing.T) {
	// A palette with a transparent entry gets a tRNS chunk; the image crate
	// expands it to RGBA, so the PNG is not converted to JPEG.
	pal := image.NewPaletted(image.Rect(0, 0, 4, 4), color.Palette{color.NRGBA{0, 0, 0, 0}, color.NRGBA{255, 0, 0, 255}})
	if !pngHasAlphaChannel(encodePNG(t, pal)) {
		t.Error("palette with tRNS must count as alpha")
	}
	opaquePal := image.NewPaletted(image.Rect(0, 0, 4, 4), color.Palette{color.Black, color.White})
	if pngHasAlphaChannel(encodePNG(t, opaquePal)) {
		t.Error("opaque palette has no alpha")
	}
	if !pngHasAlphaChannel(encodePNG(t, noise(4, 4, true))) {
		t.Error("RGBA color type has alpha")
	}
	if pngHasAlphaChannel(encodePNG(t, noise(4, 4, false))) {
		t.Error("RGB color type has no alpha")
	}
}

func TestProcessImageRejectsBadData(t *testing.T) {
	garbage := bytes.Repeat([]byte("not an image "), 5000)
	if _, _, err := processImage(garbage, "png"); err == nil || !strings.HasPrefix(err.Error(), "Failed to decode image: ") {
		t.Fatalf("got %v", err)
	}
	// Garbage below minProcessSize is saved as is, like Rust.
	if out, _, err := processImage([]byte("tiny"), "png"); err != nil || string(out) != "tiny" {
		t.Fatalf("tiny: %q %v", out, err)
	}
}

// A small file whose header claims 100000x100000 pixels must not be decoded
// (40 GB): the image crate refused it with its 512 MiB allocation limit.
func TestProcessImageRefusesDecompressionBomb(t *testing.T) {
	data := encodePNG(t, noise(200, 200, false))
	ihdr := data[8+8 : 8+8+13]
	binary.BigEndian.PutUint32(ihdr[0:], 100000)
	binary.BigEndian.PutUint32(ihdr[4:], 100000)
	binary.BigEndian.PutUint32(data[8+8+13:], crc32.ChecksumIEEE(data[8+4:8+8+13]))
	_, _, err := processImage(data, "png")
	if err == nil || err.Error() != "Failed to decode image: Memory limit exceeded" {
		t.Fatalf("got %v", err)
	}
}

func TestSavePastedImage(t *testing.T) {
	h := newHarness(t)
	data := encodePNG(t, noise(600, 400, false))
	resp := decodeJSON[struct{ ID, Filename, Path string }](t, h.mustCall("save_pasted_image", map[string]any{
		"data": base64.StdEncoding.EncodeToString(data), "mime_type": "image/png",
	}))
	if !regexp.MustCompile(`^image-\d+-[0-9a-f]{8}\.jpg$`).MatchString(resp.Filename) {
		t.Fatalf("filename %q", resp.Filename)
	}
	if resp.Path != filepath.Join(h.rt.DataDir, "pasted-images", resp.Filename) || len(resp.ID) != 36 {
		t.Fatalf("response %+v", resp)
	}
	saved, err := os.ReadFile(resp.Path)
	if err != nil {
		t.Fatal(err)
	}
	if format, w, _ := decoded(t, saved); format != "jpeg" || w != 600 {
		t.Fatalf("saved %s %d", format, w)
	}

	h.wantErr("save_pasted_image", map[string]any{"data": "", "mimeType": "image/svg+xml"},
		"Invalid image type: image/svg+xml. Allowed types: image/png, image/jpeg, image/gif, image/webp")
	big := base64.StdEncoding.EncodeToString(make([]byte, maxImageSize+1))
	h.wantErr("save_pasted_image", map[string]any{"data": big, "mimeType": "image/png"},
		"Image too large: 10485761 bytes. Maximum size: 10485760 bytes (10MB)")
	if _, err := h.call("save_pasted_image", map[string]any{"data": "!!", "mimeType": "image/png"}); err == nil ||
		!strings.HasPrefix(err.Error(), "Failed to decode base64 image data: ") {
		t.Fatalf("bad base64: %v", err)
	}
}

func TestDeletePastedImage(t *testing.T) {
	h := newHarness(t)
	images := h.dir("pasted-images")
	img := writeFile(t, filepath.Join(images, "image-1-abc.png"), "x")
	h.mustCall("delete_pasted_image", map[string]any{"path": img})
	if platform.Exists(img) {
		t.Fatal("image not deleted")
	}
	legacy := writeFile(t, filepath.Join(t.TempDir(), "repo", ".jean", "images", "old.png"), "x")
	h.mustCall("delete_pasted_image", map[string]any{"path": legacy})
	if platform.Exists(legacy) {
		t.Fatal("legacy image not deleted")
	}
	// A missing file is fine, even outside the allowed folders (Rust checks existence first).
	h.mustCall("delete_pasted_image", map[string]any{"path": "/nonexistent/x.png"})
}

func TestReadFileBase64EncodesBytesOutsideProjectRoots(t *testing.T) {
	h := newHarness(t)
	bytesIn := []byte("\x89PNG\r\n\x1a\nfake-image-bytes")
	path := filepath.Join(t.TempDir(), "login.png")
	if err := os.WriteFile(path, bytesIn, 0o644); err != nil {
		t.Fatal(err)
	}
	got := h.mustCall("read_file_base64", map[string]any{"path": path})
	want := `{"data":"` + base64.StdEncoding.EncodeToString(bytesIn) + `","mimeType":"image/png"}`
	if got != want {
		t.Fatalf("got %s", got)
	}
}

func TestMimeTypeFromPathDetectsCommonImages(t *testing.T) {
	for path, want := range map[string]string{
		"/tmp/shot.PNG": "image/png", "photo.jpeg": "image/jpeg", "x.webp": "image/webp",
		"notes.txt": "application/octet-stream", "clip.MOV": "video/quicktime", ".png": "application/octet-stream",
	} {
		if got := mimeTypeFromPath(path); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
	}
}
