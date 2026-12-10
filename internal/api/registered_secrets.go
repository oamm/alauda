package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/company/service-registry/internal/auth"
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
		if !validLocalSecret(value) {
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

func validLocalSecret(value *string) bool {
	return value != nil && len(*value) > 0 && len(*value) <= 8192
}

func startSecretVerification(w http.ResponseWriter, r *http.Request, slots chan struct{}) (context.Context, func(), bool) {
	p, _ := auth.PrincipalFromContext(r.Context())
	if !auth.HasScope(p.Scopes, "secrets.use") {
		adminError(w, storage.ErrAdminPermission)
		return nil, nil, false
	}
	select {
	case slots <- struct{}{}:
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		return ctx, func() { cancel(); <-slots }, true
	default:
		publicError(w, 429, "verification_busy", "Core is verifying other secrets. Try again shortly.", nil)
		return nil, nil, false
	}
}

func (a secretAdmin) testRegisteredDraft(w http.ResponseWriter, r *http.Request) {
	if !canListSecretGroups(r.Context()) {
		adminError(w, storage.ErrAdminPermission)
		return
	}
	var in struct {
		secrets.Reference
		Value           *string `json:"value,omitempty"`
		TestEnvironment string  `json:"testEnvironmentId,omitempty"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if !decodePublic(w, r, &in) {
		return
	}
	ctx, done, ok := startSecretVerification(w, r, a.verificationSlots)
	if !ok {
		return
	}
	defer done()
	ref := in.Reference
	var err error
	ref.Environment, ref.EnvironmentIDs, err = secrets.NormalizeEnvironmentScope(ref.Environment, ref.EnvironmentIDs)
	if err != nil {
		adminError(w, storage.ErrAdminInvalid)
		return
	}
	ref.Reusable, ref.Enabled = true, true
	entry := secrets.Entry{Reference: ref}
	guard := func() error { return nil }
	if ref.ID != "" {
		saved, err := a.db.SecretEntry(ctx, ref.ID)
		if adminError(w, err) {
			return
		}
		if !saved.Reference.Reusable || saved.Reference.Source != ref.Source || saved.Reference.Revision != ref.Revision {
			adminError(w, storage.ErrAdminConflict)
			return
		}
		guard = a.savedSecretGuard(ctx, saved)
		entry.Envelope = saved.Envelope
		if ref.Source == "Local" && in.Value == nil && !slices.Equal(saved.Reference.Scope(), ref.Scope()) {
			publicError(w, 400, "validation_failed", "Provide a replacement value when changing this secret's scope.", nil)
			return
		}
	}
	switch ref.Source {
	case "Local":
		if !requireProviderHTTPS(w, r) {
			return
		}
		if in.Value != nil || ref.ID == "" {
			if !a.allowCredentialWrite(w, r) {
				return
			}
			if !validLocalSecret(in.Value) {
				publicError(w, 400, "validation_failed", "A secret value of up to 8 KiB is required.", nil)
				return
			}
			*in.Value = ""
		}
	case "External":
		if in.Value != nil || ref.ProviderID == "" || !secrets.ValidLocation(ref.Path, ref.Key) {
			writeJSON(w, 200, verificationResult(entry, time.Now(), secrets.Code("InvalidSecretReference"), false))
			return
		}
		provider, err := a.db.SecretProvider(ctx, ref.ProviderID)
		if adminError(w, err) {
			return
		}
		if provider.CredentialSource == "Direct" && !requireProviderHTTPS(w, r) {
			return
		}
		entry.Provider = provider
		savedGuard := guard
		guard = func() error {
			if err := savedGuard(); err != nil {
				return err
			}
			current, err := a.db.SecretProvider(ctx, provider.ID)
			if err != nil || !current.Enabled || current.Revision != provider.Revision {
				return secrets.Code("SecretAccessDenied")
			}
			return nil
		}
	default:
		adminError(w, storage.ErrAdminInvalid)
		return
	}
	result, err := a.verifyRegisteredSecret(ctx, r, entry, in.TestEnvironment, guard, in.Value != nil)
	if !adminError(w, err) {
		writeJSON(w, 200, result)
	}
}

func (a secretAdmin) savedSecretGuard(ctx context.Context, entry secrets.Entry) func() error {
	return func() error {
		ref := entry.Reference
		live, err := a.db.SecretEntry(ctx, ref.ID, ref.GroupID, ref.MappingID)
		if err != nil || !live.Reference.Enabled || live.Reference.Revision != ref.Revision ||
			live.GroupRevision != entry.GroupRevision || live.DefinitionStamp() != entry.DefinitionStamp() {
			return secrets.Code("SecretAccessDenied")
		}
		return nil
	}
}

func (a secretAdmin) verifyRegisteredSecret(ctx context.Context, r *http.Request, entry secrets.Entry, environment string, guard func() error, suppliedValue bool) (secrets.VerificationResult, error) {
	started := time.Now()
	ref := entry.Reference
	if environment == "" {
		environment = ref.Environment
		if environment == "" {
			environment = entry.GroupEnvironment
		}
		if environment == "" && !ref.Reusable {
			environment = ref.Destination.Environment
		}
	}
	validate := func() error {
		if !entry.AllowsEnvironment(environment) || !ref.Reusable && ref.Destination.Environment != environment {
			return secrets.Code("EnvironmentScopeMismatch")
		}
		if environment != "" {
			var active bool
			if err := a.db.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM environments WHERE id=? AND enabled=1 AND deleted_at IS NULL)", environment).Scan(&active); err != nil {
				return err
			}
			if !active {
				return secrets.Code("EnvironmentScopeMismatch")
			}
		}
		if ref.Source != "Local" && ref.Reusable {
			if _, mapped := entry.Provider.Mapping(environment); !mapped {
				return secrets.Code("EnvironmentScopeMismatch")
			}
		}
		return nil
	}
	actor := adminActor(r)
	event := secrets.Event{Actor: actor.Name, ExecutionID: actor.CorrelationID, Reference: ref.ID, Provider: entry.Provider.ID,
		Environment: environment, Source: "Core", Action: "secret.access.test", Outcome: "Attempted"}
	if err := a.db.SecretEvent(ctx, event); err != nil {
		return secrets.VerificationResult{}, err
	}
	live := func() error {
		if err := secrets.RevalidateAuthority(ctx); err != nil {
			return err
		}
		if err := validate(); err != nil {
			return err
		}
		return guard()
	}
	var err error
	switch {
	case !ref.Enabled || ref.Source != "Local" && !entry.Provider.Enabled:
		err = secrets.Code("SecretReferenceDisabled")
	default:
		err = live()
		if err == nil && !suppliedValue {
			err = a.runtime.VerifySecret(secrets.WithGuard(ctx, live), entry, environment)
		}
		if err == nil {
			err = live()
		}
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = secrets.Code("SecretProviderTimeout")
	}
	result := verificationResult(entry, started, err, suppliedValue)
	event.Outcome = result.Reason
	if err == nil {
		event.Outcome = "Passed"
	}
	auditCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer stop()
	return result, a.db.SecretEvent(auditCtx, event)
}

func verificationResult(entry secrets.Entry, started time.Time, err error, suppliedValue bool) secrets.VerificationResult {
	result := secrets.VerificationResult{Result: "Available", Source: entry.Provider.Name, Resolution: "Fresh provider request", DurationMs: time.Since(started).Milliseconds()}
	if entry.Reference.Source == "Local" {
		result.Source, result.Resolution = "Local", "Encrypted storage"
		if suppliedValue {
			result.Resolution = "Supplied value"
		}
	} else if result.Source == "" {
		result.Source = "External"
	}
	if err == nil {
		// Registered values are opaque. A fixed mask discloses neither length nor content.
		result.MaskedValue = "\u2022\u2022\u2022\u2022\u2022\u2022\u2022\u2022"
		return result
	}
	result.Reason = string(secrets.Diagnostic(err))
	switch result.Reason {
	case "SecretNotFound":
		result.Result, result.Message = "Not found", "Secret not found"
	case "SecretReferenceDisabled", "SecretProviderDisabled":
		result.Result, result.Message = "Disabled", "Secret or provider is disabled"
	case "SecretBindingDenied":
		result.Result, result.Message = "Network policy denied", "Network policy denied"
	case "SecretAccessDenied", "SecretBindingRevisionMismatch":
		result.Result, result.Message = "Access denied", "Access denied"
	case "SecretProviderAuthenticationFailed":
		result.Result, result.Message = "Access denied", "Authentication failed"
	case "SecretProviderTimeout":
		result.Result, result.Message = "Provider unavailable", "Provider timeout"
	case "SecretProviderUnavailable", "AuthenticationProfileUnavailable":
		result.Result, result.Message = "Provider unavailable", "Provider unavailable"
	case "EnvironmentScopeMismatch":
		result.Result, result.Message = "Configuration error", "Environment scope mismatch"
	case "InvalidSecretReference":
		result.Result, result.Message = "Configuration error", "Invalid secret reference"
	case "ProviderCredentialsUnavailable":
		result.Result, result.Message = "Configuration error", "Decryption failed"
	default:
		result.Result, result.Message = "Configuration error", "Secret configuration could not be verified"
	}
	return result
}
