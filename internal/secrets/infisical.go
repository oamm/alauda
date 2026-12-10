package secrets

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// Each deployment profile has one isolated renewal gate, circuit and concurrency limit.
type Infisical struct {
	custody                 *Custody
	profile                 Profile
	client                  func(context.Context, Provider) *http.Client
	slots                   chan struct{}
	renewal                 chan struct{}
	mu                      sync.Mutex
	tokenScope              string
	token                   string
	expiryTimer             *time.Timer
	expiry, window, blocked time.Time
	requests, failures      int
}

func (i *Infisical) Capabilities() Capabilities {
	method := i.profile.Method
	if method == "" {
		method = "UniversalAuth"
	}
	return Capabilities{AuthenticationMethods: []string{method}, IndividualRead: true, VerifyAuthentication: method != "TokenAuth"}
}

func NewInfisical(profile Profile, client func(context.Context, Provider) *http.Client) *Infisical {
	return &Infisical{profile: profile, client: client, slots: make(chan struct{}, 4), renewal: make(chan struct{}, 1)}
}
func (i *Infisical) UseCustody(custody *Custody) *Infisical {
	i.custody = custody
	return i
}

func (i *Infisical) request(ctx context.Context, p Provider, method, route, token string, body []byte, out any) error {
	for attempt := 0; attempt <= p.Retries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return Code("SecretProviderTimeout")
			case <-time.After(time.Duration((100<<attempt)+rand.IntN(100)) * time.Millisecond):
			}
		}
		if err := Revalidate(ctx); err != nil {
			return err
		}
		i.mu.Lock()
		now := time.Now()
		if !now.Before(i.window) {
			i.window = now.Add(time.Second)
			i.requests = 0
		}
		if now.Before(i.blocked) || i.requests >= 16 {
			i.mu.Unlock()
			Metrics.Unavailable.Add(1)
			return Code("SecretProviderUnavailable")
		}
		i.requests++
		i.mu.Unlock()
		req, err := http.NewRequestWithContext(ctx, method, p.Endpoint+route, bytes.NewReader(body))
		if err != nil {
			return Code("SecretProviderConfigurationInvalid")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		client := i.client(ctx, p)
		resp, err := client.Do(req)
		code := Code("SecretProviderUnavailable")
		if err == nil {
			if method == http.MethodPost && (resp.StatusCode == 200 || resp.StatusCode == 401 || resp.StatusCode == 403) {
				MarkConnectionStage(ctx, TestAuth, "Failed")
			}
			switch {
			case resp.StatusCode == 200:
				data, readErr := io.ReadAll(io.LimitReader(resp.Body, 65537))
				resp.Body.Close()
				if readErr != nil || len(data) > 65536 || json.Unmarshal(data, out) != nil {
					clear(data)
					return Code("SecretResolutionFailed")
				}
				clear(data)
				i.mu.Lock()
				i.failures = 0
				i.mu.Unlock()
				return nil
			case resp.StatusCode == 401 || resp.StatusCode == 403:
				resp.Body.Close()
				if token == "" || p.Method == "TokenAuth" && resp.StatusCode == http.StatusUnauthorized {
					Metrics.AuthFailures.Add(1)
					return Code("SecretProviderAuthenticationFailed")
				}
				if resp.StatusCode == 401 {
					i.mu.Lock()
					if i.token == token {
						i.expiry = time.Time{}
					}
					i.mu.Unlock()
				}
				return Code("SecretAccessDenied")
			case resp.StatusCode == 404:
				resp.Body.Close()
				return Code("SecretNotFound")
			default:
				resp.Body.Close()
				if resp.StatusCode < 500 && resp.StatusCode != 429 {
					return Code("SecretProviderConfigurationInvalid")
				}
			}
		} else if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
			code = "SecretProviderTimeout"
		} else {
			var certErr *tls.CertificateVerificationError
			if errors.As(err, &certErr) {
				return Code("SecretProviderTlsInvalid")
			}
			var policy Code
			if errors.As(err, &policy) {
				return policy
			}
		}
		i.mu.Lock()
		i.failures++
		if i.failures >= 3 {
			i.blocked = time.Now().Add(10 * time.Second)
			i.failures = 0
		}
		i.mu.Unlock()
		if attempt == p.Retries || ctx.Err() != nil {
			Metrics.Unavailable.Add(1)
			return code
		}
	}
	return Code("SecretProviderUnavailable")
}
func (i *Infisical) login(ctx context.Context, p Provider, profile Profile, force bool) (string, error) {
	select {
	case i.renewal <- struct{}{}:
		defer func() { <-i.renewal }()
	case <-ctx.Done():
		return "", Code("SecretProviderTimeout")
	}
	var id, secret string
	if i.profile.Direct {
		credentials, draft := ctx.Value(draftCredentialsKey{}).(Credentials)
		if !draft {
			var err error
			credentials, err = i.custody.Open(p, profile)
			if err != nil {
				return "", err
			}
		}
		if !credentials.Valid(profile.Method) {
			return "", Code("SecretProviderConfigurationInvalid")
		}
		if profile.Method == "TokenAuth" {
			return credentials.AccessToken, nil
		}
		id, secret = credentials.ClientID, credentials.ClientSecret
	} else if i.profile.Method == "TokenAuth" {
		credentials := Credentials{AccessToken: os.Getenv(i.profile.AccessTokenEnv)}
		if !credentials.Valid(i.profile.Method) {
			return "", Code("AuthenticationProfileUnavailable")
		}
		return credentials.AccessToken, nil
	} else {
		id, secret = os.Getenv(i.profile.ClientIDEnv), os.Getenv(i.profile.ClientSecretEnv)
	}
	if id == "" || secret == "" {
		return "", Code("AuthenticationProfileUnavailable")
	}
	i.mu.Lock()
	scope := Digest([]any{p.ID, p.Revision, profile.Stamp(), p.NetworkEnvironment(), p.Project, p.Mappings})
	cached, expiry, cachedScope := i.token, i.expiry, i.tokenScope
	i.mu.Unlock()
	if !i.profile.Direct && !force && cachedScope == scope && time.Now().Before(expiry) {
		return cached, nil
	}
	data, _ := json.Marshal(map[string]string{"clientId": id, "clientSecret": secret})
	defer clear(data)
	var res struct {
		AccessToken string
		ExpiresIn   int
		TokenType   string
	}
	if err := i.request(ctx, p, http.MethodPost, "/api/v1/auth/universal-auth/login", "", data, &res); err != nil {
		return "", err
	}
	if len(res.AccessToken) == 0 || len(res.AccessToken) > 16384 || res.TokenType != "Bearer" || res.ExpiresIn <= 0 {
		return "", Code("SecretProviderAuthenticationFailed")
	}
	MarkConnectionStage(ctx, TestAuth, "Passed")
	if i.profile.Direct {
		return res.AccessToken, nil
	}
	i.mu.Lock()
	i.tokenScope = scope
	i.token = res.AccessToken
	i.expiry = time.Now().Add(time.Duration(min(res.ExpiresIn, 3600))*time.Second - time.Second)
	if i.expiryTimer != nil {
		i.expiryTimer.Stop()
	}
	expires := i.expiry
	i.expiryTimer = time.AfterFunc(time.Until(expires), func() {
		i.mu.Lock()
		defer i.mu.Unlock()
		if !time.Now().Before(i.expiry) {
			i.token = ""
		}
	})
	i.mu.Unlock()
	return res.AccessToken, nil
}
func (i *Infisical) begin(ctx context.Context, p Provider, profile Profile) (context.Context, func(), error) {
	if !p.Enabled {
		return nil, nil, Code("SecretProviderDisabled")
	}
	if i.profile.Runtime != profile.Runtime || !profile.Runtime && profile.Stamp() != i.profile.Stamp() || !p.Valid(profile) {
		return nil, nil, Code("SecretProviderConfigurationInvalid")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(p.Timeout)*time.Second)
	select {
	case i.slots <- struct{}{}:
		return ctx, func() { <-i.slots; cancel() }, nil
	case <-ctx.Done():
		cancel()
		return nil, nil, Code("SecretProviderTimeout")
	}
}
func (i *Infisical) Verify(ctx context.Context, p Provider, profile Profile) error {
	ctx, done, err := i.begin(ctx, p, profile)
	if err != nil {
		return err
	}
	defer done()
	_, err = i.login(ctx, p, profile, true)
	if err == nil && profile.Method == "TokenAuth" {
		// Infisical publishes an unauthenticated readiness endpoint. Verify
		// transport without disclosing the token or reading a secret.
		var status struct{}
		if err = i.request(ctx, p, http.MethodGet, "/api/status", "", nil, &status); err == nil {
			return Code("ProviderAuthenticationNotVerified")
		}
	}
	return err
}
func (i *Infisical) Resolve(ctx context.Context, e Entry, profile Profile) (value []byte, resolveErr error) {
	started := time.Now()
	defer func() { Metrics.Resolution(started, resolveErr) }()
	if err := e.Authorize(profile, e.Reference.Destination); err != nil {
		return nil, err
	}
	return i.Retrieve(ctx, e.Provider, e.Reference, profile, e.Reference.Destination.Environment)
}

