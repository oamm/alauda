package api

import (
	"context"
	"net/http"

	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/storage"
	"time"

	"github.com/company/service-registry/internal/secrets"
)

type providerInput struct {
	secrets.Provider
	Credentials *secrets.Credentials `json:"credentials,omitempty"`
}

// prepareProvider validates both persisted and draft input before any adapter
// sees credentials. Core only accepts direct credentials on its native HTTPS listener.
func (a secretAdmin) prepareProvider(w http.ResponseWriter, r *http.Request, p *secrets.Provider, profile secrets.Profile, input *secrets.Credentials) bool {
	ctx := r.Context()
	if !p.Valid(profile) || !profile.Direct && (input != nil || !profile.CredentialsConfigured()) {
		adminError(w, storage.ErrAdminInvalid)
		return false
	}
	if err := a.db.ValidateNetworkScope(ctx, p.Environment, health.All); adminError(w, err) {
		return false
	}
	if !profile.Direct {
		return true
	}
	if r.TLS == nil {
		publicError(w, 403, "InsecureTransportDenied", "Direct credentials require HTTPS at Alauda Core.", nil)
		return false
	}
	if a.custody == nil {
		publicError(w, 422, "ProviderCredentialsUnavailable", "Direct credential custody is unavailable.", nil)
		return false
	}
	p.Method = profile.Method
	if p.ID != "" {
		live, err := a.db.SecretProvider(ctx, p.ID)
		if adminError(w, err) {
			return false
		}
		if live.Revision != p.Revision {
			adminError(w, storage.ErrAdminConflict)
			return false
		}
		if live.CredentialSource == "Direct" && secrets.CredentialContext(live, profile) == secrets.CredentialContext(*p, profile) {
			p.CredentialEnvelope = live.CredentialEnvelope
		}
	}
	if input != nil && input.Valid(profile.Method) {
		return true
	}
	if input == nil {
		if _, err := a.custody.Open(*p, profile); err == nil {
			return true
		}
	}
	publicError(w, 422, "ProviderCredentialsUnavailable", "Enter credentials for this exact Infisical connection and access scope.", nil)
	return false
}

func (a secretAdmin) verifyProvider(ctx context.Context, p secrets.Provider) secrets.ConnectionTest {
	started := time.Now()
	ctx, trace := secrets.NewConnectionTrace(ctx)
	result := secrets.ConnectionTest{Result: "Passed", Provider: "Infisical", Scope: "Core"}
	profile, ok := a.runtime.Profiles[p.Profile]
	adapter := a.runtime.Adapters[p.Profile]
	var err error
	switch {
	case !p.Enabled:
		err = secrets.Code("SecretProviderDisabled")
	case !ok || adapter == nil || !profile.Direct && !profile.CredentialsConfigured():
		err = secrets.Code("AuthenticationProfileUnavailable")
	case !p.Valid(profile):
		err = secrets.Code("SecretProviderConfigurationInvalid")
	default:
		result.Destination = profile.Endpoint
		secrets.MarkConnectionStage(ctx, secrets.TestConfiguration, "Passed")
		if a.executor.CheckProviderPolicy(ctx, p) != nil {
			secrets.MarkConnectionStage(ctx, secrets.TestPolicy, "Blocked")
			err = secrets.Code("SecretBindingDenied")
		} else {
			secrets.MarkConnectionStage(ctx, secrets.TestPolicy, "Passed")
			err = adapter.Verify(ctx, p, profile)
		}
	}
	result.Stages = trace.Stages()
	result.VerifiedAt = time.Now().UTC()
	result.DurationMS = time.Since(started).Milliseconds()
	if err == nil {
		result.Action = "Review project, environment and path permissions in Infisical. This test verified the machine identity."
		return result
	}
	result.Result = string(secrets.Diagnostic(err))
	if result.Stages[0].Status == "Not executed" {
		result.Stages[0].Status = "Failed"
	}
	if detail := secrets.Explain(result.Result); detail != nil {
		result.Action = detail.RecommendedAction
	}
	for _, stage := range result.Stages {
		switch {
		case stage.Name == secrets.TestPolicy && stage.Status == "Blocked":
			result.Action = "Review the deployment network limits and the Secret provider HTTPS rule."
		case stage.Name == secrets.TestDNS && stage.Status == "Failed":
			result.Action = "Check that the configured hostname resolves from Alauda Core."
		case stage.Name == secrets.TestTCP && stage.Status == "Failed":
			result.Action = "Check the approved port and confirm that Core can reach the provider."
		case stage.Name == secrets.TestTLS && stage.Status == "Failed":
			result.Action = "Review the provider hostname, TLS configuration and trusted CA chain."
		}
	}
	return result
}
