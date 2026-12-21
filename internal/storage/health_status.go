package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/company/service-registry/internal/telemetry/perf"
)

type HealthStatusSnapshot struct {
	Services          map[string]string                 `json:"services"`
	Instances         map[string]string                 `json:"instances"`
	Monitored         map[string]bool                   `json:"monitored"`
	ConfiguredChecks  map[string]int                    `json:"configuredChecks"`
	EnabledChecks     map[string]int                    `json:"enabledChecks"`
	ActiveChecks      map[string]int                    `json:"activeChecks"`
	ServiceMonitoring map[string]ServiceMonitoringState `json:"serviceMonitoring"`
}

type ServiceMonitoringState struct {
	State     string `json:"state"`
	Monitored bool   `json:"monitored"`
}

type healthStatusQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

type instanceHealthCounts struct {
	serviceID          string
	enabled            bool
	healthOn           bool
	environmentEnabled bool
	healthy            int
	unhealthy          int
	warning            int
	critical           int
	unknown            int
	checks             int
	configured         int
	active             int
}

func AggregateHealth(healthy, unhealthy, unknown int) string {
	switch {
	case healthy > 0 && (unhealthy > 0 || unknown > 0):
		return "Degraded"
	case unhealthy > 0:
		return "Unhealthy"
	case healthy > 0:
		return "Healthy"
	default:
		return "Unknown"
	}
}

// CurrentHealth reads the latest completed execution of each active check.
// The same snapshot drives public catalog, management, discovery and the UI.
func (r *HealthRepository) CurrentHealth(ctx context.Context, environmentID string) (HealthStatusSnapshot, error) {
	return currentHealth(ctx, r.db, environmentID, "", environmentAccess(ctx), nil)
}

// MonitoringHealth adds consumer observations as evidence of monitoring activity.
// Their reported outcomes do not replace the Core health assessment.
func (r *HealthRepository) MonitoringHealth(ctx context.Context, environmentID string) (HealthStatusSnapshot, error) {
	snapshot, err := r.CurrentHealth(ctx, environmentID)
	if err != nil {
		return snapshot, err
	}
	query := `SELECT DISTINCT h.target_service_id FROM reported_health h
		JOIN application_keys k ON k.id=h.application_key_id AND k.enabled=TRUE
		JOIN services target ON target.id=h.target_service_id AND target.deleted_at IS NULL
		JOIN service_instances i ON i.id=h.reporter_instance_id AND i.deleted_at IS NULL
		JOIN service_deployments d ON d.id=i.deployment_id AND d.deleted_at IS NULL AND d.environment_id=h.environment_id
		JOIN environments env ON env.id=h.environment_id AND env.deleted_at IS NULL
		WHERE 1=1`
	var args []any
	if environmentID != "" {
		query += " AND h.environment_id=?"
		args = append(args, environmentID)
	}
	query, args = appendEnvironmentAccess(ctx, query, "h.environment_id", args)
	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return snapshot, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return snapshot, err
		}
		state := snapshot.ServiceMonitoring[id]
		if state.State == "" || state.State == "Not monitored" {
			state.State = "Unknown"
			snapshot.ServiceMonitoring[id] = state
		}
	}
	return snapshot, rows.Err()
}

// CurrentHealthForServices uses the same projection but reads only the requested catalog page.
func (r *HealthRepository) CurrentHealthForServices(ctx context.Context, environmentID string, serviceIDs []string) (HealthStatusSnapshot, error) {
	if len(serviceIDs) == 0 {
		return HealthStatusSnapshot{}, nil
	}
	return currentHealth(ctx, r.db, environmentID, "", environmentAccess(ctx), serviceIDs)
}

func currentInstanceHealthTx(ctx context.Context, tx transaction, instanceID string) (string, error) {
	snapshot, err := currentHealth(ctx, tx, "", instanceID, nil, nil)
	return snapshot.Instances[instanceID], err
}

