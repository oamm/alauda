package api

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Opt in with an SDK project, including a historical checkout, without binding CI
// to a developer-specific SDK location. All service data and credentials are local.
func TestDiscoveryDotNetSDK(t *testing.T) {
	project := os.Getenv("ALAUDA_TEST_SDK_PROJECT")
	if project == "" {
		t.Skip("set ALAUDA_TEST_SDK_PROJECT to an Alauda.csproj checkout")
	}
	f := newPublicFixture(t)
	requireRegistration(t, f.request("POST", registerRoute, `{"environment":"stg","instance":{"name":"cache","address":"cache.example"},"endpoints":[{"name":"default","kind":"tcp","port":6379}]}`))
	for _, item := range []struct{ path, body string }{{"/api/v1/services", `{"name":"Redis"}`}, {"/api/v1/environments", `{"key":"staging","name":"Staging"}`}} {
		if w := f.request("POST", item.path, item.body); w.Code != 201 {
			t.Fatal(w.Body.String())
		}
	}
	requireRegistration(t, f.request("POST", "/api/v1/services/Redis/instances", `{"environment":"staging","instance":{"name":"redis","address":"redis.example"},"endpoints":[{"name":"default","kind":"tcp","port":6379}]}`))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v1/discovery/") && (r.Header.Get("X-Alauda-Consumer") != "sdk-fixture" || r.Header.Get("X-Alauda-Consumer-Namespace") != "Staging") {
			t.Error("SDK omitted configured consumer attribution")
		}
		f.mux.ServeHTTP(w, r)
	}))
	defer server.Close()
	dir := t.TempDir()
	escaped := new(strings.Builder)
	if err := xml.EscapeText(escaped, []byte(project)); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"Fixture.csproj": `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><OutputType>Exe</OutputType><TargetFramework>net10.0</TargetFramework><ImplicitUsings>enable</ImplicitUsings><Nullable>enable</Nullable></PropertyGroup><ItemGroup><ProjectReference Include="` + escaped.String() + `" /></ItemGroup></Project>`,
		"Program.cs": `using Alauda.Client;
using Alauda.Configuration;
using Alauda.Exceptions;
using Alauda.Models.Health;
using Alauda.Models.Instances;
var origin = new Uri(Environment.GetEnvironmentVariable("FIXTURE_ORIGIN")!);
using var transport = new HttpClient(new HttpClientHandler { AllowAutoRedirect = false }) { BaseAddress = origin };
using var client = new AlaudaClient(transport, new AlaudaClientOptions { BaseAddress = origin, AccessToken = Environment.GetEnvironmentVariable("FIXTURE_TOKEN"), Environment = "stg", ConsumerName = "sdk-fixture", ConsumerNamespace = "Staging", ConsumerTransportDisablesRedirects = true, MaxRetries = 0 });
var endpoint = await client.Discovery.ResolveAsync("Authentication.Grpc");
if (endpoint.GetHostPort() != "cache.example:6379") throw new Exception("Endpoint mismatch");
var redis = await client.Discovery.ResolveAsync("Redis", "staging");
if (redis.GetHostPort() != "redis.example:6379") throw new Exception("Unmonitored Redis not resolved");
var list = await client.Discovery.ListAsync("Authentication.Grpc");
if (list.Instances.Count != 1) throw new Exception("Unmonitored instance missing");
try { await client.Discovery.ResolveAsync("Authentication.Grpc", "stg", health: "healthy"); throw new Exception("Unknown health passed healthy-only"); }
catch (AlaudaApiException ex) when (ex.StatusCode == 404) { }
try { await client.Discovery.ResolveAsync("Authentication.Grpc", "Staging"); throw new Exception("Display name aliased environment key"); }
catch (AlaudaApiException ex) when (ex.StatusCode == 404) { }
var check = await client.Health.CreateCheckAsync("Authentication.Grpc", "cache", "stg",
    new AlaudaHealthCheckCreate { Name = "monitor", Endpoint = "default", Type = "redis",
        Metadata = new Dictionary<string, string> { ["tlsMode"] = "disable" } });
if (check.Metadata?["tlsMode"] != "disable" || check.Type != "redis") throw new Exception("Health check configuration did not round-trip");
var checks = await client.Health.ListChecksPageAsync("Authentication.Grpc", "cache", "stg");
if (checks.Checks.Count != 1 || checks.Checks[0].Name != "monitor") throw new Exception("Health check missing from list");
var result = await client.Health.RunCheckAsync("Authentication.Grpc", "cache", "monitor", "stg");
if (result.Success || result.HealthState != "Unknown") throw new Exception("Blocked check was not reported as Unknown");
var shared = await client.Instances.RegisterAsync("Authentication.Grpc", new AlaudaRegistration
{
    Environment = "stg", Environments = ["stg", "staging"],
    Instance = new AlaudaInstanceRegistration { Name = "sdk-shared", Address = "shared.example" }
});
var secondary = await client.Instances.GetAsync("Authentication.Grpc", "sdk-shared", "staging");
if (shared.Instance.EnvironmentIds.Count != 2 || shared.Instance.Id != secondary.Id ||
    !shared.Instance.EnvironmentIds.SequenceEqual(secondary.EnvironmentIds)) throw new Exception("Shared instance membership did not round-trip");
Console.WriteLine("SDK discovery, shared registration, and scoped health execution passed.");`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "dotnet", "run", "--project", filepath.Join(dir, "Fixture.csproj"), "--verbosity", "quiet")
	cmd.Env = append(os.Environ(), "FIXTURE_ORIGIN="+server.URL+"/", "FIXTURE_TOKEN="+f.token)
	output, err := cmd.CombinedOutput()
	safe := strings.ReplaceAll(string(output), f.token, "[redacted]")
	if err != nil {
		t.Fatalf("SDK integration: %v: %s", err, safe)
	}
	t.Log(safe)
}

