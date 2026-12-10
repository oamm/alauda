# Production gates and incident response

## Capability release gates

| Capability | Status for this review | Evidence and outstanding operational requirement |
| --- | --- | --- |
| Registry and discovery | Partially verified | Scope and environment tests, machine writer binding and endpoint update preconditions. Before production, assign writers, test ingress TLS and certificate renewal, restore a backup, and review human write authority and admission controls for endpoint changes. |
| Credentialless checks | Partially verified | Local tests cover destination policy, IPv4/IPv6, resolved addresses, socket identity and protocol evidence. Test the independent firewall and resolver policy on the actual executor subnet. |
| Isolated executor | Partially verified | The independent process and local contract passed with controlled fixtures. Verify account ownership, file ACLs, resource quotas and firewall in the intended deployment. |
| Distributed agents | Verified in isolated API and storage tests | Distribution is off by default. Exercise the signed Linux package with verified TLS, deployment egress controls, first sync, Pod or service replacement, offline expiry, and durable outbox delivery before activation. See [Agent operations](AGENT.md). |
| Authenticated checks | Partially verified in development. Blocked in production | TLS fixture, Infisical Universal Auth and fixed operations exercised locally. Core and management share a process. The production adapter registry is empty. |
| Container releases | Not verified | Docker was unavailable locally. CI must build both runtime targets and verify the candidate IDs, runtime users, vulnerability scans and SBOMs. |
| Disaster recovery | Partially verified | Verified synthetic SQLite and PostgreSQL restores. Restore an authorized operational backup in an approved recovery environment and record the achieved recovery point and time. |
| Production secret providers | Registration and authentication testing only | Use native HTTPS, encrypted custody, and an exact authorized provider origin. Production secret reads and health execution still require process, network and identity isolation. |

## Rollout and recovery

