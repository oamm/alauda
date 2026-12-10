package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/company/service-registry/internal/secrets"
	"github.com/google/uuid"
)

type providerDocument struct {
	secrets.Provider
	Ciphertext          string     `json:"credentialEnvelope,omitempty"`
	CredentialRevision  int64      `json:"credentialRevision,omitempty"`
	CredentialUpdatedAt *time.Time `json:"credentialUpdatedAt,omitempty"`
	CredentialUpdatedBy string     `json:"credentialUpdatedBy,omitempty"`
}

// Backfill only mapping metadata. Do not rewrite approvals, revisions, ciphertext or audit history.
func migrateSecretMappings(ctx context.Context, tx *Tx) error {
	last := ""
	for {
		var id, raw, environment string
		err := tx.QueryRowContext(ctx, "SELECT id,document,environment_id FROM secret_providers WHERE id>? ORDER BY id LIMIT 1", last).Scan(&id, &raw, &environment)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		last = id
		var p secrets.Provider
		if err = json.Unmarshal([]byte(raw), &p); err != nil {
			return err
		}
		remote, err := legacyRemoteEnvironment(ctx, tx, id, environment, p.ProviderEnvironment)
		if err != nil {
			return err
		}
		var doc map[string]json.RawMessage
		if err = json.Unmarshal([]byte(raw), &doc); err != nil {
			return err
		}
		doc["environmentMappings"], err = json.Marshal([]secrets.EnvironmentMapping{{Environment: environment, Remote: remote}})
		if err != nil {
			return err
		}
		updated, err := json.Marshal(doc)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE secret_providers SET document=? WHERE id=?", string(updated), id); err != nil {
			return err
		}
	}
}

// A legacy deployment profile could leave the remote environment to its references.
func legacyRemoteEnvironment(ctx context.Context, tx *Tx, providerID, environment, remote string) (string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT document FROM secret_references WHERE provider_id=?", providerID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var ref secrets.Reference
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return "", err
		}
		if err := json.Unmarshal([]byte(raw), &ref); err != nil {
			return "", err
		}
		if ref.Destination.Environment != environment || ref.ProviderEnvironment == "" || remote != "" && ref.ProviderEnvironment != remote {
			return "", fmt.Errorf("provider %s has conflicting reference environments: separate the affected references into independent providers before upgrading", providerID)
		}
		remote = ref.ProviderEnvironment
	}
	return remote, rows.Err()
}

func encodeProvider(p secrets.Provider) string {
	// Old Core versions can read single-environment documents. A shared provider has no scalar scope.
	if len(p.Mappings) > 1 {
		p.Environment, p.ProviderEnvironment = "", ""
	}
	raw, _ := json.Marshal(providerDocument{p, p.CredentialEnvelope, p.CredentialRevision, p.CredentialUpdatedAt, p.CredentialUpdatedBy})
	return string(raw)
}

func decodeProvider(raw string, out *secrets.Provider) error {
	var document providerDocument
	if err := json.Unmarshal([]byte(raw), &document); err != nil {
		return err
	}
	*out = document.Provider
	out.NormalizeMappings()
	out.CredentialEnvelope = document.Ciphertext
	out.CredentialRevision = document.CredentialRevision
	out.CredentialUpdatedAt = document.CredentialUpdatedAt
	out.CredentialUpdatedBy = document.CredentialUpdatedBy
	return nil
}

