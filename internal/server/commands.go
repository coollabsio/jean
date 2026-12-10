package server

import (
	"context"
	"fmt"
	"net"
	"os"
	"sort"
	"strings"
	"sync"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
)

// HTTP server control commands. They serve the desktop app and the headless
// server alike: both start the server with Start, which publishes it.

func init() {
	core.CommandRequired("get_http_server_status", nil, func(context.Context, *core.Runtime, struct{}) (Status, error) {
		return CurrentStatus(), nil
	})
	core.CommandRequired("list_http_bind_host_options", nil, func(context.Context, *core.Runtime, struct{}) ([]BindHostOption, error) {
		return ListBindHostOptions(), nil
	})
	core.CommandRequired("validate_http_bind_host", []string{"host"}, func(_ context.Context, _ *core.Runtime, a struct {
		Host string `json:"host"`
	}) (string, error) {
		return ValidateBindHost(a.Host)
	})
	core.CommandRequired("regenerate_http_token", nil, func(ctx context.Context, rt *core.Runtime, _ struct{}) (string, error) {
		// A running server keeps its token until it restarts.
		token := generateToken()
		prefs, err := preferences.Load(rt)
		if err != nil {
			return "", err
		}
		prefs.HTTPServerToken = &token
		if err := preferences.Save(ctx, rt, prefs); err != nil {
			return "", err
		}
		return token, nil
	})
}

// --- the process's web access server -----------------------------------------

// Status is the web access server state (snake_case fields).
type Status struct {
	Running       bool    `json:"running"`
	URL           *string `json:"url"`
	Token         *string `json:"token"`
	Port          *uint16 `json:"port"`
	BindHost      *string `json:"bind_host"`
	LocalhostOnly *bool   `json:"localhost_only"`
	// Name is the machine name the phone app shows for this server.
	Name string `json:"name,omitempty"`
}

var (
	currentMu sync.Mutex
	current   *Server
)

func publish(s *Server) {
	currentMu.Lock()
	current = s
	currentMu.Unlock()
}

func unpublish(s *Server) {
	currentMu.Lock()
	if current == s {
		current = nil
	}
	currentMu.Unlock()
}

// Current is the running web access server, or nil.
func Current() *Server {
	currentMu.Lock()
	defer currentMu.Unlock()
	return current
}

// CurrentStatus backs get_http_server_status: the running server, or running=false.
func CurrentStatus() Status {
	s := Current()
	if s == nil {
		return Status{}
	}
	return s.Status()
}

// Status reports this server like HttpServerHandle.
func (s *Server) Status() Status {
	url, token, bindHost := s.url, s.cfg.Token, s.cfg.Host
	port := uint16(s.Port())
	localhostOnly := s.bindIP.IsLoopback()
	return Status{Running: true, URL: &url, Token: &token, Port: &port, BindHost: &bindHost, LocalhostOnly: &localhostOnly, Name: machineName()}
}

// configuredName is JEAN_SERVER_NAME, or "" when it is not set.
func configuredName() string {
	return strings.TrimSpace(os.Getenv("JEAN_SERVER_NAME"))
}

// machineName is JEAN_SERVER_NAME, else the OS hostname.
func machineName() string {
	if name := configuredName(); name != "" {
		return name
	}
	host, _ := os.Hostname()
	return strings.TrimSpace(host)
}

// --- bind hosts ----------------------------------------------------------------

// BindHostOption is one choice in the Web Access bind address picker.
type BindHostOption struct {
	Host  string `json:"host"`
	Label string `json:"label"`
}

// parseBindIP accepts an IP literal or "localhost" (127.0.0.1).
func parseBindIP(host string) (net.IP, error) {
	trimmed := strings.TrimSpace(host)
	if trimmed == "" {
		return nil, fmt.Errorf("Bind address cannot be empty")
	}
	if strings.EqualFold(trimmed, "localhost") {
		return net.IPv4(127, 0, 0, 1).To4(), nil
	}
	ip := net.ParseIP(trimmed)
	if ip == nil {
		return nil, fmt.Errorf("Invalid bind address '%s'. Use an IP address or 'localhost'", trimmed)
	}
	if v4 := ip.To4(); v4 != nil && !strings.Contains(trimmed, ":") {
		return v4, nil
	}
	return ip, nil
}

// ValidateBindHost trims the host and normalizes any case of localhost.
func ValidateBindHost(host string) (string, error) {
	trimmed := strings.TrimSpace(host)
	if _, err := parseBindIP(trimmed); err != nil {
		return "", err
	}
	if strings.EqualFold(trimmed, "localhost") {
		return "localhost", nil
	}
	return trimmed, nil
}