func currentHealth(ctx context.Context, queryer healthStatusQueryer, environmentID, instanceID string, allowedEnvironments, serviceIDs []string) (HealthStatusSnapshot, error) {
	started := time.Now()
	defer func() { perf.Phase["current_health"].Observe(time.Since(started)) }()
	snapshot := HealthStatusSnapshot{
		Services: map[string]string{}, Instances: map[string]string{}, Monitored: map[string]bool{},
		ActiveChecks:      map[string]int{},
		ConfiguredChecks:  map[string]int{},
		EnabledChecks:     map[string]int{},
		ServiceMonitoring: map[string]ServiceMonitoringState{},
	}
	resultMatches := `latest.instance_id=si.id AND ` + evidenceMeasurementSQL("latest", "hc.measurement_started_at") + `
	       AND COALESCE(NULLIF(json_extract(latest.metadata,'$.registryEnvironmentId'),''),d.environment_id)=d.environment_id`
	// Read the newest entry through the ordered index before filtering its
	// evidence. If it belongs to another measurement or environment, use the
	// original eligibility filter to find the newest qualifying entry.
	query := `SELECT d.service_id, si.id, si.enabled, d.health_enabled, env.enabled,
	 hc.id, hc.enabled, hc.interval_seconds, hc.type, hc.endpoint_id,
	 ep.enabled, ep.deleted_at, ep.port, si.port,
	 CASE WHEN hr.error_type='policy_denied' THEN NULL ELSE hr.success END, hr.timestamp, hr.metadata, hc.metadata, evaluation.status
	 FROM service_instances si
	 JOIN instance_environments m ON m.instance_id=si.id
	 JOIN service_deployments owner ON owner.id=si.deployment_id
	 JOIN service_deployments d ON d.service_id=owner.service_id AND d.environment_id=m.environment_id AND d.deleted_at IS NULL
	 JOIN services s ON s.id=d.service_id AND s.deleted_at IS NULL
	 JOIN environments env ON env.id=d.environment_id AND env.deleted_at IS NULL
	 LEFT JOIN health_checks hc ON hc.instance_id=si.id AND hc.execution_environment_id=d.environment_id AND hc.deleted_at IS NULL
	 LEFT JOIN endpoints ep ON ep.id=hc.endpoint_id
	 LEFT JOIN health_check_evaluations evaluation ON evaluation.check_id=hc.id
	 LEFT JOIN health_results hr ON hr.id=CASE WHEN hc.enabled=1 AND si.enabled=1 AND d.health_enabled=1 AND env.enabled=1 THEN COALESCE(
	     (SELECT latest.id FROM (
	         SELECT latest.id, latest.instance_id, latest.timestamp, latest.metadata
	         FROM health_results latest WHERE latest.health_check_id=hc.id
	         ORDER BY julianday(latest.timestamp) DESC, latest.id DESC LIMIT 1
	     ) latest WHERE ` + resultMatches + `),
	     (SELECT latest.id FROM health_results latest
	      WHERE latest.health_check_id=hc.id AND ` + resultMatches + `
	      ORDER BY julianday(latest.timestamp) DESC, latest.id DESC LIMIT 1)
	 ) END
	 WHERE si.deleted_at IS NULL`
	args := []any{}
	if environmentID != "" {
		query += " AND d.environment_id=?"
		args = append(args, environmentID)
	}
	if instanceID != "" {
		query += " AND si.id=?"
		args = append(args, instanceID)
	}
	if len(serviceIDs) > 0 {
		query += " AND d.service_id IN (" + strings.TrimSuffix(strings.Repeat("?,", len(serviceIDs)), ",") + ")"
		for _, id := range serviceIDs {
			args = append(args, id)
		}
	}
	if len(allowedEnvironments) > 0 {
		query += " AND d.environment_id IN (" + strings.TrimSuffix(strings.Repeat("?,", len(allowedEnvironments)), ",") + ")"
		for _, id := range allowedEnvironments {
			args = append(args, id)
		}
	}
	rows, err := queryer.QueryContext(ctx, query, args...)
	if err != nil {
		return snapshot, err
	}
	defer rows.Close()
	instances := map[string]*instanceHealthCounts{}
	now := time.Now().UTC()
	for rows.Next() {
		var service, instance string
		var enabled, healthOn, environmentEnabled bool
		var checkID, checkType, endpointID, endpointDeleted, resultAt sql.NullString
		var interval, endpointPort, instancePort sql.NullInt64
		var checkEnabled, endpointEnabled, success sql.NullBool
		var resultMeta, checkMeta, evaluation sql.NullString
		if err := rows.Scan(&service, &instance, &enabled, &healthOn, &environmentEnabled, &checkID, &checkEnabled, &interval, &checkType, &endpointID, &endpointEnabled, &endpointDeleted, &endpointPort, &instancePort, &success, &resultAt, &resultMeta, &checkMeta, &evaluation); err != nil {
			return snapshot, err
		}
		counts := instances[instance]
		if counts == nil {
			counts = &instanceHealthCounts{serviceID: service, enabled: enabled, healthOn: healthOn, environmentEnabled: environmentEnabled}
			instances[instance] = counts
		} else {
			counts.healthOn = counts.healthOn || healthOn
			counts.environmentEnabled = counts.environmentEnabled || environmentEnabled
		}
		if !checkID.Valid {
			continue
		}
		counts.configured++
		if !environmentEnabled || !enabled || !healthOn || !checkEnabled.Bool {
			continue
		}
		counts.active++
		var config map[string]string
		_ = json.Unmarshal([]byte(checkMeta.String), &config)
		port := instancePort.Int64
		if endpointID.Valid && endpointID.String != "" {
			if !endpointEnabled.Valid || !endpointEnabled.Bool || endpointDeleted.Valid {
				continue
			}
			port = endpointPort.Int64
		}
		if value, err := strconv.ParseInt(config["portOverride"], 10, 32); err == nil && value >= 1 && value <= 65535 {
			port = value
		}
		if checkType.String != "HEALTH_CHECK_TYPE_DNS" && (port < 1 || port > 65535) {
			continue
		}
		counts.checks++
		if config["impact"] == "informational" {
			continue
		}
		if !success.Valid || !resultAt.Valid {
			counts.unknown++
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, resultAt.String)
		if err != nil {
			counts.unknown++
			continue
		}
		freshFor := time.Duration(interval.Int64*3) * time.Second
		if freshFor < 5*time.Minute {
			freshFor = 5 * time.Minute
		}
		var observation map[string]string
		_ = json.Unmarshal([]byte(resultMeta.String), &observation)
		state := observation["status"]
		explicit := observation["operationalHealth"]
		if explicit != "" {
			state = explicit
		}
		evaluated := evaluation.Valid && state != ""
		if evaluated {
			state = evaluation.String
		}
		if at.After(now.Add(time.Minute)) || now.Sub(at) > freshFor || state == "Unknown" {
			counts.unknown++
		} else if state == "Degraded" {
			counts.warning++
		} else if state == "Unhealthy" && (explicit != "" || evaluated) {
			counts.critical++
		} else if state == "Healthy" {
			level := observation["verificationLevel"]
			if explicit == "" && evaluated && (level == "Network" || level == "Protocol" || level == "Security") {
				counts.unknown++
			} else {
				counts.healthy++
			}
		} else if success.Bool {
			counts.healthy++
		} else {
			counts.unhealthy++
		}
	}
	if err := rows.Err(); err != nil {
		return snapshot, err
	}
	serviceCounts := map[string]*instanceHealthCounts{}
	for id, counts := range instances {
		state := "Unknown"
		if !counts.enabled {
			state = "Disabled"
		} else if counts.healthOn {
			state = AggregateHealth(counts.healthy, counts.unhealthy, counts.unknown)
			if counts.critical > 0 {
				state = "Unhealthy"
			} else if counts.warning > 0 {
				state = "Degraded"
			}
		}
		snapshot.ActiveChecks[id] = counts.checks
		snapshot.ConfiguredChecks[id] = counts.configured
		snapshot.EnabledChecks[id] = counts.active
		if !counts.environmentEnabled {
			continue
		}
		snapshot.Instances[id] = state
		snapshot.Monitored[id] = counts.enabled && counts.healthOn && counts.checks > 0
		monitoring := snapshot.ServiceMonitoring[counts.serviceID]
		monitoring.Monitored = monitoring.Monitored || snapshot.Monitored[id]
		if counts.enabled && counts.healthOn && counts.configured == 0 {
			if monitoring.State != "Unknown" {
				monitoring.State = "Not monitored"
			}
		} else if counts.active > 0 {
			monitoring.State = "Unknown"
		} else if monitoring.State == "" {
			monitoring.State = "Disabled"
		}
		snapshot.ServiceMonitoring[counts.serviceID] = monitoring
		if state == "Disabled" {
			continue
		}
		service := serviceCounts[counts.serviceID]
		if service == nil {
			service = &instanceHealthCounts{}
			serviceCounts[counts.serviceID] = service
		}
		switch state {
		case "Healthy":
			service.healthy++
		case "Unhealthy":
			service.unhealthy++
		case "Degraded":
			service.healthy++
			service.unhealthy++
		default:
			service.unknown++
		}
	}
	for id, counts := range serviceCounts {
		snapshot.Services[id] = AggregateHealth(counts.healthy, counts.unhealthy, counts.unknown)
	}
	for id, monitoring := range snapshot.ServiceMonitoring {
		if monitoring.Monitored {
			monitoring.State = snapshot.Services[id]
		}
		snapshot.ServiceMonitoring[id] = monitoring
	}
	return snapshot, nil
}
