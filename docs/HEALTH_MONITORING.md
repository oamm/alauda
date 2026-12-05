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
- `POST /api/v1/health/test/run` executes a configured provider with a temporary check. It returns the status, reason, sanitized diagnostic, source, verification level, duration and check time. It leaves the persisted results and incident history intact. Existing `Run` actions persist the result.
- Running checks share global and per-destination concurrency limits. A database lease per check coordinates scheduled and explicit persisted runs across Core replicas, with expiration after the execution deadline plus a short grace period. The configured jitter is stable per check. The worker queue is bounded.

### Destination policy

Configuration is in `health`. With `allowedNetworks: []`, the Core allows public addresses and denies private, loopback and reserved targets unless explicitly permitted. When a CIDR list is configured, it is an allowlist for both public and private destinations. Known cloud metadata addresses, link-local addresses and several transition address ranges are always denied. `allowedPorts: []` permits valid registered ports. Configure a finite port list for deployments that monitor a fixed set of protocols. `perDestination` defaults to 2 per Core. Keep the existing HTTP API rate limit enabled.

The engine validates every address returned by DNS and dials the validated address while retaining the original hostname for TLS validation. HTTP proxies and redirects are disabled. HTTP header and optional body inspection are bounded. HTTPS, TLS, and TLS-enabled gRPC and Redis checks validate the system trust chain and hostname. The form only accepts registered targets. Destination CIDRs and ports are Core-wide. Environment authorization applies to configuration, manual checks and observation reads.

Administrative health changes and tests retain audit events with actor, operation and outcome. Request bodies are omitted. Report submissions store only accepted structured observations.

For installations monitoring private services, add the appropriate private CIDRs before enabling these checks. Legacy HTTP and TCP checks retain their original records and history. The legacy gRPC transport check continues to measure TCP connectivity. Use the gRPC Service template for the standard health protocol.

## Aggregation and history

A version 1 check evaluates its own consecutive successes and failures. Critical failures can make the instance Unhealthy, warning failures produce Degraded after confirmation, and informational checks do not affect effective health. The first successful functional observation can establish health. Recovering from a confirmed failure requires the configured success streak. An authentication challenge, a blocked target, or an expired observation cannot establish health. The freshness window for direct observations is the greater of five minutes and three configured intervals.

A successful network, protocol or certificate check appears as a successful check at that verification level. Only a functional check can establish effective Healthy status for a version 1 policy. Older checks preserve their previous aggregate semantics.

A single failed instance does not make a service with healthy peers Unhealthy. The effective service signal comes from direct checks. Consumer observations remain separate and show their reporter, latency, validity, and diagnostic reason. A consumer's failure cannot overwrite the target or create an incident for it.

Service Availability uses normalized direct observations and exposes monitoring coverage alongside observed availability. A result covers at most one configured interval or until its next observation. Unknown, Pending, Disabled and informational results contribute no coverage. Failed or degraded results within covered periods reduce observed availability. The newest 10,000 samples bound this calculation. Windows that may be incomplete due to that query limit omit the estimate. Existing incident-based API values are retained for older clients.

## Reported Health setup

1. Create an Alauda application key with `health.report` and restrict it to the reporter's environment.
2. As an unrestricted Alauda administrator, call `POST /api/v1/health/reporter-bindings` with `applicationKeyId` and the registered `instanceId`.
3. The application calls `POST /api/v1/health/reports` with that key. Reporter service, instance and environment are canonical registered keys. Each target must already be deployed in the same environment. Use the reporting service itself as the target for application self-observations.
4. Use `GET /api/v1/services/{serviceKey}/health-observations?environment=stg` or the service's Health tab to inspect observations. This view returns the 100 latest rows within the authorized scope. Topology annotates existing discovery edges for readers with `health.read`, using fresh observations for the same canonical endpoints and environment. Where reports disagree it marks the discrepancy and identifies the latest reporter. Reports never create topology edges.

The report body takes at most 32 checks, accepts only documented fields and enumerated reasons, and rejects arbitrary diagnostics. The reporting key can publish one new batch per ten seconds. Replayed or older batches are ignored. Each key has up to 128 retained check relationships. Latest observations expire five minutes after they are observed and are pruned using `health.resultRetentionHours` on Core startup. See [Public API](PUBLIC_API.md) and the OpenAPI document for route schemas.

The optional .NET companion project `Alauda.HealthReporting` integrates with Microsoft `IHealthCheckPublisher`. It publishes explicitly mapped native checks and sends only names, registered identities, status, duration and a safe reason code.

## Operational limits

This repository has no Alauda Agent registration, dispatch or observation transport. Core and Reported Health run independently. The provider catalogue and result provenance model can be reused by an agent integration. The console only displays available execution sources.

Scoped policy administration uses name-based create and update. The current console requires a registered reference instance to test and save a policy. It does not include a dedicated policy inventory or a control to clear local suppressions. Registered targets are supported. Custom destinations, per-environment CIDR ACLs and maintenance state are outside the current implementation.
