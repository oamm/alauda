package health

import (
	"context"
	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/secrets"
	"testing"
)

func TestReusableGroupBindingRequiresExactAuthorizedConsumer(t *testing.T) {
	profile := secrets.Profile{ID: "fixture", Type: "Infisical", Method: "TokenAuth", Endpoint: "https://provider.example", AccessTokenEnv: "ALAUDA_INFISICAL_TEST_TOKEN"}
	provider := secrets.Provider{ID: "provider", Name: "Fixture", Type: "Infisical", Method: "TokenAuth", Profile: profile.ID, Endpoint: profile.Endpoint, Project: "project", Path: "/", Source: "Core", Enabled: true, Revision: 1, Timeout: 2, Mappings: []secrets.EnvironmentMapping{{Environment: "development", Remote: "dev"}, {Environment: "production", Remote: "prod"}}}
	target := Target{Check: &v1.HealthCheck{Id: "check", Type: v1.HealthCheckType_HEALTH_CHECK_TYPE_REDIS, Metadata: map[string]string{"authenticationMode": "ExternalSecretProvider", TLSModeKey: TLSVerifyFull}}, Address: "redis.example", Port: 6379, ServiceID: "service", EnvironmentID: "development", Source: "Core"}
	entry := secrets.Entry{Provider: provider, Reference: secrets.Reference{ID: "reference", ProviderID: provider.ID, GroupID: "group", Reusable: true, Name: "password", Alias: "password", Path: "/redis", Key: "PASSWORD", Enabled: true, Revision: 1}}
	for _, scenario := range []string{"valid", "alias rename", "destination changed", "environment changed", "unmapped environment", "Agent", "transport changed without reapproval", "reference location changed", "provider changed", "reference disabled", "group mismatch", "missing stamp"} {
		t.Run(scenario, func(t *testing.T) {
			current := target
			current.Check = &v1.HealthCheck{Id: target.Check.Id, Type: target.Check.Type, Metadata: map[string]string{"authenticationMode": "ExternalSecretProvider", TLSModeKey: TLSVerifyFull}}
			store := &credentialFixtureStore{entry: entry}
			runtime := &CredentialRuntime{Store: store, Profiles: map[string]secrets.Profile{profile.ID: profile}}
			dest, err := runtime.ConsumptionDestination(current)
			if err != nil {
				t.Fatal(err)
			}
			b := secrets.Binding{CheckID: current.Check.Id, GroupID: "group", CredentialID: "reference", CredentialStamp: entry.DefinitionStamp(), Destination: dest, Configuration: CredentialFingerprint(current)}
			switch scenario {
			case "alias rename":
				store.entry.Reference.Alias = "renamed"
				store.entry.Reference.Name = "renamed"
			case "destination changed":
				current.Address = "other.example"
			case "environment changed":
				current.EnvironmentID = "production"
			case "unmapped environment":
				current.EnvironmentID = "staging"
			case "Agent":
				current.Source = "Agent"
			case "transport changed without reapproval":
				current.Check.Metadata[TLSModeKey] = TLSRequired
			case "reference location changed":
				store.entry.Reference.Path = "/other"
			case "provider changed":
				store.entry.Provider.Revision++
			case "reference disabled":
				store.entry.Reference.Enabled = false
			case "group mismatch":
				b.GroupID = "other"
			case "missing stamp":
				b.CredentialStamp = ""
			}
			if scenario != "transport changed without reapproval" {
				b.Configuration = CredentialFingerprint(current)
			}
			err = runtime.ValidateMapping(context.Background(), current, b)
			if scenario == "valid" || scenario == "alias rename" {
				if err != nil {
					t.Fatal("valid binding rejected", err)
				}
			} else if err == nil {
				t.Fatal("changed consumer retained credential authority")
			}
		})
	}
}

func TestCredentialOperationsRemainProtocolSpecific(t *testing.T) {
	for _, tc := range []struct {
		typ       v1.HealthCheckType
		operation string
		valid     bool
	}{
		{v1.HealthCheckType_HEALTH_CHECK_TYPE_REDIS, "RedisPing", true},
		{v1.HealthCheckType_HEALTH_CHECK_TYPE_REDIS, "HttpsBearer", false},
		{v1.HealthCheckType_HEALTH_CHECK_TYPE_POSTGRES, "PostgresSelectOne", true},
		{v1.HealthCheckType_HEALTH_CHECK_TYPE_POSTGRES, "RedisPing", false},
		{v1.HealthCheckType_HEALTH_CHECK_TYPE_HTTPS, "HttpsBasic", true},
		{v1.HealthCheckType_HEALTH_CHECK_TYPE_HTTPS, "PostgresSelectOne", false},
	} {
		err := ValidateConfiguration(tc.typ, map[string]string{"authenticationMode": "ExternalSecretProvider", "credentialOperation": tc.operation})
		if (err == nil) != tc.valid {
			t.Fatal("operation crossed protocol boundary", tc.operation, err)
		}
	}
}
