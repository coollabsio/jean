package desktop

import (
	"context"
	"encoding/base64"
	"errors"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/chat/files"
	"github.com/coollabsio/jean/internal/core"
)

func init() {
	core.CommandLocal("upload_attachment_chunk", uploadAttachmentChunk)
	core.OnStop(func(rt *core.Runtime) {
		uploadMu.Lock()
		defer uploadMu.Unlock()
		for id, p := range pendingUploads {
			if p.rt == rt {
				p.timer.Stop()
				p.upload.Abort()
				delete(pendingUploads, id)
			}
		}
	})
}

type chunkArgs struct {
	ID       string `json:"id"`
	Filename string `json:"filename"`
	Size     int64  `json:"size"`
	Offset   int64  `json:"offset"`
	Data     string `json:"data"`
	Cancel   bool   `json:"cancel"`
}

type pendingUpload struct {
	rt           *core.Runtime
	upload       *files.Upload
	offset, size int64
	timer        *time.Timer
}

// The native bridge transports JSON. Only the local window can continue
// a transfer, by its opaque ID and the next sequential byte offset.
var uploadMu sync.Mutex
var pendingUploads = map[string]*pendingUpload{}

func uploadAttachmentChunk(_ context.Context, rt *core.Runtime, a chunkArgs) (any, error) {
	uploadMu.Lock()
	defer uploadMu.Unlock()
	p := pendingUploads[a.ID]
	if a.ID != "" && (p == nil || p.rt != rt) {
		return nil, errors.New("Unknown upload")
	}
	if a.Cancel && p != nil {
		p.timer.Stop()
		delete(pendingUploads, a.ID)
		p.upload.Abort()
		return nil, nil
	}
	if a.Size <= 0 || len(a.Data) == 0 || len(a.Data) > base64.StdEncoding.EncodedLen(1<<20) {
		return nil, errors.New("Invalid attachment chunk")
	}
	data, err := base64.StdEncoding.Strict().DecodeString(a.Data)
	if err != nil || len(data) == 0 || len(data) > 1<<20 {
		return nil, errors.New("Invalid attachment data")
	}
	if p == nil {
		if a.Offset != 0 || len(pendingUploads) >= 32 {
			return nil, errors.New("Cannot start attachment upload")
		}
		u, err := files.BeginUpload(rt, a.Filename, a.Size)
		if err != nil {
			return nil, err
		}
		p = &pendingUpload{rt: rt, upload: u, size: a.Size}
		a.ID = core.NewUUID()
	} else {
		if p.offset != a.Offset || p.size != a.Size {
			return nil, errors.New("Unexpected attachment offset or size")
		}
		p.timer.Stop()
		delete(pendingUploads, a.ID)
	}
	if _, err = p.upload.Write(data); err != nil {
		p.upload.Abort()
		return nil, err
	}
	p.offset += int64(len(data))
	if p.offset == p.size {
		return p.upload.Finish()
	}
	pendingUploads[a.ID] = p
	offset := p.offset
	id := a.ID
	p.timer = time.AfterFunc(2*time.Minute, func() {
		uploadMu.Lock()
		defer uploadMu.Unlock()
		if pendingUploads[id] == p && p.offset == offset {
			delete(pendingUploads, id)
			p.upload.Abort()
		}
	})
	return map[string]string{"uploadId": id}, nil
}
