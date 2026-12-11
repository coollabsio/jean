package projects

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"gopkg.in/yaml.v3"
)

// Git hosting provider resolution.
// Precedence: jean.json `provider.git` → origin remote host (github, gitlab,
// gitea, forgejo or codeberg in the name) → origin host of a tea login →
// origin host configured in glab → GitHub.

func init() {
	core.CommandRequired("get_git_provider", []string{"project_path"}, getGitProvider)
}

// DefaultHost is the provider's public host.
func (p GitProvider) DefaultHost() string {
	switch p {
	case ProviderGitLab:
		return "gitlab.com"
	case ProviderGitea:
		return "gitea.com"
	}
	return "github.com"
}

// DisplayName is the provider's name in user-facing messages.
func (p GitProvider) DisplayName() string {
	switch p {
	case ProviderGitLab:
		return "GitLab"
	case ProviderGitea:
		return "Gitea"
	}
	return "GitHub"
}

// PRNoun is what the provider calls a pull request.
func (p GitProvider) PRNoun() string {
	if p == ProviderGitLab {
		return "merge request"
	}
	return "pull request"
}

// PRHeadRef is the remote ref that holds the head of PR number. GitLab
// publishes merge requests under merge-requests/, GitHub and Gitea under pull/.
func (p GitProvider) PRHeadRef(number uint32) string {
	if p == ProviderGitLab {
		return fmt.Sprintf("merge-requests/%d/head", number)
	}
	return fmt.Sprintf("pull/%d/head", number)
}

// pvAfterLast is the part of s after the last sep (all of s without one).
func pvAfterLast(s, sep string) string {
	if i := strings.LastIndex(s, sep); i >= 0 {
		return s[i+len(sep):]
	}
	return s
}

// pvAfterScheme is the part of url after the first "://", up to any next one.
func pvAfterScheme(url string) string { return strings.Split(url, "://")[1] }

// ExtractHost returns the host of a git remote URL: https://, http://, git://,
// ssh://[user@]host[:port]/…, or scp-like [user@]host:owner/repo.
func ExtractHost(remoteURL string) (string, bool) {
	url := strings.TrimSpace(remoteURL)
	if url == "" {
		return "", false
	}
	if !strings.Contains(url, "://") {
		before, _, found := strings.Cut(url, ":")
		if !found {
			return "", false
		}
		host := pvAfterLast(before, "@")
		return host, host != ""
	}
	authority, _, _ := strings.Cut(pvAfterScheme(url), "/")
	host, _, _ := strings.Cut(pvAfterLast(authority, "@"), ":")
	return host, host != ""
}

// ExtractRepoPath returns `owner/repo` (or `group/subgroup/repo`) from any
// form ExtractHost accepts, without trailing slashes or `.git`.
func ExtractRepoPath(remoteURL string) (string, bool) {
	url := strings.TrimSpace(remoteURL)
	if url == "" {
		return "", false
	}
	var raw string
	var found bool
	if !strings.Contains(url, "://") {
		_, raw, found = strings.Cut(url, ":")
	} else {
		_, raw, found = strings.Cut(pvAfterScheme(url), "/")
	}
	if !found {
		return "", false
	}
	path := strings.TrimRight(raw, "/")
	for strings.HasSuffix(path, ".git") {
		path = strings.TrimSuffix(path, ".git")
	}
	return path, path != ""
}

// DetectProviderFromURL classifies a remote by its host. ok is false when the
// host names no provider (for example git.company.com).
func DetectProviderFromURL(remoteURL string) (provider GitProvider, host string, ok bool) {
	host, ok = ExtractHost(remoteURL)
	if !ok {
		return "", "", false
	}
	lower := asciiLower(host)
	switch {
	case strings.Contains(lower, "github"):
		return ProviderGitHub, host, true
	case strings.Contains(lower, "gitlab"):
		return ProviderGitLab, host, true
	case strings.Contains(lower, "gitea"), strings.Contains(lower, "forgejo"), strings.Contains(lower, "codeberg"):
		return ProviderGitea, host, true
	}
	return "", "", false
}

// pvHostSource lists the hosts a forge CLI is logged in to. It classifies an
// origin whose host names no provider.
type pvHostSource struct {
	provider GitProvider
	hosts    func() []string
}

// pvCLIHostSources are consulted in order.
var pvCLIHostSources = []pvHostSource{
	{ProviderGitea, pvTeaLoginHosts},
	{ProviderGitLab, pvGlabConfiguredHosts},
}

