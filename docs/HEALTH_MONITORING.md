# Health Monitoring Engine

Alauda runs fixed health operations from Core. A Health Check belongs to an Environment and selects a registered instance or a direct endpoint. Both target sources share connection settings, credential custody, verification and scheduling. Reported Health also accepts authenticated observations from registered applications. Agents and the standalone executor retain their installed credentialless TCP and TLS operations.

## Direct endpoints

Create a check from **Health** and choose **Direct endpoint**. Select an Environment and enter the destination, then configure the protocol as usual. HTTP accepts a hostname, IP address or URL in the editor and stores the host, port and path separately. DNS uses a query name without a port. A direct check is identified by its Health Check ID and appears as **Standalone** in Health.

The registered target uses an instance and, optionally, one of its endpoints. Send either those references or a `directTarget` object containing `environmentId`, `address`, and the applicable `port` and `path`. Unscoped `ListHealthChecks` clients can receive both target kinds. Pass `targetSource: "registered"` if the caller only handles Registry-backed checks.

When a registered instance belongs to several environments, select the check's **Execution environment**. This sets `executionEnvironmentId` for Connect requests and previews. The public service health API uses the selected `environment` key. The check keeps its identity, schedule, and execution scope when memberships are added. Configure another check explicitly if another environment requires different credentials, network permissions, or an Agent. Existing inherited checks keep the deployment context where they were materialized.

Both target types enter centralized Network enforcement. Direct checks have no Service identity, so rules restricted to a specific Service do not apply. Evaluate the effective policy in the check's Environment and actual execution source. Direct credentials and reusable Secret Group references retain binding to the check and exact recipient. Service-bound legacy secret references require their existing Service.

Changing the destination or verification configuration starts a new measurement period. The earlier results remain in Health Results with their recorded attribution. Reassociation removes existing credential bindings and requires explicit credential configuration for the new target. Detach an assigned Agent and let active execution finish before reassociating. A Registry resource with attached checks must be handled explicitly. Edit each check to move it to an authorized direct or registered target, or delete it, then retry Registry deletion.

Environment and global alert policies can match incidents raised by a standalone Core check. Deployment-scoped alert policies apply to registered deployments. For direct checks, availability reports use conclusive observed evidence. The legacy incident-derived availability percentage is omitted. To publish a standalone check, approve both its Environment and the check in Service Status, and choose a public display name. Public projections apply the same sanitized history and approval boundaries as registered components.

## Provider catalogue

The catalog at `GET /api/v1/health/providers` publishes service technologies, executable operations, supported fields, and editable defaults. A template becomes a check only when saved. See the [service capability matrix](HEALTH_CAPABILITIES.md) for exact success criteria, supported authentication and transport, and coverage boundaries. Applications can publish readiness observations through Reported Health.

Templates default to 15 seconds for HTTP and gRPC, 30 seconds for TCP, Redis and databases, 60 seconds for DNS, and 3,600 seconds for certificate checks. Defaults are a five-second timeout, three failures and two successful recoveries. Targets use the registered port by default. The Network policy applies to the actual port, including overrides. Certificate warning and critical thresholds are specified in days.

### Connection and credentials

Providers with configurable TLS expose Disabled, Required, Verify CA and Verify full for their supported operations. Required encrypts the stream without validating the peer. Verify CA checks the chain. Verify full also verifies the hostname or IP address. New checks default to Verify full and use system or deployment trust roots. HTTPS always uses full verification. Connections use the selected transport through their deadline. TLS failure ends the attempt.

Select **No authentication**, **Inline credentials**, **Registered secrets** or
**Secret group** according to the selected operation. Registered secrets are
chosen individually for each field. Secret group first selects the group and
then offers its eligible aliases. Exact alias matches can be suggested and
reviewed before saving. Each check uses its own execution environment. Direct credentials are managed by unrestricted human administrators over native Core HTTPS. Alauda seals the values with its existing separately managed custody key and binds the envelope to the check, destination, environment, operation and Core execution context. The editor reads only whether an envelope exists. The editor offers explicit keep, replace, and remove actions. Test check can use credentials or alias mappings entered in the current form. Credential settings and stored values use separate API operations. If the second operation fails, the editor identifies the saved settings and the pending credential change. A check with missing credentials stays unverified.

