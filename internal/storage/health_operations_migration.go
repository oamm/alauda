package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/secrets"
)

// This is the only reader of the old check configuration. Observation rows and
// installed Agent revisions are independent of the stored check definition.
func migrateHealthOperations(ctx context.Context, tx *Tx) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, table := range []string{"health_checks", "scoped_health_policies"} {
		last := ""
		for {
			rows, err := tx.QueryContext(ctx, "SELECT id,type,metadata,enabled FROM "+table+" WHERE id>? ORDER BY id LIMIT 128", last)
			if err != nil {
				return err
			}
			type definition struct {
				id, kind, raw string
				enabled       bool
			}
			var batch []definition
			for rows.Next() {
				var d definition
				if err := rows.Scan(&d.id, &d.kind, &d.raw, &d.enabled); err != nil {
					rows.Close()
					return err
				}
				batch = append(batch, d)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			if len(batch) == 0 {
				break
			}
			for _, d := range batch {
				last = d.id
				var settings map[string]string
				if json.Unmarshal([]byte(d.raw), &settings) != nil {
					return fmt.Errorf("health operation migration: invalid metadata for %s", d.id)
				}
				if settings == nil {
					settings = map[string]string{}
				}
				kind, settings := migrateHealthOperation(parseHealthCheckType(d.kind), settings)
				kindName := kind.String()
				if kind == v1.HealthCheckType_HEALTH_CHECK_TYPE_UNSPECIFIED {
					kindName = d.kind
				}
				enabled := d.enabled && settings["reconfigurationRequired"] == ""
				if table == "health_checks" && settings["authenticationMode"] == "ExternalSecretProvider" && settings["reconfigurationRequired"] == "" {
					if err := migrateHealthBinding(ctx, tx, d.id, now, kind, settings); err != nil {
						return err
					}
				}
				metadata, err := json.Marshal(settings)
				if err != nil {
					return err
				}
				if _, err = tx.ExecContext(ctx, "UPDATE "+table+" SET type=?,metadata=?,enabled=?,updated_at=? WHERE id=?",
					kindName, string(metadata), enabled, now, d.id); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func migrateHealthOperation(kind v1.HealthCheckType, settings map[string]string) (v1.HealthCheckType, map[string]string) {
	objective := settings["verificationObjective"]
	auth := settings["authenticationMode"]
	hasCredentials := auth == "ExternalSecretProvider" || auth == "Direct"
	if settings["tls"] != "" && settings[health.TLSModeKey] != "" {
		settings["reconfigurationRequired"] = "ConflictingTransport"
	}
	delete(settings, "verificationObjective")
	delete(settings, "policyVersion")
	if kind == v1.HealthCheckType_HEALTH_CHECK_TYPE_GRPC {
		kind = v1.HealthCheckType_HEALTH_CHECK_TYPE_TCP
	}
	switch objective {
	case "NetworkReachability":
		settings[health.OperationKey] = health.OperationConnect
	case "SecureConnectivity":
		if kind != v1.HealthCheckType_HEALTH_CHECK_TYPE_TLS {
			settings[health.OperationKey] = health.OperationTLSHandshake
		}
	case "", "ProtocolAvailability", "OperationalHealth", "DNSResolution":
	default:
		settings["reconfigurationRequired"] = "UnsupportedMonitoringOperation"
	}
	if hasCredentials && objective != "OperationalHealth" {
		delete(settings, health.OperationKey)
		settings["reconfigurationRequired"] = "CredentialSourceRequiresReadiness"
	}
	switch kind {
	case v1.HealthCheckType_HEALTH_CHECK_TYPE_REDIS, v1.HealthCheckType_HEALTH_CHECK_TYPE_GRPC_HEALTH:
		if settings[health.TLSModeKey] == "" && settings["tls"] == "false" {
			settings[health.TLSModeKey] = health.TLSDisabled
		}
	case v1.HealthCheckType_HEALTH_CHECK_TYPE_POSTGRES:
		if !hasCredentials && settings[health.TLSModeKey] == "" && settings[health.OperationKey] != health.OperationConnect {
			settings["reconfigurationRequired"] = "SelectPostgresTransport"
			if settings[health.OperationKey] == health.OperationTLSHandshake {
				delete(settings, health.OperationKey)
			}
		}
	}
	delete(settings, "tls")
	if !hasCredentials {
		delete(settings, "credentialOperation")
	}
	settings = health.ConfigureNewCheck(kind, settings)
	if settings["reconfigurationRequired"] == "" {
		candidate := maps.Clone(settings)
		delete(candidate, "policyScope")
		if err := health.ValidateConfiguration(kind, candidate); err != nil {
			settings["reconfigurationRequired"] = "UnsupportedMonitoringOperation"
		}
	}
	return kind, settings
}

func migrateHealthBinding(ctx context.Context, tx *Tx, id, revision string, kind v1.HealthCheckType, metadata map[string]string) error {
	var document string
	err := tx.QueryRowContext(ctx, "SELECT document FROM health_secret_bindings WHERE check_id=?", id).Scan(&document)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var binding secrets.Binding
	if json.Unmarshal([]byte(document), &binding) != nil {
		return fmt.Errorf("health operation migration: invalid binding for %s", id)
	}
	// Pausing an instance, environment or endpoint does not change its recipient.
	// Migration checks the approval against that same recipient without making a
	// paused resource executable. Runtime admission still uses readCheckTarget.
	saved, err := readHealthMigrationTarget(ctx, tx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	t := health.Target{Check: saved.Check, Address: saved.Address, Port: saved.Port, Path: saved.Path, ServiceID: saved.ServiceID, EnvironmentID: saved.EnvironmentID, Source: "Core"}
	if binding.CheckID != id || binding.Updated != saved.Check.Metadata["_registryRevision"] || binding.Configuration != health.CredentialFingerprint(t) {
		return nil
	}
	saved.Check.Type, saved.Check.Metadata = kind, metadata
	binding.Configuration, binding.Updated = health.CredentialFingerprint(t), revision
	raw, err := json.Marshal(binding)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE health_secret_bindings SET document=? WHERE check_id=?", string(raw), id)
	return err
}

func readHealthMigrationTarget(ctx context.Context, tx *Tx, id string) (HealthCheckTarget, error) {
	check := &v1.HealthCheck{}
	target := HealthCheckTarget{Check: check}
	var kind, metadata, updated string
	err := tx.QueryRowContext(ctx, `
		SELECT hc.id,hc.instance_id,COALESCE(hc.endpoint_id,''),hc.type,hc.metadata,
		       hc.interval_seconds,hc.timeout_seconds,hc.updated_at,
		       d.environment_id,d.service_id,i.address,COALESCE(e.port,i.port),COALESCE(e.path,'')
		FROM health_checks hc
		JOIN service_instances i ON i.id=hc.instance_id AND i.deleted_at IS NULL
		JOIN service_deployments d ON d.id=i.deployment_id AND d.deleted_at IS NULL
		JOIN services s ON s.id=d.service_id AND s.deleted_at IS NULL
		JOIN environments env ON env.id=d.environment_id AND env.deleted_at IS NULL
		LEFT JOIN endpoints e ON e.id=hc.endpoint_id AND e.instance_id=i.id AND e.deleted_at IS NULL
		WHERE hc.id=? AND hc.deleted_at IS NULL
		  AND (COALESCE(hc.endpoint_id,'')='' OR e.id IS NOT NULL)`, id).Scan(
		&check.Id, &check.InstanceId, &check.EndpointId, &kind, &metadata,
		&check.IntervalSeconds, &check.TimeoutSeconds, &updated,
		&target.EnvironmentID, &target.ServiceID, &target.Address, &target.Port, &target.Path)
	if err != nil {
		return target, err
	}
	check.Type = parseHealthCheckType(kind)
	if err := json.Unmarshal([]byte(metadata), &check.Metadata); err != nil {
		return target, fmt.Errorf("health operation migration: invalid metadata for %s", id)
	}
	if check.Metadata == nil {
		check.Metadata = map[string]string{}
	}
	check.Metadata["_registryRevision"] = updated
	return target, nil
}
