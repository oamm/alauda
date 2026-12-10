package api

import (
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/secrets"
	"github.com/company/service-registry/internal/storage"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
)

type credentialMapping struct {
	CredentialMappingID string `json:"credentialMappingId,omitempty"`
	UsernameMappingID   string `json:"usernameMappingId,omitempty"`
	GroupID             string `json:"groupId,omitempty"`
	UsernameGroupID     string `json:"usernameGroupId,omitempty"`
	CredentialID        string `json:"credentialId"`
	CredentialRevision  string `json:"credentialRevision"`
	UsernameID          string `json:"usernameId,omitempty"`
	UsernameRevision    string `json:"usernameRevision,omitempty"`
}

type directTargetInput struct {
	EnvironmentID string `json:"environmentId"`
	Address       string `json:"address"`
	Port          int32  `json:"port,omitempty"`
	Path          string `json:"path,omitempty"`
}

func (d *directTargetInput) target() *v1.DirectHealthTarget {
	if d == nil {
		return nil
	}
	return &v1.DirectHealthTarget{EnvironmentId: d.EnvironmentID, Address: d.Address, Port: d.Port, Path: d.Path}
}

type healthPreviewInput struct {
	ExecutionEnvironmentID string                 `json:"executionEnvironmentId,omitempty"`
	CredentialMapping      *credentialMapping     `json:"credentialMapping,omitempty"`
	DirectCredentials      *directCredentialInput `json:"directCredentials,omitempty"`
	CheckID                string                 `json:"checkId,omitempty"`
	InstanceID             string                 `json:"instanceId"`
	EndpointID             string                 `json:"endpointId,omitempty"`
	DirectTarget           *directTargetInput     `json:"directTarget,omitempty"`
	Type                   string                 `json:"type"`
	TimeoutSeconds         int32                  `json:"timeoutSeconds"`
	IntervalSeconds        int32                  `json:"intervalSeconds,omitempty"`
	ExecutionSource        string                 `json:"executionSource,omitempty"`
	AgentID                string                 `json:"agentId,omitempty"`
	Metadata               map[string]string      `json:"metadata,omitempty"`
}

