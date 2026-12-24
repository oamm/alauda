# Alauda CLI

The executable is `alauda`; `registryctl` remains a compatibility name. Stable registration and discovery use Service / Environment / Instance / Endpoint / Health Check names.

## Canonical commands

```text
alauda environments list | create
alauda services create | list | register | deregister | instances | endpoints | resolve
alauda health checks list | create | get | configure | test | run | availability | delete | credential | references
alauda health results list
```

Bootstrap explicitly with an unrestricted registry.write credential:

```bash
alauda environments create --key stg --display-name Staging
alauda services create --name Authentication.Grpc
alauda services register --name Authentication.Grpc --environment stg --address lynx-authentication.lynx --port 81
alauda services resolve Authentication.Grpc --environment stg --output value
```

The shorthand uses the bare address as Instance name, Endpoint name `default`, kind `http`, and an empty path. Use `--path /` only when the root path should be part of the resolved URI. IPv6 and addresses that cannot form a resource key require explicit `--instance`. Repeating registration is an atomic UPSERT; IDs stay stable. Omitted mutable fields and endpoints are preserved. Only a new singleton with Primary omitted defaults to Primary. Promotion is explicit with `--primary-endpoint`; file `primary: false` is respected. See [PUBLIC_API.md](PUBLIC_API.md) for canonical reconciliation and lifecycle semantics.

## Instance environment membership

Repeat `--environment` on `services register` to set complete instance
membership. The first key identifies the registration scope. A single
environment flag preserves the memberships on an existing instance. The
registration file accepts the same `environments` list.

```sh
alauda services register --name PostgreSQL --instance shared-db --address db.internal \
  --environment development --environment staging --kind postgres --port 5432
alauda services instances PostgreSQL --environment staging --output json
alauda instance update INSTANCE_ID --address db.internal --port 5432 \
  --environment-id DEVELOPMENT_ID --environment-id STAGING_ID
```

`instance register` supports `--service-id` with repeated `--environment-id`.
`instance update` with environment IDs replaces the membership set. Removing
an environment used by a configured Health Check first requires updating or
removing the check. Named `alauda health checks create` and `run` commands use
the requested environment as their execution context.

## Endpoint semantics

Service is the logical resource; Instance is the running/network location; Endpoint is a consumable interface of that Instance. EndpointKind describes the interface and is passed with `--kind`. Address is hostname/IP only, port is separate, and path is accepted only for HTTP/HTTPS. PostgreSQL `db.internal:5432`, gRPC `lynx-authentication.lynx:81`, and HTTP `http://api.internal:8080/api` are value outputs, not stored addresses.

Path applies only to HTTP/HTTPS. gRPC, PostgreSQL, Redis, AMQP, AMQPS, TCP, UDP and Custom registration omit it automatically. Explicitly supplying a nonempty incompatible path fails before submission. The same rule applies to repeated endpoints and registration files when kind is specified. Partial file updates resolve omitted kinds on the server.

```sh
alauda services register --name PostgreSQL --environment development --instance postgres-01 --address 192.168.0.109 --kind postgres --port 5432
alauda services register --name Web --environment development --address web.internal --kind http --port 8080 --path /api
alauda services register --name RabbitMQ --environment development --address broker.internal --kind amqps --port 5671
```

Resolve `--output value` prints HTTP, HTTPS, AMQP and AMQPS as URIs. Other endpoint kinds use `host:port`. RabbitMQ discovery produces an address such as `amqps://broker.internal:5671`. Applications supply their own credentials, virtual host and TLS settings. Clients with a closed endpoint-kind enum need support for `AMQP` and `AMQPS` before they can read responses containing those values. Internal numeric endpoint commands use HTTP=1, HTTPS=2, GRPC=3, TCP=4, UDP=5, POSTGRES=6, REDIS=7, CUSTOM=8, AMQP=9, AMQPS=10.

