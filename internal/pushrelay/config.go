package pushrelay

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"strings"
)

// Config is the relay configuration, read from the environment.
type Config struct {
	Addr       string
	APNsKey    *ecdsa.PrivateKey
	KeyID      string
	TeamID     string
	Topic      string
	SealKey    []byte
	TrustProxy bool
	// ClientIPHeader names a header that holds the client IP, set by a
	// proxy in front of the relay (CF-Connecting-IP behind Cloudflare).
	ClientIPHeader string
}

// LoadConfig reads the configuration with getenv (os.Getenv in production).
// Errors name the variable but never contain key material.
func LoadConfig(getenv func(string) string) (Config, error) {
	cfg := Config{
		Addr:           getenv("JEAN_PUSH_RELAY_ADDR"),
		KeyID:          strings.TrimSpace(getenv("JEAN_APNS_KEY_ID")),
		TeamID:         strings.TrimSpace(getenv("JEAN_APNS_TEAM_ID")),
		Topic:          strings.TrimSpace(getenv("JEAN_APNS_TOPIC")),
		TrustProxy:     getenv("JEAN_PUSH_RELAY_TRUST_PROXY") == "1",
		ClientIPHeader: strings.TrimSpace(getenv("JEAN_PUSH_RELAY_CLIENT_IP_HEADER")),
	}
	if cfg.Addr == "" {
		cfg.Addr = ":8080"
	}
	if cfg.Topic == "" {
		cfg.Topic = "io.coollabs.jean"
	}
	var errs []error
	if cfg.KeyID == "" {
		errs = append(errs, errors.New("JEAN_APNS_KEY_ID is not set"))
	}
	if cfg.TeamID == "" {
		errs = append(errs, errors.New("JEAN_APNS_TEAM_ID is not set"))
	}

	keyText := getenv("JEAN_APNS_KEY")
	if keyText == "" {
		if path := getenv("JEAN_APNS_KEY_FILE"); path != "" {
			data, err := os.ReadFile(path)
			if err != nil {
				errs = append(errs, fmt.Errorf("JEAN_APNS_KEY_FILE: cannot read %s", path))
			}
			keyText = string(data)
		}
	}
	switch key, err := parseP8(keyText); {
	case keyText == "" && err != nil:
		errs = append(errs, errors.New("JEAN_APNS_KEY or JEAN_APNS_KEY_FILE is not set"))
	case err != nil:
		errs = append(errs, err)
	default:
		cfg.APNsKey = key
	}

	seal, err := base64.StdEncoding.DecodeString(strings.TrimSpace(getenv("JEAN_PUSH_RELAY_SEAL_KEY")))
	if err != nil || len(seal) != 32 {
		errs = append(errs, errors.New("JEAN_PUSH_RELAY_SEAL_KEY must be base64 of 32 bytes (openssl rand -base64 32)"))
	}
	cfg.SealKey = seal

	return cfg, errors.Join(errs...)
}

// parseP8 parses an APNs .p8 key (PKCS#8 P-256 PEM). Env values with literal "\n" are accepted.
func parseP8(text string) (*ecdsa.PrivateKey, error) {
	text = strings.TrimSpace(strings.ReplaceAll(text, `\n`, "\n"))
	invalid := errors.New("APNs key is not a .p8 key (PKCS#8 P-256 PEM)")
	block, rest := pem.Decode([]byte(text))
	if block == nil || block.Type != "PRIVATE KEY" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, invalid
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, invalid
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, invalid
	}
	return key, nil
}
