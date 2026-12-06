package opencode

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/opencodeserver"
)

// Reconnecting reader for the OpenCode 2.x event stream (GET /api/event).
// Rust: opencode_v2/stream.rs.

type v2StreamKind int

const (
	v2StreamConnected v2StreamKind = iota
	v2StreamEvent
	v2StreamDisconnected
)

type v2StreamMsg struct {
	kind   v2StreamKind
	event  any    // v2StreamEvent
	reason string // v2StreamDisconnected
}

// v2EventStream delivers stream messages until close. The channel is closed
// when the reader stops.
type v2EventStream struct {
	msgs  <-chan v2StreamMsg
	close context.CancelFunc
}

// v2SSEDecoder splits an SSE byte stream into the data: payload of each
// event.
type v2SSEDecoder struct {
	pending []byte
	data    strings.Builder
}

func (d *v2SSEDecoder) push(chunk []byte) []string {
	d.pending = append(d.pending, chunk...)
	var events []string
	for {
		end := bytes.IndexByte(d.pending, '\n')
		if end < 0 {
			return events
		}
		line := strings.TrimRight(lossyUTF8(d.pending[:end+1]), "\n\r")
		d.pending = d.pending[end+1:]
		if line == "" {
			if d.data.Len() > 0 {
				events = append(events, d.data.String())
				d.data.Reset()
			}
		} else if payload, ok := strings.CutPrefix(line, "data:"); ok {
			if d.data.Len() > 0 {
				d.data.WriteByte('\n')
			}
			d.data.WriteString(strings.TrimPrefix(payload, " "))
		}
	}
}

// lossyUTF8 is String::from_utf8_lossy.
func lossyUTF8(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	return strings.ToValidUTF8(string(b), "�")
}

// v2StreamClient connects within 5s and never times out the open stream.
var v2StreamClient = &http.Client{Transport: func() *http.Transport {
	t := v2Transport.Clone()
	t.DialContext = (&net.Dialer{Timeout: 5 * time.Second}).DialContext
	return t
}()}

// v2ReconnectDelay is the pause between stream reconnects.
var v2ReconnectDelay = 500 * time.Millisecond

func openV2Stream(server opencodeserver.Server) *v2EventStream {
	ctx, cancel := context.WithCancel(context.Background())
	msgs := make(chan v2StreamMsg, 256)
	go func() {
		defer close(msgs)
		send := func(m v2StreamMsg) bool {
			select {
			case msgs <- m:
				return true
			case <-ctx.Done():
				return false
			}
		}
		url := server.URL + "/api/event"
		for ctx.Err() == nil {
			reason := v2ReadStream(ctx, server, url, send)
			if ctx.Err() != nil || !send(v2StreamMsg{kind: v2StreamDisconnected, reason: reason}) {
				return
			}
			select {
			case <-time.After(v2ReconnectDelay):
			case <-ctx.Done():
				return
			}
		}
	}()
	return &v2EventStream{msgs: msgs, close: cancel}
}

// v2ReadStream reads one connection and returns why it ended.
func v2ReadStream(ctx context.Context, server opencodeserver.Server, url string, send func(v2StreamMsg) bool) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err.Error()
	}
	server.Authorize(req)
	req.Header.Set("Accept", "text/event-stream")
	resp, err := v2StreamClient.Do(req)
	if err != nil {
		return err.Error()
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Sprintf("status=%d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	if !send(v2StreamMsg{kind: v2StreamConnected}) {
		return "stopped"
	}
	var decoder v2SSEDecoder
	buf := make([]byte, 32*1024)
	for {
		n, err := resp.Body.Read(buf)
		for _, data := range decoder.push(buf[:n]) {
			event, parseErr := parseJSON([]byte(data))
			if parseErr != nil {
				continue
			}
			if !send(v2StreamMsg{kind: v2StreamEvent, event: event}) {
				return "stopped"
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return "stream closed"
			}
			return err.Error()
		}
	}
}