```bash
alauda services register --name Authentication.Grpc --environment stg --instance auth-01 --address lynx-authentication.lynx --endpoint default,http,81,/ --endpoint metrics,http,9090,/metrics
alauda services register --file service.yaml
alauda services list --environment stg --page-size 50 --output json
alauda services instances Authentication.Grpc --environment stg
alauda services endpoints Authentication.Grpc --environment stg --instance auth-01
alauda services deregister --name Authentication.Grpc --environment stg --instance auth-01 --yes
alauda health checks create --service Authentication.Grpc --environment stg --instance auth-01 --name alive --endpoint default --type http
alauda health checks list --service Authentication.Grpc --environment stg --instance auth-01
alauda health checks run --service Authentication.Grpc --environment stg --instance auth-01 --name alive
alauda health results list --service Authentication.Grpc --environment stg --from 2026-10-01T00:00:00Z
```

Management lists use registry routes, not discovery; disabled/unhealthy resources remain manageable. Deregistration is idempotent and retains history, endpoints and checks. Re-registration restores identity while preserving omitted state.

To rename a registered endpoint in place, use `alauda endpoint update ENDPOINT_ID --name NEW_NAME` with management credentials. Get the endpoint ID from `alauda services endpoints SERVICE --instance INSTANCE`. Omit `--enabled` to keep its current state. Names are unique within each instance. Existing monitors and results retain the endpoint ID. Discovery clients that explicitly select the endpoint by name must use the new name.

## Health check configuration

Use repeatable `--set` flags for non-secret settings. Health check configuration
and preview requests are validated by Core. Read the check ID in the create
response or in the JSON output of `health checks list`.

```sh
alauda health checks create --service Web --environment stg --instance web-1 --endpoint readiness --name ready --type https --set path=/health --set expectedStatus=200
alauda health checks configure CHECK_ID --enabled=false
alauda health checks configure CHECK_ID --set authenticationMode=Direct
alauda health checks credential status CHECK_ID
alauda health checks credential replace CHECK_ID < /path/to/protected-input.json
alauda health checks credential remove CHECK_ID
alauda health checks configure CHECK_ID --enabled=true
alauda health checks test < /path/to/preview-input.json
```

Credential replacement reads a JSON object with `secret` and an optional
`username` from stdin. Supply the input from a protected source. The command
requires verified HTTPS to Core and prints a configured flag. An empty or
omitted secret is a validation error. Removal is a separate command. Preview
accepts the `HealthPreviewInput` REST schema and requires HTTPS for transient
direct credentials. Both commands reject redirects.

For standalone or associated checks, add `--agent-id AGENT_ID` to
`alauda health checks create` or `alauda health checks configure CHECK_ID`.
Use `--agent-id=` on configure to explicitly select Core. Omitting the
flag preserves the saved executor when editing. Use `health checks test` for
Core drafts. Save Agent checks and wait for the Agent to acknowledge the
current revision before requesting execution. See [Agent deployment](AGENT.md).

Run `alauda health agents inspect AGENT_ID` over verified HTTPS with a human credential that has `agents.read` for the Agent's environments. The output includes readiness, desired and applied revisions, offline authorization expiry, queue depth and the latest delivery. `alauda-agent status --output json` reads the local Agent status on its host.

For references, select `authenticationMode=ExternalSecretProvider` and use
`health checks references list CHECK_ID` to obtain approved choices and
revisions. Use `references bind CHECK_ID --credential-id ID --credential-revision REV`
with `--username-id ID --username-revision REV` where required. For a group,
pass `--group-id GROUP_ID` and the eligible `--credential-mapping-id` and
`--username-mapping-id` reported by `references list`. The check's
operation determines how each reference is used. `references remove CHECK_ID`
detaches the binding. Change the check's source explicitly to select None.

## Verify secrets and groups

```sh
alauda security secrets test SECRET_ID --revision REV --environment-id ENVIRONMENT_ID
alauda security secret-groups test GROUP_ID --environment-id ENVIRONMENT_ID
alauda security secrets test < protected-secret-draft.json
alauda security secret-groups test < group-draft.json
```

