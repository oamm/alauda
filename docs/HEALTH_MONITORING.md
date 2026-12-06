# Health Monitoring Engine

Alauda runs credential-free health checks from Core and accepts bounded, authenticated observations from registered application instances. An active check uses a registered instance address and its registered endpoint or instance port. Reported Health lets applications run authenticated checks using their own configuration and submit structured observations.

## Provider catalogue

The provider catalogue at `GET /api/v1/health/providers` publishes categories, levels, supported fields and editable template defaults. A template becomes a check only when saved.

| Provider | Level | What is verified |
| --- | --- | --- |
| HTTP / HTTPS | Functional | A GET or HEAD status and, for GET, an optional bounded response marker |
| TCP, SQL Server, MongoDB, RabbitMQ | Network | A TCP connection to the registered port |
| gRPC Service | Functional | The standard gRPC Health Check replies SERVING |
| Redis | Protocol | PING receives PONG. An authentication challenge yields Unknown with AuthenticationRequired |
| PostgreSQL | Protocol | The server responds to the native SSLRequest negotiation packet |
| MySQL / MariaDB | Protocol | The server sends a supported initial greeting |
| DNS | Protocol | Core's configured resolver returns an A, AAAA or CNAME record and, optionally, the expected value |
| TLS Certificate | Security | Certificate trust, endpoint identity and configured expiration thresholds |

Network checks assess connectivity. PostgreSQL and MySQL checks end before authentication. Clients can use Reported Health to record the result of authenticating and executing their own readiness checks.

Templates default to 15 seconds for HTTP and gRPC, 30 seconds for TCP, Redis and databases, 60 seconds for DNS, and 3,600 seconds for certificate checks. Defaults are a five-second timeout, three failures and two successful recoveries. Targets use the registered port by default. An explicit port override remains subject to the Core allowlist. Certificate warning and critical thresholds are specified in days.

## Targets, scopes and test execution

- Configure a check for an instance, or save a named policy at service or environment scope. An instance override wins over an environment policy of the same name, and the environment policy wins over the service policy.
- Policies use the registered endpoint name to match endpoints on current and future instances. A policy requiring an endpoint waits in a disabled state on instances without that endpoint. Reconciliation also runs before every scheduler scan.
- Editing an inherited check via the instance editor creates a local override. Deleting a materialized check suppresses that inherited check on the instance and preserves its history. Save a scoped policy with its original name and scope to update it.
- `POST /api/v1/health/test/run` executes a configured provider with a temporary check. The existing response fields keep their meanings. `diagnostics` adds the effective target, executor, health and execution states, reachability, achieved verification level, policy decision, stage outcomes and timings, check time and execution/configuration identifiers. TCP latency is measured on the actual provider connection and can be null. Existing `Run` actions persist the same diagnostic in result metadata. A preview leaves persisted results and incident history intact.
- Running checks share global and per-destination concurrency limits. A database lease per check coordinates scheduled and explicit persisted runs across Core replicas, with expiration after the execution deadline plus a short grace period. The configured jitter is stable per check. The worker queue is bounded.

### Destination policy

Core uses the managed outbound evaluator for actual Health Check connections. System protections and the deployment CIDR and port restrictions take precedence over custom rules. The default policy requires explicit authorization. See [Network security and data retention](ADMINISTRATION.md) for deployment transition details, the PostgreSQL authorization workflow and offline policy evaluation.

## Verification objectives and evidence

New checks default to Protocol availability when the adapter validates application framing. TCP-only providers default to Network reachability. The TLS certificate and DNS record adapters default to Secure connectivity and DNS resolution respectively. Existing checks without an explicit objective retain their legacy execution and aggregate status behavior. Edit an existing check and choose an objective to migrate it.

| Objective | Evidence required |
| --- | --- |
| Network reachability | A successful TCP connection from the selected executor |
| Secure connectivity | A trusted TLS handshake with certificate identity and validity checks |
| Protocol availability | A recognized response from the configured protocol, including a valid authentication challenge |
| Operational health | A confirmed application-level operation using the endpoint criteria |
| DNS resolution | The configured DNS record validated from the Core resolver |