// ResolveGitProvider is the effective provider and host of a repository.
func ResolveGitProvider(repoPath string) (GitProvider, string) {
	return pvResolveGitProvider(repoPath, pvCLIHostSources)
}

func pvResolveGitProvider(repoPath string, cliHosts []pvHostSource) (GitProvider, string) {
	cfg := pvReadProviderConfig(repoPath)
	origin := pvOriginRemoteURL(repoPath)
	originHost, hasOriginHost := ExtractHost(origin)

	provider := ProviderGitHub
	if cfg != nil && cfg.Git != nil {
		provider = *cfg.Git
	} else if detected, _, ok := DetectProviderFromURL(origin); ok {
		provider = detected
	} else if hasOriginHost {
		for _, src := range cliHosts {
			if pvContainsFold(src.hosts(), originHost) {
				provider = src.provider
				break
			}
		}
	}

	// Host: explicit config → the origin host (covers self-hosted) → default.
	switch {
	case cfg != nil && cfg.Host != nil:
		return provider, pvNormalizeHost(*cfg.Host)
	case hasOriginHost:
		return provider, originHost
	}
	return provider, provider.DefaultHost()
}

func pvContainsFold(hosts []string, host string) bool {
	for _, h := range hosts {
		if asciiLower(h) == asciiLower(host) {
			return true
		}
	}
	return false
}

// pvReadProviderConfig is the provider block of <repo>/jean.json, or nil when
// the file is missing or invalid.
func pvReadProviderConfig(repoPath string) *ProviderConfig {
	content, err := os.ReadFile(filepath.Join(repoPath, "jean.json"))
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("Failed to read jean.json: %v", err)
		}
		return nil
	}
	var cfg JeanConfig
	if err := json.Unmarshal(content, &cfg); err != nil {
		log.Printf("Failed to parse jean.json: %v", err)
		return nil
	}
	return cfg.Provider
}

// pvOriginRemoteURL is the raw origin URL, or "" when there is none. It runs
// git through WSL in WSL mode.
func pvOriginRemoteURL(repoPath string) string {
	out, err := platform.WSLAwareCommand("git", repoPath, "remote", "get-url", "origin").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// pvGlabConfiguredHosts lists the hosts glab is configured for: GITLAB_HOST /
// GL_HOST, plus the `hosts:` keys of the first glab config.yml found, in
// glab's search order. It lets a self-hosted GitLab without "gitlab" in its
// domain work without a jean.json provider block.
func pvGlabConfiguredHosts() []string {
	var hosts []string
	for _, key := range []string{"GITLAB_HOST", "GL_HOST"} {
		if v, ok := os.LookupEnv(key); ok {
			if h := pvNormalizeHost(v); h != "" {
				hosts = append(hosts, h)
			}
		}
	}
	var candidates []string
	if dir, ok := os.LookupEnv("GLAB_CONFIG_DIR"); ok {
		candidates = append(candidates, dir)
	}
	home, _ := os.UserHomeDir()
	if home != "" {
		candidates = append(candidates, filepath.Join(home, ".config", "glab-cli"))
	}
	if xdg, ok := os.LookupEnv("XDG_CONFIG_HOME"); ok {
		candidates = append(candidates, filepath.Join(xdg, "glab-cli"))
	}
	for _, base := range []string{pvConfigDir(), pvDataLocalDir(home)} {
		if base != "" {
			candidates = append(candidates, filepath.Join(base, "glab-cli"))
		}
	}
	for _, dir := range candidates {
		if content, err := os.ReadFile(filepath.Join(dir, "config.yml")); err == nil {
			return append(hosts, pvHostsFromGlabConfig(string(content))...)
		}
	}
	return hosts
}

// pvConfigDir is the user config dir, or "" when unknown.
func pvConfigDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return dir
}

// pvDataLocalDir is the user's local data dir: LOCALAPPDATA on Windows,
// ~/Library/Application Support on macOS, else XDG_DATA_HOME or
// ~/.local/share.
func pvDataLocalDir(home string) string {
	switch runtime.GOOS {
	case "windows":
		return os.Getenv("LOCALAPPDATA")
	case "darwin", "ios":
		if home == "" {
			return ""
		}
		return filepath.Join(home, "Library", "Application Support")
	}
	if xdg := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(xdg) {
		return xdg
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".local", "share")
}

