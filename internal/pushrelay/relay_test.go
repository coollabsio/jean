package pushrelay

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

var testToken = strings.Repeat("ab", 32)

func newTestSealer(t *testing.T) *Sealer {
	t.Helper()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	s, err := NewSealer(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSealOpenRoundTripAndRejection(t *testing.T) {
	s := newTestSealer(t)
	want := Device{Token: testToken, Environment: Sandbox}
	blob, err := s.Seal(want)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.Open(blob); err != nil || got != want {
		t.Fatalf("Open = %+v, %v; want %+v", got, err, want)
	}

	raw, _ := base64.RawURLEncoding.DecodeString(blob)
	raw[len(raw)-1] ^= 1
	if _, err := s.Open(base64.RawURLEncoding.EncodeToString(raw)); err == nil {
		t.Error("tampered blob opened")
	}
	if _, err := newTestSealer(t).Open(blob); err == nil {
		t.Error("blob opened with another key")
	}
	for _, bad := range []string{"", "not base64!", "AAAA"} {
		if _, err := s.Open(bad); err == nil {
			t.Errorf("Open(%q) succeeded", bad)
		}
	}
}

// fakeAPNs is an APNs stand-in over TLS that answers with the queued responses (200 when empty).
type fakeAPNs struct {
	mu        sync.Mutex
	responses []fakeResponse
	requests  []*http.Request
	bodies    [][]byte
}

type fakeResponse struct {
	status int
	reason string
}

func (f *fakeAPNs) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var body json.RawMessage
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.requests = append(f.requests, r)
	f.bodies = append(f.bodies, body)
	if len(f.responses) == 0 {
		return
	}
	resp := f.responses[0]
	f.responses = f.responses[1:]
	w.WriteHeader(resp.status)
	_ = json.NewEncoder(w).Encode(map[string]string{"reason": resp.reason})
}

func newTestAPNs(t *testing.T, responses ...fakeResponse) (*APNsClient, *fakeAPNs) {
	t.Helper()
	fake := &fakeAPNs{responses: responses}
	ts := httptest.NewTLSServer(fake)
	t.Cleanup(ts.Close)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := NewAPNsClient(key, "KEYID", "TEAMID", "io.coollabs.jean")
	c.http = ts.Client()
	c.hosts = map[Environment]string{Production: ts.URL, Sandbox: ts.URL}
	return c, fake
}

func TestAPNsRequestAndJWT(t *testing.T) {
	c, fake := newTestAPNs(t)
	now := time.Unix(1_700_000_000, 0)
	c.now = func() time.Time { return now }
	d := Device{Token: testToken, Environment: Production}
	n := Notification{Title: "Session finished", Body: "fix bug", SessionID: "s1", WorktreeID: "w1", ServerRef: "srv1"}

	if err := c.Send(context.Background(), d, n); err != nil {
		t.Fatal(err)
	}
	now = now.Add(39 * time.Minute)
	if err := c.Send(context.Background(), d, n); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Minute)
	if err := c.Send(context.Background(), d, n); err != nil {
		t.Fatal(err)
	}

	r := fake.requests[0]
	if r.URL.Path != "/3/device/"+testToken {
		t.Errorf("path = %s", r.URL.Path)
	}
	for h, want := range map[string]string{
		"apns-topic": "io.coollabs.jean", "apns-push-type": "alert", "apns-priority": "10", "apns-expiration": "1700086400",
	} {
		if got := r.Header.Get(h); got != want {
			t.Errorf("%s = %q, want %q", h, got, want)
		}
	}
	var payload map[string]any
	_ = json.Unmarshal(fake.bodies[0], &payload)
	want := `{"aps":{"alert":{"body":"fix bug","title":"Session finished"},"sound":"default","thread-id":"s1"},"server_ref":"srv1","session_id":"s1","worktree_id":"w1"}`
	if got, _ := json.Marshal(payload); string(got) != want {
		t.Errorf("payload = %s\nwant      %s", got, want)
	}

	auth := func(i int) string { return fake.requests[i].Header.Get("authorization") }
	if auth(0) != auth(1) {
		t.Error("provider token was not reused within 40 minutes")
	}
	if auth(1) == auth(2) {
		t.Error("provider token was not refreshed after 40 minutes")
	}
	verifyJWT(t, &c.key.PublicKey, strings.TrimPrefix(auth(0), "bearer "))
}