1. Back up the database, deployment policy and writer assignments separately. Encrypt backups and limit operator access. SQLite needs a consistent online backup or a stopped writer with its WAL handled correctly. For PostgreSQL use a consistent logical or physical backup matching the PostgreSQL version. Restore into a disposable isolated database and run the catalog, policy, audit and retention checks there.
2. Review previous `health.allowedNetworks`, DNS check names, notification destinations, machine registration identities and active credential bindings. An empty network ceiling denies Core service connections. Populate specific CIDRs and use boundary-only plus a scoped managed Allow where granular authorization is required. Deploy the same settings to all replicas. Check the policy evaluator and the actual test separately.
3. Provision a real issuer-specific `auth.registryWriters` entry for each application that writes registry data. Human identities manage catalog definitions. Supply a distinct `metrics.read` credential to the metrics collector. Restrict ingress and trust only the configured TLS terminator. The listener supports direct TLS through both server certificate settings. Agent machine requests require a TLS connection at Core. Firewall direct access to it. Run administration on a private management network.
4. Production PostgreSQL defaults to requiring an explicit URL with `sslmode=verify-full`. Install the correct CA and use the certified hostname. The storage minimum is a deployment-only decision. See [storage transport](STORAGE.md#postgresql-transport) for isolated deployments with a different policy. The bundled development PostgreSQL overlay requires `ALAUDA_DEV_POSTGRES_PASSWORD`. An existing volume retains its database password. Rotate it in the database before changing the deployment input. Treat the database role as privileged because the registry runs migrations at startup.
5. For HTTPS alert delivery set `alerts.webhookTargets` to a mapping from an exact HTTPS URL to its verified IP. Configure that same URL on the channel. Pin rotation requires changing deployment configuration. Keep tokens out of URLs and channel fields. SMTP delivery is suspended. Rotate and remove any historical SMTP passwords from old databases and backups under the organization's preservation procedures.
6. Use a least-privilege identity for provider registration, keep the custody key separate from the database, and approve only the provider's exact outbound origin. Give development its own identity, provider project and dependency. Disable core dumps and restrict process inspection. Do not copy process memory or provider HTTP bodies into incident tickets. Language runtimes cannot promise immediate removal of secret bytes.
7. Stage first with a test identity, an allowed and a denied service, a revoked key and a simulated provider failure. Verify that blocked attempts do not reach the destination and provider failure leaves operational health unknown. Capture an audit snapshot and a successful isolated restore before release. Roll back to a vetted image and compatible database backup. Older binaries can restore unsafe behavior, so retain independent firewall, identity and network containment during rollback.

## Security incidents

| Signal | Contain and revoke outside the affected trust boundary | Investigate and recover |
| --- | --- | --- |
| Suspect Core, admin account or registry tampering | Block management ingress and service egress externally. Revoke human sessions, API tokens and affected writer keys. Withdraw affected discovery routes at their owner. | Preserve a DB snapshot, requests, correlation IDs, image digest and external ingress logs. Compare known-good registry snapshots with registration digests. Restore reviewed endpoints, rebuild from a verified artifact and confirm client cache expiry. |
| Consumer compromise or false reports | Disable its application key and reporter binding. Revoke its registry writer assignment and roll out that configuration. | Identify its scoped writes and observations. Preserve provenance, invalidate compromised observations according to retention policy, rotate credentials and validate an unrelated service remains unaffected. |
| Suspected secret disclosure, provider compromise or unauthorized egress | Block the executor's egress externally, disable references and bindings, revoke Infisical access and rotate the monitored service credential at its owner. For development, disable resolution and restart Core. | Review binding revisions, access outcomes, receiver logs and timestamps. Check proxy, backup, crash-report and telemetry access. Re-enable only with an independently verified least-privilege identity and approved destination. |
| Suspect agent | Revoke the agent identity in Core, stop its unit and quarantine the host through independent network controls. | Preserve host and network evidence. Preserve its assigned check, lease IDs, local policy fingerprint and the Core audit before recovery with a fresh enrollment. |
| Compromised build or dependency | Stop publication and deployment. Revoke CI registry credentials, quarantine affected digests and restrict egress of running workloads. | Match deployed digests with SBOMs, lockfiles, action commits and CI history. Rebuild on trusted runners and verify the replacement before restoring access. |

Record the incident owner, timeline, affected scopes, retained evidence, rotation results and recovery tests. Application audit tables share DB authority with Core. Protect an independently administered off-host copy for incident investigation. Technical logs, retained application evidence and administrative audit have different retention requirements.

## CI and release policy

Pull requests and publication enforce the 80% Go statement coverage threshold and run Go tests, PostgreSQL migration contracts, frontend tests and build, static Go checks, reachable Go vulnerability analysis, npm audit and source vulnerability/secret scanning. Publication builds the candidate locally, scans the candidate image, emits a CycloneDX SBOM and pushes the scanned tags. Workflows pin actions by commit. Enforce the checks as required in repository settings. Signed deployment identity, build provenance verification at admission and protected branch configuration require independent evidence.

Critical or High findings block release, including unfixed findings. Confirm scope and reachability before choosing remediation. An exception requires the exact component and advisory, reason, compensating control, accountable owner, expiry date, retest and remediation deadline recorded in a reviewed change. A scanner outage leaves the gate unverified. Use separate deployment approval for production capabilities. No exceptions were granted in this review.

## Product release and recovery

1. Merge the changelog, release notes and `internal/buildinfo/VERSION` through CI. Require the **CI / test** gate on the latest PR revision in branch protection. It waits for source validation and every Agent or runtime validation selected by the PR diff.
2. From the reviewed commit on `main`, create an annotated `vX.Y.Z` tag matching the embedded version and push that tag. The protected tag starts **Publish Alauda**. A protected SemVer prerelease tag produces versioned Core image tags only. Keep release registry credentials exclusive to this workflow.
3. Publish Alauda holds one repository-wide slot through verification and promotion. GitHub accepts up to 100 pending runs with `queue: max`. Waiting order can differ from version order. Each stable release can advance only the major, minor and latest aliases for which it is the highest published stable version. The GitHub Release records the source commit and the immutable Core digest. [GitHub concurrency semantics](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#concurrency)
4. After a partial push, failed attestation, interrupted draft upload or failed public install, select **Re-run failed jobs** on the original run while its artifacts are available. The publisher reuses matching immutable image references and fills missing draft assets. It verifies the stored digest, provenance and checksums before promotion. A promotion retry recomputes eligibility using current published releases.
5. If a version tag, draft file or published checksum conflicts, stop and investigate the recorded commit, image ID, registry digest and asset hashes. Preserve the original run and artifacts. A release owner can remove a verified corrupt **unpublished draft** asset before retrying the original run. For a public conflict or expired candidate, issue a new reviewed version. Never move the Git tag or replace public assets to make a retry pass.

At rollout, finish or cancel obsolete pending publications using the old workflow before enabling the new group. Historical runs retain their original workflow definition. Avoid rerunning those publishers or writing release aliases from another credential. GitHub concurrency coordinates runs in the same repository and group only.

## Priorities

- **P0 before production secrets or agents** — Security and platform owners must provide an isolated executor, verified managed or external agent identity, egress segmentation and independently testable local restrictions. Keep both gates closed.
- **P1 before broad registry rollout** — Provision service/environment assignments, restrict human privileged roles, validate admission TLS and firewall rules, enforce release gates, protect registry ownership changes and prove restore/revocation procedures. Remove historical delivery credentials where preservation rules permit. Verify every replica and the SDK cache window.
- **P2** — Extend atomic revision and sanitized change evidence to remaining write routes. Introduce independent audit export and runtime/migration DB roles. Track scheduler saturation and timeout budgets by bounded dimensions. Evaluate OIDC for humans and platform mTLS for workloads using the existing authorization model. Resolve remaining build-tool advisories and exercise response in staging.

## Reproduce an execution or deployment validation

Build the two tools from the reviewed checkout. On Windows add `.exe` to the output filenames and use those paths when running them.

```sh
go build -o ./alauda-executor ./cmd/alauda-executor
go build -o ./alauda-validate ./cmd/alauda-validate
pwsh -File scripts/test-isolated-executor.ps1 -Binary ./alauda-executor
```

The harness creates its own loopback listener and private fixture files. To run an operator-approved check, install a policy using the structure below. Replace the sample identities and documentation address with the exact authorized values. The executable uses its system trust store for TLS.

```json
{
  "executorId": "10000000-0000-4000-8000-000000000001",
  "networks": ["192.0.2.17/32"],
  "timeoutSeconds": 15,
  "definition": {
    "configurationId": "20000000-0000-4000-8000-000000000002",
    "environmentId": "30000000-0000-4000-8000-000000000003",
    "serviceId": "40000000-0000-4000-8000-000000000004",
    "host": "test-listener.example",
    "port": 443,
    "protocol": "tls",
    "verificationObjective": "SecureConnectivity"
  }
}
```

Run `./alauda-executor -policy policy.json -revisions`. Copy both returned revision fields into a request file along with `executorId`, `configurationId`, a new UUID in `executionId` and an RFC 3339 `deadlineUtc` within the installed budget. Run `./alauda-executor -policy policy.json -request request.json`. Exit zero means the objective passed. A measured failure writes sanitized evidence and exits nonzero. An invalid request exits nonzero before measurement. Run one process at a time under a dedicated identity with read-only policy access and network access restricted to the controlled destinations. For a built image use the same arguments after `docker run --rm --read-only --cap-drop ALL --security-opt no-new-privileges --mount type=bind,src=/approved/fixtures,dst=/inputs,readonly IMAGE`. Configure appropriate cgroup limits and an approved egress network before running it.

### TLS ingress

```sh
./alauda-validate ingress -origin https://registry.staging.example -http-origin http://registry.staging.example -min-days 14 -timeout 15s
```

Use only an approved origin from the intended client network. The tool uses system CA and hostname verification, a TLS 1.2 minimum and a single total deadline. It checks liveness (200), anonymous administrative access (401/403), negotiated TLS and remaining leaf lifetime. Two handshake-only probes require an explicit protocol-version rejection of TLS 1.0 and 1.1. A reset or timeout is inconclusive and exits nonzero. The optional HTTP check expects a redirect to the same authorized HTTPS health URL. Redirects are inspected without forwarding. Omit the HTTP origin for HTTPS-only installations and verify that port 80 is closed using the deployment's ingress controls. Retain probe results with the ingress configuration and verify direct backend access is restricted to the proxy. A public URL measurement alone cannot establish backend isolation, certificate renewal or trust of forwarding headers.

### Infrastructure egress

```sh
./alauda-validate egress -peer 192.0.2.17:8443 -expect connect -timeout 5s
./alauda-validate egress -peer 192.0.2.17:8444 -expect timeout -timeout 5s
```

Substitute controlled single-IP listeners for the example addresses. First verify both listeners from an authorized positive-control host. Run these checks under the executor's actual account, network namespace and firewall policy. Use a controlled listener in each relevant segment and a separate approved dependency test port. Use a representative listener behind the same sensitive-segment ACL instead of targeting metadata or infrastructure management services. The tool rejects protected addresses and accepts one literal IP/port per invocation. Unexpected reachability, refusal, invalid input and inconclusive errors exit nonzero. A timeout provides a transport observation. Correlate the timestamp with firewall drop evidence and the positive control to establish attribution. Application no-dial regression tests exercise a different boundary.

### Restore an authorized backup

Use a dedicated recovery account, an encrypted temporary volume with restricted access, sufficient free space, an approved backup inventory checksum and an independently known live service/environment pair. Allow filesystem and database access only inside that recovery environment. A database archive is trusted input to its database engine. Run restoration under the privileges approved for its contents. The tools never accept an active destination database. Both compare restored column names and types, named indexes and the migration journal to a fresh schema built by the same release on the same engine. Missing release objects and unknown migrations fail the drill. Both return zero only after migration, integrity and representative deployment checks complete and disposable resources close.

```sh
./alauda-validate restore-sqlite -backup /recovery/approved.sqlite -sha256 EXPECTED_SHA256 -service KNOWN_SERVICE -environment KNOWN_ENV -timeout 5m
./alauda-validate restore-postgres -pg-bin /usr/lib/postgresql/16/bin -backup /recovery/approved.dump -sha256 EXPECTED_SHA256 -service KNOWN_SERVICE -environment KNOWN_ENV -timeout 10m
```

SQLite requires a complete offline snapshot, for example an authorized SQLite backup or `VACUUM INTO` output. The validator hashes the bytes while copying to a new private directory. It opens only the copy, runs the Core migrations, SQLite integrity and foreign-key checks, and validates the representative deployment. PostgreSQL requires a trusted, compatible local installation with `initdb`, `pg_ctl`, `pg_restore` and `pg_amcheck` including the amcheck extension. Use a custom-format archive. The tool starts a fresh SCRAM-protected cluster on loopback with a random password and a new directory, restores the verified copy transactionally, applies migrations and checks relations, indexes, foreign keys and the deployment. It stops the cluster before cleanup. A stop failure retains the private cluster directory for operator containment. Temporary storage must follow the same handling requirements as the original backup.

To exercise synthetic restores, set `ALAUDA_TEST_PG_BIN` to the absolute local PostgreSQL bin directory, then run `go test -count=1 ./cmd/alauda-validate -run TestRestore`. The test creates and dumps a synthetic cluster and restores into a second one. Record real drills independently with backup ID and checksum, source snapshot time, binary revision, test context, exit status, elapsed time, integrity outcome and recovery point. A successful synthetic drill establishes tool behavior only.

### Container verification

```sh
docker build --target core -t local/alauda:core .
docker build --target executor -t local/alauda:executor .
docker image inspect --format '{{.Id}} {{.Config.User}}' local/alauda:executor
trivy image --scanners vuln,secret --severity HIGH,CRITICAL --exit-code 1 local/alauda:executor
trivy image --format cyclonedx --output executor.cdx.json local/alauda:executor
```

Run the two Trivy commands for `local/alauda:core` as well. CI validates both candidates, including their IDs and default users. Core publication separately verifies each scanned local tag's image ID immediately before pushing. The executor candidate workflow only builds and inspects. The executor image is a non-root static binary with CA roots, requires no writable data volume, and has no listener. Leave registry publication, admission and signing controls to the authorized release workflow.


## Runtime network management rollout

Follow [Network authorization and migration](NETWORK_AUTHORIZATION.md) before
switching an existing installation. Upgrade all replicas, preserve the database
and configuration backup, explicitly select management mode, and explicitly
retain operator ceilings during consolidation. Review the startup migration requirements and check the reported revision after upgrading. Verify the rule revisions, effective CIDR intersections, Default deny, denied attempts and protected transport afterward. Check a subsequent restart for grant replay. Already admitted bounded jobs may complete. Agent-local limits remain independently enforced.

## Secret groups and status composition rollout
Follow [Secret groups and status composition](SECRET_GROUPS_STATUS_COMPOSITION.md) for additive migration and rollback. Back up the database and custody key and upgrade all replicas before using composition publication. Independently verify mapped retrieval, exact consumer binding, verified TLS, scheduled execution and revocation in an isolated environment. Public approval requires explicit environments, component visibility and current per-check approval. A downgrade must not leave the public endpoint serving old per-check semantics against new composition-only restrictions.

### HTTP registry compatibility release gate

For shared IPv4, exercise an authorized and an unlisted RFC6598 client, then revoke the
grant on an already established HTTP connection. Verify with infrastructure controls
that an address in the same range cannot enter through an unapproved interface or route.

Run httpaccess, storage HTTPAPI contract (SQLite and isolated PostgreSQL), API
administration and server dual-listener integration tests, plus the full/race and
web suites. Verify HTTPS survives runtime changes, HTTP privileged routes stay
denied, spoofed forwarding metadata cannot grant access, and a reused HTTP socket
observes revocation. Confirm database/audit failure does not partially apply a
policy. Operators must separately validate private host port publication, trusted
proxy source preservation and firewall isolation. Do not expose new production
ports or relax outbound/Agent policies to satisfy fixtures. See
[configuration and operational limits](HTTP_API_COMPATIBILITY.md).

## Environment deletion and reassignment

Upgrade all Core replicas before using reviewed environment reassignment. The
operation changes registry associations only; endpoint addresses and infrastructure
stay in place. No database migration or new entity is required. Old binaries do
not understand historical environment snapshots or queued check revision guards;
do not mix them with lifecycle operations. Before downgrading after a transfer,
preserve evidence and restore a reviewed compatible backup in an isolated recovery
workflow rather than relabeling observations or rewriting public records.

Use the environment menu's Delete environment action, review dependencies, choose
an eligible destination when services are present, then type the exact source name.
For the CLI, first run `registryctl environment delete SOURCE_ID --preview --destination-id DESTINATION_ID`.
Review its dependency list and revision. Execute
with the same destination, `--revision REVIEW_REVISION --confirm-name SOURCE_NAME`.
Omit destination for an empty environment. A changed review requires a fresh review;
do not automatically retry deterministic conflicts with an unreviewed revision.

Source and destination events use the existing event stream to refresh other clients; a vanished selection resets to All environments on catalog refresh.

The existing API paths are GET `/api/v1/environments/{id}/deletion?destinationId=...`
and POST `/api/v1/environments/{id}/delete`, whose JSON body carries destinationId,
confirmation and revision. Only unrestricted human administrators may use them.
The registry-only HTTP listener does not admit either lifecycle path. Source
writer assignments in deployment configuration require an operator update first.

Use the named owning pages to resolve source provider mappings, credential bindings,
network rules, status publication, identity assignments and Agent relationships.
Do not duplicate credentials, remove destination Deny rules or authorize an Agent
merely to make a transfer pass. Active check leases and open incidents must finish
or be explicitly resolved first. Atomic failure, including audit failure, retains
the entire original registry. Retained identities and historical data keep their
normal retention policies. Metadata writes briefly serialize during dependency
review and execution; ordinary registry reads use the existing queries.

After success, the UI refreshes counters and removes a deleted selection from the
global selector and URL. Core discovery reads the new association immediately.
Already cached consumer SDK endpoints keep their documented expiry window; Core
cannot invalidate independently held SDK caches. Already admitted bounded draft
previews may finish without persisting a result.

Regression coverage includes empty deletion, destination/identity conflicts,
security dependencies, atomic audit rollback, concurrent deletion, stale queued
checks/results, source history isolation, discovery without monitoring and selected
environment refresh. A disposable PostgreSQL 16 cluster and SQLite exercised the
full lifecycle matrix, including rollback, concurrency and security blockers. The
full Go suite, API/storage race checks, 356 UI tests, production frontend build and
Postman collection lint passed. Release preparation also exercised upgrades from
the 0.13.0 production image with its CLI on both databases over HTTP/verified HTTPS.
The existing browser fixture provided 21 responsive/theme dialog checks and
inspected screenshots, with authenticated manual and scheduled Redis verification.
This supersedes the earlier unavailable browser-host result.

## Consolidated policy validation

Run `go test ./...` and the health/API/storage/CLI race suites. Shared vectors live
in `tests/fixtures/network-policy-conformance.json`; domain and authenticated
API/CLI drivers assert decisions and stable reasons. Core/installed-executor
controlled transports assert equivalent evidence and revisions; Agent lease,
identity, expiry and local request tests retain their independent limits.

Use the existing production Docker target and `scripts/test-distribution.py` for
shipped CLI validation on SQLite/PostgreSQL and HTTP/verified HTTPS. The Security
CLI delegates reads, reviewed rule mutations and revisioned settings updates to
the existing authenticated endpoints. See [CLI administration](CLI.md#runtime-network-policy-administration). Run the UI fixture with
`node scripts/test-network-policy-ui.mjs` and an installed Playwright package
selected with `PLAYWRIGHT_PACKAGE_ROOT`; it writes fixture screenshots, cleans
its temporary entrypoints and stops its server. Preserve the live deployment's
policies and credentials while testing. Do not accept static diagnostics as a
runtime authorization ticket or a proof of provider credential validity.

The optional `docker build --target security-conformance -t local/alauda:security-conformance-tests .`
reuses the production compiler/source stages to run the Linux Agent, standalone
host, wire, health, API, storage and architecture suites. It is not a runtime
image; the default final target remains `core`. Systemd lifecycle still requires
the explicitly provisioned `deploy/agent/test-systemd.sh` fixture. DNS tests inject
finite answers through the same private resolver seam; no production resolver or
network policy is relaxed to accommodate a container test.

## Health check credential rollout

Back up the registry database and the separately managed custody key before
applying migrations 045 and 046. Upgrade Core replicas together. Review checks flagged
for reconfiguration, confirm their fixed readiness operation and reference
mapping, and explicitly enable them. Preserve the custody key and configured
previous key during rotation until administrators have replaced envelopes
that depend on the previous key.

Verify administrative operations over Core's native HTTPS listener. Use an
isolated registered HTTPS target and scoped Network rule to test replacement,
manual and scheduled execution, removal, and rejection after revocation.
Inspect the configured flag and audit outcome. Preserve encrypted backups as
sensitive material. Agents and the standalone executor have no credential
delivery capability.

## Secret cache rollout

Upgrade Core replicas together to apply migration 050. Verify the effective
policy with `alauda security secret-cache configuration` over the authorized
management listener. In an isolated fixture, warm an authorized external
reference, check cached execution during a provider outage, and run the masked
fresh test in the same environment. Invalidate the reference and verify that
a cold outage reports Unknown with service authentication unexecuted. Exercise
rotation against a test target and confirm a single authentication retry.

Check policy persistence and invalidation through the shipped CLI in
`scripts/test-distribution.py`. Validate execution and authorization boundaries
with the Go cache, health, API and storage race suites. Review stage details,
audit records and metrics for credential disclosure. Cache values start empty
after restart. [Runtime policy and troubleshooting](EXTERNAL_SECRET_PROVIDERS.md#secret-resolution-caching)
