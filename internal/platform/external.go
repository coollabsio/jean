package platform

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image/png"
	"net/url"
	"strings"
)

// Checks for data the page sends to or reads from the app's shell (links and
// the clipboard), shared by the desktop app and the phone app.

// ExternalURL checks a URL the page asks the app to open in another app. Only
// http(s) links with a host and mailto links are allowed. It returns the URL
// to open.
func ExternalURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("Invalid URL: %s", raw)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if u.Host == "" {
			return "", fmt.Errorf("Invalid URL: %s", raw)
		}
	case "mailto":
	default:
		return "", fmt.Errorf("Opening %q URLs is not allowed", u.Scheme)
	}
	return u.String(), nil
}

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// DecodePNGBase64 decodes a base64 PNG image that the page puts on the clipboard.
func DecodePNGBase64(s string) ([]byte, error) {
	data, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("Invalid image data: %w", err)
	}
	if !bytes.HasPrefix(data, pngSignature) {
		return nil, errors.New("Invalid image data: not a PNG")
	}
	return data, nil
}

// ClipboardImage is a clipboard PNG image for the page.
type ClipboardImage struct {
	Data     string `json:"data"`
	MimeType string `json:"mimeType"`
}

// maxClipboardPixels limits the size of pasted clipboard images.
const maxClipboardPixels = 50_000_000

// EncodeClipboardPNG checks a PNG image read from the clipboard and encodes it
// for the page.
func EncodeClipboardPNG(data []byte) (*ClipboardImage, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("Invalid clipboard image data: %w", err)
	}
	if cfg.Width*cfg.Height > maxClipboardPixels {
		return nil, fmt.Errorf("Clipboard image too large: %dx%d", cfg.Width, cfg.Height)
	}
	return &ClipboardImage{Data: base64.StdEncoding.EncodeToString(data), MimeType: "image/png"}, nil
}