func verifyJWT(t *testing.T, pub *ecdsa.PublicKey, jwt string) {
	t.Helper()
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		t.Fatalf("jwt has %d parts", len(parts))
	}
	header, _ := base64.RawURLEncoding.DecodeString(parts[0])
	claims, _ := base64.RawURLEncoding.DecodeString(parts[1])
	if string(header) != `{"alg":"ES256","kid":"KEYID"}` || string(claims) != `{"iat":1700000000,"iss":"TEAMID"}` {
		t.Errorf("jwt header %s claims %s", header, claims)
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	r, s := new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])
	if len(sig) != 64 || !ecdsa.Verify(pub, digest[:], r, s) {
		t.Error("jwt signature does not verify")
	}
}

func TestAPNsExpiredProviderTokenRetriesWithNewToken(t *testing.T) {
	c, fake := newTestAPNs(t, fakeResponse{http.StatusForbidden, "ExpiredProviderToken"})
	if err := c.Send(context.Background(), Device{Token: testToken, Environment: Sandbox}, Notification{Title: "t"}); err != nil {
		t.Fatalf("Send = %v, want success after retry", err)
	}
	if len(fake.requests) != 2 {
		t.Fatalf("%d requests, want 2", len(fake.requests))
	}
	if fake.requests[0].Header.Get("authorization") == fake.requests[1].Header.Get("authorization") {
		t.Error("retry reused the expired provider token")
	}
}

func TestPayloadFitsAPNsLimit(t *testing.T) {
	n := Notification{Title: strings.Repeat("t", maxTitleRunes), Body: strings.Repeat(" ", maxBodyRunes), SessionID: "s"}
	if p := buildPayload(n); len(p) > apnsMaxPayload || !json.Valid(p) {
		t.Errorf("payload is %d bytes (valid=%v), limit %d", len(p), json.Valid(p), apnsMaxPayload)
	}
}

func newTestServer(t *testing.T, responses ...fakeResponse) (*Server, *Sealer, *fakeAPNs) {
	t.Helper()
	c, fake := newTestAPNs(t, responses...)
	sealer := newTestSealer(t)
	return NewServer(sealer, c, false, ""), sealer, fake
}

func TestPushReplacesEarlierPushOfSession(t *testing.T) {
	srv, sealer, fake := newTestServer(t)
	blob, _ := sealer.Seal(Device{Token: testToken, Environment: Production})
	if rec := do(srv.Handler(), "/push/v1/push", `{"device":"`+blob+`","title":"Fix login","body":"Finished","session_id":"s1"}`); rec.Code != 204 {
		t.Fatalf("status %d", rec.Code)
	}
	if got := fake.requests[0].Header.Get("apns-collapse-id"); got != "s1" {
		t.Errorf("apns-collapse-id = %q, want the session id", got)
	}
}

func TestPayloadWithoutBodyHasOnlyTitle(t *testing.T) {
	got := string(buildPayload(Notification{Title: "Session finished", SessionID: "s1"}))
	want := `{"aps":{"alert":{"title":"Session finished"},"sound":"default","thread-id":"s1"},"session_id":"s1"}`
	if got != want {
		t.Errorf("payload = %s\nwant      %s", got, want)
	}
}

