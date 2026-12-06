package opencode

import (
	"bytes"
	"context"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

// The SSE listener of one working directory. Rust: ensure_shared_sse_listener
// and shared_sse_listener_loop.
//
// Rust keeps an idle listener thread alive forever and polls for
// subscribers every 200ms. Here the goroutine ends once its directory has no
// subscribers, and the next subscriber starts a new one; the decision is made
// under v1sse.mu so a subscriber that registers while the goroutine exits
// always gets a listener.

// v1SSEClient has no timeout (the stream is long-lived) and no proxy, like
// Rust's `.no_proxy()` client.
var v1SSEClient = &http.Client{Transport: &http.Transport{Proxy: nil}}

// v1SSEReconnectDelay backs off after short-lived disconnects: 250ms, then
// doubling up to 5s.
func v1SSEReconnectDelay(shortLivedDisconnects int) time.Duration {
	if shortLivedDisconnects == 0 {
		return v1SSEBaseReconnectDelay
	}
	exp := min(shortLivedDisconnects-1, 5)
	return min(v1SSEBaseReconnectDelay*time.Duration(1<<exp), v1SSEMaxReconnectDelay)
}

// v1ListenerStateLocked returns the state of a directory's listener.
// Caller holds v1sse.mu.
func v1ListenerStateLocked(workingDir string) *v1ListenerState {
	st, ok := v1sse.listeners[workingDir]
	if !ok {
		st = &v1ListenerState{}
		v1sse.listeners[workingDir] = st
	}
	return st
}

func (st *v1ListenerState) inCooldownLocked() bool {
	return !st.disabledUntil.IsZero() && st.disabledUntil.After(time.Now())
}

func v1HasSubscribersLocked(workingDir string) bool {
	for _, e := range v1sse.subscribers {
		if e.workingDir == workingDir {
			return true
		}
	}
	return false
}

// v1EnsureListener starts the listener of a directory unless one runs or
// the directory is in cooldown (then the POST response is used instead).
func v1EnsureListener(baseURL, workingDir string) {
	v1sse.mu.Lock()
	defer v1sse.mu.Unlock()
	st := v1ListenerStateLocked(workingDir)
	if st.inCooldownLocked() {
		log.Printf("OpenCode shared SSE: listener in cooldown for dir=%s, skipping spawn (POST fallback will be used)", workingDir)
		return
	}
	if st.running {
		log.Printf("OpenCode shared SSE: listener already running for dir=%s", workingDir)
		return
	}
	st.running = true
	v1sse.wg.Add(1)
	go v1ListenerLoop(baseURL, workingDir, st)
}

// v1SSEConnected reports whether the directory's listener has a live stream.
func v1SSEConnected(workingDir string) bool {
	v1sse.mu.Lock()
	defer v1sse.mu.Unlock()
	st, ok := v1sse.listeners[workingDir]
	return ok && st.connected.Load()
}

// v1WaitForSSEConnection polls until the listener connects, the timeout
// passes, or the turn is cancelled.
func v1WaitForSSEConnection(ctx context.Context, timeout time.Duration, workingDir string) bool {
	start := time.Now()
	for time.Since(start) < timeout {
		if ctx.Err() != nil {
			log.Printf("OpenCode shared SSE: wait aborted by cancel dir=%s wait_ms=%d", workingDir, time.Since(start).Milliseconds())
			return false
		}
		if v1SSEConnected(workingDir) {
			log.Printf("OpenCode shared SSE: connection ready dir=%s wait_ms=%d", workingDir, time.Since(start).Milliseconds())
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	connected := v1SSEConnected(workingDir)
	log.Printf("OpenCode shared SSE: wait finished dir=%s connected=%t wait_ms=%d", workingDir, connected, time.Since(start).Milliseconds())
	return connected
}

// v1ListenerExitIfIdle stops the listener when its directory has no
// subscribers left, or when it is in cooldown.
func v1ListenerExitIfIdle(workingDir string, st *v1ListenerState) bool {
	v1sse.mu.Lock()
	defer v1sse.mu.Unlock()
	if !v1HasSubscribersLocked(workingDir) {
		st.connected.Store(false)
		st.running = false
		return true
	}
	if st.inCooldownLocked() {
		log.Printf("OpenCode shared SSE: cooldown active for dir=%s, listener exiting", workingDir)
		st.connected.Store(false)
		st.running = false
		return true
	}
	return false
}

func v1ListenerLoop(baseURL, workingDir string, st *v1ListenerState) {
	defer v1sse.wg.Done()
	url := v1Query(baseURL+"/event", workingDir, true)
	connectAttempt := 0
	shortLived := 0
	for {
		if v1ListenerExitIfIdle(workingDir, st) {
			return
		}
		connectAttempt++
		log.Printf("OpenCode shared SSE: connecting to %s/event dir=%s (attempt #%d)", baseURL, workingDir, connectAttempt)

		started := time.Now()
		emitted, connected := v1ListenOnce(url, workingDir, st)
		if !connected {
			st.connected.Store(false)
			time.Sleep(v1SSERetryDelay)
			continue
		}

		if time.Since(started) < v1SSEShortLivedThreshold && emitted == 0 {
			shortLived++
		} else {
			shortLived = 0
			v1sse.mu.Lock()
			st.disabledUntil = time.Time{}
			v1sse.mu.Unlock()
		}

		if shortLived >= v1SSEMaxShortLivedDisconnects {
			log.Printf("OpenCode shared SSE: disabling listener for dir=%s after %d short-lived disconnects; POST response fallback will be used for %ds",
				workingDir, shortLived, int(v1SSEDisabledCooldown.Seconds()))
			v1sse.mu.Lock()
			st.disabledUntil = time.Now().Add(v1SSEDisabledCooldown)
			st.connected.Store(false)
			st.running = false
			v1sse.mu.Unlock()
			return
		}

		v1sse.mu.Lock()
		hasSubscribers := v1HasSubscribersLocked(workingDir)
		v1sse.mu.Unlock()
		if hasSubscribers {
			delay := v1SSEReconnectDelay(shortLived)
			log.Printf("OpenCode shared SSE: reconnecting after %dms (short_lived_disconnects=%d)", delay.Milliseconds(), shortLived)
			time.Sleep(delay)
		}
	}
}

// v1ListenOnce connects to /event and dispatches events until the stream
// ends or the directory has no subscribers. connected is false when the
// stream never opened. emitted counts events that produced output.
func v1ListenOnce(url, workingDir string, st *v1ListenerState) (emitted int, connected bool) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		log.Printf("OpenCode shared SSE: /event connection failed: %v", err)
		return 0, false
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := v1SSEClient.Do(req)
	if err != nil {
		log.Printf("OpenCode shared SSE: /event connection failed: %v", err)
		return 0, false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		log.Printf("OpenCode shared SSE: /event returned %s", v1StatusText(resp.StatusCode))
		return 0, false
	}
	contentType := resp.Header.Get("Content-Type")
	if !strings.Contains(contentType, "text/event-stream") {
		log.Printf("OpenCode shared SSE: /event returned 200 but content-type='%s'", contentType)
		return 0, false
	}
	log.Printf("OpenCode shared SSE: connected (content-type: %s)", contentType)
	st.connected.Store(true)

	chunks := make(chan []byte)
	readDone := make(chan error, 1)
	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, err := resp.Body.Read(buf)
			if n > 0 {
				select {
				case chunks <- bytes.Clone(buf[:n]):
				case <-ctx.Done():
					readDone <- ctx.Err()
					return
				}
			}
			if err != nil {
				readDone <- err
				return
			}
		}
	}()

	started := time.Now()
	var pending []byte
	var data strings.Builder
	dispatch := func() {
		if data.Len() > 0 && v1ProcessEvent(data.String()) {
			emitted++
		}
		data.Reset()
	}
	ticker := time.NewTicker(v1SSEIdleCheck)
	defer ticker.Stop()
	for {
		select {
		case chunk := <-chunks:
			pending = append(pending, chunk...)
			for {
				i := bytes.IndexByte(pending, '\n')
				if i < 0 {
					break
				}
				line := strings.TrimRight(strings.ToValidUTF8(string(pending[:i]), "�"), "\r")
				pending = pending[i+1:]
				if line == "" {
					dispatch()
					continue
				}
				payload, ok := strings.CutPrefix(line, "data: ")
				if !ok {
					payload, ok = strings.CutPrefix(line, "data:")
				}
				if ok {
					if data.Len() > 0 {
						data.WriteByte('\n')
					}
					data.WriteString(payload)
				}
			}
		case err := <-readDone:
			dispatch()
			if err == io.EOF {
				log.Printf("OpenCode shared SSE: stream ended after %d events emitted, elapsed_ms=%d", emitted, time.Since(started).Milliseconds())
			} else {
				log.Printf("OpenCode shared SSE: read error: %v", err)
			}
			st.connected.Store(false)
			return emitted, true
		case <-ticker.C:
			v1sse.mu.Lock()
			idle := !v1HasSubscribersLocked(workingDir)
			v1sse.mu.Unlock()
			if idle {
				st.connected.Store(false)
				cancel()
				<-readDone
				return emitted, true
			}
		}
	}
}