func TestDiscoveryWithoutMonitoringAndValidation(t *testing.T) {
	f := newPublicFixture(t)
	requireRegistration(t, f.request("POST", registerRoute, `{"environment":"stg","instance":{"name":"cache","address":"cache.example"},"endpoints":[{"name":"default","kind":"tcp","port":6379}]}`))
	resolve := "/api/v1/discovery/Authentication.Grpc/resolve?environment=stg&health=usable"
	assertUnknown := func() {
		t.Helper()
		w := f.request("GET", resolve, "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"healthState":"Unknown"`) {
			t.Fatalf("unmonitored resolve: %d %s", w.Code, w.Body.String())
		}
	}
	assertUnknown()
	w := f.request("POST", registerRoute+"/cache/health-checks?environment=stg", `{"name":"ping","endpoint":"default","type":"redis"}`)
	if w.Code != 201 {
		t.Fatalf("check: %s", w.Body.String())
	}
	assertUnknown()
	// Invalid/missing monitoring credentials must not trigger secret resolution.
	if _, err := f.db.Exec(t.Context(), `UPDATE health_checks SET metadata='{"authenticationMode":"ExternalSecretProvider"}'`); err != nil {
		t.Fatal(err)
	}
	assertUnknown()
	if _, err := f.db.Exec(t.Context(), "UPDATE health_checks SET enabled=0"); err != nil {
		t.Fatal(err)
	}
	assertUnknown()
	for _, tc := range []struct {
		query  string
		status int
		code   string
	}{
		{"", 400, "validation_failed"}, {"?environment=stg&health=true", 400, "validation_failed"}, {"?environment=Staging", 404, "environment_not_found"}, {"?environment=stg&health=healthy", 404, "no_healthy_instance"},
	} {
		w := f.request("GET", "/api/v1/discovery/Authentication.Grpc/resolve"+tc.query, "")
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if w.Header().Get("X-Correlation-ID") == "" {
			t.Fatal("missing discovery correlation")
		}
		if w.Code != tc.status || body["code"] != tc.code {
			t.Fatalf("%s: %d %s", tc.query, w.Code, w.Body.String())
		}
	}
}
