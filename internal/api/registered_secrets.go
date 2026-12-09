package api

import (
	"context"
	"net/http"
	"time"

	"github.com/company/service-registry/internal/secrets"
	"github.com/company/service-registry/internal/storage"
)

func (a secretAdmin) saveRegisteredSecret(w http.ResponseWriter, r *http.Request, ref secrets.Reference, value *string) {
	if !canListSecretGroups(r.Context()) {
		adminError(w, storage.ErrAdminPermission)
		return
	}
	if ref.Source != "Local" && value != nil {
		adminError(w, storage.ErrAdminInvalid)
		return
	}
	var seal func(string, string) (string, error)
	if ref.Source == "Local" && (value != nil || ref.ID == "") {
		if !requireProviderHTTPS(w, r) || !a.allowCredentialWrite(w, r) {
			return
		}
		if value == nil || len(*value) == 0 || len(*value) > 8192 {
			publicError(w, 400, "validation_failed", "A secret value of up to 8 KiB is required.", nil)
			return
		}
		seal = func(id, environment string) (string, error) {
			plain := []byte(*value)
			defer clear(plain)
			*value = ""
			return a.custody.SealBound(secrets.LocalSecretContext(id, environment), plain)
		}
	}
	saved, err := a.db.SaveRegisteredSecret(r.Context(), adminActor(r), ref, seal)
	if !adminError(w, err) {
		a.runtime.Cache.ForgetDefinition(saved.ID, saved.Revision)
		writeJSON(w, 200, saved)
	}
}

func (a secretAdmin) verifyRegisteredSecret(r *http.Request, entry secrets.Entry, environment string) (string, error) {
	ref := entry.Reference
	if environment == "" {
		environment = ref.Environment
		if environment == "" {
			environment = entry.GroupEnvironment
		}
	}
	if ref.Environment != "" && ref.Environment != environment || entry.GroupEnvironment != "" && entry.GroupEnvironment != environment {
		return "Access denied", nil
	}
	if environment != "" {
		var active bool
		if err := a.db.QueryRow(r.Context(), "SELECT EXISTS(SELECT 1 FROM environments WHERE id=? AND enabled=1 AND deleted_at IS NULL)", environment).Scan(&active); err != nil {
			return "", err
		}
		if !active {
			return "Configuration error", nil
		}
	}
	event := secrets.Event{Actor: adminActor(r).Name, Reference: ref.ID, Provider: entry.Provider.ID,
		Environment: environment, Source: "Core", Action: "secret.access.test", Outcome: "Attempted"}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := a.db.SecretEvent(ctx, event); err != nil {
		return "", err
	}
	guard := func() error {
		if err := secrets.RevalidateAuthority(ctx); err != nil {
			return err
		}
		live, err := a.db.SecretEntry(ctx, ref.ID, ref.GroupID)
		if err != nil || !live.Reference.Enabled || live.Reference.Revision != ref.Revision || live.GroupRevision != entry.GroupRevision ||
			live.DefinitionStamp() != entry.DefinitionStamp() || live.GroupEnvironment != entry.GroupEnvironment {
			return secrets.Code("SecretAccessDenied")
		}
		return nil
	}
	guarded := secrets.WithGuard(ctx, guard)
	var value []byte
	var err error
	result := "Available"
	switch {
	case !ref.Enabled || ref.Source != "Local" && !entry.Provider.Enabled:
		result = "Disabled"
	case ref.Source == "Local":
		value, err = a.runtime.OpenLocalSecret(guarded, entry)
	default:
		adapter, _ := a.runtime.Adapter(entry.Provider).(*secrets.Infisical)
		if entry.Provider.Profile == secrets.RuntimeProfileID {
			adapter = a.applicationVerifier
		}
		if _, mapped := entry.Provider.Mapping(environment); !mapped {
			result = "Configuration error"
		} else if adapter == nil {
			result = "Provider unavailable"
		} else {
			value, err = adapter.Retrieve(guarded, entry.Provider, ref, a.providerProfile(entry.Provider), environment)
		}
	}
	clear(value)
	if err == nil && result == "Available" {
		err = guard()
	}
	if err != nil {
		switch secrets.Diagnostic(err) {
		case "SecretNotFound":
			result = "Not found"
		case "SecretReferenceDisabled", "SecretProviderDisabled":
			result = "Disabled"
		case "SecretBindingDenied":
			result = "Network policy denied"
		case "SecretAccessDenied", "SecretProviderAuthenticationFailed":
			result = "Access denied"
		case "SecretProviderUnavailable", "SecretProviderTimeout", "AuthenticationProfileUnavailable":
			result = "Provider unavailable"
		default:
			result = "Configuration error"
		}
	}
	event.Outcome = result
	auditCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer stop()
	return result, a.db.SecretEvent(auditCtx, event)
}
