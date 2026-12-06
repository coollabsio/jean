package files

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"math"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	// maxImageDimension is Claude's vision limit: larger images are
	// downscaled by Claude anyway (AGENTS.md "Image Processing on Paste/Drop").
	maxImageDimension = 1568
	jpegQuality       = 85
	// minProcessSize skips re-encoding tiny images.
	minProcessSize = 50 * 1024
	// maxDecodeBytes is the image crate's default allocation limit (512MiB).
	maxDecodeBytes = 512 * 1024 * 1024
)

// processImage resizes to maxImageDimension and turns opaque PNGs into JPEG.
// It returns the bytes to save and their extension, which may change
// (png -> jpg). Mirrors process_image in chat/commands.rs.
func processImage(data []byte, ext string) ([]byte, string, error) {
	if ext == "gif" || len(data) < minProcessSize {
		return data, ext, nil
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, "", fmt.Errorf("Failed to decode image: %w", err)
	}
	if uint64(cfg.Width)*uint64(cfg.Height)*4 > maxDecodeBytes {
		return nil, "", errors.New("Failed to decode image: Memory limit exceeded")
	}
	needsResize := max(cfg.Width, cfg.Height) > maxImageDimension
	convertToJPEG := ext == "png" && !hasAlpha(data, format, cfg)
	if !needsResize && !convertToJPEG {
		return data, ext, nil
	}

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", fmt.Errorf("Failed to decode image: %w", err)
	}
	targetExt := ext
	if convertToJPEG {
		targetExt = "jpg"
	}
	if needsResize {
		img = resize(img)
	}

	var buf bytes.Buffer
	if targetExt == "jpg" {
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: jpegQuality}); err != nil {
			return nil, "", fmt.Errorf("Failed to encode JPEG: %w", err)
		}
	} else {
		// Rust also writes PNG bytes for a resized WebP (no WebP encoder).
		if err := png.Encode(&buf, img); err != nil {
			return nil, "", fmt.Errorf("Failed to encode PNG: %w", err)
		}
	}
	return buf.Bytes(), targetExt, nil
}

// resize scales the longest side down to maxImageDimension with a bilinear
// (Triangle) filter. The size math repeats Rust's: an f32 scale truncated to
// integers, then DynamicImage::resize's f64 fit-inside rounding.
func resize(img image.Image) image.Image {
	w, h := uint32(img.Bounds().Dx()), uint32(img.Bounds().Dy())
	scale := float32(maxImageDimension) / float32(max(w, h))
	nw, nh := uint32(float32(w)*scale), uint32(float32(h)*scale)
	ratio := min(float64(nw)/float64(w), float64(nh)/float64(h))
	outW := max(int(math.Round(float64(w)*ratio)), 1)
	outH := max(int(math.Round(float64(h)*ratio)), 1)

	dst := image.NewRGBA(image.Rect(0, 0, outW, outH))
	draw.BiLinear.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Src, nil)
	return dst
}

// hasAlpha is the image crate's color().has_alpha() for the decoded image.
// For PNG that is the header's color type, with tRNS expanded to alpha, not
// whether any pixel is actually transparent.
func hasAlpha(data []byte, format string, cfg image.Config) bool {
	if format == "png" {
		return pngHasAlphaChannel(data)
	}
	switch cfg.ColorModel {
	case color.YCbCrModel, color.GrayModel, color.Gray16Model, color.CMYKModel:
		return false
	}
	return true
}

// pngHasAlphaChannel reads the IHDR color type (4 = gray+alpha, 6 = RGBA)
// and looks for a tRNS chunk before the image data.
func pngHasAlphaChannel(data []byte) bool {
	const sigLen = 8
	if len(data) < sigLen+8+13 {
		return false
	}
	colorType := data[sigLen+8+9]
	if colorType == 4 || colorType == 6 {
		return true
	}
	for off := sigLen; off+8 <= len(data); {
		length := int(binary.BigEndian.Uint32(data[off:]))
		kind := string(data[off+4 : off+8])
		switch kind {
		case "tRNS":
			return true
		case "IDAT", "IEND":
			return false
		}
		next := off + 12 + length
		if length < 0 || next < off {
			return false
		}
		off = next
	}
	return false
}