PostgreSQL and Redis support Disabled, Required, Verify CA, and Verify full for each supported credential source. Verify full is the default. Core enforces `health.minimumTLSMode` alongside Network destination authorization. HTTP and HTTPS checks use the selected scheme, with full certificate and identity verification on HTTPS. Plaintext may expose traffic and authentication data. Required encrypts traffic without verifying the server certificate. Core establishes the configured transport and pins the authorized recipient before resolving values, then rechecks authorization before delivery. It never retries with weaker transport.

External credentials can be reused until their configured TTL or provider deadline. Open **Technical details** to see credential source, expiry, provider outcomes and any authentication refresh. A provider failure without an eligible value leaves service health Unknown. [Secret resolution caching](EXTERNAL_SECRET_PROVIDERS.md#secret-resolution-caching)

Secret Provider checks retain their approved exact reference binding. Reusable groups contain reference definitions, and a check maps them to credential and username fields. Credential submission uses Core's protected HTTPS management listener. Secret Provider communication retains verified HTTPS. Credentialed checks stay on Core.

### HTTP result validation

Configure `httpMethod`, `path` and `expectedStatus` in check metadata. Status accepts individual codes and ranges. GET supports `expectedBody` and a JSON field assertion in the same response. For a JSON object field such as `$.status`, use `jsonField`, `jsonOperator` and `jsonValue`. Encode the value as a JSON scalar, for example `"Healthy"` or `42`. Operators are `equals`, `not-equals`, `exists`, `contains`, `gt`, `gte`, `lt` and `lte`. `exists` accepts explicit null and omits `jsonValue`. Missing fields and mismatched types fail comparison. Body validation reads at most 64 KiB plus one byte to detect overflow. Configure a dedicated monitoring endpoint whose GET or HEAD behavior is appropriate for repeated calls.

## Targets, scopes and test execution

- Configure a check for an instance, or save a named policy at service or environment scope. An instance override wins over an environment policy of the same name, and the environment policy wins over the service policy.
- Policies use the registered endpoint name to match endpoints on current and future instances. A policy requiring an endpoint waits in a disabled state on instances without that endpoint. Reconciliation also runs before every scheduler scan.
- Editing an inherited check via the instance editor creates a local override. Deleting a materialized check suppresses that inherited check on the instance and preserves its history. Save a scoped policy with its original name and scope to update it.
- `POST /api/v1/health/test/run` executes a configured provider with a temporary check. The existing response fields keep their meanings. `diagnostics` adds the effective target, executor, health and execution states, reachability, achieved verification level, policy decision, stage outcomes and timings, check time and execution/configuration identifiers. TCP latency is measured on the actual provider connection and can be null. Existing `Run` actions persist the same diagnostic in result metadata. A preview leaves persisted results and incident history intact.
- Running checks share global and per-destination concurrency limits. A database lease per check coordinates scheduled and explicit persisted runs across Core replicas, with expiration after the execution deadline plus a short grace period. The configured jitter is stable per check. The worker queue is bounded.

### Destination policy

Core uses the managed outbound evaluator for actual Health Check connections. System protections and the deployment CIDR and port restrictions take precedence over custom rules. The default policy requires explicit authorization. See [Network security and data retention](ADMINISTRATION.md) for deployment transition details, the PostgreSQL authorization workflow and offline policy evaluation.

## Operations and evidence

The provider catalogue publishes the supported operations and the default. Check configuration uses the `operation` metadata key. Omit it to use the protocol default. Credentialed PostgreSQL uses `postgres-readiness`. Redis uses `redis-ping` and HTTPS uses `http-request` with or without credentials. HTTP status and body requirements apply to the HTTP request operation.

| Operation            | What a pass confirms                                                                     |
| -------------------- | ---------------------------------------------------------------------------------------- |
| `connect`            | TCP connection to the authorized destination                                             |
| `tls-handshake`      | TLS handshake under the selected transport settings                                      |
| `check-certificate`  | Certificate trust, identity and configured expiration thresholds                         |
| `http-request`       | HTTP status and configured response assertions                                           |
| `grpc-health`        | The gRPC health service reports SERVING                                                  |
| `redis-ping`         | Redis returns PONG after any required authentication                                     |
| `postgres-connect`   | PostgreSQL TLS negotiation or a credentialless startup response using explicit plaintext |
| `postgres-readiness` | An authenticated PostgreSQL session returns the expected result from SELECT 1            |
| `mysql-handshake`    | A recognized MySQL greeting                                                              |
| `dns-lookup`         | The configured DNS record resolves and meets the expected result                         |

Results record the operation, its outcome, reachability, protocol evidence and operational health separately. An HTTP or Redis authentication challenge can confirm protocol availability while leaving readiness blocked and operational health unknown. TCP, TLS and DNS measurements have independent outcomes. Confirmed application failures can affect availability and incidents. Historical observations retain their original result and recorded verification objective.

### Upgrade to operations

Migration 046 converts saved instance and inherited check definitions, clears the old verification objective, Boolean TLS flag and check policy-version marker, and converts former gRPC transport checks to TCP with the same Network scope. An explicit TCP or TLS handshake check keeps its operation and authorization scope. The old implicit plaintext PostgreSQL negotiation is retired. Its checks are paused until an operator selects the transport and reviews the operation. Migration 046 also flags credentialed checks that would previously have skipped authentication.

Existing matching Secret Provider bindings receive the converted configuration fingerprint and keep their original approval revision, destination, group and reference revisions. Stale approvals stay stale. Direct credential envelopes retain their custody format and destination binding. To resume a flagged check, review its configuration and existing mapping in the editor, then explicitly enable it. Historical results, availability observations and incidents are preserved.

Clients that submit the former `verificationObjective` field must switch to the default operation or provide a supported `metadata.operation` value. The installed Agent/standalone policy retains its v1 wire field and revision contract, then runs its fixed operation in the shared executor.

## Application reports

1. Create an application key with `health.report` limited to the reporter environment.
2. Bind it with `POST /api/v1/health/reporter-bindings` using `applicationKeyId`, the reporter's `instanceId` and optional `targetServiceIds`. The new binding permits the reporter's own service and the explicitly listed service IDs in the same environment. Set `evidenceTtlSeconds` between 60 and 3600. The default is 300.
3. Submit `POST /api/v1/health/reports` using the registered reporter service, instance and environment names. Supply the observation timestamp and up to 32 check observations. A contextual result declares `verificationLevel` as `Operational` for confirmed operational health or `None` for unknown health. Optional target instance and endpoint IDs must resolve inside the authorized service and environment. Display messages are derived from the enumerated reason code.
4. Review recent reports in Service Details and the complete paginated panel in the consumer observations section. Topology annotates existing discovery relationships with recent observations. Core, application identity, target scope and freshness remain distinct. Expired evidence is shown as Stale and does not affect the effective service state.

A bound application key can send one new batch per ten seconds. Replayed or older timestamps are ignored. Core rejects timestamps more than two minutes old or 30 seconds ahead, and limits each key to 128 stored check relationships. Accepted batches are logged with the key ID, environment and count. Credentials, raw responses and arbitrary diagnostic text are excluded from the payload.

Migration 033 adds scope, expiry configuration, target identity and evidence level to report storage. An existing binding keeps its legacy same-environment behavior for the legacy payload until an administrator rebinds it. Contextual observations for another service require an explicit target grant. Legacy observations keep unknown verification levels. The Application health observations retention policy removes expired rows after the configured window and starts paused.

Use the optional method `Health.ReportDependencyHealthAsync` in the separate .NET SDK to submit a result measured by your own application. Core remains the only supported direct executor. An unavailable agent request reports a blocked execution and leaves the destination untouched.

For authenticated operational checks, see [External secret providers](EXTERNAL_SECRET_PROVIDERS.md) for deployment profiles, approval, supported operations and diagnostics.
