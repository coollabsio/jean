package opencodeserver

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// health is what answers on an OpenCode server URL.
type health int

const (
	// unreachable: no answer yet, or a server that is not healthy yet.
	unreachable health = iota
	healthyV1
	healthyV2
	// locked: a 2.x server that rejects the password Jean has (or has none).
	locked
	// unsupported: a server answered, but not with a supported OpenCode API.
	unsupported
)

func healthyFor(api API) health {
	if api == APIV2 {
		return healthyV2
	}
	return healthyV1
}

func (h health) api() (API, bool) {
	switch h {
	case healthyV1:
		return APIV1, true
	case healthyV2:
		return APIV2, true
	}
	return 0, false
}

// classifyV1Health classifies GET /global/health. 1.x answers JSON; 2.x
// serves its web UI HTML there, so a non-JSON answer needs the 2.x probe
// (ok == false).
func classifyV1Health(success bool, body string) (h health, ok bool) {
	if !success {
		return unreachable, true
	}
	var v struct {
		Healthy *bool `json:"healthy"`
	}
	if json.Unmarshal([]byte(body), &v) != nil || v.Healthy == nil {
		return 0, false
	}
	if *v.Healthy {
		return healthyV1, true
	}
	return unreachable, true
}

// classifyV2Info classifies the 2.x GET /api/info answer
// ({"version":"2.3.0",...}).
func classifyV2Info(status int, body string) health {
	switch status {
	case http.StatusOK:
		var v struct {
			Version *string `json:"version"`
		}
		if json.Unmarshal([]byte(body), &v) == nil && v.Version != nil {
			if major, ok := versionMajor(*v.Version); ok && major == 2 {
				return healthyV2
			}
		}
		return unsupported
	case http.StatusUnauthorized:
		return locked
	}
	return unsupported
}

// versionMajor reads the major version of "1.19.5" or "v2.3.0".
func versionMajor(version string) (uint64, bool) {
	trimmed := strings.TrimLeft(strings.TrimSpace(version), "v")
	first, _, _ := strings.Cut(trimmed, ".")
	n, err := strconv.ParseUint(first, 10, 64)
	return n, err == nil
}

// probeClient never uses a proxy: the server is always on loopback.
var probeClient = &http.Client{
	Timeout:   1200 * time.Millisecond,
	Transport: &http.Transport{Proxy: nil},
}

func probeGet(url, password string) (status int, body string, err error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return 0, "", err
	}
	if password != "" {
		req.SetBasicAuth(Username, password)
	}
	resp, err := probeClient.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data), nil
}

func probeHealth(url, password string) health {
	status, body, err := probeGet(url+"/global/health", "")
	if err != nil {
		return unreachable
	}
	if h, ok := classifyV1Health(status >= 200 && status < 300, body); ok {
		return h
	}
	status, body, err = probeGet(url+"/api/info", password)
	if err != nil {
		return unreachable
	}
	return classifyV2Info(status, body)
}

// waitForServer polls until the server answers with anything but unreachable.
func waitForServer(url, password string, attempts int) health {
	for range attempts {
		if h := probeHealth(url, password); h != unreachable {
			return h
		}
		time.Sleep(200 * time.Millisecond)
	}
	return unreachable
}

func unsupportedServerError(url string) error {
	return fmt.Errorf("The OpenCode server at %s does not serve a supported OpenCode API (1.x or 2.x). "+
		"Install a supported version in Settings > Backends > OpenCode > Change version.", url)
}

func lockedServerError(url string) error {
	return fmt.Errorf("The OpenCode 2.x server at %s requires a password. Stop it so Jean can start "+
		"its own server, or start Jean with %s set to that server's password.", url, serverPasswordEnv)
}