func registerHealthMonitoring(mux *http.ServeMux, db *storage.Database, executor *health.Executor, agentsEnabled bool) {
	repo := storage.NewHealthRepository(db)
	mux.HandleFunc("/api/v1/health/providers", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		showAgents := agentsEnabled
		if !showAgents {
			if p, ok := auth.PrincipalFromContext(r.Context()); ok && p.UserID != "" && p.ApplicationKeyID == "" && auth.HasScope(p.Scopes, "agents.read") {
				var err error
				showAgents, err = db.HasAssignedAgent(r.Context())
				if adminError(w, err) {
					return
				}
			}
		}
		writeJSON(w, 200, map[string]any{"providers": health.Definitions(), "technologies": health.Technologies(), "minimumTLSMode": executor.MinimumTLSMode(), "agentAdministration": showAgents, "externalAuthenticationAvailable": executor.SupportsCredentials() && secrets.ExecutionAuthority(r.Context()).Execute, "directCredentialSettingsFields": health.DirectCredentialSettingsFields(), "directAuthenticationAvailable": executor.SupportsDirectCredentials() && r.TLS != nil && directCredentialAuthority(r)})
	})
	mux.HandleFunc("/api/v1/health/test/run", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		var input healthPreviewInput
		if !decodePublic(w, r, &input) {
			return
		}
		if input.DirectCredentials != nil && (r.TLS == nil || !directCredentialAuthority(r) || !executor.SupportsDirectCredentials()) {
			publicError(w, 403, "permission_denied", "Direct credential tests require authorized HTTPS administration and custody.", nil)
			return
		}
		if input.DirectCredentials != nil && (input.CredentialMapping != nil || input.Metadata["authenticationMode"] != "Direct") {
			publicError(w, 400, "validation_failed", "Choose one credential source.", nil)
			return
		}
		fields := map[string][]string{}
		if input.InstanceID == "" && input.DirectTarget == nil {
			fields["instanceId"] = []string{"Select a registered instance or provide a direct target."}
		} else if input.InstanceID != "" && input.DirectTarget != nil {
			fields["target"] = []string{"Select one registered or direct target."}
		}
		if input.TimeoutSeconds < 1 || input.TimeoutSeconds > 300 {
			fields["timeoutSeconds"] = []string{"Use 1 to 300 seconds."}
		}
		if input.IntervalSeconds < 0 {
			fields["intervalSeconds"] = []string{"Use a positive interval."}
		}
		if input.ExecutionSource != "" && input.ExecutionSource != "Core" && input.ExecutionSource != "Agent" {
			fields["executionSource"] = []string{"Select Core or Agent."}
		}
		if input.ExecutionSource == "Agent" && input.AgentID == "" || input.AgentID != "" && input.ExecutionSource != "Agent" {
			fields["executionSource"] = []string{"Choose the Agent that will run this test."}
		}
		if len(fields) > 0 {
			publicError(w, 400, "validation_failed", "Review the health check configuration.", fields)
			return
		}
		typ := v1.HealthCheckType(v1.HealthCheckType_value[input.Type])
		if typ == v1.HealthCheckType_HEALTH_CHECK_TYPE_UNSPECIFIED {
			typ = health.ParseProviderType(strings.ToLower(input.Type))
		}
		if err := health.ValidateConfiguration(typ, input.Metadata); err != nil {
			var field *health.ConfigurationError
			if errors.As(err, &field) {
				fields[field.Field] = []string{field.Message}
			}
			publicError(w, 400, "validation_failed", err.Error(), fields)
			return
		}
		check := &v1.HealthCheck{InstanceId: input.InstanceID, EndpointId: input.EndpointID, ExecutionEnvironmentId: input.ExecutionEnvironmentID, DirectTarget: input.DirectTarget.target(),
			Type: typ, Metadata: input.Metadata, TimeoutSeconds: input.TimeoutSeconds, IntervalSeconds: input.IntervalSeconds}
		target, err := repo.ResolveHealthTarget(r.Context(), check, true)
		if err != nil {
			if errors.Is(err, storage.ErrAdminInvalid) {
				publicError(w, 400, "validation_failed", err.Error(), nil)
				return
			}
			if errors.Is(err, sql.ErrNoRows) {
				field := "instanceId"
				if input.EndpointID != "" {
					field = "endpointId"
				}
				if input.DirectTarget != nil {
					field = "environmentId"
				}
				publicError(w, 404, "target_not_found", "The monitoring target is unavailable.", map[string][]string{field: {"Choose a target available in this scope."}})
				return
			}
			publicLookupError(w, err, "target_not_found", "The monitoring target is unavailable.")
			return
		}
		if input.CheckID != "" {
			saved, err := repo.CredentialConfigurationTarget(r.Context(), input.CheckID)
			if err != nil || saved.EnvironmentID != target.EnvironmentID || saved.Check.InstanceId != input.InstanceID ||
				saved.Check.EndpointId != input.EndpointID || !proto.Equal(saved.Check.DirectTarget, check.DirectTarget) {
				publicError(w, 400, "invalid_check", "Use the saved target with this check ID. Test a changed target as a draft.", nil)
				return
			}
			if input.ExecutionSource == "" {
				owner, err := db.CheckAgent(r.Context(), input.CheckID)
				if adminError(w, err) {
					return
				}
				if owner != "" {
					input.ExecutionSource, input.AgentID = "Agent", owner
				}
			}
		}
		if input.ExecutionSource == "Agent" {
			if !canConfigureHealthAgent(r.Context(), agentsEnabled, r.TLS != nil) {
				publicError(w, 403, "permission_denied", "Agent tests require authorized HTTPS administration.", nil)
				return
			}
			if input.DirectCredentials != nil || input.CredentialMapping != nil || health.UsesCredentials(check) {
				publicError(w, 400, "AgentOperationUnsupported", "Agent tests support credentialless operations only.", nil)
				return
			}
			publicError(w, 409, "AgentMonitorSynchronizationRequired", "Save this health check and wait for the Agent to apply its revision before requesting execution.", nil)
			return
		}
		if input.CheckID != "" {
			target.Check.Id = input.CheckID
		}
		t := health.Target{Check: target.Check, Address: target.Address, Port: target.Port, Path: target.Path, ServiceID: target.ServiceID, EnvironmentID: target.EnvironmentID, Source: input.ExecutionSource}
		if input.DirectCredentials != nil {
			t.DraftDirect = &health.DirectCredentials{Username: []byte(input.DirectCredentials.Username), Secret: []byte(input.DirectCredentials.Secret)}
			defer clear(t.DraftDirect.Username)
			defer clear(t.DraftDirect.Secret)
		}
		if input.CredentialMapping != nil {
			if !secrets.ExecutionAuthority(r.Context()).Execute {
				publicError(w, 403, "permission_denied", "Authenticated checks require credential use and execution permission.", nil)
				return
			}
			t.Check.Id = "preview-" + uuid.NewString()
			mapping := input.CredentialMapping
			b := &secrets.Binding{CredentialMappingID: mapping.CredentialMappingID, UsernameMappingID: mapping.UsernameMappingID, GroupID: mapping.GroupID, UsernameGroupID: mapping.UsernameGroupID, CredentialID: mapping.CredentialID, CredentialStamp: mapping.CredentialRevision, UsernameID: mapping.UsernameID, UsernameStamp: mapping.UsernameRevision}
			if _, err := uuid.Parse(b.CredentialID); err != nil {
				publicError(w, 400, "invalid_reference", "Select a registered credential reference.", nil)
				return
			}
			if b.UsernameID != "" {
				if _, err := uuid.Parse(b.UsernameID); err != nil {
					publicError(w, 400, "invalid_reference", "Select a registered username reference.", nil)
					return
				}
			}
			b.CheckID = t.Check.Id
			b.Configuration = health.CredentialFingerprint(t)
			b.Revision = "preview"
			entry, entryErr := db.SecretEntry(r.Context(), b.CredentialID, b.GroupID, b.CredentialMappingID)
			if adminError(w, entryErr) {
				return
			}
			usernameReusable := false
			if b.UsernameID != "" {
				username, err := db.SecretEntry(r.Context(), b.UsernameID, b.UsernameGroupID, b.UsernameMappingID)
				if adminError(w, err) {
					return
				}
				usernameReusable = username.Reference.Reusable
			}
			if entry.Reference.Reusable || usernameReusable {
				principal, _ := auth.PrincipalFromContext(r.Context())
				if principal.UserID == "" || principal.ApplicationKeyID != "" || principal.Role == auth.RoleAutomation || len(principal.EnvironmentIDs) > 0 || !auth.HasScope(principal.Scopes, auth.ScopeAdmin) {
					adminError(w, storage.ErrAdminPermission)
					return
				}
				b.Destination, _ = executor.CredentialDestinationForGroup(t)
			}
			t.DraftBinding = b
		}
		if !canRunCheck(r.Context(), t.Check) {
			publicError(w, 403, "permission_denied", "Authenticated checks require credential use and execution permission.", nil)
			return
		}
		result := executor.Execute(r.Context(), t)
		diagnostic := visibleDiagnostic(r.Context(), result)
		source := result.Metadata["executionSource"]
		if diagnostic != nil {
			requested := health.DiagnosticSource{Type: "Core", Name: "Alauda Core"}
			diagnostic.RequestedExecutionSource = &requested
			executed := slices.ContainsFunc(diagnostic.Stages, func(stage health.DiagnosticStage) bool {
				return (stage.Name == "DnsResolution" || stage.Name == "TcpConnectivity" ||
					stage.Name == "TlsValidation" || stage.Name == "ProtocolValidation") &&
					stage.Status != "NotExecuted" && stage.Status != "NotApplicable" && stage.Status != "Skipped"
			})
			if !executed {
				source = "None"
				diagnostic.ExecutionSource = health.DiagnosticSource{Type: source, Name: "Not executed"}
			}
		}
		writeJSON(w, 200, map[string]any{
			"status": result.Metadata["status"], "reasonCode": result.Metadata["reasonCode"], "message": result.ErrorMessage,
			"executionSource": source, "verificationLevel": result.Metadata["verificationLevel"], "durationMs": result.LatencyMs,
			"checkedAt":   result.Timestamp.AsTime().UTC(),
			"diagnostics": diagnostic,
			"evidence":    health.ResultEvidence(result),
		})
	})
}
