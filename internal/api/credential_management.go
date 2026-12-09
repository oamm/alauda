package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/secrets"
	"github.com/company/service-registry/internal/storage"
)

const credentialManagementPath = "/api/v1/security/credential-management"

type providerCustody struct {
	key        *secrets.Custody
	source     string
	status     string
	restricted bool
	hasScope   bool
	runtime    bool
}

func loadProviderCustody(db *storage.Database, cfg *config.Config, declarations []secrets.Profile, resolution bool) providerCustody {
	settings := cfg.SecretProviders.ApplicationCredentials
	c := providerCustody{source: "Automatically managed", status: "Not initialized",
		restricted: settings.AllowRegistration != nil && !*settings.AllowRegistration}
	legacy := os.Getenv("ALAUDA_INFISICAL_CUSTODY_KEY")
	if settings.KeyFile != "" || legacy != "" {
		c.source = "Deployment-managed"
	}
	c.hasScope = slices.ContainsFunc(declarations, func(p secrets.Profile) bool {
		return p.Direct && !p.Disabled && p.Valid() && countProfile(declarations, p.ID) == 1
	})
	// An explicitly declared direct scope remains authoritative, including a
	// disabled or malformed declaration. Deployment-only profiles are independent.
	c.runtime = cfg.Auth.Enabled && len(cfg.SecretProviders.ApplicationCredentials.Connections) == 0 &&
		!slices.ContainsFunc(declarations, func(p secrets.Profile) bool { return p.Direct })
	if !cfg.Server.NativeTLS() || !(c.runtime || resolution && c.hasScope) || db == nil {
		return c
	}
	var key *secrets.Custody
	var err error
	switch {
	case settings.KeyFile != "":
		key, err = secrets.ReadCustodyKey(settings.KeyFile)
	case legacy != "":
		key = secrets.NewCustody(legacy)
		if key == nil {
			err = secrets.ErrCustodyKeyInvalid
		}
	default:
		path := settings.AutomaticKeyFile
		if path == "" {
			if cfg.Storage.Path == ":memory:" || cfg.Storage.Path == "" {
				return c
			}
			path = filepath.Join(filepath.Dir(cfg.Storage.Path), "security", "infisical-custody.key")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		key, err = db.OpenAutomaticProviderKey(ctx, path, !c.restricted)
	}
	var previous *secrets.Custody
	if err == nil && settings.PreviousKeyFile != "" {
		previous, err = secrets.ReadCustodyKey(settings.PreviousKeyFile)
	}
	agent := secrets.NewCustody(os.Getenv("ALAUDA_AGENT_CA_KEY"))
	if err == nil && agent != nil && (agent.KeyVersion() == key.KeyVersion() || agent.KeyVersion() == previous.KeyVersion()) {
		err = secrets.ErrCustodyKeyInvalid
	}
	if err != nil {
		switch {
		case errors.Is(err, os.ErrNotExist):
			c.status = "Unavailable"
		case errors.Is(err, secrets.ErrCustodyKeyInvalid):
			c.status = "Invalid"
		default:
			c.status = "Unavailable"
		}
		slog.Warn("Provider encryption key unavailable", "status", c.status)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := db.SecretEvent(ctx, secrets.Event{Actor: "Core", Source: "Core", Action: "secret.provider.custody.unavailable", Outcome: c.status}); err != nil {
			slog.Warn("Provider custody failure audit unavailable")
		}
		return c
	}
	key.AddPreviousKey(previous)
	c.key, c.status = key, "Available"
	return c
}

func countProfile(profiles []secrets.Profile, id string) int {
	count := 0
	for _, p := range profiles {
		if p.ID == id {
			count++
		}
	}
	return count
}

type credentialCapabilities struct {
	storage.CredentialPolicy
	RegistrationAvailable bool   `json:"registrationAvailable"`
	RuntimeDirect         bool   `json:"runtimeDirect"`
	PolicyEditable        bool   `json:"policyEditable"`
	Reason                string `json:"reason,omitempty"`
	Algorithm             string `json:"algorithm"`
	KeySource             string `json:"keySource"`
	KeyStatus             string `json:"keyStatus"`
	KeyVersion            string `json:"keyVersion,omitempty"`
	ProtectedProviders    int    `json:"protectedProviders"`
	UnavailableProviders  int    `json:"unavailableProviders"`
	PreviousKeyProviders  int    `json:"previousKeyProviders"`
}

func (a secretAdmin) credentialCapabilities(r *http.Request) (credentialCapabilities, error) {
	ctx := r.Context()
	p, err := a.db.CredentialPolicy(ctx)
	if err != nil {
		return credentialCapabilities{}, err
	}
	out := credentialCapabilities{CredentialPolicy: p, Algorithm: "AES-256-GCM",
		RuntimeDirect: a.protection.runtime,
		KeySource:     a.protection.source, KeyStatus: a.protection.status, KeyVersion: a.custody.KeyVersion()}
	out.ProtectedProviders, out.UnavailableProviders, out.PreviousKeyProviders, err = a.db.ProviderCustodyInventory(ctx, a.custody)
	if err != nil {
		return out, err
	}
	if out.UnavailableProviders > 0 {
		out.KeyStatus = "Recovery required"
	}
	deploymentAllows := !a.protection.restricted && (a.protection.runtime || a.resolution && a.protection.hasScope)
	out.AllowRegistration = p.AllowRegistration && deploymentAllows
	out.PolicyEditable = deploymentAllows && r.TLS != nil
	switch {
	case a.protection.restricted:
		out.Reason = "DeploymentRestriction"
	case r.TLS == nil:
		out.Reason = "SecureTransportRequired"
	case !a.protection.runtime && !a.resolution:
		out.Reason = "CoreResolutionDisabled"
	case !a.protection.runtime && !a.protection.hasScope:
		out.Reason = "NoAuthorizedConnections"
	case a.custody == nil:
		out.Reason = "CustodyUnavailable"
	case !p.AllowRegistration:
		out.Reason = "RegistrationDisabled"
	default:
		out.RegistrationAvailable = true
	}
	return out, nil
}

func (a secretAdmin) credentialManagement(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut {
		if !requireProviderHTTPS(w, r) {
			return
		}
		if a.protection.restricted || !(a.protection.runtime || a.resolution && a.protection.hasScope) {
			publicError(w, 403, "DeploymentRestriction", "The Core deployment prohibits application-managed registration.", nil)
			return
		}
		var input struct {
			AllowRegistration *bool `json:"allowRegistration"`
			Revision          int64 `json:"revision"`
		}
		if !adminDecode(w, r, &input) {
			return
		}
		if input.AllowRegistration == nil || input.Revision < 1 {
			adminError(w, storage.ErrAdminInvalid)
			return
		}
		if _, err := a.db.SetCredentialPolicy(r.Context(), adminActor(r), storage.CredentialPolicy{AllowRegistration: *input.AllowRegistration, Revision: input.Revision}); adminError(w, err) {
			return
		}
	}
	out, err := a.credentialCapabilities(r)
	if !adminError(w, err) {
		writeJSON(w, 200, out)
	}
}

func requireProviderHTTPS(w http.ResponseWriter, r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	publicError(w, 403, "InsecureTransportDenied", "Provider credential operations require HTTPS at Alauda Core.", nil)
	return false
}

func (a secretAdmin) allowCredentialWrite(w http.ResponseWriter, r *http.Request) bool {
	if a.protection.restricted {
		publicError(w, 403, "DeploymentRestriction", "The Core deployment prohibits application-managed registration.", nil)
		return false
	}
	p, err := a.db.CredentialPolicy(r.Context())
	if adminError(w, err) {
		return false
	}
	if !p.AllowRegistration {
		publicError(w, 403, "RegistrationDisabled", "Application-managed credential registration is disabled.", nil)
		return false
	}
	return true
}

type providerView struct {
	secrets.Provider
	CredentialStatus   string     `json:"credentialStatus,omitempty"`
	CredentialRevision int64      `json:"credentialRevision,omitempty"`
	CredentialsUpdated *time.Time `json:"credentialsUpdatedAt,omitempty"`
}

func (a secretAdmin) providerView(p secrets.Provider) providerView {
	v := providerView{Provider: p, CredentialRevision: p.CredentialRevision, CredentialsUpdated: p.CredentialUpdatedAt}
	if p.CredentialSource == "Direct" {
		switch {
		case p.CredentialEnvelope == "":
			v.CredentialStatus = "Not configured"
		case !a.custody.CanRead(p.CredentialEnvelope):
			v.CredentialStatus = "Credentials unavailable"
		default:
			v.CredentialStatus = "Configured"
		}
	}
	return v
}

func (a secretAdmin) removeCredentials(w http.ResponseWriter, r *http.Request) {
	if !requireProviderHTTPS(w, r) {
		return
	}
	var input struct {
		Revision  int64 `json:"revision"`
		Confirmed bool  `json:"confirmed"`
	}
	if !adminDecode(w, r, &input) {
		return
	}
	if !input.Confirmed || input.Revision < 1 {
		adminError(w, storage.ErrAdminInvalid)
		return
	}
	p, err := a.db.RemoveProviderCredentials(r.Context(), adminActor(r), r.PathValue("id"), input.Revision)
	if errors.Is(err, storage.ErrAdminInvalid) {
		publicError(w, 409, "ProviderDisableRequired", "Disable the application-managed provider before removing credentials.", nil)
	} else if !adminError(w, err) {
		a.runtime.Cache.ForgetProvider(p.ID, p.Revision)
		writeJSON(w, 200, a.providerView(p))
	}
}