The draft secret is a JSON object with `source` and either a local `value` or
`providerId`, `secretPath`, and `secretName`. Set `testEnvironmentId` to select
the provider mapping. To verify an existing local value while editing, supply
its `id` and current `revision` and omit `value`. Draft secret submission uses
verified HTTPS. Supply sensitive input through protected stdin.

A draft group accepts `references` containing `id` and `alias` for each mapping,
its optional `environmentId` or nonempty `environmentIds` scope, and the
`testEnvironmentId`. Use an explicit environment when verifying external
references with multiple provider mappings. Results identify the resolution
outcome and the group successful-mapping count. Secret verification returns
a fixed full mask on success. Group verification returns only status per mapping.
Verification leaves the execution cache and its expiry untouched.

## Secret cache administration

The `security secret-cache` commands use the existing authenticated Settings API.
Cache policy and invalidation require an unrestricted human administrator. The
fresh test uses the current revision from the registered secret inventory and
the existing secret-use permissions. Use Core's verified HTTPS listener for local secrets and providers
with application-managed credentials.

```sh
alauda security secret-cache configuration --output json > cache-policy.json
alauda security secret-cache configure --file cache-policy.json
alauda security secret-cache show SECRET_ID
alauda security secret-cache invalidate SECRET_ID
alauda security secret-cache invalidate-all
alauda security secret-cache test SECRET_ID --revision REV --environment-id ENVIRONMENT_ID
```

