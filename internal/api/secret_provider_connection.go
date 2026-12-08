package api

import (
	"context"
	"net/http"
	"time"

	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/secrets"
	"github.com/company/service-registry/internal/storage"
)

type providerInput struct {
	secrets.Provider
	Credentials        *secrets.Credentials `json:"credentials,omitempty"`
	CredentialStatus   string               `json:"credentialStatus,omitempty"`
	CredentialRevision int64                `json:"credentialRevision,omitempty"`
	CredentialsUpdated *time.Time           `json:"credentialsUpdatedAt,omitempty"`
}

func decodeProviderInput(w http.ResponseWriter, r *http.Request, input *providerInput) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	return decodePublic(w, r, input)
}

// Preserve the persisted path ceiling and prevent older clients from truncating a shared provider.
func (a secretAdmin) providerDefaults(w http.ResponseWriter, r *http.Request, p *secrets.Provider) bool {
	if p.ID == "" {
		return true
	}
	live, err := a.db.SecretProvider(r.Context(), p.ID)
	if adminError(w, err) {
		return false
	}
	if p.Mappings == nil && len(live.Mappings) > 1 {
		adminError(w, storage.ErrAdminConflict)
		return false
	}
	if p.Path == "" {
		p.Path = live.Path
	}
	return true
}

func (a secretAdmin) blockedProviderEnvironments(ctx context.Context, p secrets.Provider) ([]string, []secrets.ProviderPolicyDiagnostic) {
	var blocked []string
	var diagnostics []secrets.ProviderPolicyDiagnostic
	for _, m := range p.Mappings {
		p.ExecutionEnvironment = m.Environment
		decision, err := a.executor.ExplainProviderPolicy(ctx, p)
		if err != nil || decision.Decision == "Denied" {
			blocked = append(blocked, m.Environment)
			d := secrets.ProviderPolicyDiagnostic{Version: decision.Version, Protocol: decision.Destination.Protocol, Source: decision.Source, Environment: m.Environment, Host: decision.Destination.Host, Port: decision.Destination.Port,
				Reason: decision.ReasonCode, Message: decision.Message, Setting: decision.Setting, Rule: decision.MatchedRuleID}
			if err != nil {
				d.Reason, d.Message = "PolicyUnavailable", "The effective network policy could not be evaluated."
			}
			diagnostics = append(diagnostics, d)
		}
	}
	return blocked, diagnostics
}

func blockedMappingFields(ids []string, diagnostics []secrets.ProviderPolicyDiagnostic) map[string][]string {
	if len(ids) == 0 {
		return nil
	}
	fields := map[string][]string{"blockedEnvironmentIds": ids}
	for _, d := range diagnostics {
		value := d.Environment + ": " + d.Reason + ". " + d.Message
		if d.Setting != "" {
			value += " Configuration property: " + d.Setting + "."
		}
		if d.Rule != "" {
			value += " Policy: " + d.Rule + "."
		}
		if d.Version != "" {
			value += " Policy revision: " + d.Version + "."
		}
		if d.Protocol != "" {
			value += " Protocol: " + d.Protocol + "."
		}
		if d.Source != "" {
			value += " Execution source: " + d.Source + "."
		}
		if d.ResolvedAddress != "" {
			value += " Resolved address: " + d.ResolvedAddress + "."
		}
		fields["networkPolicy"] = append(fields["networkPolicy"], value)
	}
	return fields
}

