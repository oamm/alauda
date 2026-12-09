package storage

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/company/service-registry/internal/secrets"
)

const credentialPolicyKey = "provider_credential_policy"
const automaticCustodyKey = "provider_automatic_key"
const encryptedProviderFilter = `%"credentialEnvelope":%`

type CredentialPolicy struct {
	AllowRegistration bool  `json:"allowRegistration"`
	Revision          int64 `json:"revision"`
}

func readCredentialPolicy(ctx context.Context, query statusRowReader) (CredentialPolicy, error) {
	var policy CredentialPolicy
	var document string
	var revision int64
	if err := query(ctx, "SELECT document,revision FROM application_settings WHERE setting_key=?", credentialPolicyKey).Scan(&document, &revision); err != nil {
		return policy, err
	}
	err := json.Unmarshal([]byte(document), &policy)
	policy.Revision = revision
	return policy, err
}

func (d *Database) CredentialPolicy(ctx context.Context) (CredentialPolicy, error) {
	return readCredentialPolicy(ctx, d.QueryRow)
}

func (d *Database) SetCredentialPolicy(ctx context.Context, actor AdminActor, policy CredentialPolicy) (CredentialPolicy, error) {
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return policy, err
	}
	defer tx.Rollback()
	before, err := readCredentialPolicy(ctx, tx.QueryRowContext)
	if err != nil {
		return policy, err
	}
	if before.Revision != policy.Revision {
		return policy, ErrAdminConflict
	}
	raw, _ := json.Marshal(policy)
	result, err := tx.ExecContext(ctx, "UPDATE application_settings SET document=?,revision=revision+1 WHERE setting_key=? AND revision=?", string(raw), credentialPolicyKey, policy.Revision)
	if err != nil {
		return policy, err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return policy, errors.Join(ErrAdminConflict, err)
	}
	policy.Revision++
	if err := adminAudit(ctx, tx, actor, "secret_provider.credential_policy.update", "application_setting", credentialPolicyKey,
		"Provider credential registration changed", "success", before, policy); err != nil {
		return policy, err
	}
	return policy, tx.Commit()
}

func requireCredentialRegistration(ctx context.Context, tx *Tx) error {
	if _, err := tx.ExecContext(ctx, "UPDATE application_settings SET revision=revision WHERE setting_key=?", credentialPolicyKey); err != nil {
		return err
	}
	policy, err := readCredentialPolicy(ctx, tx.QueryRowContext)
	if err != nil {
		return err
	}
	if !policy.AllowRegistration {
		return ErrAdminPermission
	}
	return nil
}

// OpenAutomaticProviderKey serializes initialization with other Core replicas via
// the database. The marker is a safe key identifier, never key material.
func (d *Database) OpenAutomaticProviderKey(ctx context.Context, path string, initialize bool) (*secrets.Custody, error) {
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE application_settings SET revision=revision WHERE setting_key=?", automaticCustodyKey); err != nil {
		return nil, err
	}
	var raw, marker string
	if err := tx.QueryRowContext(ctx, "SELECT document FROM application_settings WHERE setting_key=?", automaticCustodyKey).Scan(&raw); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(raw), &marker); err != nil {
		return nil, err
	}
	var encrypted bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM secret_providers WHERE document LIKE ?) OR EXISTS(SELECT 1 FROM health_checks WHERE direct_credential_envelope<>'') OR EXISTS(SELECT 1 FROM secret_references WHERE envelope<>'')", encryptedProviderFilter).Scan(&encrypted); err != nil {
		return nil, err
	}
	key, err := secrets.AutomaticCustody(path, initialize && !encrypted && marker == "")
	if err != nil {
		return nil, err
	}
	if marker != "" && key.KeyVersion() != marker {
		return nil, secrets.ErrCustodyKeyInvalid
	}
	if marker == "" {
		value, _ := json.Marshal(key.KeyVersion())
		if _, err := tx.ExecContext(ctx, "UPDATE application_settings SET document=?,revision=revision+1 WHERE setting_key=?", string(value), automaticCustodyKey); err != nil {
			return nil, err
		}
	}
	return key, tx.Commit()
}

func (d *Database) ProviderCustodyInventory(ctx context.Context, key *secrets.Custody) (count, unavailable, previous int, err error) {
	rows, err := d.Query(ctx, "SELECT document FROM secret_providers WHERE document LIKE ?", encryptedProviderFilter)
	if err != nil {
		return 0, 0, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var document string
		var provider secrets.Provider
		if err := rows.Scan(&document); err != nil {
			return 0, 0, 0, err
		}
		if err := decodeProvider(document, &provider); err != nil {
			return 0, 0, 0, err
		}
		if provider.CredentialEnvelope == "" {
			continue
		}
		count++
		if !key.CanRead(provider.CredentialEnvelope) {
			unavailable++
		} else if secrets.CredentialKeyVersion(provider.CredentialEnvelope) != key.KeyVersion() {
			previous++
		}
	}
	return count, unavailable, previous, rows.Err()
}
