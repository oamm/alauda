package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/secrets"
	"github.com/company/service-registry/internal/storage"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPersistedRedisCredentialBindingExecution(t *testing.T) {
	for _, source := range []string{"deployment", "UniversalAuth", "TokenAuth", "RuntimeUniversalAuth", "RuntimeTokenAuth", "RuntimeGroupTokenAuth", "RuntimeGroupTokenAuthACL", "RuntimeGroupTokenAuthStandalone"} {
		t.Run(source, func(t *testing.T) { testPersistedRedisCredentialBindingExecution(t, source) })
	}
}

func testPersistedRedisCredentialBindingExecution(t *testing.T, source string) {
	t.Helper()
	acl := strings.HasSuffix(source, "ACL")
	standalone := strings.HasSuffix(source, "Standalone")
	source = strings.TrimSuffix(source, "Standalone")
	source = strings.TrimSuffix(source, "ACL")
	applicationManaged := source != "deployment"
	groupMode := strings.Contains(source, "Group")
	runtimeRegistration := strings.HasPrefix(source, "Runtime")
	tokenAuth := strings.HasSuffix(source, "TokenAuth")
	f := newPublicFixture(t)
	const canary = "fixture-password-7z9"
	const rotatedCanary = "fixture-password-7z8"
	var rotated, rejectAuthentication atomic.Bool
	var authAttempts atomic.Int32
	var logs bytes.Buffer
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(previousLogger)
	spans := tracetest.NewInMemoryExporter()
	tracer := trace.NewTracerProvider(trace.WithSyncer(spans))
	previousTracer := otel.GetTracerProvider()
	otel.SetTracerProvider(tracer)
	defer otel.SetTracerProvider(previousTracer)
	defer func() {
		traceData := fmt.Sprint(spans.GetSpans())
		for _, s := range []string{canary, rotatedCanary, "test-bootstrap", "test-provider-session"} {
			if strings.Contains(logs.String(), s) || strings.Contains(traceData, s) {
				t.Error("credential leaked into logs or traces")
			}
		}
	}()
	var gets atomic.Int32
	var retrievalFailure atomic.Int32
	inf := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/universal-auth/login":
			if tokenAuth {
				t.Error("Token Auth attempted Universal Auth login")
			}
			fmt.Fprint(w, `{"accessToken":"test-provider-session","expiresIn":600,"tokenType":"Bearer"}`)
		case "/api/status":
			if !tokenAuth || r.Header.Get("Authorization") != "" {
				t.Error("unexpected authentication on connectivity probe")
			}
			fmt.Fprint(w, `{}`)
		case "/api/v4/secrets/USER":
			gets.Add(1)
			fmt.Fprint(w, `{"secret":{"workspace":"project","environment":"prod","secretPath":"/redis","secretKey":"USER","secretValue":"fixture-user","type":"shared"}}`)
		case "/api/v4/secrets/MONITOR":
			switch retrievalFailure.Load() {
			case 1:
				w.WriteHeader(404)
				return
			case 2:
				w.WriteHeader(401)
				return
			case 3:
				w.WriteHeader(403)
				return
			case 4:
				w.WriteHeader(503)
				return
			}
			if r.Header.Get("Authorization") != "Bearer test-provider-session" {
				t.Error("approved secret read did not authenticate")
			}
			gets.Add(1)
			value := canary
			if rotated.Load() {
				value = rotatedCanary
			}
			fmt.Fprintf(w, `{"secret":{"workspace":"project","environment":"prod","secretPath":"/redis","secretKey":"MONITOR","secretValue":"%s","type":"shared"}}`, value)
		default:
			w.WriteHeader(404)
		}
	}))
	defer inf.Close()
	redis, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: inf.TLS.Certificates})
	if err != nil {
		t.Fatal(err)
	}
	defer redis.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := redis.Accept()
			if err != nil {
				return
			}
			func() {
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(5 * time.Second))
				auth := fmt.Sprintf("*2\r\n$4\r\nAUTH\r\n$%d\r\n%s\r\n", len(canary), canary)
				if acl {
					auth = fmt.Sprintf("*3\r\n$4\r\nAUTH\r\n$12\r\nfixture-user\r\n$%d\r\n%s\r\n", len(canary), canary)
				}
				buf := make([]byte, len(auth))
				if n, err := io.ReadFull(conn, buf); err != nil {
					if n != 0 {
						t.Error("Redis received an incomplete AUTH")
					}
					return
				}
				if string(buf) != auth && string(buf) != strings.Replace(auth, canary, rotatedCanary, 1) {
					t.Error("Redis received an invalid AUTH")
					return
				}
				authAttempts.Add(1)
				if rejectAuthentication.Load() || rotated.Load() && string(buf) == auth {
					io.WriteString(conn, "-WRONGPASS rejected\r\n")
					return
				}
				io.WriteString(conn, "+OK\r\n")
				var ping [14]byte
				if _, err := io.ReadFull(conn, ping[:]); err != nil || string(ping[:]) != "*1\r\n$4\r\nPING\r\n" {
					t.Error("expected PING")
					return
				}
				io.WriteString(conn, "+PONG\r\n")
			}()
		}
	}()
	defer func() { redis.Close(); <-done }()
	port := redis.Addr().(*net.TCPAddr).Port
	p := secrets.Profile{ID: "deployment", Type: "Infisical", Method: "UniversalAuth", Endpoint: inf.URL, ClientIDEnv: "ALAUDA_INFISICAL_FIXTURE_ID", ClientSecretEnv: "ALAUDA_INFISICAL_FIXTURE_SECRET"}
	cfg := &config.Config{Auth: config.AuthConfig{Enabled: true}}
	cfg.Server.DevMode = true
	cfg.SecretProviders.EnableDevelopmentResolution = !groupMode
	if applicationManaged {
		t.Setenv("ALAUDA_INFISICAL_CUSTODY_KEY", "")
		cfg.Server.TLSCert, cfg.Server.TLSKey = "fixture.crt", "fixture.key"
		cfg.SecretProviders.ApplicationCredentials = secrets.ApplicationCredentialConfig{
			AutomaticKeyFile: filepath.Join(t.TempDir(), "security", "custody.key"),
			Connections: []secrets.CredentialConnection{{ID: "monitoring", Endpoint: inf.URL,
				Environments: []string{f.environmentID}, Projects: []string{"project"},
				ProviderEnvironments: []string{"prod"}, Paths: []string{"/redis"}}},
		}
		if runtimeRegistration {
			cfg.SecretProviders.ApplicationCredentials.Connections = nil
			p.ID, p.Method = "", "UniversalAuth"
			if tokenAuth {
				p.Method = "TokenAuth"
			}
			if _, err := f.db.SaveNetworkRule(t.Context(), storage.AdminActor{Name: "fixture"}, "", health.NetworkRule{
				Name: "Infisical origin", Justification: "Isolated integration fixture", Action: "Allow",
				DestinationType: "IP", Destination: "127.0.0.1", Ports: strings.TrimPrefix(inf.URL, "https://127.0.0.1:"),
				Protocol: "secret-provider-https", EnvironmentID: f.environmentID, ServiceID: health.All, Source: "Core", Enabled: true,
			}, false); err != nil {
				t.Fatal(err)
			}
		} else {
			p = cfg.SecretProviders.ApplicationCredentials.Profiles()[0]
			if tokenAuth {
				p = cfg.SecretProviders.ApplicationCredentials.Profiles()[1]
			}
		}
	} else {
		t.Setenv(p.ClientIDEnv, "test-client")
		t.Setenv(p.ClientSecretEnv, "test-bootstrap")
		cfg.SecretProviders.AuthenticationProfiles = []secrets.Profile{p}
	}
	roots := x509.NewCertPool()
	roots.AddCert(inf.Certificate())
	executor := health.NewPolicyExecutor(health.TargetPolicy{Provider: f.db, Networks: []string{"127.0.0.1/32"}, NetworkSecurity: &health.NetworkDeployment{ManagementMode: health.PolicyOnly}, TrustedRoots: roots})
	f.mux = http.NewServeMux()
	RegisterRoutesWithDiscovery(f.mux, f.db, cfg, nil, executor)
	if !runtimeRegistration {
		allowFixtureConnection(t, f, "secret-provider-https", strings.TrimPrefix(inf.URL, "https://127.0.0.1:"))
	}
	allowFixtureConnection(t, f, "redis", strconv.Itoa(port))
	req := func(method, path string, input any, code int, out any) {
		t.Helper()
		var body string
		if input != nil {
			raw, _ := json.Marshal(input)
			body = string(raw)
		}
		r := httptest.NewRequest(method, "https://fixture.example"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+f.token)
		w := httptest.NewRecorder()
		f.mux.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s %s returned %d: %.500s", method, path, w.Code, w.Body.String())
		}
		if strings.Contains(path, secretGroupsPath) && w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("group response can be cached")
		}
		if strings.Contains(w.Body.String(), canary) || strings.Contains(w.Body.String(), rotatedCanary) || strings.Contains(w.Body.String(), "test-bootstrap") || strings.Contains(w.Body.String(), "test-provider-session") {
			t.Fatal("API leaked credential")
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	if standalone {
		req("POST", networkAPI, health.NetworkRule{Name: "Standalone Redis fixture", Action: "Allow", DestinationType: "IP",
			Destination: "127.0.0.1", Protocol: "redis", Ports: strconv.Itoa(port), EnvironmentID: f.environmentID,
			ServiceID: health.All, Source: "Core", Enabled: true}, 201, nil)
	}
	reg := requireRegistration(t, f.request("POST", registerRoute, fmt.Sprintf(`{"environment":"stg","instance":{"name":"redis","address":"127.0.0.1"},"endpoints":[{"name":"redis","kind":"redis","port":%d}]}`, port)))
	provider := secrets.Provider{Name: "Production", Profile: p.ID, Endpoint: inf.URL, Project: "project", ProviderEnvironment: "prod", Path: "/redis", Environment: f.environmentID, Source: "Core", Enabled: true, Timeout: 3}
	if applicationManaged {
		provider.CredentialSource = "Direct"
		provider.Method = p.Method
		provider.ProviderEnvironment = "prod"
		credentials := secrets.Credentials{ClientID: "test-client", ClientSecret: "test-bootstrap"}
		expectedVerification := "Connected"
		if tokenAuth {
			credentials = secrets.Credentials{AccessToken: "test-provider-session"}
			expectedVerification = "Connectivity verified"
		}
		req("POST", providersPath, providerInput{Provider: provider, Credentials: &credentials}, 200, &provider)
		if provider.Verification != expectedVerification {
			t.Fatal("saved provider verification does not match its evidence")
		}
		// Recreate the HTTP API, adapter and key handle while preserving the
		// database and persistent key file.
		f.mux = http.NewServeMux()
		RegisterRoutesWithDiscovery(f.mux, f.db, cfg, nil, executor)
	} else {
		other, err := storage.NewEnvironmentRepository(f.db).Create(t.Context(), &v1.CreateEnvironmentRequest{Key: "other", Name: "Other"})
		if err != nil {
			t.Fatal(err)
		}
		provider.Mappings = []secrets.EnvironmentMapping{{Environment: other.Id, Remote: "other"}, {Environment: f.environmentID, Remote: "prod"}}
		req("POST", providersPath, provider, 200, &provider)
	}
	reference := secrets.Reference{Name: "Monitoring password", ProviderID: provider.ID, Project: "project", ProviderEnvironment: "prod", Key: "MONITOR", Path: "/redis", Enabled: true, Role: "credential", Destination: secrets.Destination{Protocol: "redis", Host: "127.0.0.1", Port: port, Source: "Core", Service: f.serviceID, Environment: f.environmentID, Operation: "RedisPing"}}
	var group storage.SecretGroup
	if groupMode {
		group = storage.SecretGroup{Name: "Redis credentials", Enabled: true}
		register := func(name, key string) secrets.Reference {
			var out secrets.Reference
			req("POST", referencesPath, secrets.Reference{Name: name, Source: "External", ProviderID: provider.ID, Key: key, Path: "/redis", Enabled: true}, 200, &out)
			return out
		}
		reference = register("Monitoring password", "MONITOR")
		group.References = append(group.References, secrets.Reference{ID: reference.ID, Alias: "token"})
		if acl {
			var user secrets.Reference
			req("POST", referencesPath, map[string]any{
				"name": "Monitoring username", "source": "Local", "value": "fixture-user", "enabled": true,
			}, 200, &user)
			group.References = append(group.References, secrets.Reference{ID: user.ID, Alias: "login"})
		}
		groupRequest := func() map[string]any {
			refs := make([]map[string]string, 0, len(group.References))
			for _, member := range group.References {
				refs = append(refs, map[string]string{"id": member.ID, "alias": member.Alias})
			}
			return map[string]any{"name": group.Name, "enabled": group.Enabled, "revision": group.Revision, "references": refs}
		}
		req("POST", secretGroupsPath, groupRequest(), 200, &group)
		entry, e := f.db.SecretEntry(t.Context(), reference.ID, group.ID)
		if e != nil {
			t.Fatal(e)
		}
		reference.Approval = entry.DefinitionStamp()
		beforeListing := gets.Load()
		var unverified struct{ Items []referenceChoice }
		req("POST", bindingsPath+"/choices", map[string]any{"type": "redis", "instanceId": reg.Instance.ID, "endpointId": reg.Endpoints[0].ID, "metadata": map[string]string{"authenticationMode": "ExternalSecretProvider"}}, 200, &unverified)
		if len(unverified.Items) == 0 || gets.Load() != beforeListing {
			t.Fatal("listing required secret verification")
		}
		var verified struct {
			Items []struct{ Status, Preview string }
		}
		req("POST", secretGroupsPath+"/"+group.ID+"/test", map[string]any{"environmentId": f.environmentID, "referenceIds": []string{reference.ID}}, 200, &verified)

		if len(verified.Items) != 1 || verified.Items[0].Status != "Available" || verified.Items[0].Preview != "" {
			t.Fatal("group verification did not return a value-free status")
		}
		for _, scenario := range []struct {
			mode int32
			want string
		}{{1, "Not found"}, {2, "Access denied"}, {3, "Access denied"}, {4, "Provider unavailable"}} {
			retrievalFailure.Store(scenario.mode)
			verified.Items = nil
			req("POST", secretGroupsPath+"/"+group.ID+"/test", map[string]any{"environmentId": f.environmentID, "referenceIds": []string{reference.ID}}, 200, &verified)
			if len(verified.Items) != 1 || verified.Items[0].Status != scenario.want || verified.Items[0].Preview != "" {
				t.Fatal("retrieval failure classification", scenario.want)
			}
		}
		retrievalFailure.Store(0)
		unmapped, err := storage.NewEnvironmentRepository(f.db).Create(t.Context(), &v1.CreateEnvironmentRequest{Key: "unmapped", Name: "Unmapped"})
		if err != nil {
			t.Fatal(err)
		}
		req("POST", secretGroupsPath+"/"+group.ID+"/test", map[string]any{"environmentId": unmapped.Id, "referenceIds": []string{reference.ID}}, 200, &verified)
		if verified.Items[0].Status != "Configuration error" {
			t.Fatal("environment silently substituted")
		}
		req("POST", secretGroupsPath+"/"+group.ID+"/test", map[string]any{"environmentId": f.environmentID, "referenceIds": []string{"unknown"}}, 400, nil)
		gets.Store(0)
	} else {
		req("POST", referencesPath, reference, 200, &reference)
		req("POST", referencesPath+"/"+reference.ID+"/approve", map[string]any{"revision": reference.Revision}, 200, &reference)
	}
	checks := registerRoute + "/redis/health-checks"
	var id string
	direct := &directTargetInput{EnvironmentID: f.environmentID, Address: "127.0.0.1", Port: int32(port)}
	if standalone {
		var created struct{ HealthCheck struct{ ID string } }
		req("POST", "/registry.v1.HealthService/CreateHealthCheck", map[string]any{
			"name": "standalone", "type": "HEALTH_CHECK_TYPE_REDIS", "directTarget": direct, "enabled": true,
			"intervalSeconds": 30, "timeoutSeconds": 3, "metadata": map[string]string{"authenticationMode": "ExternalSecretProvider"},
		}, 200, &created)
		id = created.HealthCheck.ID
	} else {
		req("POST", checks+"?environment=stg", map[string]any{"name": "probe", "type": "redis", "endpoint": "redis", "metadata": map[string]string{"authenticationMode": "ExternalSecretProvider"}}, 201, nil)
		if err = f.db.QueryRow(context.Background(), "SELECT id FROM health_checks WHERE instance_id=?", reg.Instance.ID).Scan(&id); err != nil {
			t.Fatal(err)
		}
	}
	var state struct {
		Configuration string            `json:"configurationRevision"`
		Updated       string            `json:"checkUpdatedAt"`
		Choices       []referenceChoice `json:"choices"`
	}
	req("GET", bindingsPath+"/"+id, nil, 200, &state)
	choicesInput := map[string]any{"type": "redis", "metadata": map[string]string{"authenticationMode": "ExternalSecretProvider"}, "instanceId": reg.Instance.ID, "endpointId": reg.Endpoints[0].ID, "executionSource": "Core"}
	if standalone {
		delete(choicesInput, "instanceId")
		delete(choicesInput, "endpointId")
		choicesInput["directTarget"] = direct
	}
	if groupMode {
		for _, protocol := range []string{"redis", "https", "http", "postgres"} {
			for _, mode := range []string{"verify-full", "require"} {
				metadata := map[string]string{"authenticationMode": "ExternalSecretProvider"}
				if protocol == "redis" || protocol == "postgres" {
					metadata[health.TLSModeKey] = mode
				}
				input := map[string]any{"type": protocol, "metadata": metadata, "instanceId": reg.Instance.ID, "endpointId": reg.Endpoints[0].ID, "executionSource": "Core"}
				var listed struct{ Items []referenceChoice }
				req("POST", bindingsPath+"/choices", input, 200, &listed)
				if !slices.ContainsFunc(listed.Items, func(choice referenceChoice) bool { return choice.GroupID == group.ID }) {
					t.Fatal("group eligibility depended on protocol or alias", protocol, mode, listed)
				}
			}
		}
	}
	if groupMode {
		invalid := map[string]any{"type": "redis", "instanceId": reg.Instance.ID, "endpointId": reg.Endpoints[0].ID, "metadata": map[string]string{"tls": "true", "tlsMode": "verify-full"}}
		var rejected struct{ Errors map[string][]string }
		req("POST", bindingsPath+"/choices", invalid, 400, &rejected)
		if len(rejected.Errors["tlsMode"]) == 0 {
			t.Fatal("ambiguous TLS rejection omitted field diagnostic")
		}
	}
	var choices struct{ Items []referenceChoice }
	req("POST", bindingsPath+"/choices", choicesInput, 200, &choices)
	invalidDraft := healthPreviewInput{Type: "redis", InstanceID: reg.Instance.ID, EndpointID: reg.Endpoints[0].ID, ExecutionSource: "Core", TimeoutSeconds: 1, Metadata: map[string]string{"authenticationMode": "ExternalSecretProvider"}, CredentialMapping: &credentialMapping{CredentialID: "not-a-reference"}}
	req("POST", "/api/v1/health/test/run", invalidDraft, 400, nil)
	invalidDraft.CredentialMapping.CredentialID = reference.ID
	invalidDraft.CredentialMapping.UsernameID = "unregistered"
	req("POST", "/api/v1/health/test/run", invalidDraft, 400, nil)
	invalidDraft.CredentialMapping = nil
	invalidDraft.CheckID = "missing"
	req("POST", "/api/v1/health/test/run", invalidDraft, 400, nil)
	if gets.Load() != 0 {
		t.Fatal("invalid draft caused secret retrieval")
	}
	expectedChoices := 1
	if groupMode {
		expectedChoices = len(group.References) * 4
		invalidDraft.CheckID = ""
		if standalone {
			invalidDraft.InstanceID, invalidDraft.EndpointID, invalidDraft.DirectTarget = "", "", direct
		}
		invalidDraft.CredentialMapping = &credentialMapping{
			CredentialID: reference.ID, GroupID: group.ID, CredentialMappingID: "not-a-mapping",
		}
		req("POST", "/api/v1/health/test/run", invalidDraft, 404, nil)
		invalidDraft.CredentialMapping.GroupID = ""
		req("POST", "/api/v1/health/test/run", invalidDraft, 400, nil)
	}
	if len(choices.Items) != expectedChoices {
		t.Fatal("authorized mapping missing from configuration preview")
	}
	if len(state.Choices) != expectedChoices {
		t.Fatal("missing compatible reference")
	}
	mapping := secrets.Binding{GroupID: group.ID, CredentialID: reference.ID, CredentialStamp: reference.Approval, Configuration: state.Configuration, Updated: state.Updated}
	if groupMode {
		for _, member := range group.References {
			if member.ID == reference.ID {
				mapping.CredentialMappingID = member.MappingID
			}
		}
	}
	if acl {
		var userID string
		for _, r := range group.References {
			if r.Alias == "login" {
				userID = r.ID
			}
		}
		entry, err := f.db.SecretEntry(t.Context(), userID)
		if err != nil {
			t.Fatal(err)
		}
		mapping.UsernameID = entry.Reference.ID
		mapping.UsernameStamp = entry.DefinitionStamp()
	}
	req("PUT", bindingsPath+"/"+id, mapping, 200, nil)
	expectedReads := int32(1)
	var result struct {
		Evidence health.Evidence `json:"evidence"`
	}
	if groupMode {
		preview := healthPreviewInput{Type: "redis", InstanceID: reg.Instance.ID, EndpointID: reg.Endpoints[0].ID, ExecutionSource: "Core", TimeoutSeconds: 2, Metadata: map[string]string{"authenticationMode": "ExternalSecretProvider"}, CredentialMapping: &credentialMapping{GroupID: mapping.GroupID, CredentialMappingID: mapping.CredentialMappingID, UsernameGroupID: mapping.UsernameGroupID, CredentialID: mapping.CredentialID, CredentialRevision: mapping.CredentialStamp, UsernameID: mapping.UsernameID, UsernameRevision: mapping.UsernameStamp}}
		if standalone {
			preview.InstanceID, preview.EndpointID, preview.DirectTarget = "", "", direct
		}
		req("POST", "/api/v1/health/test/run", preview, 200, &result)
		if result.Evidence.Operational != "Healthy" || gets.Load() != expectedReads {
			t.Fatal("draft authentication did not complete PING/PONG", result.Evidence)
		}
		if acl {
			req("POST", "/api/v1/health/test/run", preview, 200, &result)
			if result.Evidence.Operational != "Healthy" || gets.Load() != expectedReads {
				t.Fatal("an equivalent authorized draft did not reuse its cached resolution", result.Evidence)
			}
		}
		expectedReads *= 2
	}
	run := func() {
		t.Helper()
		if standalone {
			var execution struct {
				Result struct{ Metadata map[string]string }
			}
			req("POST", "/registry.v1.HealthService/RunHealthCheck", map[string]string{"id": id}, 200, &execution)
			evidence := health.EvidenceFromMetadata(execution.Result.Metadata)
			if evidence == nil {
				t.Fatal("missing standalone execution evidence")
			}
			result.Evidence = *evidence
		} else {
			req("POST", checks+"/probe/run?environment=stg", nil, 200, &result)
		}
	}
	run()
	if result.Evidence.Outcome != "Passed" || result.Evidence.Operational != "Healthy" || gets.Load() != expectedReads {
		t.Fatalf("evidence: %+v", result.Evidence)
	}
	if acl {
		lastDiagnostic := func() health.DiagnosticStage {
			t.Helper()
			var raw string
			if err := f.db.QueryRow(t.Context(), "SELECT metadata FROM health_results WHERE health_check_id=? ORDER BY timestamp DESC LIMIT 1", id).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			var metadata map[string]string
			var diag health.Diagnostic
			if strings.Contains(raw, canary) || strings.Contains(raw, rotatedCanary) || json.Unmarshal([]byte(raw), &metadata) != nil || json.Unmarshal([]byte(metadata["diagnostics"]), &diag) != nil {
				t.Fatal("persisted diagnostics were missing or contained a credential")
			}
			for _, stage := range diag.Stages {
				if stage.Name == "SecretResolution" {
					return stage
				}
			}
			t.Fatal("missing secret resolution stage")
			return health.DiagnosticStage{}
		}
		refPath := referencesPath + "/" + reference.ID
		cachePath := refPath + "/cache"
		var cache secrets.CacheMetadata
		req("GET", cachePath, nil, 200, &cache)
		if cache.Status != "Cached" || cache.EffectiveTTLSeconds != 300 || cache.ExpiresAt == nil {
			t.Fatal("cache metadata did not describe the loaded credential", cache)
		}
		retrievalFailure.Store(4)
		run()
		if result.Evidence.Operational != "Healthy" || gets.Load() != expectedReads {
			t.Fatal("provider outage affected a warm health check", result.Evidence)
		}
		if stage := lastDiagnostic(); len(stage.Credentials) != 2 || stage.Credentials[0].Outcome != "CacheHit" || stage.Credentials[1].Source != "LocalCustody" {
			t.Fatal("warm stage did not report sources for both credentials", stage)
		}
		var verification struct{ Result string }
		req("POST", refPath+"/test", map[string]any{"revision": reference.Revision, "environmentId": f.environmentID}, 200, &verification)
		if verification.Result != "Provider unavailable" {
			t.Fatal("fresh provider test reused the health cache", verification)
		}
		var afterFailure secrets.CacheMetadata
		req("GET", cachePath, nil, 200, &afterFailure)
		if afterFailure.ExpiresAt == nil || !cache.ExpiresAt.Equal(*afterFailure.ExpiresAt) {
			t.Fatal("failed verification changed the live cache expiry")
		}
		retrievalFailure.Store(0)
		draftReference := map[string]any{"source": "External", "providerId": provider.ID, "secretPath": reference.Path,
			"secretName": reference.Key, "testEnvironmentId": f.environmentID}
		var draftResult secrets.VerificationResult
		req("POST", referencesPath+"/test", draftReference, 200, &draftResult)
		expectedReads++
		if draftResult.Result != "Available" || draftResult.MaskedValue == "" || gets.Load() != expectedReads {
			t.Fatal("draft did not retrieve from the provider independently of the warm cache", draftResult)
		}
		var afterDraft secrets.CacheMetadata
		req("GET", cachePath, nil, 200, &afterDraft)
		if afterDraft.ExpiresAt == nil || !cache.ExpiresAt.Equal(*afterDraft.ExpiresAt) {
			t.Fatal("draft verification modified a persisted cache entry")
		}
		var checkedGroup struct {
			Resolved int
			Items    []secrets.MappingVerification
		}
		req("POST", secretGroupsPath+"/test", map[string]any{
			"testEnvironmentId": f.environmentID,
			"references":        []map[string]string{{"id": reference.ID, "alias": "primary"}, {"id": reference.ID, "alias": "secondary"}},
		}, 200, &checkedGroup)
		expectedReads++
		if checkedGroup.Resolved != 2 || gets.Load() != expectedReads {
			t.Fatal("draft group did not coalesce aliases for one resource in one environment", checkedGroup)
		}
		before := authAttempts.Load()
		rotated.Store(true)
		run()
		expectedReads++
		if result.Evidence.Operational != "Healthy" || gets.Load() != expectedReads || authAttempts.Load() != before+2 {
			t.Fatal("credential rotation did not recover through one refresh", result.Evidence)
		}
		if refresh := lastDiagnostic().Refresh; refresh == nil || !refresh.CacheInvalidated || refresh.Resolution != "CacheRefreshed" || refresh.AuthenticationRetry != "Passed" {
			t.Fatal("successful authentication refresh diagnostics are incomplete", refresh)
		}
		before = authAttempts.Load()
		rejectAuthentication.Store(true)
		retrievalFailure.Store(4)
		run()
		if refresh := lastDiagnostic().Refresh; result.Evidence.Code != "CredentialRejected" || refresh == nil || refresh.Resolution != "SecretProviderUnavailable" || refresh.AuthenticationRetry != "NotExecuted" || authAttempts.Load() != before+1 {
			t.Fatal("a failed refresh lost the initial authentication rejection", result.Evidence, refresh)
		}
		rejectAuthentication.Store(false)
		retrievalFailure.Store(0)
		run()
		expectedReads++
		if result.Evidence.Operational != "Healthy" || gets.Load() != expectedReads {
			t.Fatal("successful resolution did not recover after the provider outage", result.Evidence)
		}
		before = authAttempts.Load()
		rejectAuthentication.Store(true)
		run()
		expectedReads++
		if result.Evidence.Code != "CredentialRejected" || gets.Load() != expectedReads || authAttempts.Load() != before+2 {
			t.Fatal("rejected refreshed credential did not stop after one retry", result.Evidence)
		}
		rejectAuthentication.Store(false)
		req("DELETE", cachePath, nil, 204, nil)
		req("GET", cachePath, nil, 200, &cache)
		if cache.Status != "Not cached" {
			t.Fatal("explicit invalidation preserved cached values", cache)
		}
		before = authAttempts.Load()
		retrievalFailure.Store(4)
		run()
		if result.Evidence.Code != "SecretProviderUnavailable" || result.Evidence.Operational != "Unknown" || authAttempts.Load() != before {
			t.Fatal("cold provider outage attempted service authentication", result.Evidence)
		}
		retrievalFailure.Store(0)
		customTTL := 22
		reference.CacheTTLSeconds = &customTTL
		req("PUT", refPath, reference, 200, &reference)
		run()
		expectedReads++
		req("GET", cachePath, nil, 200, &cache)
		if result.Evidence.Operational != "Healthy" || cache.EffectiveTTLSeconds != customTTL || cache.Status != "Cached" {
			t.Fatal("TTL override did not apply to the existing binding", result.Evidence, cache)
		}
		provider.Name = "Updated provider"
		req("PUT", providersPath+"/"+provider.ID, provider, 200, &provider)
		req("GET", cachePath, nil, 200, &cache)
		run()
		if cache.Status != "Not cached" || result.Evidence.Code != "SecretBindingRevisionMismatch" || gets.Load() != expectedReads {
			t.Fatal("provider update permitted reuse of an earlier credential approval", result.Evidence, cache)
		}
	}
	reference.Enabled = false
	if groupMode {
		group.Enabled = false
		refs := make([]map[string]string, 0, len(group.References))
		for _, member := range group.References {
			refs = append(refs, map[string]string{"id": member.ID, "alias": member.Alias})
		}
		req("PUT", secretGroupsPath+"/"+group.ID, map[string]any{"name": group.Name, "enabled": false, "revision": group.Revision, "references": refs}, 200, &group)
	} else {
		req("PUT", referencesPath+"/"+reference.ID, reference, 200, &reference)
	}
	run()
	if result.Evidence.Operational != "Unknown" || gets.Load() != expectedReads {
		t.Fatal("revoked reference resolved")
	}
	if groupMode {
		var revoked struct{ Items []referenceChoice }
		req("POST", bindingsPath+"/choices", choicesInput, 200, &revoked)
		if len(revoked.Items) == 0 || slices.ContainsFunc(revoked.Items, func(choice referenceChoice) bool { return choice.GroupID != "" }) {
			t.Fatal("disabling the group should revoke only group-member choices")
		}
		req("GET", "/api/v1/discovery/Authentication.Grpc/resolve?environment=stg", nil, 200, nil)
		req("DELETE", secretGroupsPath+"/"+group.ID, map[string]any{"revision": group.Revision}, 409, nil)
		var binding struct{ Binding secrets.Binding }
		req("GET", bindingsPath+"/"+id, nil, 200, &binding)
		if binding.Binding.GroupID != group.ID || binding.Binding.Destination.Host != "127.0.0.1" {
			t.Fatal("consumption not bound to exact target")
		}
		req("DELETE", bindingsPath+"/"+id, map[string]any{"revision": binding.Binding.Revision}, 200, nil)
		req("DELETE", secretGroupsPath+"/"+group.ID, map[string]any{"revision": group.Revision}, 200, nil)
		for _, query := range []string{"SELECT document FROM secret_providers", "SELECT metadata FROM health_results", "SELECT COALESCE(changes,'') FROM audit_logs"} {
			rows, e := f.db.Query(t.Context(), query)
			if e != nil {
				t.Fatal(e)
			}
			for rows.Next() {
				var raw string
				rows.Scan(&raw)
				if strings.Contains(raw, canary) || strings.Contains(raw, "-7z9") {
					t.Fatal("verification persisted sensitive data")
				}
			}
			rows.Close()
		}
		return
	}
	var providers struct{ Items []secrets.Provider }
	req("GET", providersPath+"?environment="+f.environmentID, nil, 200, &providers)
	if len(providers.Items) != 1 || providers.Items[0].ID != provider.ID {
		t.Fatal("incorrect provider scope")
	}
	req("GET", providersPath+"?source=Agent", nil, 200, &providers)
	if len(providers.Items) != 0 {
		t.Fatal("provider leaked across executor filter")
	}
	req("GET", providersPath+"/profiles", nil, 200, nil)
	var verification secrets.ConnectionTest
	req("POST", providersPath+"/test", provider, 200, &verification)
	expectedResult, expectedAuthenticationStage := "Passed", "Passed"
	if tokenAuth {
		expectedResult, expectedAuthenticationStage = "ProviderAuthenticationNotVerified", "Not executed"
	}
	if verification.Result != expectedResult || verification.VerifiedAt.IsZero() || len(verification.Stages) != 7 ||
		verification.Stages[1].Status != "Passed" || verification.Stages[3].Status != "Passed" ||
		verification.Stages[4].Status != "Passed" || verification.Stages[5].Status != expectedAuthenticationStage ||
		verification.Stages[6].Status != "Not executed" || gets.Load() != expectedReads {
		t.Fatalf("connection verification did not preserve transport evidence or performed a secret read: %+v", verification)
	}
	req("POST", providersPath+"/"+provider.ID+"/test", map[string]any{"revision": provider.Revision - 1}, 409, nil)
	req("POST", providersPath+"/"+provider.ID+"/test", map[string]any{"revision": provider.Revision}, 200, nil)
	req("GET", providersPath+"/"+provider.ID+"/usages", nil, 200, nil)
	req("GET", referencesPath+"/"+reference.ID+"/usages", nil, 200, nil)
	var refs struct{ Items []secrets.Reference }
	req("GET", referencesPath+"?provider="+provider.ID, nil, 200, &refs)
	if len(refs.Items) != 1 || refs.Items[0].UsedBy != 1 || refs.Items[0].Approval != "" {
		t.Fatal("incorrect disabled reference projection")
	}
	var access struct{ Result string }
	req("POST", referencesPath+"/"+reference.ID+"/test", map[string]any{"revision": reference.Revision}, 200, &access)
	if access.Result == "Passed" || gets.Load() != expectedReads {
		t.Fatal("disabled reference was used")
	}
	req("DELETE", referencesPath+"/"+reference.ID, reference, 409, nil)
	req("DELETE", providersPath+"/"+provider.ID, provider, 409, nil)
	var binding struct {
		Binding secrets.Binding
		Stale   bool
	}
	req("GET", bindingsPath+"/"+id, nil, 200, &binding)
	if !binding.Stale {
		t.Fatal("disabled mapping should be stale")
	}
	req("DELETE", bindingsPath+"/"+id, map[string]any{"revision": binding.Binding.Revision}, 200, nil)
	req("DELETE", referencesPath+"/"+reference.ID, reference, 200, nil)
	req("DELETE", providersPath+"/"+provider.ID, provider, 200, nil)
	for _, query := range []string{"SELECT document FROM secret_providers", "SELECT document FROM secret_references", "SELECT document FROM health_secret_bindings", "SELECT metadata FROM health_checks", "SELECT metadata FROM health_results", "SELECT COALESCE(changes,'') FROM audit_logs"} {
		rows, err := f.db.Query(context.Background(), query)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var raw string
			if err = rows.Scan(&raw); err != nil {
				t.Fatal(err)
			}
			for _, s := range []string{canary, "test-provider-session", "test-bootstrap"} {
				if strings.Contains(raw, s) {
					t.Fatal("persistent credential found", query)
				}
			}
		}
		rows.Close()
	}
}