Edit the settings in `cache-policy.json` and retain the returned `revision`
before running `configure`. A conflict requires reading the current revision
before submitting again. The environment flag selects the mapped environment
for an external secret shared across environments. Status is process-local.
Invalidation advances the Core revision and leaves the registered definitions
in place. The fresh test displays the masked outcome. [Cache behavior and troubleshooting](EXTERNAL_SECRET_PROVIDERS.md#secret-resolution-caching)

## Service Status

Use the authenticated status projection for current health and historical evidence.
An administrator can also inspect publication settings and the saved public preview,
including while anonymous access is disabled.

```sh
alauda health status --range 6h --output json
alauda health status configuration --output json
alauda health status preview --range 24h --output json
```

These operations read existing evidence. See [Service Status](SERVICE_STATUS.md)
for the supported ranges, evidence metrics and publication rules.

## Files and precedence

Files use the REST registration DTO plus a top-level `service` routing key. JSON or a single YAML document is supported; unknown fields are rejected. Files preserve tags, metadata, enabled, primary and replaceEndpoints. Explicit flags override corresponding file fields; a file Environment overrides ALAUDA_ENVIRONMENT, which overrides nonsecret config and defaults. File endpoint arrays are replaced only when repeated --endpoint values are explicitly supplied. Endpoint field overrides require exactly one submitted endpoint; ambiguous multi-endpoint overrides fail validation. Repeated --endpoint accepts name,kind,port[,path]; a single name requires --port. Legacy --endpoints is deprecated.

Administrators can set `instance.primaryAllEnvironments: true` together with
`instance.primary` in a registration file. Core applies that state to every
final membership in the same transaction. Setting `primary` to `false` clears
only assignments held by the registered instance. Without `primaryAllEnvironments`,
the state applies to the registration environment.

Example:

```yaml
service: Authentication.Grpc
environment: stg
instance:
  name: auth-01
  address: lynx-authentication.lynx
endpoints:
  - name: default
    kind: http
    port: 81
    path: /
    primary: true
    enabled: true
```

## Authentication and configuration

Use --server or ALAUDA_URL, and --token or ALAUDA_TOKEN (REGISTRY_TOKEN is a compatibility fallback). Tokens are resolved at execution, never printable help defaults, never stored by the CLI, and redacted from final errors. Prefer environment injection over command-line secrets, which may be visible in process listings and shell history. Username/password login remains for interactive legacy administration, not required for automation. Discovery clients should use discovery.read-only Application Keys, optionally Environment-restricted.

A modest optional nonsecret config defaults to ~/.config/alauda/config.yaml; override with --config. Only server, environment, output are accepted. Secret fields are rejected. No credential store or contexts are implemented. Server precedence: explicit flag > ALAUDA_URL > config > localhost:9700. Environment precedence: explicit flag > registration file > ALAUDA_ENVIRONMENT > config. Output: explicit flag > config > pretty.

## Output and exit codes

Public query output supports --output table, json, yaml. Resolve additionally supports value, printing the transport value: HTTP/HTTPS URI, otherwise host:port. Pretty JSON remains for compatibility; legacy protobuf commands retain their JSON/YAML/pretty renderers rather than the public table layouts. Unknown formats fail validation. Machine-readable stdout contains data only; errors and deprecation/page diagnostics use stderr. --quiet suppresses ancillary diagnostics and registration/bootstrap success responses, not requested query data. Resolve value still prints under --quiet.

Public lists accept pageSize/pageToken through --page-size/--page-token where shown in help. Use nextPageToken to continue; the CLI does not silently fetch every page.

| Exit | Meaning                         |
| ---- | ------------------------------- |
| 0    | Success                         |
| 2    | Validation or CLI usage         |
| 3    | Authentication                  |
| 4    | Permission denied               |
| 5    | Resource not found              |
| 6    | Conflict or failed precondition |
| 7    | No eligible discovery candidate |
| 8    | Network or server failure       |

## Compatibility boundary

Singular environment/service/deployment/instance/endpoint, health-check, and old health create/list/run are legacy UUID-based workflows with deprecation warnings. Auth, audit-log, incidents, events, alert-policy and notification-channel remain operational/administrative commands. Legacy read/write/admin credentials remain supported through capability mapping; Environment restrictions are never bypassed for compatibility. Use --help for the exact legacy flags and [API.md](API.md) for the internal/administrative boundary.

## Distribution validation

Run unit/integration tests first, then use the CLI shipped in the production image for supported operations. Use existing API fixtures for provider/group administration, credential mapping and other operations absent from CLI help; use actual SDK-to-API tests for compatibility. Browser checks cover layout and interactions. Do not add CLI commands or access storage directly merely to satisfy validation.

```sh
docker build --target core -t local/alauda:candidate .
python3 scripts/test-distribution.py --image local/alauda:candidate
docker pull oamm/alauda:0.13.0
python3 scripts/test-distribution.py --image local/alauda:candidate --previous-image oamm/alauda:0.13.0
```

The script invokes `alauda --help`, `auth me`, `environments create`, `services create/register/resolve/instances`, `health checks create/run`, `health results list`, and the existing reviewed `environment delete` workflow. Inspect per-command `--help` for flags. Select a subset with `--database sqlite|postgres` and `--transport http|https`; both default to both. Bootstrap/password rotation and explicit check metadata use the existing API. Network rule creation, inspection, enable/disable, deletion, blocked diagnostics and policy evaluation use the shipped CLI. Fresh fixtures require no deployment network settings. The script asserts invalid-authentication and usage exit codes, strict environment keys, explicit healthy-only behavior, default denial and Deny precedence, identity preservation and persisted discovery after restart.

For a v0.18.6 candidate, pass `--previous-image oamm/alauda:0.18.4` to exercise migration 052. The PostgreSQL/HTTPS fixture creates scoped secrets and both grouped and individual credential bindings through the API, then runs the production updater's preservation checks against the migrated data.

For v0.18.7, use `--database postgres --transport https --previous-image oamm/alauda:0.18.6` to exercise migration 053. The fixture enrolls an Agent in two environments before the upgrade, verifies the updated migration journal and preserved Agent metadata, and authenticates with the original credential afterward.

For v0.18.9, use `--database postgres --transport https --previous-image oamm/alauda:0.18.8` to exercise migrations 054 and 055. The fixture verifies the updated migration journal and preservation of Agent identities, environment grants, Health Check targets, and credential bindings before authenticating again with the original Agent credential.

For v0.18.10, use `--database postgres --transport https --previous-image oamm/alauda:0.18.9` to exercise migrations 056 and 057. The fixture checks that Agent assignments and due times transfer to their Health Checks, preserves Agent identities and evidence, and authenticates with the original credential.

For v0.18.12, use `--database postgres --transport https --previous-image oamm/alauda:0.18.11` to exercise migration 058. The fixture preserves Agent assignments and credentials, confirms per-monitor acknowledgment, and exercises the shipped execution queue CLI.

For v0.18.19, use `--database postgres --transport https --previous-image oamm/alauda:0.18.18` to exercise migration 062. The fixture writes two durable events on the old release, verifies their preserved data, and resumes the stream from a pre-upgrade event ID.

Resources use unique names and a dedicated bridge, with the API published only on loopback. The script supports local Docker and SSH Docker contexts through a bounded loopback forwarding process. It does not reuse existing databases or container configuration. Synthetic credentials stay in memory; the private CA is explicitly trusted rather than disabling TLS validation. Readiness uses bounded probes. Fixture containers, volumes, forwarding processes and temporary files are removed on completion or failure. A failure returns nonzero without dumping credentials or API bodies. CI runs this smoke against its exact candidate before scanning/exporting the image for publication.

Reviewed lifecycle example, using identifiers from actual `environments list --output json` output:

```sh
alauda environment delete SOURCE_ID --preview --destination-id DESTINATION_ID --output json
alauda environment delete SOURCE_ID --destination-id DESTINATION_ID --confirm-name 'Source name' --revision REVIEW_REVISION
```

Omit the destination for an empty environment. Inspect and resolve every blocker before executing; a changed revision requires another review. The old identifier-only deletion RPC deliberately rejects this operation.

## Security diagnostics

Use `alauda security http-api configuration` to read the current revision, mode,
and trusted CIDRs over the existing authorized management origin. Use
`alauda security http-api validate --file policy.json` for a dry validation and
`alauda security http-api configure --file policy.json` to apply a complete policy.
For example, this update authorizes one RFC6598 client. Use the current revision
and retain every existing CIDR you want to keep.

```json
{
  "revision": 3,
  "allowHttp": true,
  "sourceNetworkMode": "private-and-shared",
  "allowedHttpNetworks": ["192.168.0.0/24", "100.107.180.164/32"],
  "confirmed": true
}
```

See [HTTP registry compatibility](HTTP_API_COMPATIBILITY.md) for infrastructure
and transport requirements.

The CLI delegates these administrator operations to the existing primary API:

```sh
alauda security network-policies configuration --output json
alauda security network-policies list --output json
alauda security network-policies evaluate --file connection.json --output json
```

The evaluation file accepts an explicit connection request or
`{"healthCheckId":"<saved check ID>"}`. Core derives the settings for a saved
check. Submit the selector without manual connection fields. To validate a Core
service destination, include `"mode":"validate-destination"` in either input.
The default `policy-only` mode skips DNS. Destination validation can perform a
forward lookup and check the returned addresses. Both modes leave service
connectivity untested. The input is bounded to 16 KiB. A completed
diagnostic returns exit zero even when its structured decision is Denied; normal
HTTP authentication/authorization/error exit codes still apply. Configuration,
revision, candidate mismatches, blocking setting, phase and recommended resolution
are server output. Runtime updates retain the existing API/UI CAS and audit flow.

To evaluate an unsaved rule, include `candidateRule` with the create-rule fields
alongside a concrete connection within its scope. For a proposed replacement,
also include `replaceRuleId` and the rule's current `version` inside the candidate.
Use the same `evaluate --file` command. Drafts require the corresponding create
or update permission in addition to evaluation permission. Core evaluates the
draft against the current policy revision without publishing it. Reports mark
the result as hypothetical and identify the evaluated revision.

## Runtime network policy administration

All operations use the authenticated server API and existing capabilities. No
local policy engine or database mutation is used by the CLI. Inspect syntax with
`alauda security network-policies --help`.

```sh
alauda security network-policies configuration
alauda security network-policies list
alauda security network-policies show RULE_ID
alauda security network-policies create --file reviewed-rule.json
alauda security network-policies update RULE_ID --file reviewed-rule.json
alauda security network-policies delete RULE_ID --file reviewed-delete.json
alauda security network-policies blocked --page-size 25
alauda security network-policies evaluate --file connection.json
```

Create accepts the existing API rule fields. Update requires the complete rule
and its current `version`; use `enabled: false` or `enabled: true` to disable or
enable it. Delete accepts `{"version": CURRENT_VERSION}`. Justification is optional
for all three. Files must be regular JSON files within 16 KiB. Settings updates
use the documented API body, current `policyVersion` and explicit `confirmed`
when expanding authorization. Configuration reports migration markers,
restrictions and active revision. Stale mutations return conflict. Evaluation
returns policy diagnostics and any address evidence collected by the selected mode.
Use `alauda security network-policies blocked` to inspect the recorded environment, check, reason and rule revision of denied Core attempts. A blocked observation has unknown operational health. Policy matching is a static assessment. Connection and transport evidence comes from the runtime check.

For a saved check assigned to an Agent, use the assigned Agent action in the evaluator or run:

```sh
alauda health checks run --check-id CHECK_ID --agent-id AGENT_ID --output json
alauda-agent status --output json
```

The first command requires Agent read and assignment permissions. It returns a
pending request ID. Use these commands to inspect synchronization and follow
the request through its result.

```sh
alauda health agents monitors AGENT_ID --output json
alauda health agents runtime AGENT_ID --request-poll-seconds 30
alauda health requests list --agent AGENT_ID --status Pending --output json
alauda health requests get REQUEST_ID --output json
alauda health requests cancel REQUEST_ID
```

Use `--request-poll-seconds 0` to inherit Core's 15-second default. Agent
management permission is required to change settings or cancel a pending
request. `alauda-agent status` runs at the Agent deployment and reports the
local identity, last authenticated heartbeat, readiness and safe failure reasons.

The configuration command reports the active revision, Default deny, migration completion and retained operator limits. Legacy eligibility and Default allow commands were removed.

### Standalone Health Checks

Use `alauda services create --name Broker --technology nats` to classify a service. To select a fixed verification operation, pass `--set operation=OPERATION_ID` to `health checks create` or `health checks configure`. The [capability matrix](HEALTH_CAPABILITIES.md) documents the operation IDs and permitted settings. Existing direct and registered commands use the same operations.

Use the existing `health checks` commands with a direct target. The following examples assume an authenticated client and a site-approved monitoring destination.

```powershell
alauda health checks create --target-source direct --environment staging --name dependency-readiness --type https --address status.example.test --port 443 --path /ready
alauda health checks list --environment staging --target-source direct --output json
alauda health checks get --check-id CHECK_ID --output json
alauda health checks run --check-id CHECK_ID --output json
alauda health results list --check-id CHECK_ID --output json
alauda health checks availability --check-id CHECK_ID --output json
```

Use `health checks configure CHECK_ID --instance-id INSTANCE_ID --endpoint-id ENDPOINT_ID` to associate an existing check with the Registry. To select a direct target, pass `--environment`, `--address` and the applicable `--port` and `--path` to `configure`. A target change preserves retained history and requires credentials to be bound again. Use `health checks delete --check-id CHECK_ID` to remove the configuration explicitly.

## Reusable outbound network rules

Use the existing file-based `alauda security network-policies create` and
`update` commands with either individual selectors or the structured arrays
documented in [the API contract](API.md#multi-destination-network-policies).
The server validates destinations and scope and records audited revisions.

```sh
alauda security network-policies list --source AGENT_ID --environment-id ENVIRONMENT_ID
alauda security network-policies evaluate --file connection.json --output json
alauda health agents inspect AGENT_ID --output json
alauda health agents monitors AGENT_ID --output json
```

An evaluation input file can use the saved `healthCheckId` or an explicit
destination with `agentId`, `httpMethod` and `httpPath`. Review the effective
revision before requesting execution. Only queue or scheduled results provide
runtime evidence from the selected Agent.
