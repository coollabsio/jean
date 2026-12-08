package appcmds

// QwenCloud model discovery for custom providers.
//
// The OpenAI-compatible endpoint exposes GET {base_url}/models; the
// Anthropic-compatible one does not. The API key comes from Jean's process
// environment, never from the UI, so it is never stored in preferences or
// sent over Web Access.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
)

const defaultQwenAPIKeyEnv = "DASHSCOPE_API_KEY"

var allowedQwenAPIKeyEnvs = []string{defaultQwenAPIKeyEnv, "QWENCLOUD_TOKEN_PLAN_API_KEY"}

// parseOpenAIModels turns a GET /models response into sorted, unique ids.
func parseOpenAIModels(body []byte) ([]string, error) {
	var response struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, fmt.Errorf("Invalid model list response: %v", err)
	}
	ids := []string{}
	for _, m := range response.Data {
		if id := strings.TrimSpace(m.ID); id != "" {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

// validateQwenBaseURL only allows https QwenCloud hosts, because the API key
// is attached to the request. The URL is parsed, not string-matched, and
// anything that could hide a different host (userinfo, query, fragment,
// backslash, non-default port) is rejected.
func validateQwenBaseURL(baseURL string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	notQwen := fmt.Errorf("Not a QwenCloud base URL: %s", baseURL)
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return "", notQwen
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return "", errors.New("QwenCloud base URL must use https")
	}
	host := strings.ToLower(u.Hostname())
	hostOK := (host == "maas.qwencloudapi.com" || strings.HasSuffix(host, ".maas.qwencloudapi.com")) &&
		strings.Trim(host, "abcdefghijklmnopqrstuvwxyz0123456789-.") == ""
	// An explicit :443 is the https default port, so it is allowed.
	portOK := u.Port() == "" || u.Port() == "443"
	if !hostOK || !portOK || u.User != nil || strings.ContainsAny(trimmed, `?#\`) {
		return "", notQwen
	}
	return trimmed, nil
}

// FetchQwenCloudModels lists the model ids available to a QwenCloud API key
// in the selected region. apiKeyEnv names the environment variable holding
// the key (nil or blank: DASHSCOPE_API_KEY). It backs the
// fetch_qwencloud_models command.
func FetchQwenCloudModels(ctx context.Context, baseURL string, apiKeyEnv *string) ([]string, error) {
	base, err := validateQwenBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	envName := defaultQwenAPIKeyEnv
	if apiKeyEnv != nil && strings.TrimSpace(*apiKeyEnv) != "" {
		envName = strings.TrimSpace(*apiKeyEnv)
	}
	// The env var name comes from the UI; never let it read arbitrary secrets.
	if !slices.Contains(allowedQwenAPIKeyEnvs, envName) {
		return nil, fmt.Errorf("API key env var not allowed: %s", envName)
	}
	apiKey, ok := os.LookupEnv(envName)
	if !ok {
		return nil, fmt.Errorf("%s is not set in Jean's environment", envName)
	}
	if strings.TrimSpace(apiKey) == "" {
		return nil, fmt.Errorf("%s is empty", envName)
	}
	return fetchOpenAIModels(ctx, &http.Client{Timeout: 10 * time.Second}, base, apiKey)
}

func fetchOpenAIModels(ctx context.Context, client *http.Client, base, apiKey string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
	if err != nil {
		return nil, fmt.Errorf("Failed to reach QwenCloud: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Failed to reach QwenCloud: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("Failed to read QwenCloud response: %v", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var envelope struct {
			Error struct {
				Message *string `json:"message"`
			} `json:"error"`
		}
		var detail string
		if json.Unmarshal(body, &envelope) == nil && envelope.Error.Message != nil {
			detail = *envelope.Error.Message
		} else {
			runes := []rune(string(body))
			detail = string(runes[:min(200, len(runes))])
		}
		return nil, fmt.Errorf("QwenCloud returned HTTP %s: %s", statusDisplay(resp.StatusCode), detail)
	}
	return parseOpenAIModels(body)
}

// statusDisplay formats a status as "<code> <reason>", e.g. "404 Not Found".
func statusDisplay(code int) string {
	text := http.StatusText(code)
	if text == "" {
		text = "<unknown status code>"
	}
	return fmt.Sprintf("%d %s", code, text)
}
