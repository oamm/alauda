package health

import (
	"testing"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/secrets"
)

func TestCredentialUseIsBoundToTheOperation(t *testing.T) {
	for _, tc := range []struct {
		name, provider, protocol, operation, database, path string
		settings                                            map[string]string
		want                                                string
	}{
		{"HTTPS exact endpoint", "https", "https", "HttpsBearer", "", "/health", nil, ""},
		{"different path", "https", "https", "HttpsBearer", "", "/health", map[string]string{"path": "/status"}, "SecretBindingDenied"},
		{"different method", "https", "https", "HttpsBearer", "", "/health", map[string]string{"httpMethod": "HEAD"}, "SecretBindingDenied"},
		{"unapproved response processing", "https", "https", "HttpsBearer", "", "/health", map[string]string{"expectedBody": "test"}, "SecretBindingDenied"},
		{"HTTP exact endpoint", "http", "http", "HttpsBasic", "", "/health", nil, ""},
		{"HTTPS reference cannot be used over HTTP", "http", "https", "HttpsBasic", "", "/health", nil, "SecretBindingDenied"},
		{"HTTP reference cannot be used over HTTPS", "https", "http", "HttpsBasic", "", "/health", nil, "SecretBindingDenied"},
		{"HTTP definition with an HTTPS scheme", "http", "https", "HttpsBasic", "", "/health", map[string]string{"scheme": "https"}, ""},
		{"wrong application protocol", "https", "redis", "RedisPing", "", "", nil, "SecretBindingDenied"},
		{"unencrypted Redis", "redis", "redis", "RedisPing", "", "", map[string]string{TLSModeKey: TLSDisabled}, ""},
		{"pinned PostgreSQL database", "postgres", "postgres", "PostgresSelectOne", "monitor", "", nil, ""},
		{"wrong PostgreSQL operation", "postgres", "redis", "RedisPing", "", "", nil, "SecretBindingDenied"},
		{"generic TCP", "tcp", "redis", "RedisPing", "", "", nil, "SecretBindingDenied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			metadata := map[string]string{"authenticationMode": "ExternalSecretProvider"}
			for k, v := range tc.settings {
				metadata[k] = v
			}
			target := Target{ServiceID: "svc", EnvironmentID: "dev", Address: "service.example", Port: 8443, Path: tc.path, Check: &v1.HealthCheck{Type: ParseProviderType(tc.provider), Metadata: metadata}}
			dest := secrets.Destination{Service: target.ServiceID, Environment: target.EnvironmentID, Source: "Core", Host: target.Address, Port: 8443, Protocol: tc.protocol, Operation: tc.operation, Database: tc.database, Path: tc.path}
			_, err := (&CredentialRuntime{}).CredentialDestination(target, secrets.Reference{Destination: dest})
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || string(secrets.Diagnostic(err)) != tc.want {
				t.Fatalf("expected %s, got %v", tc.want, err)
			}
		})
	}
}
