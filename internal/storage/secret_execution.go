package storage

import (
	"context"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/secrets"
)

// Check the registered target again after DNS, queueing and provider access.
func (d *Database) ValidateCredentialTarget(ctx context.Context, expected secrets.RegisteredTarget) error {
	repo := NewHealthRepository(d)
	t, s, err := repo.PreviewHealthTarget(ctx, expected.Instance, expected.Endpoint)
	if err != nil || s != expected.Service || t.EnvironmentID != expected.Environment || t.Address != expected.Host || t.Port != expected.Port || t.Path != expected.Path {
		return secrets.Code("SecretBindingRevisionMismatch")
	}
	if expected.Draft {
		return nil
	}
	t, err = repo.GetHealthCheckTarget(ctx, expected.Check)
	if err != nil {
		return secrets.Code("SecretBindingRevisionMismatch")
	}
	live := health.Target{Check: t.Check, Address: t.Address, Port: t.Port, Path: t.Path, ServiceID: t.ServiceID, EnvironmentID: t.EnvironmentID, Source: "Core"}
	if health.CredentialFingerprint(live) != expected.Stamp {
		return secrets.Code("SecretBindingRevisionMismatch")
	}
	return nil
}