func do(h http.Handler, path, body string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestRegisterDevice(t *testing.T) {
	srv, sealer, _ := newTestServer(t)
	h := srv.Handler()
	tests := []struct {
		name, body string
		status     int
	}{
		{"ok production", `{"token":"` + strings.ToUpper(testToken) + `","environment":"production"}`, 200},
		{"ok sandbox 200 chars", `{"token":"` + strings.Repeat("0", 200) + `","environment":"sandbox"}`, 200},
		{"short token", `{"token":"` + strings.Repeat("0", 62) + `","environment":"sandbox"}`, 400},
		{"long token", `{"token":"` + strings.Repeat("0", 202) + `","environment":"sandbox"}`, 400},
		{"non-hex token", `{"token":"` + strings.Repeat("zz", 32) + `","environment":"sandbox"}`, 400},
		{"bad environment", `{"token":"` + testToken + `","environment":"development"}`, 400},
		{"missing environment", `{"token":"` + testToken + `"}`, 400},
		{"not json", `token=1`, 400},
		{"over 8 KiB", `{"token":"` + testToken + `","environment":"sandbox","x":"` + strings.Repeat("a", 9000) + `"}`, 400},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(h, "/push/v1/devices", tt.body)
			if rec.Code != tt.status {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tt.status, rec.Body)
			}
			if tt.status != 200 {
				if strings.TrimSpace(rec.Body.String()) != `{"error":"bad_request"}` {
					t.Errorf("body = %s", rec.Body)
				}
				return
			}
			var resp struct{ Device string }
			_ = json.Unmarshal(rec.Body.Bytes(), &resp)
			d, err := sealer.Open(resp.Device)
			if err != nil || d.Token != strings.ToLower(d.Token) || !validToken(d.Token) {
				t.Errorf("returned device %+v, %v", d, err)
			}
		})
	}
}

