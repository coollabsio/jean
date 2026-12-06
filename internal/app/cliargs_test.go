package app

import (
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/preferences"
)

func envMap(kv ...string) func(string) string {
	m := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return func(k string) string { return m[k] }
}

func ptr[T any](v T) *T { return &v }

func TestParseCLIArgsReadsHeadlessEnvDefaults(t *testing.T) {
	c, err := ParseCLIArgs(nil, envMap("JEAN_HEADLESS", "1", "JEAN_HOST", "127.0.0.1", "JEAN_PORT", "4567", "JEAN_TOKEN", "secret"))
	if err != nil {
		t.Fatal(err)
	}
	if !c.Headless || *c.Host != "127.0.0.1" || *c.Port != 4567 || *c.Token != "secret" || c.NoToken || c.AllowNativeOpen {
		t.Fatalf("got %+v", c)
	}
}

func TestCLIArgsOverrideEnvDefaults(t *testing.T) {
	c, err := ParseCLIArgs([]string{"--host", "100.64.0.1", "--port", "5678", "--token", "cli-secret", "--unknown"},
		envMap("JEAN_HEADLESS", "1", "JEAN_HOST", "127.0.0.1", "JEAN_PORT", "4567", "JEAN_TOKEN", "secret"))
	if err != nil {
		t.Fatal(err)
	}
	if *c.Host != "100.64.0.1" || *c.Port != 5678 || *c.Token != "cli-secret" {
		t.Fatalf("got %+v", c)
	}
}

func TestParseCLIArgsAllowNativeOpen(t *testing.T) {
	if c, _ := ParseCLIArgs([]string{"--headless"}, envMap("JEAN_ALLOW_NATIVE_OPEN", "1")); !c.AllowNativeOpen {
		t.Fatal("env not read")
	}
	if c, _ := ParseCLIArgs([]string{"--headless", "--allow-native-open"}, envMap()); !c.AllowNativeOpen {
		t.Fatal("flag not read")
	}
	if c, _ := ParseCLIArgs([]string{"--headless"}, envMap()); c.AllowNativeOpen {
		t.Fatal("on by default")
	}
}

func TestParseCLIArgsErrors(t *testing.T) {
	cases := map[string]struct {
		args []string
		env  func(string) string
		want string
	}{
		"exclusive": {[]string{"--token", "secret"}, envMap("JEAN_NO_TOKEN", "1"), "mutually exclusive"},
		"bad port":  {[]string{"--port", "70000"}, envMap(), "--port requires a valid port number (1-65535)"},
		"no port":   {[]string{"--port"}, envMap(), "--port requires a port number argument"},
		"env port":  {nil, envMap("JEAN_PORT", "x"), "JEAN_PORT must be a valid port number (1-65535)"},
		"no host":   {[]string{"--host", " "}, envMap(), "--host requires an address argument"},
		"no token":  {[]string{"--token"}, envMap(), "--token requires a token argument"},
	}
	for name, tc := range cases {
		_, err := ParseCLIArgs(tc.args, tc.env)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestHeadlessConfigUsesSavedTokenAndPrefs(t *testing.T) {
	prefs := preferences.Default()
	prefs.HTTPServerToken = ptr("saved")
	prefs.HTTPServerPort = 4000
	cfg, persist, err := headlessConfig(prefs, CLIArgs{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Token != "saved" || persist || cfg.Port != 4000 || cfg.Host != "127.0.0.1" || !cfg.TokenRequired {
		t.Fatalf("got %+v persist=%v", cfg, persist)
	}
}

func TestHeadlessConfigGeneratesAndPersistsMissingToken(t *testing.T) {
	cfg, persist, err := headlessConfig(preferences.Default(), CLIArgs{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Token == "" || !persist {
		t.Fatalf("token %q persist=%v", cfg.Token, persist)
	}
}

func TestHeadlessConfigExplicitTokenIsNotPersisted(t *testing.T) {
	prefs := preferences.Default()
	prefs.HTTPServerTokenRequired = false
	cfg, persist, err := headlessConfig(prefs, CLIArgs{Token: ptr("cli"), Port: ptr(uint16(5000)), Host: ptr("100.64.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Token != "cli" || persist || !cfg.TokenRequired || cfg.Port != 5000 || cfg.Host != "100.64.0.1" {
		t.Fatalf("got %+v persist=%v", cfg, persist)
	}
}

func TestHeadlessConfigRefusesNoTokenOnWildcardHost(t *testing.T) {
	if _, _, err := headlessConfig(preferences.Default(), CLIArgs{Host: ptr("0.0.0.0"), NoToken: true}); err == nil ||
		!strings.Contains(err.Error(), "Refusing to disable token authentication") {
		t.Fatalf("got %v", err)
	}
	if _, _, err := headlessConfig(preferences.Default(), CLIArgs{Host: ptr("0.0.0.0"), NoToken: true, AllowUnsafeNoToken: true}); err != nil {
		t.Fatal(err)
	}
	prefs := preferences.Default()
	prefs.HTTPServerTokenRequired = false
	if _, _, err := headlessConfig(prefs, CLIArgs{Host: ptr("0.0.0.0")}); err == nil {
		t.Fatal("disabled token preference on wildcard host must fail")
	}
}
