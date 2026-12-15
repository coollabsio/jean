package pushrelay

// apns.go: sends alerts to Apple's push service over HTTP/2 (adapted from Orbit's client).
//
// The provider token is an ES256 JWT signed with the .p8 key. APNs accepts one for an hour and
// rejects tokens that change more often than every 20 minutes, so one is kept for tokenLifetime
// and made again early only when APNs answers 403 ExpiredProviderToken.

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const (
	tokenLifetime     = 40 * time.Minute
	apnsExpiration    = 24 * time.Hour
	apnsSendTimeout   = 15 * time.Second
	apnsMaxPayload    = 4096
	maxCollapseIDSize = 64
)

// Notification is one alert for one device.
type Notification struct {
	Title      string
	Body       string
	SessionID  string
	WorktreeID string
	ServerRef  string // the phone's id for the Jean server that sent it
	CollapseID string // optional
}

// APNsError is a push that APNs refused or that did not reach APNs (Status 0).
type APNsError struct {
	Status int
	Reason string
}

func (e *APNsError) Error() string {
	return fmt.Sprintf("apns: status %d reason %q", e.Status, e.Reason)
}

// Gone reports whether the device token is no longer valid and the device must be forgotten.
func (e *APNsError) Gone() bool {
	switch e.Reason {
	case "BadDeviceToken", "DeviceTokenNotForTopic", "Unregistered":
		return true
	}
	return e.Status == http.StatusGone
}

// APNsClient sends alerts with one provider key. It is safe for concurrent use.
type APNsClient struct {
	http   *http.Client
	hosts  map[Environment]string
	now    func() time.Time
	key    *ecdsa.PrivateKey
	keyID  string
	teamID string
	topic  string

	mu    sync.Mutex
	token string
	made  time.Time
}

// NewAPNsClient returns a client for Apple's production and sandbox hosts.
func NewAPNsClient(key *ecdsa.PrivateKey, keyID, teamID, topic string) *APNsClient {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ForceAttemptHTTP2 = true // APNs speaks HTTP/2 only (ALPN h2).
	return &APNsClient{
		http: &http.Client{
			Transport:     transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		hosts: map[Environment]string{
			Production: "https://api.push.apple.com",
			Sandbox:    "https://api.sandbox.push.apple.com",
		},
		now:    time.Now,
		key:    key,
		keyID:  keyID,
		teamID: teamID,
		topic:  topic,
	}
}

// Send sends n to d. A non-nil error is always an *APNsError. When APNs says the provider token
// expired, Send makes a new one and tries once more.
func (c *APNsClient) Send(ctx context.Context, d Device, n Notification) error {
	payload := buildPayload(n)
	err := c.send(ctx, d, n, payload)
	if e, ok := err.(*APNsError); ok && e.Status == http.StatusForbidden && e.Reason == "ExpiredProviderToken" {
		err = c.send(ctx, d, n, payload)
	}
	return err
}

func (c *APNsClient) send(ctx context.Context, d Device, n Notification, payload []byte) error {
	ctx, cancel := context.WithTimeout(ctx, apnsSendTimeout)
	defer cancel()
	jwt, err := c.providerToken()
	if err != nil {
		return &APNsError{Reason: "sign provider token"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.hosts[d.Environment]+"/3/device/"+d.Token, bytes.NewReader(payload))
	if err != nil {
		return &APNsError{Reason: "build request"}
	}
	req.Header.Set("authorization", "bearer "+jwt)
	req.Header.Set("apns-topic", c.topic)
	req.Header.Set("apns-push-type", "alert")
	req.Header.Set("apns-priority", "10")
	req.Header.Set("apns-expiration", strconv.FormatInt(c.now().Add(apnsExpiration).Unix(), 10))
	req.Header.Set("content-type", "application/json")
	if n.CollapseID != "" {
		req.Header.Set("apns-collapse-id", truncateBytes(n.CollapseID, maxCollapseIDSize))
	}
	resp, err := c.http.Do(req)
	if err != nil {
		// The error text contains the URL, and with it the device token: do not keep it.
		return &APNsError{Reason: "request failed"}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return nil
	}
	var refusal struct {
		Reason string `json:"reason"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&refusal)
	if resp.StatusCode == http.StatusForbidden && refusal.Reason == "ExpiredProviderToken" {
		c.expire(jwt)
	}
	return &APNsError{Status: resp.StatusCode, Reason: refusal.Reason}
}

func (c *APNsClient) providerToken() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if c.token != "" && now.Sub(c.made) < tokenLifetime {
		return c.token, nil
	}
	token, err := signES256(c.key,
		map[string]any{"alg": "ES256", "kid": c.keyID},
		map[string]any{"iss": c.teamID, "iat": now.Unix()})
	if err != nil {
		return "", err
	}
	c.token, c.made = token, now
	return token, nil
}

// expire drops token if it is still current, so concurrent refusals make only one new token.
func (c *APNsClient) expire(token string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token == token {
		c.token = ""
	}
}

func signES256(key *ecdsa.PrivateKey, header, claims map[string]any) (string, error) {
	h, err := json.Marshal(header)
	if err != nil {
		return "", err
	}
	cl, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	signing := enc.EncodeToString(h) + "." + enc.EncodeToString(cl)
	digest := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64) // JWS ES256: r and s, 32 bytes each, big-endian.
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return signing + "." + enc.EncodeToString(sig), nil
}

// buildPayload returns the APNs JSON for n. If it is over the APNs limit, the body is shortened.
func buildPayload(n Notification) []byte {
	for {
		payload := marshalPayload(n)
		over := len(payload) - apnsMaxPayload
		if over <= 0 || n.Body == "" {
			return payload
		}
		// JSON escaping can make the body longer than its bytes; shorten by at least the excess.
		n.Body = truncateBytes(n.Body, max(0, len(n.Body)-over))
	}
}

func marshalPayload(n Notification) []byte {
	alert := map[string]string{"title": n.Title}
	if n.Body != "" {
		alert["body"] = n.Body
	}
	aps := map[string]any{"alert": alert, "sound": "default"}
	if n.SessionID != "" {
		aps["thread-id"] = n.SessionID
	}
	p := map[string]any{"aps": aps}
	if n.SessionID != "" {
		p["session_id"] = n.SessionID
	}
	if n.WorktreeID != "" {
		p["worktree_id"] = n.WorktreeID
	}
	if n.ServerRef != "" {
		p["server_ref"] = n.ServerRef
	}
	b, _ := json.Marshal(p)
	return b
}
