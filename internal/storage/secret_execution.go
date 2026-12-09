package storage

import (
	"context"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/secrets"
)

// Check the target again after DNS, queueing and provider access.
func (d *Database) ValidateCredentialTarget(ctx context.Context, expected secrets.ExecutionTarget) error {
	repo := NewHealthRepository(d)
	check := &v1.HealthCheck{InstanceId: expected.Instance, EndpointId: expected.Endpoint, Type: v1.HealthCheckType(expected.Protocol)}
	if expected.Instance == "" && expected.Draft {
		check.DirectTarget = &v1.DirectHealthTarget{EnvironmentId: expected.Environment, Address: expected.Host, Port: expected.Port, Path: expected.Path}
	}
	if expected.Instance != "" {
		check.ExecutionEnvironmentId = expected.Environment
	}
	var t HealthCheckTarget
	var err error
	if expected.Draft {
		t, err = repo.ResolveHealthTarget(ctx, check, true)
	} else {
		t, err = readCheckTarget(ctx, d.QueryRow, expected.Check, true, true)
	}
	if err != nil || t.ServiceID != expected.Service || t.EnvironmentID != expected.Environment || t.Address != expected.Host || t.Port != expected.Port || t.Path != expected.Path ||
		t.Check.GetInstanceId() != expected.Instance || t.Check.GetEndpointId() != expected.Endpoint {
		return secrets.Code("SecretBindingRevisionMismatch")
	}
	if expected.Draft {
		return nil
	}
	live := health.Target{Check: t.Check, Address: t.Address, Port: t.Port, Path: t.Path, ServiceID: t.ServiceID, EnvironmentID: t.EnvironmentID, Source: "Core"}
	if health.CredentialFingerprint(live) != expected.Stamp {
		return secrets.Code("SecretBindingRevisionMismatch")
	}
	return nil
}
