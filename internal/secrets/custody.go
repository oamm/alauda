package secrets

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// Credentials contains only Infisical identity inputs. It is accepted by the
// administrative input DTO and never included in the Provider response model.
type Credentials struct {
	ClientID     string `json:"clientId,omitempty"`
	ClientSecret string `json:"clientSecret,omitempty"`
	AccessToken  string `json:"accessToken,omitempty"`
}

func (c Credentials) Valid(method string) bool {
	safe := func(s string, max int) bool {
		return len(s) > 0 && len(s) <= max && s != "Configured" && !strings.ContainsAny(s, " \r\n\t\x00•") && !strings.HasPrefix(s, "****")
	}
	switch method {
	case "UniversalAuth":
		return safe(c.ClientID, 256) && safe(c.ClientSecret, 4096) && c.AccessToken == ""
	case "TokenAuth":
		return safe(c.AccessToken, 16384) && c.ClientID == "" && c.ClientSecret == ""
	}
	return false
}

type Custody struct {
	aead     cipher.AEAD
	prefix   string
	previous *Custody
}

func (c *Custody) KeyVersion() string {
	if c == nil {
		return ""
	}
	return strings.TrimSuffix(c.prefix, ".")
}

var envelopeVersion = regexp.MustCompile(`^v1\.[a-f0-9]{16}\.`)

func CredentialKeyVersion(envelope string) string {
	return strings.TrimSuffix(envelopeVersion.FindString(envelope), ".")
}

func (c *Custody) CanRead(envelope string) bool {
	version := CredentialKeyVersion(envelope)
	return c != nil && version != "" && (version == c.KeyVersion() || version == c.previous.KeyVersion())
}

// NewCustody fails closed for missing or invalid deployment keys.
func NewCustody(encoded string) *Custody {
	key, err := base64.StdEncoding.DecodeString(encoded)
	defer clear(key)
	if err != nil || len(key) != 32 {
		return nil
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil
	}
	id := sha256.Sum256(key)
	return &Custody{aead: aead, prefix: fmt.Sprintf("v1.%x.", id[:8])}
}

func CredentialContext(p Provider, profile Profile) string {
	if len(p.Mappings) > 1 {
		return Digest([]any{"alauda:infisical:credential:v2", p.ID, profile.Stamp(), p.Endpoint, p.Method, p.Project, p.Mappings, p.Path, p.Source})
	}
	return Digest([]string{"alauda:infisical:credential:v1", p.ID, profile.Stamp(), p.Endpoint, p.Method, p.Environment, p.Project, p.ProviderEnvironment, p.Path, p.Source})
}

func (c *Custody) Seal(p Provider, profile Profile, input Credentials) (string, error) {
	if c == nil || p.ID == "" || !profile.Direct || !p.Valid(profile) || !input.Valid(profile.Method) {
		return "", Code("SecretProviderConfigurationInvalid")
	}
	plain, err := json.Marshal(input)
	if err != nil {
		return "", Code("SecretProviderConfigurationInvalid")
	}
	defer clear(plain)
	return c.SealBound(CredentialContext(p, profile), plain)
}

// SealBound protects credentials using an application-specific recipient binding.
func (c *Custody) SealBound(binding string, plain []byte) (string, error) {
	if c == nil || binding == "" {
		return "", Code("ProviderCredentialsUnavailable")
	}
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", Code("ProviderCredentialsUnavailable")
	}
	ciphertext := c.aead.Seal(nonce, nonce, plain, []byte(binding))
	return c.prefix + base64.RawStdEncoding.EncodeToString(ciphertext), nil
}

func (c *Custody) Open(p Provider, profile Profile) (Credentials, error) {
	var out Credentials
	unavailable := Code("ProviderCredentialsUnavailable")
	if !profile.Direct || !p.Valid(profile) {
		return out, unavailable
	}
	plain, err := c.OpenBound(CredentialContext(p, profile), p.CredentialEnvelope)
	defer clear(plain)
	if err != nil || json.Unmarshal(plain, &out) != nil || !out.Valid(profile.Method) {
		return Credentials{}, unavailable
	}
	return out, nil
}

func (c *Custody) OpenBound(binding, envelope string) ([]byte, error) {
	unavailable := Code("ProviderCredentialsUnavailable")
	if c != nil && c.previous != nil && strings.HasPrefix(envelope, c.previous.prefix) {
		return c.previous.OpenBound(binding, envelope)
	}
	if c == nil || binding == "" || !strings.HasPrefix(envelope, c.prefix) {
		return nil, unavailable
	}
	data, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(envelope, c.prefix))
	size := c.aead.NonceSize()
	if err != nil || len(data) < size {
		return nil, unavailable
	}
	plain, err := c.aead.Open(nil, data[:size], data[size:], []byte(binding))
	if err != nil {
		return nil, unavailable
	}
	return plain, nil
}

type draftCredentialsKey struct{}

// WithDraftCredentials gives an authorized connection test a request-local
// input; the adapter never caches tokens obtained from direct credentials.
func WithDraftCredentials(ctx context.Context, input Credentials) context.Context {
	return context.WithValue(ctx, draftCredentialsKey{}, input)
}
