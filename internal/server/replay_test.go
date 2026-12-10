package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/coollabsio/jean/internal/core"
)

func TestTerminalReplayOverWebSocket(t *testing.T) {
	srv := startTestServer(t)
	rt := srv.rt
	_ = rt.Emit("terminal:started", map[string]any{"terminal_id": "t1", "cols": 80, "rows": 24})
	_ = rt.Emit("terminal:output", map[string]any{"terminal_id": "t2", "data": "other"})
	_ = rt.Emit("terminal:output", map[string]any{"terminal_id": "t1", "data": "hello"})
	_ = rt.Emit("terminal:output", map[string]any{"data": "missing id"})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, wsURL(srv, "secret"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()

	c.Write(ctx, websocket.MessageText, []byte(`{"type":"terminal_replay","terminal_id":"t1","last_seq":0}`))
	first := readUntil(t, ctx, c, "event")
	second := readUntil(t, ctx, c, "event")
	if first["event"] != "terminal:started" || second["event"] != "terminal:output" ||
		second["payload"].(map[string]any)["data"] != "hello" || first["seq"].(float64) >= second["seq"].(float64) {
		t.Fatalf("replay = %v, %v", first, second)
	}

	// Only events after last_seq come back.
	c.Write(ctx, websocket.MessageText, []byte(`{"type":"terminal_replay","terminal_id":"t1","last_seq":`+jsonNumber(first["seq"])+`}`))
	if ev := readUntil(t, ctx, c, "event"); ev["payload"].(map[string]any)["data"] != "hello" {
		t.Fatalf("replay after seq = %v", ev)
	}

	// terminal:stopped drops the buffer: the next message is the live stop
	// event, then the invoke response, with no replay in between.
	_ = rt.Emit("terminal:stopped", map[string]any{"terminal_id": "t1", "exit_code": 0, "signal": nil})
	if ev := readUntil(t, ctx, c, "event"); ev["event"] != "terminal:stopped" || ev["seq"] == nil {
		t.Fatalf("live event = %v", ev)
	}
	c.Write(ctx, websocket.MessageText, []byte(`{"type":"terminal_replay","terminal_id":"t1","last_seq":0}`))
	c.Write(ctx, websocket.MessageText, []byte(`{"type":"invoke","id":"after","command":"test_server_echo","args":{"value":"x"}}`))
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		_ = json.Unmarshal(data, &m)
		if m["type"] == "response" {
			break
		}
		if m["type"] == "event" && strings.HasPrefix(m["event"].(string), "terminal:") {
			t.Fatalf("replayed after terminal:stopped: %v", m)
		}
	}
}

func jsonNumber(v any) string {
	out, _ := json.Marshal(v)
	return string(out)
}

func TestMalformedMessagesGetErrors(t *testing.T) {
	srv := startTestServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, wsURL(srv, "secret"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	for msg, want := range map[string]string{
		`{"type":"invoke","id":"1"}`:              "Invalid request: missing field `command`",
		`{"type":"terminal_replay","last_seq":1}`: "Invalid request: missing field `terminal_id`",
	} {
		c.Write(ctx, websocket.MessageText, []byte(msg))
		if e := readUntil(t, ctx, c, "error"); e["id"] != "unknown" || e["error"] != want {
			t.Errorf("%s -> %v", msg, e)
		}
	}
	// Legacy invokes without a type still work.
	c.Write(ctx, websocket.MessageText, []byte(`{"id":"legacy","command":"test_server_echo","args":{"value":"v"}}`))
	if r := readUntil(t, ctx, c, "response"); r["id"] != "legacy" {
		t.Errorf("legacy invoke = %v", r)
	}
}

func TestDisconnectHookRunsWithClientID(t *testing.T) {
	srv := startTestServer(t)
	// Connections of earlier tests can close late and run this hook too.
	gone := make(chan core.ClientID, 16)
	OnClientDisconnect(func(id core.ClientID) {
		select {
		case gone <- id:
		default:
		}
	})
	t.Cleanup(func() {
		disconnectMu.Lock()
		disconnectHooks = nil
		disconnectMu.Unlock()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, wsURL(srv, "secret"), nil)
	if err != nil {
		t.Fatal(err)
	}
	c.Write(ctx, websocket.MessageText, []byte(`{"type":"invoke","id":"1","command":"test_server_echo","args":{}}`))
	client := readUntil(t, ctx, c, "response")["data"].(map[string]any)["client"]
	c.Close(websocket.StatusNormalClosure, "")
	for {
		select {
		case id := <-gone:
			if string(id) == client {
				return
			}
		case <-ctx.Done():
			t.Fatalf("disconnect hook did not run for %s", client)
		}
	}
}

func TestReplayBuffers(t *testing.T) {
	r := newReplayBuffers()
	push := func(event string, payload any) uint64 {
		raw, _ := json.Marshal(payload)
		seq := nextSeq()
		r.record(event, raw, bufferedEvent{seq: seq, json: raw})
		return seq
	}
	push("chat:chunk", map[string]string{"session_id": "s1"})
	push("cache:invalidate", map[string]any{"keys": []string{"x"}, "session_id": "s1"})
	if n := len(r.sessionEvents("s1", 0)); n != 1 {
		t.Fatalf("session events = %d, want only replayable ones", n)
	}
	push("chat:done", map[string]string{"session_id": "s1"})
	if n := len(r.sessionEvents("s1", 0)); n != 0 {
		t.Fatalf("chat:done kept %d events", n)
	}
	for i := 0; i < sessionBufferCap+5; i++ {
		push("chat:chunk", map[string]string{"session_id": "s2"})
	}
	if n := len(r.sessionEvents("s2", 0)); n != sessionBufferCap {
		t.Fatalf("session buffer = %d, want cap %d", n, sessionBufferCap)
	}

	chunk := strings.Repeat("x", 4096)
	for i := 0; i < terminalBufferMaxBytes/4096+128; i++ {
		push("terminal:output", map[string]string{"terminal_id": "t", "data": chunk})
	}
	total := 0
	for _, ev := range r.terminalEvents("t", 0) {
		total += len(ev.json)
	}
	if total > terminalBufferMaxBytes || total < terminalBufferMaxBytes-8192 {
		t.Fatalf("terminal buffer holds %d bytes", total)
	}
	push("terminal:output", map[string]string{"terminal_id": "t", "data": strings.Repeat("y", terminalBufferMaxBytes+1)})
	if n := len(r.terminalEvents("t", 0)); n != 0 {
		t.Fatalf("oversize event left %d buffered events", n)
	}
}
