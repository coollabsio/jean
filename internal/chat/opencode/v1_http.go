package opencode

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// HTTP and JSON helpers of the 1.x path. 1.x servers take no auth; every
// call scopes the server instance with `?directory=`.

// v1Response is a read HTTP response. readErr is a failure while reading the
// body after the headers arrived.
type v1Response struct {
	status  int
	body    []byte
	readErr error
}

func (r v1Response) ok() bool { return r.status >= 200 && r.status < 300 }

// statusText is the status the way Rust's http::StatusCode prints it.
func (r v1Response) statusText() string { return v1StatusText(r.status) }

// text is the body, "" when it could not be read (reqwest's
// text().unwrap_or_default()).
func (r v1Response) text() string {
	if r.readErr != nil {
		return ""
	}
	return string(r.body)
}

// decode parses the body as JSON (reqwest's json()).
func (r v1Response) decode() (any, error) {
	if r.readErr != nil {
		return nil, r.readErr
	}
	return parseJSON(r.body)
}

// v1StatusText prints a status code like Rust: "404 Not Found".
func v1StatusText(code int) string {
	text := http.StatusText(code)
	if text == "" {
		text = "<unknown status code>"
	}
	return strconv.Itoa(code) + " " + text
}

// v1URL joins the server URL and path segments, escaping each segment.
// Rust interpolates the ids raw; escaping keeps an id from changing the path.
func v1URL(base string, segments ...string) string {
	var b strings.Builder
	b.WriteString(base)
	for _, s := range segments {
		b.WriteByte('/')
		b.WriteString(url.PathEscape(s))
	}
	return b.String()
}

// v1Query is `?directory=dir`, or no query when withDir is false.
func v1Query(rawURL, dir string, withDir bool) string {
	if !withDir {
		return rawURL
	}
	return rawURL + "?" + url.Values{"directory": {dir}}.Encode()
}

// v1Send makes one request with a JSON body (payload nil sends none) and
// reads the whole response. The error is a failure to send.
func v1Send(ctx context.Context, timeout time.Duration, method, rawURL string, payload any) (v1Response, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var body io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return v1Response{}, err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return v1Response{}, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return v1Response{}, err
	}
	defer resp.Body.Close()
	data, readErr := io.ReadAll(resp.Body)
	return v1Response{status: resp.StatusCode, body: data, readErr: readErr}, nil
}
