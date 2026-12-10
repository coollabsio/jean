package main

import (
	"context"
	"errors"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// The page opens links, uses the clipboard and reads the app version with the
// same local commands as on the desktop (internal/desktop). The phone opens
// links in Safari or the app for the link.

type urlArgs struct {
	URL string `json:"url"`
}

type textArgs struct {
	Text string `json:"text"`
}

type writeImageArgs struct {
	PNGBase64 string `json:"pngBase64"`
}

func init() {
	core.CommandLocal("opener_open_url", func(_ context.Context, _ *core.Runtime, a urlArgs) (any, error) {
		u, err := platform.ExternalURL(a.URL)
		if err != nil {
			return nil, err
		}
		return nil, mygo.Shell.OpenExternal(u)
	})

	core.CommandLocal("write_clipboard_text", func(_ context.Context, _ *core.Runtime, a textArgs) (any, error) {
		return nil, writeClipboard(transfer.Text, []byte(a.Text))
	})

	core.CommandLocal("clipboard_write_image", func(_ context.Context, _ *core.Runtime, a writeImageArgs) (any, error) {
		png, err := platform.DecodePNGBase64(a.PNGBase64)
		if err != nil {
			return nil, err
		}
		return nil, writeClipboard(transfer.PNG, png)
	})

	core.CommandLocal("read_clipboard_text", func(context.Context, *core.Runtime, struct{}) (string, error) {
		data, err := readClipboard(transfer.Text)
		return string(data), err
	})

	core.CommandLocal("read_clipboard_image", func(context.Context, *core.Runtime, struct{}) (*platform.ClipboardImage, error) {
		data, err := readClipboard(transfer.PNG)
		if err != nil || len(data) == 0 {
			return nil, err
		}
		return platform.EncodeClipboardPNG(data)
	})

	core.CommandLocal("app_get_version", func(context.Context, *core.Runtime, struct{}) (string, error) {
		return mygo.App.Version(), nil
	})
}

// readClipboard returns no data when the clipboard has nothing in format f.
func readClipboard(f transfer.Format) ([]byte, error) {
	data, err := mygo.Clipboard.ReadFormat(f)
	if errors.Is(err, transfer.ErrFormat) {
		return nil, nil
	}
	return data, err
}

func writeClipboard(f transfer.Format, data []byte) error {
	return mygo.Clipboard.Write(transfer.New(transfer.NewItem(transfer.Bytes(f, data))))
}
