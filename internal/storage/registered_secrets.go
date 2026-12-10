package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/company/service-registry/internal/secrets"
	"github.com/google/uuid"
)

func (d *Database) SaveRegisteredSecret(ctx context.Context, actor AdminActor, ref secrets.Reference, seal func(string, string) (string, error)) (secrets.Reference, error) {
	ref.Name, ref.Description = strings.TrimSpace(ref.Name), strings.TrimSpace(ref.Description)
	if ref.CacheTTLSeconds != nil && (ref.Source != "External" || !secrets.ValidCacheTTL(ref.CacheTTLSeconds)) {
		return ref, ErrAdminInvalid
	}
	if ref.Name == "" || !statusText(ref.Name, 100) || !statusText(ref.Description, 500) {
		return ref, ErrAdminInvalid
	}
	if ref.Source == "Local" && (ref.ProviderID != "" || ref.Path != "" || ref.Key != "") ||
		ref.Source == "External" && (seal != nil || ref.ProviderID == "" || !secrets.ValidLocation(ref.Path, ref.Key)) ||
		ref.Source != "Local" && ref.Source != "External" {
		return ref, ErrAdminInvalid
	}
	var err error
	ref.Environment, ref.EnvironmentIDs, err = secrets.NormalizeEnvironmentScope(ref.Environment, ref.EnvironmentIDs)
	if err != nil {
		return ref, ErrAdminInvalid
	}
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return ref, err
	}
	defer tx.Rollback()
	if seal != nil {
		if err = requireCredentialRegistration(ctx, tx); err != nil {
			return ref, err
		}
	}
	for _, id := range ref.Scope() {
		if err = validateSecretEnvironment(ctx, tx, id); err != nil {
			return ref, err
		}
	}
	prior := ref.Revision
	ref = secrets.Reference{
		ID: ref.ID, Name: ref.Name, Description: ref.Description, Environment: ref.Environment, EnvironmentIDs: ref.EnvironmentIDs,
		Source: ref.Source, Enabled: ref.Enabled, ProviderID: ref.ProviderID, Path: ref.Path,
		Key: ref.Key, Reusable: true, Revision: prior + 1, DefinitionRevision: 1, CacheTTLSeconds: ref.CacheTTLSeconds,
	}
	ref.Lifecycle, err = secretLifecycle(ctx, tx, actor, ref.ID, true)
	if err != nil {
		return ref, err
	}
	var envelope string
	if ref.ID != "" {
		var before secrets.Reference
		var raw string
		// Serialize scope edits with new consumers before checking dependencies.
		if _, err = tx.ExecContext(ctx, "UPDATE secret_references SET revision=revision WHERE id=? AND revision=?", ref.ID, prior); err != nil {
			return ref, err
		}
		if err = tx.QueryRowContext(ctx, "SELECT document,envelope FROM secret_references WHERE id=? AND revision=?", ref.ID, prior).Scan(&raw, &envelope); err != nil {
			if err == sql.ErrNoRows {
				err = ErrAdminConflict
			}
			return ref, err
		}
		if err = json.Unmarshal([]byte(raw), &before); err != nil {
			return ref, err
		}
		if !before.Reusable || (before.Source == "Local") != (ref.Source == "Local") {
			return ref, ErrAdminInvalid
		}
		ref.DefinitionRevision = before.DefinitionRevision
		scopeChanged := !slices.Equal(ref.Scope(), before.Scope())
		if scopeChanged {
			var used bool
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM health_secret_bindings WHERE credential_id=? OR username_id=?)
				OR EXISTS(SELECT 1 FROM secret_group_members WHERE secret_id=?)`, ref.ID, ref.ID, ref.ID).Scan(&used); err != nil {
				return ref, err
			}
			if used || ref.Source == "Local" && seal == nil {
				return ref, fmt.Errorf("%w: detach the secret or provide a replacement value before changing its scope", ErrAdminConflict)
			}
		}
		if ref.ProviderID != before.ProviderID || ref.Path != before.Path || ref.Key != before.Key || scopeChanged {
			ref.DefinitionRevision = max(1, before.DefinitionRevision+1)
		}
		// Older reusable definitions used the storage revision in their binding.
		// Preserve that revision for harmless presentation and availability edits.
		if ref.DefinitionRevision == 0 {
			ref.BindingRevision = before.BindingRevision
			if ref.BindingRevision == 0 {
				ref.BindingRevision = before.Revision
			}
		}
	} else {
		if prior != 0 {
			return ref, ErrAdminInvalid
		}
		ref.ID = uuid.NewString()
	}
	if ref.Source == "Local" {
		if seal != nil {
			envelope, err = seal(ref.ID, ref.LocalCustodyScope())
			if err != nil {
				return ref, err
			}
		}
		if envelope == "" {
			return ref, ErrAdminInvalid
		}
	} else {
		var provider secrets.Provider
		var raw string
		if _, err = tx.ExecContext(ctx, "UPDATE secret_providers SET revision=revision WHERE id=?", ref.ProviderID); err != nil {
			return ref, err
		}
		if err = tx.QueryRowContext(ctx, "SELECT document FROM secret_providers WHERE id=?", ref.ProviderID).Scan(&raw); err != nil {
			return ref, err
		}
		if err = decodeProvider(raw, &provider); err != nil {
			return ref, err
		}
		for _, id := range ref.Scope() {
			if _, mapped := provider.Mapping(id); !mapped {
				return ref, ErrAdminInvalid
			}
		}
		if !(provider.Path == "/" || ref.Path == provider.Path || strings.HasPrefix(ref.Path, provider.Path+"/")) {
			return ref, ErrAdminInvalid
		}
	}
	raw, err := json.Marshal(ref)
	if err != nil {
		return ref, err
	}
	var result sql.Result
	action := "update"
	if prior == 0 {
		action = "create"
		result, err = tx.ExecContext(ctx, `INSERT INTO secret_references(id,provider_id,revision,document,name,environment_id,service_id,enabled,envelope)
			VALUES(?,?,?,?,?,?,'',?,?)`, ref.ID, nullIfEmpty(ref.ProviderID), ref.Revision, string(raw), ref.Name, ref.Environment, secretEnabled(ref.Enabled), envelope)
	} else {
		if seal != nil {
			action = "replace_value"
		}
		result, err = tx.ExecContext(ctx, `UPDATE secret_references SET provider_id=?,revision=?,document=?,name=?,environment_id=?,enabled=?,envelope=?
			WHERE id=? AND revision=?`, nullIfEmpty(ref.ProviderID), ref.Revision, string(raw), ref.Name, ref.Environment, secretEnabled(ref.Enabled), envelope, ref.ID, prior)
	}
	return ref, finishSecretMutation(ctx, tx, actor, result, err, action, "secret_reference", ref.ID, ref.Revision)
}