// Retrieve performs an administrator-authorized location verification. Callers
// must authorize the verification operation; this does not authorize consumption.
func (i *Infisical) Retrieve(ctx context.Context, p Provider, r Reference, profile Profile, environment string) ([]byte, error) {
	if !p.Enabled || !r.Enabled {
		return nil, Code("SecretReferenceDisabled")
	}
	if !p.Valid(profile) {
		return nil, Code("SecretProviderConfigurationInvalid")
	}
	if r.ProviderID != p.ID || !ValidLocation(r.Path, r.Key) ||
		!(p.Path == "/" || p.Path == r.Path || strings.HasPrefix(r.Path, p.Path+"/")) {
		return nil, Code("InvalidSecretReference")
	}
	if !profile.AllowsPath(r.Path) {
		return nil, Code("SecretAccessDenied")
	}
	e := Entry{Provider: p, Reference: r}
	e.Reference.Destination.Environment = environment
	r = e.Reference
	remote, mapped := e.Provider.Mapping(r.Destination.Environment)
	if !mapped {
		return nil, Code("SecretBindingDenied")
	}
	e.Provider.ExecutionEnvironment = e.Reference.Destination.Environment
	ctx, done, err := i.begin(ctx, e.Provider, profile)
	if err != nil {
		return nil, err
	}
	defer done()
	token, err := i.login(ctx, e.Provider, profile, false)
	if err != nil {
		return nil, err
	}
	query := url.Values{"projectId": {e.Provider.Project}, "environment": {remote}, "secretPath": {r.Path}, "type": {"shared"}, "includeImports": {"false"}, "expandSecretReferences": {"false"}, "viewSecretValue": {"true"}}
	var res struct {
		Secret struct {
			Workspace, Environment, SecretPath, SecretKey, SecretValue, Type string
			SecretValueHidden                                                bool
		}
	}
	err = i.request(ctx, e.Provider, http.MethodGet, "/api/v4/secrets/"+url.PathEscape(r.Key)+"?"+query.Encode(), token, nil, &res)
	if err != nil {
		return nil, err
	}
	s := res.Secret
	if s.Workspace != e.Provider.Project || s.Environment != remote || s.SecretPath != r.Path || s.SecretKey != r.Key || s.Type != "shared" || s.SecretValueHidden || s.SecretValue == "" || len(s.SecretValue) > 8192 {
		return nil, Code("SecretResolutionFailed")
	}
	return []byte(s.SecretValue), nil
}
