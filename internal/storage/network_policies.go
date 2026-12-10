package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/company/service-registry/internal/health"
	"github.com/google/uuid"
)

var (
	ErrAdminConflict   = errors.New("The configuration changed. Reload and try again.")
	ErrAdminProtected  = errors.New("This system-managed configuration is protected.")
	ErrAdminPermission = errors.New("This operation requires additional administrative permission.")
	ErrAdminInvalid    = errors.New("The administration request is invalid.")
)

type AdminActor struct {
	Name          string
	ID            string
	CorrelationID string
}

func adminAudit(ctx context.Context, tx *Tx, actor AdminActor, action, resource, id, reason, status string, before, after any) error {
	changes, err := json.Marshal(map[string]any{"before": before, "after": after})
	if err != nil {
		return err
	}
	if actor.CorrelationID == "" {
		actor.CorrelationID = uuid.NewString()
	}
	metadata, _ := json.Marshal(map[string]string{"correlationId": actor.CorrelationID})
	var environmentID any
	if resource == "environment" {
		environmentID = id
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO audit_logs(id,timestamp,actor,actor_id,action,resource_type,resource_id,changes,change_description,status,metadata,environment_id)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, uuid.NewString(), time.Now().UTC().Format(time.RFC3339Nano), actor.Name, nullIfEmptyAudit(actor.ID), action, resource, id, string(changes), reason, status, string(metadata), environmentID)
	return err
}

func (d *Database) NetworkPolicy(ctx context.Context) (health.PolicySnapshot, error) {
	return readNetworkPolicy(ctx, d.QueryContext)
}

func readNetworkPolicy(ctx context.Context, query func(context.Context, string, ...any) (*sql.Rows, error)) (health.PolicySnapshot, error) {
	rows, err := query(ctx, `SELECT p.version,p.deployment_fingerprint,p.default_action,p.authorization_document,r.policy_document FROM network_policy_revision p LEFT JOIN network_policy_rules r ON 1=1 WHERE p.id=1 ORDER BY r.id`)
	if err != nil {
		return health.PolicySnapshot{}, err
	}
	defer rows.Close()
	var out health.PolicySnapshot
	for rows.Next() {
		var version int64
		var raw sql.NullString
		var authorization string
		if err = rows.Scan(&version, &out.DeploymentFingerprint, &out.DefaultAction, &authorization, &raw); err != nil {
			return out, err
		}
		out.Version = strconv.FormatInt(version, 10)
		if authorization != "" {
			var a health.NetworkAuthorization
			if err = json.Unmarshal([]byte(authorization), &a); err != nil {
				return out, err
			}
			out.Authorization = &a
		}
		if raw.Valid {
			var rule health.NetworkRule
			if err = json.Unmarshal([]byte(raw.String), &rule); err != nil {
				return out, err
			}
			out.Rules = append(out.Rules, rule)
		}
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	if out.Version == "" {
		return out, errors.New("missing network policy revision")
	}
	return out, nil
}

func (d *Database) RecordNetworkDeployment(ctx context.Context, fingerprint string, rules []health.NetworkRule, bootstrap ...health.NetworkBootstrap) error {
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// All publication of the effective snapshot uses this one revision lock.
	if _, err = tx.ExecContext(ctx, "UPDATE network_policy_revision SET version=version WHERE id=1"); err != nil {
		return err
	}
	changed := false
	if len(bootstrap) > 0 {
		changed, err = syncNetworkAuthorization(ctx, tx, bootstrap[0])
		if err != nil {
			return err
		}
	}
	var priorFingerprint string
	if err = tx.QueryRowContext(ctx, "SELECT deployment_fingerprint FROM network_policy_revision WHERE id=1").Scan(&priorFingerprint); err != nil {
		return err
	}
	if priorFingerprint == fingerprint && !changed {
		return tx.Commit()
	}
	if _, err = tx.ExecContext(ctx, "UPDATE network_policy_revision SET deployment_fingerprint=?,version=version+1 WHERE id=1", fingerprint); err != nil {
		return err
	}
	var previous sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT changes FROM audit_logs WHERE resource_type='network_policy' AND resource_id='deployment' AND action='deployment.sync' ORDER BY julianday(timestamp) DESC,id DESC LIMIT 1`).Scan(&previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var prior struct {
		After json.RawMessage `json:"after"`
	}
	if previous.Valid {
		if err = json.Unmarshal([]byte(previous.String), &prior); err != nil {
			return err
		}
	}
	// Older versions recorded the effective port boundary in deployment audits,
	// before the authorization document carried its explicit removal marker.
	if len(bootstrap) > 0 && priorFingerprint != "" && priorFingerprint != fingerprint && !bootstrap[0].OperatorPorts && !bootstrap[0].Deployment.PortsDeclared && !previouslyUnrestrictedPorts(prior.After) {
		return fmt.Errorf("%w Restore the previous health.allowedPorts or explicitly declare an empty port list after operator review.", ErrAdminProtected)
	}
	var after any = rules
	if len(bootstrap) > 0 {
		after = map[string]any{"rules": rules, "networkSecurity": bootstrap[0].Deployment}
	}
	if err = adminAudit(ctx, tx, AdminActor{Name: "system"}, "deployment.sync", "network_policy", "deployment", "Effective outbound deployment configuration changed.", "success", prior.After, after); err != nil {
		return err
	}
	return tx.Commit()
}

func previouslyUnrestrictedPorts(after json.RawMessage) bool {
	var published struct {
		Rules []health.NetworkRule `json:"rules"`
	}
	if err := json.Unmarshal(after, &published); err != nil {
		// Before management modes, deployment.sync stored the rule array directly.
		if err = json.Unmarshal(after, &published.Rules); err != nil {
			return false
		}
	}
	if published.Rules == nil {
		return false
	}
	for _, rule := range published.Rules {
		if rule.ID == "deployment:ports" {
			return false
		}
	}
	return true
}

func (d *Database) NetworkRule(ctx context.Context, id string) (health.NetworkRule, error) {
	var raw string
	var rule health.NetworkRule
	if err := d.QueryRow(ctx, "SELECT policy_document FROM network_policy_rules WHERE id=?", id).Scan(&raw); err != nil {
		return rule, err
	}
	err := json.Unmarshal([]byte(raw), &rule)
	return rule, err
}

func (d *Database) SaveNetworkRule(ctx context.Context, actor AdminActor, id string, rule health.NetworkRule, remove bool) (health.NetworkRule, error) {
	if err := health.NormalizeNetworkRule(&rule); err != nil && !remove {
		return rule, fmt.Errorf("%w %s", ErrAdminInvalid, err)
	}
	if id != "" && rule.Version < 1 {
		return rule, ErrAdminConflict
	}
	if id != "" && (len(id) > 64 || !validNetworkRuleID(id)) {
		return rule, ErrAdminProtected
	}
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return rule, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "UPDATE network_policy_revision SET version=version+1 WHERE id=1"); err != nil {
		return rule, err
	}
	var before *health.NetworkRule
	var after any
	rule.LegacyPublicOnly = false
	action := "create"
	now := time.Now().UTC()
	if id != "" {
		var raw string
		var version int64
		if err = tx.QueryRowContext(ctx, "SELECT version,policy_document FROM network_policy_rules WHERE id=?", id).Scan(&version, &raw); err != nil {
			return rule, err
		}
		if version != rule.Version {
			return rule, ErrAdminConflict
		}
		before = &health.NetworkRule{}
		if err = json.Unmarshal([]byte(raw), before); err != nil {
			return rule, err
		}
		rule.LegacyPublicOnly = before.LegacyPublicOnly
		action = "update"
		if rule.Enabled != before.Enabled {
			if rule.Enabled {
				action = "enable"
			} else {
				action = "disable"
			}
		}
		rule.CreatedAt, rule.CreatedBy, rule.Version = before.CreatedAt, before.CreatedBy, version+1
	} else {
		var count int
		if err = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM network_policy_rules").Scan(&count); err != nil {
			return rule, err
		}
		if count >= 1000 {
			return rule, fmt.Errorf("%w The limit is 1,000 custom rules.", ErrAdminInvalid)
		}
		id = uuid.NewString()
		rule.CreatedAt, rule.CreatedBy, rule.Version = now, actor.Name, 1
	}
	if remove {
		if len(rule.Justification) > 1000 {
			return rule, ErrAdminInvalid
		}
		action = "delete"
		_, err = tx.ExecContext(ctx, "DELETE FROM network_policy_rules WHERE id=?", id)
	} else {
		if err = validateNetworkRuleScope(ctx, tx, rule); err != nil {
			return rule, err
		}
		rule.ID, rule.Origin, rule.SystemManaged, rule.UpdatedAt, rule.UpdatedBy = id, "Custom", false, now, actor.Name
		raw, marshalErr := json.Marshal(rule)
		if marshalErr != nil {
			return rule, marshalErr
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO network_policy_rules(id,version,policy_document) VALUES(?,?,?)
 ON CONFLICT(id) DO UPDATE SET version=excluded.version,policy_document=excluded.policy_document`, id, rule.Version, string(raw))
		after = rule
	}
	if err != nil {
		return rule, err
	}
	if err = adminAudit(ctx, tx, actor, action, "network_policy", id, rule.Justification, "success", before, after); err != nil {
		return rule, err
	}
	return rule, tx.Commit()
}