func (d *Database) SecretProvider(ctx context.Context, id string) (secrets.Provider, error) {
	var p secrets.Provider
	var raw, status string
	var at, success sql.NullString
	err := d.QueryRow(ctx, `SELECT document,verified_at,verification,(SELECT MAX(timestamp) FROM audit_logs WHERE resource_type='secret_provider' AND resource_id=p.id AND action='secret_provider.verify.Connected') FROM secret_providers p WHERE id=?`, id).Scan(&raw, &at, &status, &success)
	if err == nil {
		err = decodeProvider(raw, &p)
		p.Verification = status
		if success.Valid {
			t, err := time.Parse(time.RFC3339Nano, success.String)
			if err == nil {
				p.LastSuccess = &t
			}
		}
		if at.Valid {
			t, _ := time.Parse(time.RFC3339Nano, at.String)
			p.VerifiedAt = &t
			if status == "Connected" {
				p.LastSuccess = p.VerifiedAt
			}
		}
	}
	return p, err
}
func (d *Database) SecretEntry(ctx context.Context, id string, groups ...string) (secrets.Entry, error) {
	var e secrets.Entry
	var p sql.NullString
	var raw string
	if err := d.QueryRow(ctx, "SELECT p.document,r.document,r.envelope,r.cache_revision FROM secret_references r LEFT JOIN secret_providers p ON r.provider_id=p.id WHERE r.id=?", id).Scan(&p, &raw, &e.Envelope, &e.CacheRevision); err != nil {
		return e, err
	}
	if p.Valid {
		if err := decodeProvider(p.String, &e.Provider); err != nil {
			return e, err
		}
	}
	if err := json.Unmarshal([]byte(raw), &e.Reference); err != nil {
		return e, err
	}
	e.Reference.GroupID, e.Reference.Alias, e.Reference.MappingID = "", "", ""
	if len(groups) > 1 && groups[1] != "" && groups[0] == "" {
		return e, ErrAdminInvalid
	}
	if len(groups) > 0 && groups[0] != "" {
		mappingID := id
		if len(groups) > 1 && groups[1] != "" {
			mappingID = groups[1]
		}
		var active int
		var scope, scopeJSON string
		if err := d.QueryRow(ctx, "SELECT g.enabled,g.environment_id,g.environment_ids,m.alias,g.revision FROM secret_group_members m JOIN secret_groups g ON g.id=m.group_id WHERE m.group_id=? AND m.secret_id=? AND m.mapping_id=?", groups[0], id, mappingID).Scan(&active, &scope, &scopeJSON, &e.Reference.Alias, &e.GroupRevision); err != nil {
			return e, err
		}
		e.Reference.GroupID, e.Reference.MappingID = groups[0], mappingID
		e.GroupEnvironment = scope
		if err := json.Unmarshal([]byte(scopeJSON), &e.GroupEnvironmentIDs); err != nil {
			return e, err
		}
		e.Reference.Enabled = e.Reference.Enabled && active != 0
	} else if !e.Reference.Reusable {
		var disabled bool
		if err := d.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM secret_group_members m JOIN secret_groups g ON g.id=m.group_id WHERE m.secret_id=? AND g.enabled<1)", id).Scan(&disabled); err != nil {
			return e, err
		}
		e.Reference.Enabled = e.Reference.Enabled && !disabled
	}
	e.Provider.ExecutionEnvironment = e.Reference.Destination.Environment
	return e, nil
}
func (d *Database) SecretBinding(ctx context.Context, id string) (secrets.Binding, error) {
	var b secrets.Binding
	var raw, updated string
	var group, usernameGroup, credentialMapping, usernameMapping sql.NullString
	err := d.QueryRow(ctx, "SELECT b.document,h.updated_at,b.group_id,b.username_group_id,b.credential_mapping_id,b.username_mapping_id FROM health_secret_bindings b JOIN health_checks h ON h.id=b.check_id WHERE b.check_id=? AND h.deleted_at IS NULL", id).Scan(&raw, &updated, &group, &usernameGroup, &credentialMapping, &usernameMapping)
	if errors.Is(err, sql.ErrNoRows) {
		return b, nil
	}
	if err != nil {
		return b, err
	}
	if err = json.Unmarshal([]byte(raw), &b); err != nil {
		return b, err
	}
	b.GroupID, b.UsernameGroupID = group.String, usernameGroup.String
	b.CredentialMappingID, b.UsernameMappingID = credentialMapping.String, usernameMapping.String
	if b.Updated != updated {
		return b, secrets.Code("SecretBindingRevisionMismatch")
	}
	return b, nil
}
func secretEnabled(v bool) int {
	if v {
		return 1
	}
	return 0
}

// secretScopeMatch adds the secondary environments to the indexed legacy scalar.
func secretScopeMatch(provider, column string, document bool) string {
	if provider == "postgres" {
		expr := column + "::jsonb"
		if document {
			expr += "->'environmentIds'"
		}
		return "EXISTS (SELECT 1 FROM jsonb_array_elements_text(CASE WHEN jsonb_typeof(" + expr + ")='array' THEN " + expr + " ELSE '[]'::jsonb END) AS member(value) WHERE member.value=?)"
	}
	expr := column
	if document {
		expr += ",'$.environmentIds'"
	}
	return "EXISTS (SELECT 1 FROM json_each(" + expr + ") AS member WHERE member.value=?)"
}

