package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/secrets"
)

type EnvironmentDependency struct {
	Kind           string `json:"kind"`
	ID             string `json:"id"`
	Name           string `json:"name"`
	Classification string `json:"classification"`
	Reason         string `json:"reason"`
	Count          int    `json:"count,omitempty"`
}
type EnvironmentDeletionReview struct {
	SourceID              string                  `json:"sourceId"`
	DestinationID         string                  `json:"destinationId"`
	Name                  string                  `json:"name"`
	Key                   string                  `json:"key"`
	Enabled               bool                    `json:"enabled"`
	Services              int                     `json:"services"`
	Instances             int                     `json:"instances"`
	SharedInstances       int                     `json:"sharedInstances"`
	ReassignmentInstances int                     `json:"reassignmentInstances"`
	Revision              string                  `json:"revision"`
	Dependencies          []EnvironmentDependency `json:"dependencies"`
	Blocked               bool                    `json:"blocked"`
}
type EnvironmentDeletionInput struct {
	DestinationID string `json:"destinationId"`
	Confirmation  string `json:"confirmation"`
	Revision      string `json:"revision"`
}

var ErrEnvironmentDependencies = errors.New("Resolve the environment dependencies before deleting it.")

// A short, database-wide metadata critical section prevents JSON-scoped policy
// phantoms as well as registry writes. No network work is performed in it.
func (r *EnvironmentRepository) lifecycleTx(ctx context.Context) (*Tx, error) {
	tx, err := r.db.BeginTx(ctx)
	if err != nil {
		return nil, err
	}
	if err = lockHealthAssociations(ctx, tx); err != nil {
		tx.Rollback()
		return nil, err
	}
	if r.db.provider == "postgres" {
		_, err = tx.ExecContext(ctx, `LOCK TABLE environments,services,service_deployments,service_instances,instance_environments,endpoints,health_checks,health_check_leases,health_secret_bindings,secret_providers,secret_references,secret_groups,secret_group_members,network_policy_rules,monitoring_agents,monitoring_agent_environments,monitoring_agent_jobs,scoped_health_policies,health_reporter_bindings,application_keys,api_tokens,application_settings,alert_policies,incidents IN SHARE ROW EXCLUSIVE MODE`)
		if err != nil {
			tx.Rollback()
			return nil, err
		}
	}
	return tx, nil
}
func (r *EnvironmentRepository) ReviewDeletion(ctx context.Context, id, destination string) (EnvironmentDeletionReview, error) {
	tx, err := r.lifecycleTx(ctx)
	if err != nil {
		return EnvironmentDeletionReview{}, err
	}
	defer tx.Rollback()
	return reviewEnvironmentDeletion(ctx, tx, id, destination)
}
func reviewEnvironmentDeletion(ctx context.Context, tx *Tx, id, destination string) (EnvironmentDeletionReview, error) {
	out := EnvironmentDeletionReview{SourceID: id, DestinationID: destination, Dependencies: []EnvironmentDependency{}}
	var updated string
	if err := tx.QueryRowContext(ctx, "SELECT name,key,enabled,updated_at FROM environments WHERE id=? AND deleted_at IS NULL", id).Scan(&out.Name, &out.Key, &out.Enabled, &updated); err != nil {
		return out, err
	}
	evidence := []any{id, destination, out.Name, out.Key, out.Enabled, updated}
	add := func(kind, id, name, class, reason string, count int) {
		out.Dependencies = append(out.Dependencies, EnvironmentDependency{kind, id, name, class, reason, count})
		if class == "blocking" || class == "resolution" {
			out.Blocked = true
		}
	}
	scan := func(query string, args []any, consume func([]string)) error {
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		cols, err := rows.Columns()
		if err != nil {
			return err
		}
		for rows.Next() {
			values := make([]string, len(cols))
			ptr := make([]any, len(cols))
			for i := range values {
				ptr[i] = &values[i]
			}
			if err = rows.Scan(ptr...); err != nil {
				return err
			}
			consume(values)
		}
		return rows.Err()
	}
	checks := map[string]bool{}
	err := scan(`SELECT d.id,s.name,d.service_id,d.updated_at FROM service_deployments d JOIN services s ON s.id=d.service_id WHERE d.environment_id=? AND d.deleted_at IS NULL ORDER BY d.id`, []any{id}, func(v []string) {
		out.Services++
		evidence = append(evidence, v)
		add("deployment", v[0], v[1], "transferable", "The environment association is retired or reassigned with its remaining instances.", 1)
	})
	if err != nil {
		return out, err
	}
	shared := map[string]bool{}
	err = scan(`SELECT i.id,i.name,i.updated_at,i.address,CAST((SELECT COUNT(*) FROM instance_environment_scope other WHERE other.instance_id=i.id) AS TEXT)
        FROM service_instances i JOIN instance_environment_scope m ON m.instance_id=i.id WHERE m.environment_id=? ORDER BY i.id`, []any{id}, func(v []string) {
		out.Instances++
		evidence = append(evidence, v)
		if v[4] != "1" {
			shared[v[0]] = true
			out.SharedInstances++
			add("sharedInstance", v[0], v[1], "retained", "The instance remains in its other environments.", 1)
		} else {
			out.ReassignmentInstances++
			add("instance", v[0], v[1], "transferable", "The last environment association requires a destination.", 1)
		}
	})
	if err != nil {
		return out, err
	}
	if err = scan(`SELECT instance_id,environment_id FROM instance_environment_scope
        WHERE instance_id IN (SELECT instance_id FROM instance_environment_scope WHERE environment_id=?)
        ORDER BY instance_id,environment_id`, []any{id}, func(v []string) { evidence = append(evidence, v) }); err != nil {
		return out, err
	}
	if destination != "" {
		var enabled bool
		var destUpdated string
		err = tx.QueryRowContext(ctx, "SELECT enabled,updated_at FROM environments WHERE id=? AND deleted_at IS NULL", destination).Scan(&enabled, &destUpdated)
		if errors.Is(err, sql.ErrNoRows) || err == nil && (!enabled || destination == id) {
			add("destination", destination, "Destination environment", "blocking", "Choose a different enabled destination environment.", 0)
		} else if err != nil {
			return out, err
		}
		evidence = append(evidence, enabled, destUpdated)
		err = scan(`SELECT dst.id,s.name FROM service_deployments src JOIN service_deployments dst ON dst.service_id=src.service_id AND dst.environment_id=?
            JOIN services s ON s.id=src.service_id WHERE src.environment_id=? AND src.deleted_at IS NULL AND EXISTS (
                SELECT 1 FROM instance_environment_scope m WHERE m.deployment_id=src.id AND
                (SELECT COUNT(*) FROM instance_environment_scope other WHERE other.instance_id=m.instance_id)=1)
            ORDER BY dst.id`, []any{destination, id}, func(v []string) {
			evidence = append(evidence, v)
			add("destinationConflict", v[0], v[1], "blocking", "This service already has a deployment in the destination. Choose another destination or move its instances explicitly.", 1)
		})
		if err != nil {
			return out, err
		}
	} else if out.ReassignmentInstances > 0 {
		add("destination", "", "Destination environment", "blocking", "Select a destination for instances losing their last environment.", 0)
	}
	err = scan(`SELECT e.id,e.updated_at,e.name,CAST(e.port AS TEXT),COALESCE(e.path,'') FROM endpoints e JOIN service_instances i ON i.id=e.instance_id JOIN service_deployments d ON d.id=i.deployment_id WHERE d.environment_id=? AND d.deleted_at IS NULL ORDER BY e.id`, []any{id}, func(v []string) { evidence = append(evidence, v) })
	if err != nil {
		return out, err
	}
	err = scan(`SELECT h.id,h.name,h.updated_at,h.metadata,COALESCE(b.document,''),h.status_visibility,scope.instance_id
		FROM health_checks h JOIN health_check_scope scope ON scope.check_id=h.id
		LEFT JOIN health_secret_bindings b ON b.check_id=h.id WHERE scope.environment_id=? ORDER BY h.id`, []any{id}, func(v []string) {
		checks[v[0]] = true
		evidence = append(evidence, v)
		if v[6] == "" {
			add("directHealthCheck", v[0], v[1], "resolution", "Move or delete this direct Health Check before removing its environment.", 1)
		} else if shared[v[6]] {
			add("executionEnvironment", v[0], v[1], "resolution", "Change this Health Check's execution environment or delete the check before detaching the instance.", 1)
		} else {
			add("registeredHealthCheck", v[0], v[1], "transferable", "This check will run in the explicitly reviewed destination after reassignment.", 1)
		}
		var m map[string]string
		_ = json.Unmarshal([]byte(v[3]), &m)
		if m["authenticationMode"] == "ExternalSecretProvider" || m["authenticationMode"] == "Direct" || v[4] != "" {
			add("credentialBinding", v[0], v[1], "resolution", "Detach the credential binding and remove authenticated configuration using the existing health editor. Reauthorize it explicitly for the destination after transfer; credentials and provider environments are never retargeted.", 1)
		}
		if v[5] == "public" {
			add("publicCheck", v[0], v[1], "resolution", "Withdraw public check approval before moving its environment.", 1)
		}
	})
	if err != nil {
		return out, err
	}
	// Explicitly enumerate environment-scoped configuration. Definitions and history
	// are never rewritten through a generic migration mechanism.
	queries := []struct{ kind, query, reason string }{
		{"healthPolicy", `SELECT id,name FROM scoped_health_policies WHERE environment_id=? ORDER BY id`, "Remove or explicitly reconfigure this environment-scoped health policy first."},
		{"alertPolicy", `SELECT id,'Alert policy '||id FROM alert_policies WHERE (environment_id=? OR deployment_id IN (SELECT id FROM service_deployments WHERE environment_id=? AND deleted_at IS NULL)) AND deleted_at IS NULL ORDER BY id`, "Remove or explicitly reconfigure the alert policy first."},
		{"agent", `SELECT DISTINCT a.id,a.name FROM monitoring_agents a LEFT JOIN monitoring_agent_environments m ON m.agent_id=a.id WHERE (a.environment_id=? OR m.environment_id=?) AND a.status<>'Deleted' ORDER BY a.id`, "Remove this environment from the Agent association or delete the Agent using its existing administration flow. Agent authorization is never transferred."},
		{"incident", `SELECT id,COALESCE(reason,id) FROM incidents WHERE environment_id=? AND (state='INCIDENT_STATE_OPEN' OR resolved_at IS NULL) ORDER BY id`, "Resolve this open incident before moving its monitored instance. Historical incidents remain in the source environment."},
	}
	for _, q := range queries {
		args := []any{id}
		if q.kind == "agent" || q.kind == "alertPolicy" {
			args = append(args, id)
		}
		if err = scan(q.query, args, func(v []string) { evidence = append(evidence, v); add(q.kind, v[0], v[1], "resolution", q.reason, 1) }); err != nil {
			return out, err
		}
	}
	if err = scan(`SELECT r.id,r.name,r.document,COALESCE(p.document,'{}'),COALESCE(CAST(g.enabled AS TEXT),'1')
		FROM secret_references r LEFT JOIN secret_providers p ON p.id=r.provider_id
		LEFT JOIN secret_group_members m ON m.secret_id=r.id AND r.service_id<>''
		LEFT JOIN secret_groups g ON g.id=m.group_id WHERE (r.environment_id=? OR `+secretScopeMatch(tx.provider, "r.document", true)+`) ORDER BY r.id`, []any{id, id}, func(v []string) {
		evidence = append(evidence, v)
		var ref secrets.Reference
		var provider secrets.Provider
		if json.Unmarshal([]byte(v[2]), &ref) != nil || json.Unmarshal([]byte(v[3]), &provider) != nil {
			add("secretReference", v[0], v[1], "blocking", "Repair this stored reference configuration before deletion.", 1)
			return
		}
		if ref.Enabled && (ref.Source == "Local" || provider.Enabled) && (v[4] == "1" || v[4] == "true") {
			add("secretReference", v[0], v[1], "resolution", "Disable or remove this source-scoped secret through Secrets. Its credential authority stays in the source environment.", 1)
		} else {
			add("secretReference", v[0], v[1], "retained", "Disabled source credential metadata is retained without transfer or destination authority.", 1)
		}
	}); err != nil {
		return out, err
	}
	if err = scan(`SELECT id,name FROM secret_groups WHERE (environment_id=? OR `+secretScopeMatch(tx.provider, "environment_ids", false)+`) AND enabled>0 ORDER BY id`, []any{id, id}, func(v []string) {
		evidence = append(evidence, v)
		add("secretGroup", v[0], v[1], "resolution", "Disable or remove this source-scoped group before deleting the environment.", 1)
	}); err != nil {
		return out, err
	}
	if err = scan(`SELECT h.id,h.name FROM health_check_leases l JOIN health_checks h ON h.id=l.check_id JOIN health_check_scope scope ON scope.check_id=h.id WHERE scope.environment_id=? AND l.expires_at_us>? ORDER BY h.id`, []any{id, time.Now().UnixMicro()}, func(v []string) {
		add("execution", v[0], v[1], "blocking", "A health check is executing. Wait for its bounded execution to finish and review again.", 1)
	}); err != nil {
		return out, err
	}
	if err = scan(`SELECT j.id,h.name FROM monitoring_agent_jobs j JOIN health_checks h ON h.id=j.check_id JOIN health_check_scope scope ON scope.check_id=h.id WHERE scope.environment_id=? AND j.state IN ('Pending','Leased','Cancelled') AND j.deadline>? ORDER BY j.id`, []any{id, time.Now().UnixMilli()}, func(v []string) {
		add("agentExecution", v[0], v[1], "blocking", "An Agent execution may still be in flight. Wait for its bounded deadline before reassignment.", 1)
	}); err != nil {
		return out, err
	}
	if err = scan(`SELECT a.id,a.name,hc.id FROM monitoring_agents a JOIN health_checks hc ON hc.execution_agent_id=a.id WHERE hc.deleted_at IS NULL ORDER BY a.id,hc.id`, nil, func(v []string) {
		if checks[v[2]] {
			evidence = append(evidence, v)
			add("agentAssignment", v[0], v[1], "resolution", "Unassign this check from the Agent before transfer. Reassign only after independently authorizing the destination.", 1)
		}
	}); err != nil {
		return out, err
	}
	if err = scan(`SELECT b.application_key_id,i.name FROM health_reporter_bindings b JOIN service_instances i ON i.id=b.instance_id JOIN service_deployments d ON d.id=i.deployment_id WHERE d.environment_id=? AND d.deleted_at IS NULL ORDER BY b.application_key_id`, []any{id}, func(v []string) {
		evidence = append(evidence, v)
		add("reporterBinding", v[0], v[1], "resolution", "Unbind the reporting application before transferring its instance.", 1)
	}); err != nil {
		return out, err
	}
	for _, q := range []struct{ kind, query, reason string }{
		{"secretProvider", `SELECT id,name,document FROM secret_providers ORDER BY id`, "Remove this source environment mapping through Secret Providers. Destination mappings must be independently configured; no secret context is copied."},
		{"networkPolicy", `SELECT id,id,policy_document FROM network_policy_rules ORDER BY id`, "Remove or explicitly reconfigure this source-scoped network rule. Allow rules are not copied and destination Deny rules remain effective."},
		{"statusConfiguration", `SELECT setting_key,setting_key,document FROM application_settings WHERE setting_key='public-service-status' ORDER BY setting_key`, "Remove this environment and its components from service status configuration first."},
		{"applicationKey", `SELECT id,name,COALESCE(environment_ids,'[]') FROM application_keys WHERE enabled=TRUE ORDER BY id`, "Remove this environment assignment from the application key first. Destination access is never granted automatically."},
		{"apiToken", `SELECT id,name,COALESCE(environment_ids,'[]') FROM api_tokens WHERE enabled=TRUE ORDER BY id`, "Remove this environment assignment from the API token first."},
	} {
		if err = scan(q.query, nil, func(v []string) {
			matched, valid := environmentDependencyMatches(q.kind, v[2], id, checks)
			if !valid {
				out.Blocked = true
				add(q.kind, v[0], v[1], "blocking", "Stored dependency configuration cannot be validated. Repair it before deletion.", 1)
				return
			}
			if matched {
				evidence = append(evidence, v)
				retired := false
				if q.kind == "secretProvider" {
					var p secrets.Provider
					_ = json.Unmarshal([]byte(v[2]), &p)
					retired = !p.Enabled
				}
				if q.kind == "networkPolicy" {
					var rule health.NetworkRule
					_ = json.Unmarshal([]byte(v[2]), &rule)
					retired = !rule.Enabled
				}
				if retired {
					add(q.kind, v[0], v[1], "retained", "Disabled source configuration is retained without transfer or destination authority.", 1)
				} else {
					add(q.kind, v[0], v[1], "resolution", q.reason, 1)
				}
			}
		}); err != nil {
			return out, err
		}
	}
	for _, q := range []struct{ kind, query string }{
		{"archivedDeployments", `SELECT COUNT(*) FROM service_deployments WHERE environment_id=? AND deleted_at IS NOT NULL`},
		{"archivedInstances", `SELECT COUNT(*) FROM service_instances i JOIN service_deployments d ON d.id=i.deployment_id WHERE d.environment_id=? AND (d.deleted_at IS NOT NULL OR i.deleted_at IS NOT NULL)`},
		{"retiredAgents", `SELECT COUNT(*) FROM monitoring_agents WHERE environment_id=? AND status='Deleted'`},
		{"healthResults", `SELECT COUNT(*) FROM health_results h LEFT JOIN service_instances i ON i.id=h.instance_id LEFT JOIN service_deployments d ON d.id=i.deployment_id WHERE COALESCE(NULLIF(json_extract(h.metadata,'$.registryEnvironmentId'),''),d.environment_id)=?`},
		{"incidents", `SELECT COUNT(*) FROM incidents WHERE environment_id=?`},
		{"availability", `SELECT COUNT(*) FROM availability_history WHERE environment_id=?`},
		{"events", `SELECT COUNT(*) FROM events WHERE environment_id=?`},
		{"audit", `SELECT COUNT(*) FROM audit_logs WHERE environment_id=?`},
		{"discovery", `SELECT COUNT(*) FROM service_discovery_activity WHERE environment_id=?`},
		{"consumers", `SELECT COUNT(*) FROM discovery_consumer_relationships WHERE environment_id=?`},
		{"reportedHealth", `SELECT COUNT(*) FROM reported_health WHERE environment_id=?`},
	} {
		var count int
		if err = tx.QueryRowContext(ctx, q.query, id).Scan(&count); err != nil {
			return out, err
		}
		if count > 0 {
			add(q.kind, id, q.kind, "retained", "Historical evidence keeps its source environment identity and retention policy.", count)
		}
	}
	var endpointCount int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM endpoints e JOIN service_instances i ON i.id=e.instance_id JOIN service_deployments d ON d.id=i.deployment_id WHERE d.environment_id=? AND d.deleted_at IS NULL AND i.deleted_at IS NULL AND e.deleted_at IS NULL`, id).Scan(&endpointCount); err != nil {
		return out, err
	}
	if endpointCount > 0 {
		add("endpoints", id, "Registered endpoints", "transferable", "Addresses, ports, paths and endpoint identifiers remain unchanged.", endpointCount)
	}
	if len(checks) > 0 {
		add("healthChecks", id, "Health checks", "transferable", "Optional check configuration and identifiers are preserved; old observations never become destination health.", len(checks))
	}
	// Historical counts can grow during review; they do not grant transfer authority.
	out.Revision = secrets.Digest(evidence)
	return out, nil
}
func environmentDependencyMatches(kind, raw, id string, checks map[string]bool) (bool, bool) {
	switch kind {
	case "secretProvider":
		var p secrets.Provider
		if json.Unmarshal([]byte(raw), &p) != nil {
			return false, false
		}
		if p.Environment == id {
			return true, true
		}
		for _, m := range p.Mappings {
			if m.Environment == id {
				return true, true
			}
		}
	case "networkPolicy":
		var rule health.NetworkRule
		if json.Unmarshal([]byte(raw), &rule) != nil {
			return false, false
		}
		return slices.Contains(rule.Environments(), id), true
	case "statusConfiguration":
		var s PublicStatusSettings
		if json.Unmarshal([]byte(raw), &s) != nil {
			return false, false
		}
		for _, env := range s.Environments {
			if env.ID == id {
				return true, true
			}
		}
		for _, g := range s.Groups {
			for _, c := range g.Components {
				if c.EnvironmentID == id {
					return true, true
				}
				for _, check := range c.CheckIDs {
					if checks[check] {
						return true, true
					}
				}
			}
		}
	case "applicationKey", "apiToken":
		var ids []string
		if json.Unmarshal([]byte(raw), &ids) != nil {
			return false, false
		}
		for _, env := range ids {
			if env == id {
				return true, true
			}
		}
	}
	return false, true
}

func (r *EnvironmentRepository) DeleteReviewed(ctx context.Context, actor AdminActor, id string, in EnvironmentDeletionInput) (EnvironmentDeletionReview, error) {
	tx, err := r.lifecycleTx(ctx)
	if err != nil {
		return EnvironmentDeletionReview{}, err
	}
	defer tx.Rollback()
	review, err := reviewEnvironmentDeletion(ctx, tx, id, in.DestinationID)
	if err != nil {
		return review, err
	}
	if in.Confirmation != review.Name || in.Revision == "" {
		return review, ErrAdminInvalid
	}
	if in.Revision != review.Revision {
		return review, ErrAdminConflict
	}
	if review.Blocked {
		return review, ErrEnvironmentDependencies
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if err := freezeInstanceResultEnvironments(ctx, tx, "", id); err != nil {
		return review, err
	}
	if err := detachSharedEnvironment(ctx, tx, id); err != nil {
		return review, err
	}
	if review.ReassignmentInstances > 0 {
		// The reviewed transfer applies only to instances losing their last membership.
		if _, err = tx.ExecContext(ctx, `UPDATE health_checks SET execution_environment_id=?,updated_at=?
            WHERE execution_environment_id=? AND instance_id IN (SELECT instance_id FROM instance_environment_scope WHERE environment_id=?)`, in.DestinationID, now, id, id); err != nil {
			return review, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE health_check_evaluations SET status='Unknown',failures=0,successes=0 WHERE check_id IN
            (SELECT id FROM health_checks WHERE execution_environment_id=? AND instance_id IN (SELECT instance_id FROM instance_environment_scope WHERE environment_id=?))`, in.DestinationID, id); err != nil {
			return review, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE health_states SET current_state='HEALTH_STATE_UNKNOWN',consecutive_successes=0,consecutive_failures=0,last_check_time=NULL,updated_at=?
            WHERE instance_id IN (SELECT instance_id FROM instance_environment_scope WHERE environment_id=?)`, now, id); err != nil {
			return review, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE service_deployments SET environment_id=?,updated_at=? WHERE environment_id=? AND deleted_at IS NULL
            AND EXISTS(SELECT 1 FROM instance_environment_scope m WHERE m.deployment_id=service_deployments.id)`, in.DestinationID, now, id); err != nil {
			return review, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE instance_environments SET primary_deployment_id=NULL WHERE environment_id=? AND primary_deployment_id IS NOT NULL`, id); err != nil {
			return review, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE instance_environments SET environment_id=? WHERE environment_id=? AND instance_id IN
            (SELECT i.id FROM service_instances i JOIN service_deployments d ON d.id=i.deployment_id WHERE d.environment_id=? AND i.deleted_at IS NULL)`, in.DestinationID, id, in.DestinationID); err != nil {
			return review, err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE service_deployments SET deleted_at=?,updated_at=? WHERE environment_id=? AND deleted_at IS NULL`, now, now, id); err != nil {
		return review, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE environments SET deleted_at=?,updated_at=? WHERE id=? AND deleted_at IS NULL", now, now, id); err != nil {
		return review, err
	}
	summary := map[string]any{"sourceEnvironmentId": id, "destinationEnvironmentId": in.DestinationID, "services": review.Services, "instances": review.Instances}
	if err = adminAudit(ctx, tx, actor, "environment.delete", "environment", id, "Reviewed registry reassignment and environment deletion", "Success", nil, summary); err != nil {
		return review, err
	}
	metadata := map[string]string{"services": fmt.Sprint(review.Services), "instances": fmt.Sprint(review.Instances)}
	if err = createEventTx(ctx, tx, &v1.Event{Type: "environment.deleted", ResourceType: "environment", ResourceId: id, EnvironmentId: id, Actor: actor.Name, ActorId: actor.ID, Message: "Environment removed from registry", Metadata: metadata}); err != nil {
		return review, err
	}
	if review.ReassignmentInstances > 0 {
		if err = createEventTx(ctx, tx, &v1.Event{Type: "registry.reassigned", ResourceType: "environment", ResourceId: in.DestinationID, EnvironmentId: in.DestinationID, Actor: actor.Name, ActorId: actor.ID, Message: "Registry environment associations reassigned", Metadata: metadata}); err != nil {
			return review, err
		}
	}
	if err = tx.Commit(); err != nil {
		return review, fmt.Errorf("environment deletion transaction: %w", err)
	}
	return review, nil
}

// Legacy repository callers can delete only a dependency-free environment.
func (r *EnvironmentRepository) deleteEmpty(ctx context.Context, id string) error {
	review, err := r.ReviewDeletion(ctx, id, "")
	if err != nil {
		return err
	}
	if review.Blocked {
		return ErrEnvironmentDependencies
	}
	_, err = r.DeleteReviewed(ctx, environmentDeletionActor(ctx), id, EnvironmentDeletionInput{Confirmation: review.Name, Revision: review.Revision})
	return err
}

func environmentDeletionActor(ctx context.Context) AdminActor {
	actor, _ := ctx.Value(registryActorKey{}).(AdminActor)
	return actor
}
