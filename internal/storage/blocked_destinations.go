package storage

import (
	"context"
	"fmt"
	"time"
)

type BlockedDestination struct {
	Host          string `json:"host"`
	Port          int    `json:"port"`
	Protocol      string `json:"protocol"`
	ServiceID     string `json:"serviceId"`
	Service       string `json:"service"`
	EnvironmentID string `json:"environmentId"`
	Environment   string `json:"environment"`
	InstanceID    string `json:"instanceId"`
	Source        string `json:"executionSource"`
	Reason        string `json:"reason"`
	Origin        string `json:"policyOrigin"`
	PolicyVersion string `json:"policyVersion"`
	RuleID        string `json:"matchedRuleId"`
	CheckID       string `json:"healthCheckId"`
	Attempts      int64  `json:"attempts"`
	First         string `json:"firstSeenUtc"`
	Last          string `json:"lastSeenUtc"`
}

type BlockedFilters struct {
	Search, Environment, Source, Reason string
	Since                               time.Time
}

func (d *Database) blockedProjection() string {
	field := func(group, key string) string {
		path := key
		if group != "" {
			path = group + "." + key
		}
		if d.Provider() == "postgres" {
			var root string
			switch group {
			case "target":
				root = "->'target'"
			case "policy":
				root = "->'policy'"
			case "executionSource":
				root = "->'executionSource'"
			}
			return "(NULLIF(hr.metadata::jsonb->>'diagnostics','')::jsonb" + root + "->>'" + key + "')"
		}
		return fmt.Sprintf("json_extract(json_extract(hr.metadata,'$.diagnostics'),'$.%s')", path)
	}
	text := func(group, key string) string { return "COALESCE(" + field(group, key) + ",'')" }
	return `SELECT RTRIM(LOWER(` + text("target", "host") + `), '.') AS host, COALESCE(CAST(` + field("target", "port") + ` AS INTEGER),0) AS port,
 LOWER(` + text("target", "protocol") + `) AS protocol, d.service_id, s.name AS service, e.id AS environment_id, e.name AS environment,
 hr.instance_id,COALESCE(NULLIF(` + field("executionSource", "type") + `,''),'Core') AS source, ` + text("policy", "reasonCode") + ` AS reason,` +
		text("policy", "policyOrigin") + ` AS origin,` + text("policy", "policyVersion") + ` AS policy_version,` + text("policy", "matchedRuleId") +
		` AS rule_id,hr.health_check_id,hr.timestamp AS observed,hr.id AS result_id
 FROM health_results hr JOIN service_instances i ON i.id=hr.instance_id JOIN service_deployments d ON d.id=i.deployment_id
 JOIN services s ON s.id=d.service_id JOIN environments e ON e.id=COALESCE(NULLIF(json_extract(hr.metadata,'$.registryEnvironmentId'),''),d.environment_id)
 WHERE hr.error_type='policy_denied' AND julianday(hr.timestamp)>=julianday(?)`
}

func (d *Database) BlockedDestinations(ctx context.Context, f BlockedFilters, limit, offset int) ([]BlockedDestination, error) {
	query := `WITH filtered AS (SELECT * FROM (` + d.blockedProjection() + `) b WHERE host<>''`
	args := []any{f.Since.UTC().Format(time.RFC3339Nano)}
	for _, filter := range []struct{ key, value string }{{"environment_id", f.Environment}, {"source", f.Source}, {"reason", f.Reason}} {
		if filter.value != "" {
			query += " AND " + filter.key + "=?"
			args = append(args, filter.value)
		}
	}
	if f.Search != "" {
		query += " AND (LOWER(host) LIKE LOWER(?) OR LOWER(service) LIKE LOWER(?))"
		args = append(args, "%"+f.Search+"%", "%"+f.Search+"%")
	}
	query += `), ranked AS (
 SELECT *, COUNT(*) OVER group_key AS attempts,
 FIRST_VALUE(observed) OVER (group_key ORDER BY julianday(observed), result_id) AS first_seen,
 ROW_NUMBER() OVER (group_key ORDER BY julianday(observed) DESC, result_id DESC) AS pos
 FROM filtered WINDOW group_key AS (PARTITION BY host,port,protocol,service_id,environment_id,source,reason)
 )
 SELECT host,port,protocol,service_id,service,environment_id,environment,instance_id,source,reason,origin,policy_version,rule_id,health_check_id,attempts,first_seen,observed
 FROM ranked WHERE pos=1 ORDER BY julianday(observed) DESC,host,port,protocol,service_id,environment_id,source,reason LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	rows, err := d.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BlockedDestination{}
	for rows.Next() {
		var b BlockedDestination
		if err = rows.Scan(&b.Host, &b.Port, &b.Protocol, &b.ServiceID, &b.Service, &b.EnvironmentID, &b.Environment, &b.InstanceID, &b.Source, &b.Reason, &b.Origin, &b.PolicyVersion, &b.RuleID, &b.CheckID, &b.Attempts, &b.First, &b.Last); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

type BlockedAttempt struct {
	Observed      string `json:"observedUtc"`
	Origin        string `json:"policyOrigin"`
	PolicyVersion string `json:"policyVersion"`
	RuleID        string `json:"matchedRuleId"`
	CheckID       string `json:"healthCheckId"`
}

func (d *Database) BlockedAttempts(ctx context.Context, key BlockedDestination, since time.Time, limit, offset int) ([]BlockedAttempt, error) {
	query := `SELECT observed,origin,policy_version,rule_id,health_check_id FROM (` + d.blockedProjection() + `) b
 WHERE host=? AND port=? AND protocol=? AND service_id=? AND environment_id=? AND source=? AND reason=?
 ORDER BY julianday(observed) DESC,result_id DESC LIMIT ? OFFSET ?`
	rows, err := d.Query(ctx, query, since.UTC().Format(time.RFC3339Nano), key.Host, key.Port, key.Protocol, key.ServiceID,
		key.EnvironmentID, key.Source, key.Reason, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []BlockedAttempt{}
	for rows.Next() {
		var entry BlockedAttempt
		if err := rows.Scan(&entry.Observed, &entry.Origin, &entry.PolicyVersion, &entry.RuleID, &entry.CheckID); err != nil {
			return nil, err
		}
		items = append(items, entry)
	}
	return items, rows.Err()
}

func (d *Database) BlockedAttemptCount(ctx context.Context, since time.Time) (int64, error) {
	var count int64
	err := d.QueryRow(ctx, "SELECT COUNT(*) FROM health_results hr WHERE hr.error_type='policy_denied' AND julianday(hr.timestamp)>=julianday(?)", since.UTC().Format(time.RFC3339Nano)).Scan(&count)
	return count, err
}