func (d *Database) CandidateSecretEntries(ctx context.Context, environment, service string) ([]secrets.Entry, error) {
	rows, err := d.Query(ctx, "SELECT id FROM secret_references WHERE enabled>0 AND (environment_id='' OR environment_id=? OR "+secretScopeMatch(d.provider, "document", true)+") AND (service_id='' OR service_id=?) ORDER BY name,id", environment, environment, service)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	out := []secrets.Entry{}
	for _, id := range ids {
		e, err := d.SecretEntry(ctx, id)
		if err != nil {
			return nil, err
		}
		_, mapped := e.Provider.Mapping(environment)
		if e.Reference.Enabled && e.AllowsEnvironment(environment) && (e.Reference.Source == "Local" || e.Provider.Enabled && mapped) && (e.Reference.Reusable || e.Reference.Destination.Environment == environment && e.Reference.Destination.Service == service) {
			out = append(out, e)
		}
	}
	return out, nil
}

func (d *Database) SecretIDs(ctx context.Context, refs bool, offset, limit int, search, environment, status, provider string, sources ...string) ([]string, error) {
	q := "SELECT id FROM secret_providers WHERE 1=1"
	if refs {
		q = "SELECT id FROM secret_references WHERE 1=1"
	}
	var args []any
	if search != "" {
		term := "%" + search + "%"
		if refs {
			q += " AND (LOWER(name) LIKE LOWER(?) OR EXISTS (SELECT 1 FROM secret_providers p WHERE p.id=secret_references.provider_id AND LOWER(p.name) LIKE LOWER(?)))"
			args = append(args, term, term)
		} else {
			q += " AND LOWER(name) LIKE LOWER(?)"
			args = append(args, term)
		}
	}
	if environment != "" {
		switch {
		case refs:
			q += " AND (environment_id=? OR environment_id='' OR " + secretScopeMatch(d.provider, "document", true) + ")"
			args = append(args, environment)
		case d.provider == "postgres":
			q += " AND EXISTS (SELECT 1 FROM jsonb_array_elements(document::jsonb->'environmentMappings') m WHERE m->>'environmentId'=?)"
		default:
			q += " AND EXISTS (SELECT 1 FROM json_each(document,'$.environmentMappings') m WHERE json_extract(m.value,'$.environmentId')=?)"
		}
		args = append(args, environment)
	}
	if status != "" {
		q += " AND enabled=?"
		args = append(args, secretEnabled(status == "Enabled"))
	}
	if provider != "" && refs {
		q += " AND provider_id=?"
		args = append(args, provider)
	}
	if refs && len(sources) > 0 {
		switch sources[0] {
		case "Local":
			q += " AND provider_id IS NULL"
		case "External":
			q += " AND provider_id IS NOT NULL"
		}
	}
	q += " ORDER BY name,id LIMIT ? OFFSET ?"
	args = append(args, limit, offset)
	rows, err := d.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
func (d *Database) SecretUsages(ctx context.Context, id string) ([]string, error) {
	rows, err := d.Query(ctx, "SELECT check_id FROM health_secret_bindings WHERE credential_id=? OR username_id=? ORDER BY check_id", id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
func (d *Database) SaveSecretProvider(ctx context.Context, actor AdminActor, p secrets.Provider, profile secrets.Profile, remove bool) (secrets.Provider, error) {
	return d.SaveSecretProviderWithCredentials(ctx, actor, p, profile, remove, nil)
}

func (d *Database) SaveSecretProviderWithCredentials(ctx context.Context, actor AdminActor, p secrets.Provider, profile secrets.Profile, remove bool, seal func(secrets.Provider) (string, error)) (secrets.Provider, error) {
	legacyInput := p.Mappings == nil
	p.NormalizeMappings()
	if !remove && !p.Valid(profile) {
		if p.ID == "" || p.Enabled {
			return p, ErrAdminInvalid
		}
		existing, err := d.SecretProvider(ctx, p.ID)
		if err != nil || existing.Revision != p.Revision || !legacyInput && !slices.Equal(existing.Mappings, p.Mappings) {
			return p, ErrAdminConflict
		}
		existing.Enabled = false
		p = existing
	}
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	if !remove && seal != nil {
		if err := requireCredentialRegistration(ctx, tx); err != nil {
			return p, err
		}
	}
	if !remove {
		if p.Valid(profile) {
			p.Type, p.Method = profile.Type, profile.Method
		}
		p.Lifecycle, err = secretLifecycle(ctx, tx, actor, p.ID, false)
		if err != nil {
			return p, err
		}
	}
	prior := p.Revision
	p.Revision++
	p.VerifiedAt = nil
	p.LastSuccess = nil
	p.ReferenceCount = 0
	p.Verification = ""
	create := !remove && p.ID == "" && prior == 0
	if create {
		p.ID = uuid.NewString()
	}
	var previous secrets.Provider
	var verifiedAt any
	if !remove && !create {
		if _, err := tx.ExecContext(ctx, "UPDATE secret_providers SET revision=revision WHERE id=? AND revision=?", p.ID, prior); err != nil {
			return p, err
		}
		var raw, verification string
		var at sql.NullString
		if err := tx.QueryRowContext(ctx, "SELECT document,verification,verified_at FROM secret_providers WHERE id=? AND revision=?", p.ID, prior).Scan(&raw, &verification, &at); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				err = ErrAdminConflict
			}
			return p, err
		}
		if err := decodeProvider(raw, &previous); err != nil {
			return p, err
		}
		if legacyInput && len(previous.Mappings) > 1 || previous.Path != "/" && p.Path != previous.Path && !strings.HasPrefix(p.Path, previous.Path+"/") {
			return p, ErrAdminConflict
		}
		if !slices.Equal(previous.Mappings, p.Mappings) || previous.Path != p.Path || previous.Project != p.Project {
			if err := validateProviderReferences(ctx, tx, p); err != nil {
				return p, err
			}
		}
		p.CredentialRevision, p.CredentialUpdatedAt, p.CredentialUpdatedBy = previous.CredentialRevision, previous.CredentialUpdatedAt, previous.CredentialUpdatedBy
		if p.CredentialSource == previous.CredentialSource && p.Profile == previous.Profile && secrets.CredentialContext(p, profile) == secrets.CredentialContext(previous, profile) && p.CredentialEnvelope == previous.CredentialEnvelope {
			p.Verification = verification
			if at.Valid {
				verifiedAt = at.String
				t, err := time.Parse(time.RFC3339Nano, at.String)
				if err == nil {
					p.VerifiedAt = &t
				}
			}
		}
	}
	action := "update"
	if !remove && seal != nil {
		p.CredentialEnvelope, err = seal(p)
		if err != nil {
			return p, err
		}
		updateCredentialMetadata(&p, actor)
		p.Verification = p.CredentialVerification
		p.VerifiedAt = nil
		verifiedAt = nil
		if p.Verification != "" {
			p.VerifiedAt = p.CredentialUpdatedAt
			verifiedAt = p.VerifiedAt.Format(time.RFC3339Nano)
		}
		action = "credentials.register"
		if previous.CredentialEnvelope != "" {
			action = "credentials.replace"
		}
	} else if !remove && !create && previous.CredentialSource != p.CredentialSource {
		p.CredentialEnvelope = ""
		updateCredentialMetadata(&p, actor)
		action = "credentials.source_change"
	}
	if !remove && p.Enabled && profile.Direct && p.CredentialEnvelope == "" {
		return p, ErrAdminInvalid
	}
	raw := encodeProvider(p)
	var result sql.Result
	switch {
	case remove:
		action = "delete"
		result, err = tx.ExecContext(ctx, "DELETE FROM secret_providers WHERE id=? AND revision=? AND NOT EXISTS (SELECT 1 FROM secret_references WHERE provider_id=?)", p.ID, prior, p.ID)
	case create:
		if seal == nil {
			action = "create"
		}
		result, err = tx.ExecContext(ctx, "INSERT INTO secret_providers(id,revision,document,name,environment_id,enabled,verification,verified_at) VALUES(?,?,?,?,?,?,?,?)", p.ID, p.Revision, raw, p.Name, p.Environment, secretEnabled(p.Enabled), p.Verification, verifiedAt)
	default:
		result, err = tx.ExecContext(ctx, "UPDATE secret_providers SET document=?,revision=?,name=?,environment_id=?,enabled=?,verification=?,verified_at=? WHERE id=? AND revision=?", raw, p.Revision, p.Name, p.Environment, secretEnabled(p.Enabled), p.Verification, verifiedAt, p.ID, prior)
	}
	return p, finishSecretMutation(ctx, tx, actor, result, err, action, "secret_provider", p.ID, p.Revision)
}

func validateProviderReferences(ctx context.Context, tx *Tx, p secrets.Provider) error {
	rows, err := tx.QueryContext(ctx, "SELECT document FROM secret_references WHERE provider_id=?", p.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var doc string
		var ref secrets.Reference
		if err = rows.Scan(&doc); err == nil {
			err = json.Unmarshal([]byte(doc), &ref)
		}
		if err != nil {
			return err
		}
		if ref.Reusable {
			for _, id := range ref.Scope() {
				if _, mapped := p.Mapping(id); !mapped {
					return fmt.Errorf("%w: a registered secret requires this environment mapping", ErrAdminConflict)
				}
			}
			if !secrets.ValidLocation(ref.Path, ref.Key) || !(p.Path == "/" || p.Path == ref.Path || strings.HasPrefix(ref.Path, p.Path+"/")) {
				return ErrAdminConflict
			}
			continue
		}
		if !ref.Valid(p) {
			return fmt.Errorf("%w: a secret reference uses this project, environment mapping or path. Review dependent references before changing the provider", ErrAdminConflict)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	groups, err := tx.QueryContext(ctx, `SELECT DISTINCT g.environment_id,g.environment_ids FROM secret_groups g
  JOIN secret_group_members m ON m.group_id=g.id JOIN secret_references r ON r.id=m.secret_id WHERE r.provider_id=?`, p.ID)
	if err != nil {
		return err
	}
	defer groups.Close()
	for groups.Next() {
		var environment, raw string
		var ids []string
		if err := groups.Scan(&environment, &raw); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(raw), &ids); err != nil {
			return err
		}
		for _, id := range secrets.ScopedEnvironmentIDs(environment, ids) {
			if _, mapped := p.Mapping(id); !mapped {
				return fmt.Errorf("%w: a secret group requires this environment mapping", ErrAdminConflict)
			}
		}
	}
	return groups.Err()
}

func updateCredentialMetadata(p *secrets.Provider, actor AdminActor) {
	now := time.Now().UTC()
	p.CredentialRevision++
	p.CredentialUpdatedAt = &now
	p.CredentialUpdatedBy = actor.Name
}

func (d *Database) RemoveProviderCredentials(ctx context.Context, actor AdminActor, id string, revision int64) (secrets.Provider, error) {
	p, err := d.SecretProvider(ctx, id)
	if err != nil {
		return p, err
	}
	if p.Revision != revision {
		return p, ErrAdminConflict
	}
	if p.Enabled || p.CredentialSource != "Direct" || p.CredentialEnvelope == "" {
		return p, ErrAdminInvalid
	}
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	p.Revision++
	p.CredentialEnvelope, p.Verification = "", ""
	p.VerifiedAt, p.LastSuccess = nil, nil
	updateCredentialMetadata(&p, actor)
	res, err := tx.ExecContext(ctx, "UPDATE secret_providers SET document=?,revision=?,verification='',verified_at=NULL WHERE id=? AND revision=? AND enabled=?", encodeProvider(p), p.Revision, id, revision, secretEnabled(false))
	return p, finishSecretMutation(ctx, tx, actor, res, err, "credentials.remove", "secret_provider", id, p.Revision)
}
func (d *Database) SaveSecretReference(ctx context.Context, actor AdminActor, r secrets.Reference, profile secrets.Profile, action string) (secrets.Reference, error) {
	if !secrets.ValidCacheTTL(r.CacheTTLSeconds) {
		return r, ErrAdminInvalid
	}
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return r, err
	}
	defer tx.Rollback()
	prior := r.Revision
	var result sql.Result
	if action == "delete" {
		result, err = tx.ExecContext(ctx, "DELETE FROM secret_references WHERE id=? AND revision=? AND NOT EXISTS (SELECT 1 FROM health_secret_bindings WHERE credential_id=? OR username_id=?) AND NOT EXISTS (SELECT 1 FROM secret_group_members WHERE secret_id=?)", r.ID, prior, r.ID, r.ID, r.ID)
	} else {
		if action == "approve" {
			var raw string
			if err = tx.QueryRowContext(ctx, "SELECT document FROM secret_references WHERE id=? AND revision=?", r.ID, prior).Scan(&raw); err != nil {
				return r, err
			}
			if err = json.Unmarshal([]byte(raw), &r); err != nil {
				return r, err
			}
		}
		var p secrets.Provider
		var raw string
		if _, err = tx.ExecContext(ctx, "UPDATE secret_providers SET revision=revision WHERE id=?", r.ProviderID); err != nil {
			return r, err
		}
		if err = tx.QueryRowContext(ctx, "SELECT document FROM secret_providers WHERE id=?", r.ProviderID).Scan(&raw); err != nil {
			return r, err
		}
		if err = decodeProvider(raw, &p); err != nil {
			return r, err
		}
		if r.Project == "" {
			r.Project = p.Project
		}
		if r.ProviderEnvironment == "" {
			r.ProviderEnvironment, _ = p.Mapping(r.Destination.Environment)
		}
		if !profile.AllowsPath(r.Path) || !r.Valid(p) || !p.Valid(profile) || !profile.AllowsProviderEnvironment(r.ProviderEnvironment) || !p.Enabled && (r.Enabled || prior == 0) {
			return r, ErrAdminInvalid
		}
		if err = validateNetworkScope(ctx, tx, r.Destination.Environment, r.Destination.Service); err != nil {
			return r, err
		}
		r.Lifecycle, err = secretLifecycle(ctx, tx, actor, r.ID, true)
		if err != nil {
			return r, err
		}
		r.Revision++
		r.UsedBy = 0
		r.Approval = ""
		if action == "approve" {
			if !r.Enabled || !p.Enabled {
				return r, ErrAdminInvalid
			}
			r.Approval = (secrets.Entry{Provider: p, Reference: r}).Stamp(profile)
			if (secrets.Entry{Provider: p, Reference: r}).Authorize(profile, r.Destination) != nil {
				return r, ErrAdminInvalid
			}
		}
		if r.ID == "" && prior == 0 {
			r.ID = uuid.NewString()
			action = "create"
			b, _ := json.Marshal(r)
			result, err = tx.ExecContext(ctx, "INSERT INTO secret_references(id,provider_id,revision,document,name,environment_id,service_id,enabled) VALUES(?,?,?,?,?,?,?,?)", r.ID, r.ProviderID, r.Revision, string(b), r.Name, r.Destination.Environment, r.Destination.Service, secretEnabled(r.Enabled))
		} else {
			b, _ := json.Marshal(r)
			result, err = tx.ExecContext(ctx, "UPDATE secret_references SET provider_id=?,revision=?,document=?,name=?,environment_id=?,service_id=?,enabled=? WHERE id=? AND revision=?", r.ProviderID, r.Revision, string(b), r.Name, r.Destination.Environment, r.Destination.Service, secretEnabled(r.Enabled), r.ID, prior)
		}
	}
	return r, finishSecretMutation(ctx, tx, actor, result, err, action, "secret_reference", r.ID, prior+1)
}
func finishSecretMutation(ctx context.Context, tx *Tx, actor AdminActor, res sql.Result, err error, action, kind, id string, revision any) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrAdminConflict
	}
	status := "success"
	if strings.HasPrefix(action, "verify.") && action != "verify.Connected" && action != "verify.Connectivity verified" {
		status = "failure"
	}
	if err = adminAudit(ctx, tx, actor, kind+"."+action, kind, id, "Credential access metadata changed.", status, nil, map[string]any{"revision": revision}); err != nil {
		return err
	}
	return tx.Commit()
}
func (d *Database) VerifySecretProvider(ctx context.Context, actor AdminActor, p secrets.Provider, status string) error {
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "UPDATE secret_providers SET verified_at=?,verification=? WHERE id=? AND revision=?", time.Now().UTC().Format(time.RFC3339Nano), status, p.ID, p.Revision)
	return finishSecretMutation(ctx, tx, actor, res, err, "verify."+status, "secret_provider", p.ID, p.Revision)
}
func (d *Database) SaveSecretBinding(ctx context.Context, actor AdminActor, b secrets.Binding, previous string, remove bool) error {
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := lockCheckSource(ctx, tx, b.CheckID); err != nil {
		return err
	}
	var res sql.Result
	expectedUpdated := b.Updated
	if err = tx.QueryRowContext(ctx, "SELECT updated_at FROM health_checks WHERE id=? AND deleted_at IS NULL", b.CheckID).Scan(&b.Updated); err != nil {
		return err
	}
	if !remove && expectedUpdated != "" && expectedUpdated != b.Updated {
		return ErrAdminConflict
	}
	rawBefore := ""
	var old secrets.Binding
	err = tx.QueryRowContext(ctx, "SELECT document FROM health_secret_bindings WHERE check_id=?", b.CheckID).Scan(&rawBefore)
	if err == nil {
		if err = json.Unmarshal([]byte(rawBefore), &old); err != nil {
			return err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if previous != old.Revision {
		return ErrAdminConflict
	}
	if !remove && b.Destination.Environment != "" {
		// Hold the same rows that scope edits lock before checking dependencies.
		// Validation during execution still uses the current authorized target.
		for _, group := range []string{b.GroupID, b.UsernameGroupID} {
			if group == "" {
				continue
			}
			if _, err := tx.ExecContext(ctx, "UPDATE secret_groups SET revision=revision WHERE id=?", group); err != nil {
				return err
			}
			var scope, raw string
			var ids []string
			if err := tx.QueryRowContext(ctx, "SELECT environment_id,environment_ids FROM secret_groups WHERE id=?", group).Scan(&scope, &raw); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(raw), &ids); err != nil {
				return err
			}
			if !secrets.ScopeAllows(secrets.ScopedEnvironmentIDs(scope, ids), b.Destination.Environment) {
				return ErrAdminConflict
			}
		}
		for _, id := range []string{b.CredentialID, b.UsernameID} {
			if id == "" {
				continue
			}
			if _, err := tx.ExecContext(ctx, "UPDATE secret_references SET revision=revision WHERE id=?", id); err != nil {
				return err
			}
			var raw string
			var ref secrets.Reference
			if err := tx.QueryRowContext(ctx, "SELECT document FROM secret_references WHERE id=?", id).Scan(&raw); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(raw), &ref); err != nil {
				return err
			}
			if !secrets.ScopeAllows(ref.Scope(), b.Destination.Environment) {
				return ErrAdminConflict
			}
		}
	}
	if b.GroupID != "" && b.CredentialMappingID == "" {
		b.CredentialMappingID = b.CredentialID
	}
	if b.UsernameGroupID != "" && b.UsernameMappingID == "" {
		b.UsernameMappingID = b.UsernameID
	}
	b.Revision = uuid.NewString()
	raw, _ := json.Marshal(b)
	switch {
	case remove:
		res, err = tx.ExecContext(ctx, "DELETE FROM health_secret_bindings WHERE check_id=? AND document=?", b.CheckID, rawBefore)
	case previous == "":
		res, err = tx.ExecContext(ctx, "INSERT INTO health_secret_bindings(check_id,credential_id,username_id,group_id,username_group_id,credential_mapping_id,username_mapping_id,document) VALUES(?,?,?,?,?,?,?,?)", b.CheckID, b.CredentialID, nullIfEmpty(b.UsernameID), nullIfEmpty(b.GroupID), nullIfEmpty(b.UsernameGroupID), nullIfEmpty(b.CredentialMappingID), nullIfEmpty(b.UsernameMappingID), string(raw))
	default:
		res, err = tx.ExecContext(ctx, "UPDATE health_secret_bindings SET credential_id=?,username_id=?,group_id=?,username_group_id=?,credential_mapping_id=?,username_mapping_id=?,document=? WHERE check_id=? AND document=?", b.CredentialID, nullIfEmpty(b.UsernameID), nullIfEmpty(b.GroupID), nullIfEmpty(b.UsernameGroupID), nullIfEmpty(b.CredentialMappingID), nullIfEmpty(b.UsernameMappingID), string(raw), b.CheckID, rawBefore)
	}
	return finishSecretMutation(ctx, tx, actor, res, err, "bind", "health_check", b.CheckID, b.Revision)
}
func (d *Database) SecretEvent(ctx context.Context, e secrets.Event) error {
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	status := "success"
	if e.Outcome != "Passed" && e.Outcome != "Attempted" && e.Outcome != "ProviderAuthenticationNotVerified" && e.Outcome != "Retrieved" && e.Outcome != "Available" {
		status = "denied"
	}
	description := "Authenticated monitoring."
	if e.Action == "secret.group.verify" {
		description = "Secret reference retrieval verification."
	}
	if err = adminAudit(ctx, tx, AdminActor{Name: e.Actor, CorrelationID: e.ExecutionID}, e.Action, "secret_access", e.Reference, description, status, nil, e); err != nil {
		return err
	}
	return tx.Commit()
}