func isV4(ip net.IP) bool { return ip.To4() != nil && len(ip) == net.IPv4len }

func isDisplayableBindIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() {
		return false
	}
	return isV4(ip) || !ip.IsLinkLocalUnicast()
}

type interfaceAddr struct {
	name string
	ip   net.IP
}

// interfaceAddrs lists every interface address (get_if_addrs).
var interfaceAddrs = func() []interfaceAddr {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []interfaceAddr
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil {
				continue
			}
			if v4 := ip.To4(); v4 != nil {
				ip = v4
			}
			out = append(out, interfaceAddr{iface.Name, ip})
		}
	}
	return out
}

// displayIPForBindIP picks the address shown in the server URL: the bind IP
// itself, or for a wildcard the first usable interface address of the same
// family (IPv6 falls back to IPv4), else loopback.
func displayIPForBindIP(bind net.IP, candidates []net.IP) net.IP {
	if !bind.IsUnspecified() {
		return bind
	}
	var v4, v6 net.IP
	for _, ip := range candidates {
		if !isDisplayableBindIP(ip) {
			continue
		}
		if isV4(ip) {
			if v4 == nil {
				v4 = ip
			}
		} else if v6 == nil {
			v6 = ip
		}
	}
	if isV4(bind) {
		if v4 != nil {
			return v4
		}
		return net.IPv4(127, 0, 0, 1).To4()
	}
	switch {
	case v6 != nil:
		return v6
	case v4 != nil:
		return v4
	}
	return net.IPv6loopback
}

func displayHostForBindIP(bind net.IP) string {
	var candidates []net.IP
	for _, a := range interfaceAddrs() {
		candidates = append(candidates, a.ip)
	}
	return displayIPForBindIP(bind, candidates).String()
}

func formatHTTPURL(host string, port int) string {
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		return fmt.Sprintf("http://[%s]:%d", host, port)
	}
	return fmt.Sprintf("http://%s:%d", host, port)
}

func isTailscaleIPv4(ip net.IP) bool {
	v4 := ip.To4()
	return isV4(ip) && v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127
}

func isTailscaleIPv6(ip net.IP) bool {
	return !isV4(ip) && len(ip) == net.IPv6len &&
		ip[0] == 0xfd && ip[1] == 0x7a && ip[2] == 0x11 && ip[3] == 0x5c && ip[4] == 0xa1 && ip[5] == 0xe0
}

func bindHostOptionLabel(name string, ip net.IP) string {
	switch {
	case isTailscaleIPv4(ip) || isTailscaleIPv6(ip):
		return fmt.Sprintf("Tailscale (%s)", ip)
	case isV4(ip) && ip.IsPrivate():
		return fmt.Sprintf("Local network (%s: %s)", name, ip)
	}
	return fmt.Sprintf("%s (%s)", name, ip)
}

func bindHostOptionRank(host string) int {
	ip := net.ParseIP(host)
	if v4 := ip.To4(); v4 != nil && !strings.Contains(host, ":") {
		ip = v4
	}
	switch {
	case ip == nil:
		return 4
	case isTailscaleIPv4(ip) || isTailscaleIPv6(ip):
		return 0
	case isV4(ip) && ip.IsPrivate():
		return 1
	case isV4(ip):
		return 2
	}
	return 3
}

// ListBindHostOptions returns the bind host choices: localhost and all
// interfaces, then each usable interface address (Tailscale first, then
// private LAN, public IPv4, IPv6).
func ListBindHostOptions() []BindHostOption {
	seen := map[string]bool{"127.0.0.1": true, "0.0.0.0": true, "::1": true, "::": true}
	options := []BindHostOption{
		{Host: "127.0.0.1", Label: "This device only (localhost)"},
		{Host: "0.0.0.0", Label: "All interfaces"},
	}
	var detected []BindHostOption
	for _, a := range interfaceAddrs() {
		if !isDisplayableBindIP(a.ip) {
			continue
		}
		host := a.ip.String()
		if seen[host] {
			continue
		}
		seen[host] = true
		detected = append(detected, BindHostOption{Host: host, Label: bindHostOptionLabel(a.name, a.ip)})
	}
	sort.SliceStable(detected, func(i, j int) bool {
		ri, rj := bindHostOptionRank(detected[i].Host), bindHostOptionRank(detected[j].Host)
		if ri != rj {
			return ri < rj
		}
		return detected[i].Label < detected[j].Label
	})
	return append(options, detected...)
}
