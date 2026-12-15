package pushrelay

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
)

// Environment is the APNs environment a device token belongs to.
type Environment string

const (
	Production Environment = "production"
	Sandbox    Environment = "sandbox"
)

func (e Environment) valid() bool { return e == Production || e == Sandbox }

// Device is an opened device blob.
type Device struct {
	Token       string
	Environment Environment
}

// sealedDevice is the blob plaintext. The field names are on-the-wire format: do not rename.
type sealedDevice struct {
	V int         `json:"v"`
	T string      `json:"t"`
	E Environment `json:"e"`
}

var errBadDevice = errors.New("invalid device blob")

// Sealer seals and opens device blobs: base64url(nonce || AES-256-GCM ciphertext).
type Sealer struct {
	aead cipher.AEAD
}

// NewSealer returns a Sealer for a 32-byte key.
func NewSealer(key []byte) (*Sealer, error) {
	if len(key) != 32 {
		return nil, errors.New("seal key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Sealer{aead: aead}, nil
}

// Seal returns the blob for d.
func (s *Sealer) Seal(d Device) (string, error) {
	plain, err := json.Marshal(sealedDevice{V: 1, T: d.Token, E: d.Environment})
	if err != nil {
		return "", err
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(s.aead.Seal(nonce, nonce, plain, nil)), nil
}

// Open returns the device in blob, or an error when the blob is malformed, tampered with or
// sealed with another key.
func (s *Sealer) Open(blob string) (Device, error) {
	raw, err := base64.RawURLEncoding.DecodeString(blob)
	if err != nil || len(raw) < s.aead.NonceSize()+s.aead.Overhead() {
		return Device{}, errBadDevice
	}
	n := s.aead.NonceSize()
	plain, err := s.aead.Open(nil, raw[:n], raw[n:], nil)
	if err != nil {
		return Device{}, errBadDevice
	}
	var sd sealedDevice
	if json.Unmarshal(plain, &sd) != nil || sd.V != 1 || !validToken(sd.T) || !sd.E.valid() {
		return Device{}, errBadDevice
	}
	return Device{Token: sd.T, Environment: sd.E}, nil
}

// validToken reports whether t is a lowercase hex APNs token of 64–200 characters.
func validToken(t string) bool {
	if len(t) < 64 || len(t) > 200 || len(t)%2 != 0 {
		return false
	}
	for i := 0; i < len(t); i++ {
		c := t[i]
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}