Set `verificationObjective` through the editor or in health check metadata. REST create also accepts it as a top-level field. Use `NetworkReachability`, `SecureConnectivity`, `ProtocolAvailability`, `OperationalHealth` or `DNSResolution`. The provider catalogue describes compatible objectives. Where TLS is configurable, Secure connectivity requires an enabled TLS transport. Core applies outbound policy and DNS address validation before opening the socket. Network and Secure objectives stop at their respective layers. HTTP redirect following stays disabled.

Results separate `reachability`, `protocolAvailability`, `operationalHealth` and `checkOutcome`. An explicit objective makes legacy `success` equivalent to `checkOutcome == Passed`. The existing `status` and `healthStatus` fields describe operational health for explicit objectives. Checks that use legacy behavior keep these fields' historical meaning. The nested `evidence` object gives the achieved `verificationLevel` and ordered `verifiedCapabilities`. TCP latency and per-stage timing appear in diagnostics with null timing for unmeasured operations.

The Redis adapter sends PING. A RESP PONG can verify basic operational health. A valid RESP NOAUTH confirms the protocol and leaves operational health unknown. HTTP 401 confirms HTTP and indicates an authentication challenge. HTTP 403 confirms HTTP and indicates authorization denial. A configured health operation must meet its response criteria to establish operational health. The PostgreSQL probe verifies the SSLRequest response, while MySQL interprets its initial handshake. SQL Server, MongoDB, RabbitMQ and legacy gRPC transport checks support network reachability. These checks use credentialless operations.

## Aggregation and history

The administrator sees the check outcome in Health Checks and Health Results. Operational health drives service and instance status and topology node colors. Failed DNS, TCP and TLS observations are evidence about the monitoring path. Confirmed application-level failures can change operational health and open incidents. A successful network objective leaves operational health unknown. Verified incident recovery requires operational evidence for evidence-based checks.

Explicit objective results preserve independently verified capabilities, the diagnostic code and outcome in result metadata. Historical rows without that evidence keep their original interpretation. Availability calculations use operational observations. Retention aggregates use explicit check outcomes when present, with older rows retaining their previous classification.

## Application reports

1. Create an application key with `health.report` limited to the reporter environment.
2. Bind it with `POST /api/v1/health/reporter-bindings` using `applicationKeyId`, the reporter's `instanceId` and optional `targetServiceIds`. The new binding permits the reporter's own service and the explicitly listed service IDs in the same environment. Set `evidenceTtlSeconds` between 60 and 3600. The default is 300.
3. Submit `POST /api/v1/health/reports` using the registered reporter service, instance and environment names. Supply the observation timestamp and up to 32 check observations. A contextual result declares `verificationLevel` as `Operational` for confirmed operational health or `None` for unknown health. Optional target instance and endpoint IDs must resolve inside the authorized service and environment. Display messages are derived from the enumerated reason code.
4. Review recent reports in Service Details and the complete paginated panel in the consumer observations section. Topology annotates existing discovery relationships with recent observations. Core, application identity, target scope and freshness remain distinct. Expired evidence is shown as Stale and does not affect the effective service state.

A bound application key can send one new batch per ten seconds. Replayed or older timestamps are ignored. Core rejects timestamps more than two minutes old or 30 seconds ahead, and limits each key to 128 stored check relationships. Accepted batches are logged with the key ID, environment and count. Credentials, raw responses and arbitrary diagnostic text are excluded from the payload.

Migration 033 adds scope, expiry configuration, target identity and evidence level to report storage. An existing binding keeps its legacy same-environment behavior for the legacy payload until an administrator rebinds it. Contextual observations for another service require an explicit target grant. Legacy observations keep unknown verification levels. The Application health observations retention policy removes expired rows after the configured window and starts paused.

Use the optional method `Health.ReportDependencyHealthAsync` in the separate .NET SDK to submit a result measured by your own application. Core remains the only supported direct executor. An unavailable agent request reports a blocked execution and leaves the destination untouched.

For authenticated operational checks, see [External secret providers](EXTERNAL_SECRET_PROVIDERS.md) for deployment profiles, approval, supported operations and diagnostics.