// pvHostsFromGlabConfig lists the string keys of `hosts:` in a glab config.yml.
func pvHostsFromGlabConfig(content string) []string {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil || len(doc.Content) == 0 {
		return nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil
	}
	var hosts []string
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value != "hosts" || root.Content[i].Tag != "!!str" {
			continue
		}
		m := root.Content[i+1]
		if m.Kind != yaml.MappingNode {
			return nil
		}
		for j := 0; j+1 < len(m.Content); j += 2 {
			if key := m.Content[j]; key.Kind == yaml.ScalarNode && key.Tag == "!!str" {
				if h := pvNormalizeHost(key.Value); h != "" {
					hosts = append(hosts, h)
				}
			}
		}
		return hosts
	}
	return nil
}

// TeaLogin is one entry of `logins:` in tea's config.yml.
type TeaLogin struct {
	Name    string `yaml:"name"`
	URL     string `yaml:"url"`
	SSHHost string `yaml:"ssh_host"`
}

// Hosts are the bare hosts the login serves: its URL host and its SSH host.
func (l TeaLogin) Hosts() []string {
	var hosts []string
	for _, raw := range []string{l.URL, l.SSHHost} {
		if h := pvBareHost(raw); h != "" {
			hosts = append(hosts, h)
		}
	}
	return hosts
}

// TeaLoginForHost is the first tea login that serves host.
func TeaLoginForHost(host string) (TeaLogin, bool) {
	for _, l := range TeaLogins() {
		if pvContainsFold(l.Hosts(), host) {
			return l, true
		}
	}
	return TeaLogin{}, false
}

// TeaLogins lists the logins in tea's config file, which tea finds the way
// pvTeaConfigPath does. A missing or invalid file lists nothing.
func TeaLogins() []TeaLogin {
	home, _ := os.UserHomeDir()
	content, err := os.ReadFile(pvTeaConfigPath(home))
	if err != nil {
		return nil
	}
	return pvParseTeaLogins(content)
}

func pvTeaLoginHosts() []string {
	var hosts []string
	for _, l := range TeaLogins() {
		hosts = append(hosts, l.Hosts()...)
	}
	return hosts
}

// pvTeaConfigPath is tea's config file: tea/config.yml in the XDG config
// home (github.com/adrg/xdg: XDG_CONFIG_HOME, else ~/.config on Linux,
// ~/Library/Application Support on macOS, LOCALAPPDATA on Windows). tea
// falls back to the legacy ~/.tea/tea.yml when only that exists.
func pvTeaConfigPath(home string) string {
	configHome := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(configHome) {
		switch runtime.GOOS {
		case "windows":
			configHome = os.Getenv("LOCALAPPDATA")
		case "darwin", "ios":
			configHome = filepath.Join(home, "Library", "Application Support")
		default:
			configHome = filepath.Join(home, ".config")
		}
	}
	current := filepath.Join(configHome, "tea", "config.yml")
	if _, err := os.Stat(current); err != nil {
		legacy := filepath.Join(home, ".tea", "tea.yml")
		if _, err := os.Stat(legacy); err == nil {
			return legacy
		}
	}
	return current
}

func pvParseTeaLogins(content []byte) []TeaLogin {
	var cfg struct {
		Logins []TeaLogin `yaml:"logins"`
	}
	if err := yaml.Unmarshal(content, &cfg); err != nil {
		return nil
	}
	return cfg.Logins
}

// pvBareHost is pvNormalizeHost without a port.
func pvBareHost(raw string) string {
	host := pvNormalizeHost(raw)
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return host
}

// pvNormalizeHost strips scheme, user@, path and trailing slash from a
// user-supplied host, so it is a bare host for GITLAB_HOST / glab --hostname.
func pvNormalizeHost(raw string) string {
	trimmed := strings.TrimSpace(raw)
	authority, _, _ := strings.Cut(pvAfterLast(trimmed, "://"), "/")
	return strings.TrimRight(pvAfterLast(authority, "@"), "/")
}

// GitProviderInfo is the resolved provider of a project, for provider-aware UI.
type GitProviderInfo struct {
	Provider string `json:"provider"` // "github" | "gitlab" | "gitea"
	Host     string `json:"host"`
}

type pvProjectPathArgs struct {
	ProjectPath string `json:"projectPath"`
}

func getGitProvider(_ context.Context, _ *core.Runtime, a pvProjectPathArgs) (*GitProviderInfo, error) {
	provider, host := ResolveGitProvider(a.ProjectPath)
	return &GitProviderInfo{Provider: string(provider), Host: host}, nil
}
