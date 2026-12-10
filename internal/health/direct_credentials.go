package health

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/secrets"
)

// DirectCredentials is accepted only by the protected management and preview
// endpoints. User and secret are the fields required by the selected operation.
type DirectCredentials struct {
	Username []byte `json:"-"`
	Secret   []byte `json:"-"`
}

func DirectCredentialSettingsFields() []string {
	return []string{"authenticationMode", "credentialOperation", "scheme", TLSModeKey, OperationKey,
		"portOverride", "path", "httpMethod", "database"}
}

func DirectCredentialSettings(config map[string]string) string {
	// Preserve the sealed v1 domain for existing checks. New fixed operations
	// bind the envelope to the selected operation even when two share a path.
	operation := ""
	if op := fixedHTTPDefinition(config[OperationKey]); op != nil {
		operation = op.ID
	}
	fields := DirectCredentialSettingsFields()
	settings := make([]string, 0, len(fields)+1)
	for _, field := range fields {
		value := config[field]
		if field == OperationKey {
			value = operation
		}
		settings = append(settings, value)
	}
	return secrets.Digest(append(settings, "OperationalHealth"))
}

func (r *CredentialRuntime) directDestination(t Target) (secrets.Destination, string, error) {
	d, err := r.CredentialChoiceDestination(t)
	p, _ := providerFor(t.Check.GetType())
	config := t.Check.GetMetadata()
	if err != nil || !d.Valid() || config["authenticationMode"] != directAuthentication ||
		validateOperation(p, config) != nil {
		return d, "", secrets.Code("SecretBindingDenied")
	}
	binding := secrets.Digest([]any{"alauda:health:direct:v1", t.Check.GetId(), t.Check.GetInstanceId(),
		t.Check.GetEndpointId(), t.Check.GetType().String(), d, DirectCredentialSettings(config)})
	return d, binding, nil
}

func validDirectCredentials(d secrets.Destination, c DirectCredentials) bool {
	if len(c.Secret) == 0 || len(c.Secret) > 4096 || len(c.Username) > 256 ||
		strings.ContainsRune(string(c.Username), 0) || strings.ContainsRune(string(c.Secret), 0) {
		return false
	}
	switch d.Operation {
	case "HttpsBearer", "HttpsApiKey":
		return len(c.Username) == 0 && !strings.ContainsAny(string(c.Secret), "\r\n")
	case "RedisPing":
		return true
	case "PostgresSelectOne", "HttpsBasic":
		return len(c.Username) > 0
	}
	return false
}

func (r *CredentialRuntime) CanManageDirect() bool {
	return r != nil && r.DirectCustody != nil && r.DirectEnvelope != nil
}

func (r *CredentialRuntime) SealDirect(t Target, c DirectCredentials) (string, error) {
	d, binding, err := r.directDestination(t)
	if err != nil || !validDirectCredentials(d, c) {
		return "", secrets.Code("SecretResolutionFailed")
	}
	payload, err := json.Marshal([2][]byte{c.Username, c.Secret})
	if err != nil {
		return "", secrets.Code("SecretResolutionFailed")
	}
	defer clear(payload)
	return r.DirectCustody.SealBound(binding, payload)
}

func (e *Executor) authenticateDirect(ctx context.Context, x execution, original Target, result *v1.HealthResult) {
	r := e.credentials
	if !r.CanManageDirect() || !secrets.ExecutionAuthority(ctx).Execute {
		credentialFail(result, secrets.Code("SecretAccessDenied"))
		return
	}
	d, binding, err := r.directDestination(original)
	if err != nil {
		credentialFail(result, err)
		return
	}
	b := secrets.Binding{CheckID: original.Check.GetId(), Revision: "direct"}
	resolve := func() (user, key []byte, err error) {
		live := secrets.ExecutionTarget{Check: b.CheckID, Instance: original.Check.InstanceId, Endpoint: original.Check.EndpointId, Protocol: int32(original.Check.Type),
			Service: original.ServiceID, Environment: original.EnvironmentID, Host: original.Address, Port: original.Port,
			Path: original.Path, Stamp: CredentialFingerprint(original), Draft: original.DraftDirect != nil}
		verify := func() error {
			if err := r.Store.ValidateCredentialTarget(ctx, live); err != nil {
				return err
			}
			decision := x.authorizeDial(ctx)
			if decision.Decision != "Allowed" {
				x.diag.Policy = &decision.DiagnosticPolicy
				return secrets.Code("SecretBindingDenied")
			}
			return nil
		}
		if err := verify(); err != nil {
			return nil, nil, err
		}
		if err := r.audit(ctx, original, b, result.Id, "", "", "health.direct.access", "Attempted"); err != nil {
			return nil, nil, secrets.Code("SecretAccessDenied")
		}
		if input := original.DraftDirect; input != nil {
			if !validDirectCredentials(d, *input) {
				return nil, nil, secrets.Code("SecretResolutionFailed")
			}
			return input.Username, input.Secret, nil
		}
		envelope, err := r.DirectEnvelope(ctx, b.CheckID)
		if err != nil || envelope == "" {
			return nil, nil, secrets.Code("SecretNotFound")
		}
		payload, err := r.DirectCustody.OpenBound(binding, envelope)
		if err != nil {
			return nil, nil, err
		}
		defer clear(payload)
		var fields [2][]byte
		if json.Unmarshal(payload, &fields) != nil || !validDirectCredentials(d, DirectCredentials{fields[0], fields[1]}) {
			return fields[0], fields[1], secrets.Code("SecretResolutionFailed")
		}
		if err = verify(); err != nil {
			return fields[0], fields[1], err
		}
		current, err := r.DirectEnvelope(ctx, b.CheckID)
		if err != nil || current != envelope {
			return fields[0], fields[1], secrets.Code("SecretBindingRevisionMismatch")
		}
		return fields[0], fields[1], nil
	}
	x.runAuthenticated(ctx, d, resolve, result)
	auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	if err := r.audit(auditCtx, original, b, result.Id, "", "", "health.direct.execute", result.Metadata["reasonCode"]); err != nil {
		credentialFail(result, secrets.Code("SecretAccessDenied"))
		x.diag.operationalState = ""
	}
}