func TestPush(t *testing.T) {
	tests := []struct {
		name     string
		apns     []fakeResponse
		status   int
		wantBody string
	}{
		{"sent", nil, 204, ""},
		{"410 gone", []fakeResponse{{410, "Unregistered"}}, 410, `{"error":"device_gone"}`},
		{"400 BadDeviceToken", []fakeResponse{{400, "BadDeviceToken"}}, 410, `{"error":"device_gone"}`},
		{"400 DeviceTokenNotForTopic", []fakeResponse{{400, "DeviceTokenNotForTopic"}}, 410, `{"error":"device_gone"}`},
		{"400 other", []fakeResponse{{400, "PayloadTooLarge"}}, 502, `{"error":"apns_error"}`},
		{"500", []fakeResponse{{500, "InternalServerError"}}, 502, `{"error":"apns_error"}`},
		{"403 expired twice", []fakeResponse{{403, "ExpiredProviderToken"}, {403, "ExpiredProviderToken"}}, 502, `{"error":"apns_error"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, sealer, _ := newTestServer(t, tt.apns...)
			blob, _ := sealer.Seal(Device{Token: testToken, Environment: Production})
			rec := do(srv.Handler(), "/push/v1/push", `{"device":"`+blob+`","title":"Done","body":"b"}`)
			if rec.Code != tt.status || strings.TrimSpace(rec.Body.String()) != tt.wantBody {
				t.Errorf("got %d %s, want %d %s", rec.Code, rec.Body, tt.status, tt.wantBody)
			}
		})
	}
}

func TestPushValidationAndTruncation(t *testing.T) {
	srv, sealer, fake := newTestServer(t)
	h := srv.Handler()
	blob, _ := sealer.Seal(Device{Token: testToken, Environment: Production})
	foreign, _ := newTestSealer(t).Seal(Device{Token: testToken, Environment: Production})
	for name, body := range map[string]string{
		"foreign blob": `{"device":"` + foreign + `","title":"x"}`,
		"no title":     `{"device":"` + blob + `","body":"x"}`,
		"long id":      `{"device":"` + blob + `","title":"x","session_id":"` + strings.Repeat("s", 129) + `"}`,
		"long ref":     `{"device":"` + blob + `","title":"x","server_ref":"` + strings.Repeat("r", 129) + `"}`,
	} {
		if rec := do(h, "/push/v1/push", body); rec.Code != 400 {
			t.Errorf("%s: status %d, want 400", name, rec.Code)
		}
	}
	if len(fake.requests) != 0 {
		t.Fatalf("invalid pushes reached APNs")
	}

	rec := do(h, "/push/v1/push", `{"device":"`+blob+`","title":"`+strings.Repeat("é", 300)+`","body":"`+strings.Repeat("ü", 1500)+`"}`)
	if rec.Code != 204 {
		t.Fatalf("status %d", rec.Code)
	}
	var p struct {
		Aps struct{ Alert struct{ Title, Body string } }
	}
	_ = json.Unmarshal(fake.bodies[0], &p)
	if n := len([]rune(p.Aps.Alert.Title)); n != maxTitleRunes {
		t.Errorf("title has %d runes, want %d", n, maxTitleRunes)
	}
	if n := len([]rune(p.Aps.Alert.Body)); n != maxBodyRunes {
		t.Errorf("body has %d runes, want %d", n, maxBodyRunes)
	}
}

func TestPushRateLimitPerDevice(t *testing.T) {
	srv, sealer, _ := newTestServer(t)
	h := srv.Handler()
	// Two blobs of the same token share one limit: the key is the token, not the blob.
	a, _ := sealer.Seal(Device{Token: testToken, Environment: Production})
	b, _ := sealer.Seal(Device{Token: testToken, Environment: Production})
	other, _ := sealer.Seal(Device{Token: strings.Repeat("cd", 32), Environment: Production})
	for i := range 120 {
		blob := a
		if i%2 == 1 {
			blob = b
		}
		if rec := do(h, "/push/v1/push", `{"device":"`+blob+`","title":"x"}`); rec.Code != 204 {
			t.Fatalf("push %d: status %d", i, rec.Code)
		}
	}
	if rec := do(h, "/push/v1/push", `{"device":"`+a+`","title":"x"}`); rec.Code != 429 || strings.TrimSpace(rec.Body.String()) != `{"error":"rate_limited"}` {
		t.Errorf("push 121: %d %s, want 429 rate_limited", rec.Code, rec.Body)
	}
	if rec := do(h, "/push/v1/push", `{"device":"`+other+`","title":"x"}`); rec.Code != 204 {
		t.Errorf("other device: status %d, want 204", rec.Code)
	}
}

func TestRegisterRateLimitPerIP(t *testing.T) {
	body := `{"token":"` + testToken + `","environment":"production"}`
	t.Run("RemoteAddr, X-Forwarded-For ignored", func(t *testing.T) {
		srv, _, _ := newTestServer(t)
		h := srv.Handler()
		for i := range 30 {
			// A spoofed header must not give a fresh limit when the proxy is not trusted.
			if rec := do(h, "/push/v1/devices", body, "X-Forwarded-For", strings.Repeat("1", i+1)); rec.Code != 200 {
				t.Fatalf("register %d: status %d", i, rec.Code)
			}
		}
		if rec := do(h, "/push/v1/devices", body, "X-Forwarded-For", "9.9.9.9"); rec.Code != 429 {
			t.Errorf("register 31: status %d, want 429", rec.Code)
		}
	})
	t.Run("trusted proxy uses last X-Forwarded-For entry", func(t *testing.T) {
		srv, _, _ := newTestServer(t)
		srv.trustProxy = true
		h := srv.Handler()
		for i := range 30 {
			if rec := do(h, "/push/v1/devices", body, "X-Forwarded-For", "spoof"+strings.Repeat("x", i)+", 1.1.1.1"); rec.Code != 200 {
				t.Fatalf("register %d: status %d", i, rec.Code)
			}
		}
		if rec := do(h, "/push/v1/devices", body, "X-Forwarded-For", "1.1.1.1"); rec.Code != 429 {
			t.Errorf("same client: status %d, want 429", rec.Code)
		}
		if rec := do(h, "/push/v1/devices", body, "X-Forwarded-For", "2.2.2.2"); rec.Code != 200 {
			t.Errorf("other client: status %d, want 200", rec.Code)
		}
	})
	t.Run("client IP header wins over X-Forwarded-For", func(t *testing.T) {
		srv, _, _ := newTestServer(t)
		srv.trustProxy = true
		srv.ipHeader = "CF-Connecting-IP"
		h := srv.Handler()
		// Behind Cloudflare the last X-Forwarded-For entry is an edge IP that changes per
		// request; the limit must follow the client in the header.
		for i := range 30 {
			if rec := do(h, "/push/v1/devices", body, "CF-Connecting-IP", "2001:db8::1", "X-Forwarded-For", fmt.Sprintf("172.70.0.%d", i)); rec.Code != 200 {
				t.Fatalf("register %d: status %d", i, rec.Code)
			}
		}
		if rec := do(h, "/push/v1/devices", body, "CF-Connecting-IP", "2001:DB8:0::1", "X-Forwarded-For", "172.70.1.1"); rec.Code != 429 {
			t.Errorf("same client: status %d, want 429", rec.Code)
		}
		if rec := do(h, "/push/v1/devices", body, "CF-Connecting-IP", "2001:db8::2", "X-Forwarded-For", "172.70.0.0"); rec.Code != 200 {
			t.Errorf("other client on a used edge IP: status %d, want 200", rec.Code)
		}
		// No usable header: fall back to the trusted X-Forwarded-For entry.
		for i := range 30 {
			if rec := do(h, "/push/v1/devices", body, "CF-Connecting-IP", "not-an-ip", "X-Forwarded-For", "3.3.3.3"); rec.Code != 200 {
				t.Fatalf("fallback register %d: status %d", i, rec.Code)
			}
		}
		if rec := do(h, "/push/v1/devices", body, "X-Forwarded-For", "3.3.3.3"); rec.Code != 429 {
			t.Errorf("fallback: status %d, want 429", rec.Code)
		}
	})
}

func TestRateLimiterRefills(t *testing.T) {
	l := newRateLimiter(2, time.Minute)
	now := time.Unix(0, 0)
	l.now = func() time.Time { return now }
	if !l.allow("k") || !l.allow("k") || l.allow("k") {
		t.Fatal("limit of 2 not enforced")
	}
	now = now.Add(30 * time.Second)
	if !l.allow("k") || l.allow("k") {
		t.Error("half a window should refill exactly one event")
	}
}

func TestLoadConfig(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	pemText := "-----BEGIN PRIVATE KEY-----\\n" + base64.StdEncoding.EncodeToString(der) + "\\n-----END PRIVATE KEY-----"
	env := map[string]string{
		"JEAN_APNS_KEY":                    pemText,
		"JEAN_APNS_KEY_ID":                 "K",
		"JEAN_APNS_TEAM_ID":                "T",
		"JEAN_PUSH_RELAY_SEAL_KEY":         base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"JEAN_PUSH_RELAY_CLIENT_IP_HEADER": " CF-Connecting-IP ",
	}
	cfg, err := LoadConfig(func(k string) string { return env[k] })
	if err != nil || cfg.Addr != ":8080" || cfg.Topic != "io.coollabs.jean" || cfg.APNsKey == nil || cfg.ClientIPHeader != "CF-Connecting-IP" {
		t.Fatalf("LoadConfig = %+v, %v", cfg, err)
	}

	env["JEAN_PUSH_RELAY_SEAL_KEY"] = base64.StdEncoding.EncodeToString(make([]byte, 16))
	env["JEAN_APNS_KEY"] = "-----BEGIN PRIVATE KEY-----\nsecretmaterial\n-----END PRIVATE KEY-----"
	_, err = LoadConfig(func(k string) string { return env[k] })
	if err == nil || !strings.Contains(err.Error(), "JEAN_PUSH_RELAY_SEAL_KEY") || strings.Contains(err.Error(), "secretmaterial") {
		t.Errorf("err = %v", err)
	}
}