// prepareProvider validates both persisted and draft input before any adapter
// sees credentials. Core only accepts direct credentials on its native HTTPS listener.
func (a secretAdmin) prepareProvider(w http.ResponseWriter, r *http.Request, p *secrets.Provider, profile secrets.Profile, candidate *providerInput) bool {
	input := candidate.Credentials
	ctx := r.Context()
	if p.CredentialSource == "Direct" {
		if !requireProviderHTTPS(w, r) || input != nil && !a.allowCredentialWrite(w, r) {
			return false
		}
		if a.custody == nil {
			publicError(w, 422, "ProviderCredentialsUnavailable", "Stored credentials are unavailable. Restore the provider encryption key or configure a protected key and replace the affected credentials.", nil)
			return false
		}
	}
	if !p.Valid(profile) || !profile.Direct && (input != nil || !profile.CredentialsConfigured()) {
		adminError(w, storage.ErrAdminInvalid)
		return false
	}
	for _, m := range p.Mappings {
		if err := a.db.ValidateNetworkScope(ctx, m.Environment, health.All); adminError(w, err) {
			return false
		}
	}
	if !profile.Direct {
		return true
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
		} else if input == nil && candidate.Mappings != nil && live.CredentialSource == "Direct" && live.Profile == p.Profile && live.Endpoint == p.Endpoint && live.Method == p.Method && live.Project == p.Project && live.Path == p.Path && live.Source == p.Source {
			// An authorized scope change reseals the original credential only for the same machine identity and origin.
			if !a.allowCredentialWrite(w, r) {
				return false
			}
			credentials, err := a.custody.Open(live, a.providerProfile(live))
			if err == nil {
				candidate.Credentials = &credentials
				input = &credentials
			}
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

func providerVerification(result string) string {
	switch result {
	case "Passed":
		return "Connected"
	case "ProviderAuthenticationNotVerified":
		return "Connectivity verified"
	default:
		return result
	}
}

func (a secretAdmin) verifyProviderWrite(w http.ResponseWriter, r *http.Request, p secrets.Provider, input secrets.Credentials) (string, bool) {
	p.Enabled = true
	result := a.verifyProvider(a.providerDraftContext(r.Context(), p, &input), p)
	actor := adminActor(r)
	id := p.ID
	if id == "" {
		id = "draft"
	}
	if adminError(w, a.db.SecretEvent(r.Context(), secrets.Event{Actor: actor.Name, ExecutionID: actor.CorrelationID, Provider: id, Environment: p.Environment, Source: "Core", Action: "secret.provider.credentials.verify", Outcome: result.Result, PolicyDiagnostics: result.PolicyDiagnostics})) {
		return "", false
	}
	if result.Result != "Passed" && result.Result != "ProviderAuthenticationNotVerified" {
		publicError(w, 422, result.Result, result.Action, blockedMappingFields(result.BlockedEnvironments, result.PolicyDiagnostics))
		return "", false
	}
	return providerVerification(result.Result), true
}

func (a secretAdmin) providerDraftContext(ctx context.Context, p secrets.Provider, input *secrets.Credentials) context.Context {
	if input != nil {
		ctx = secrets.WithDraftCredentials(ctx, *input)
	}
	return secrets.WithGuard(ctx, func() error {
		if input != nil {
			policy, err := a.db.CredentialPolicy(ctx)
			if err != nil || !policy.AllowRegistration || a.protection.restricted {
				return secrets.Code("SecretBindingDenied")
			}
		}
		if p.ID != "" {
			live, err := a.db.SecretProvider(ctx, p.ID)
			if err != nil || live.Revision != p.Revision {
				return secrets.Code("SecretBindingRevisionMismatch")
			}
		}
		return nil
	})
}

func (a secretAdmin) verifyProvider(ctx context.Context, p secrets.Provider) secrets.ConnectionTest {
	started := time.Now()
	ctx, trace := secrets.NewConnectionTrace(ctx)
	result := secrets.ConnectionTest{Result: "Passed", Provider: "Infisical", Scope: "Core"}
	profile := a.providerProfile(p)
	adapter := a.runtime.Adapter(p)
	if profile.Runtime && a.applicationVerifier != nil {
		adapter = a.applicationVerifier
	}
	var err error
	switch {
	case !p.Enabled:
		err = secrets.Code("SecretProviderDisabled")
	case adapter == nil || !profile.Direct && !profile.CredentialsConfigured():
		err = secrets.Code("AuthenticationProfileUnavailable")
	case !p.Valid(profile):
		err = secrets.Code("SecretProviderConfigurationInvalid")
	default:
		result.Destination = profile.Endpoint
		secrets.MarkConnectionStage(ctx, secrets.TestConfiguration, "Passed")
		result.BlockedEnvironments, result.PolicyDiagnostics = a.blockedProviderEnvironments(ctx, p)
		if len(result.BlockedEnvironments) > 0 {
			secrets.MarkConnectionStage(ctx, secrets.TestPolicy, "Blocked")
			err = secrets.Code("SecretBindingDenied")
		} else {
			secrets.MarkConnectionStage(ctx, secrets.TestPolicy, "Passed")
			err = adapter.Verify(ctx, p, profile)
		}
	}
	result.Stages = trace.Stages()
	if diagnostic := trace.ProviderPolicy(); diagnostic != nil {
		result.PolicyDiagnostics = append(result.PolicyDiagnostics, *diagnostic)
		result.BlockedEnvironments = append(result.BlockedEnvironments, diagnostic.Environment)
	}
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
			if len(result.BlockedEnvironments) == 0 {
				result.BlockedEnvironments = []string{p.NetworkEnvironment()}
			}
			result.Action = "Review the deployment network limits and the Secret provider HTTPS rule. Application-managed origins require an Allow rule for the exact host, port, and Alauda environment with execution source Core."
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