func validNetworkRuleID(id string) bool {
	_, err := uuid.Parse(id)
	return err == nil
}

type rowQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func validateNetworkScope(ctx context.Context, tx rowQuerier, environment, service string) error {
	if environment != health.All {
		var id string
		if err := tx.QueryRowContext(ctx, "SELECT id FROM environments WHERE id=? AND deleted_at IS NULL", environment).Scan(&id); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("%w Select an existing environment.", ErrAdminInvalid)
			}
			return err
		}
	}
	if service != health.All {
		var id string
		if err := tx.QueryRowContext(ctx, "SELECT id FROM services WHERE id=? AND deleted_at IS NULL", service).Scan(&id); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("%w Select an existing service.", ErrAdminInvalid)
			}
			return err
		}
	}
	return nil
}

func (d *Database) ValidateNetworkScope(ctx context.Context, environment, service string) error {
	if environment == "" || service == "" || len(environment) > 128 || len(service) > 128 {
		return ErrAdminInvalid
	}
	return validateNetworkScope(ctx, databaseRows{d}, environment, service)
}

func validateNetworkRuleScope(ctx context.Context, q rowQuerier, rule health.NetworkRule) error {
	for _, id := range rule.Environments() {
		if err := validateNetworkScope(ctx, q, id, rule.ServiceID); err != nil {
			return err
		}
	}
	for _, source := range rule.ExecutionSources {
		if source == "Core" || source == "Agent" {
			continue
		}
		var id string
		err := q.QueryRowContext(ctx, "SELECT id FROM monitoring_agents WHERE id=? AND status <> 'Deleted'", source).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w Select an existing Agent.", ErrAdminInvalid)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (d *Database) ValidateNetworkRuleScope(ctx context.Context, rule health.NetworkRule) error {
	return validateNetworkRuleScope(ctx, databaseRows{d}, rule)
}
