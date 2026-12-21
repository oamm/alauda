# Alauda performance audit

**Baseline** · Core v0.18.18, release commit `188f24a`, 20 December 2026. The repository checkout has the same source tree as the release tag. This audit changes no runtime behavior. The benchmark instrumentation requires explicit Go build tags and an opt-in environment variable.

## 1. Executive summary

- **Confirmed historical incident.** Before v0.18.18, concurrent discovery requests ran an environment-wide health projection. PostgreSQL chose bitmap scans and sorted matching history for each check. The original query hit a 3.5-second statement cap in a deliberately bounded production probe. An indexed variant executed in 40 ms plus 196 ms of planning on the same environment. In a separate 15-request application sample, median discovery latency fell from 1,973 ms on v0.18.17 to 31 ms on v0.18.18, with a 60 ms post-release maximum. Every probe returned HTTP 200. The probes are observations at two times under live traffic, rather than a controlled version comparison.
- **Confirmed recurring work.** Browser event streams each issue a database read every second, even without events. Agent requests advance replay state and ready Agents renew and acknowledge grants even when their configuration digest matches. Bearer discovery updates credential last-use metadata synchronously. These behaviors are evidenced by the source and isolated trace counts.
- **Current production evidence.** A two-minute sample on v0.18.18 recorded 18 HTTP requests and zero 5xx responses. PostgreSQL had two idle application sessions at both activity samples and no observed blockers. The sample had no registered Agent activity. It cannot attribute the earlier incident to agents, locks or connection-pool exhaustion.

## 2. Architecture and persistence boundaries

Core is one Go process serving authenticated REST, Connect, SSE, readiness and UI requests. The scheduler, execution workers, discovery insights collector, cleanup worker and operational settings watcher share the same `database/sql` pool. HTTP handlers authenticate before reading scoped resources. Agent requests use a separate outbound-only HTTPS protocol, with enrollment, short-lived sessions, persisted replay fencing and optional managed client certificates. The Agent has a separate local database and a single execution mutex shared by scheduled and requested work. External HTTP, DNS, PostgreSQL, Redis and provider interactions belong to configured monitoring operations. Discovery uses stored evidence. See [Core lifecycle](../internal/server/server.go), [API composition](../internal/api/router.go), [Agent loop](../cmd/alauda-agent/main_linux.go) and [Agent state](../internal/agentstate/store.go).

SQLite Core uses WAL, a 5 s default busy timeout, foreign keys and immediate writer transactions. The pool is capped at four open and four idle connections. SQLite still has one writer. PostgreSQL uses pgx through `database/sql`, with no Core-set maximum open connections or connection lifetime and the Go default maximum of two idle connections. Those are code defaults. Pool use is not equivalent to `pg_stat_activity` connection state. The Agent opens SQLite with DELETE journaling, FULL synchronous mode, immediate transactions, a 3 s busy timeout, a one-connection pool and a 4,096-page ceiling. [Core pool](../internal/storage/database.go#L95), [SQLite DSN](../internal/storage/database.go#L128), [Agent store](../internal/agentstate/store.go#L40).

## 3. Recurring work and SQL inventory

Counts here are **calculated from reachable code paths**. **R** means a SQL read statement. **W** means an issued DML statement, including statements affecting zero rows and deliberate row-lock updates. Transaction control is counted separately. An SQL statement can affect many rows. Retention, monitoring and policy overlays can add branches to the base counts.

| Trigger and concurrency | SQL and transaction shape | Scaling and idle behavior |
| --- | --- | --- |
| Core health scheduler, immediately and every 10 s by default. One scheduler per Core, default 20 workers and 1,000 queued targets. | Reconciles inherited policies in one transaction using a PostgreSQL advisory lock or SQLite's immediate transaction, then a ranked `INSERT … ON CONFLICT … WHERE changed`. Reads due checks with a correlated latest-result join. One due read and one DML statement per tick, plus the PostgreSQL lock statement. [Scheduler](../internal/server/server.go#L215), [reconciliation](../internal/storage/scoped_health.go#L89), [due query](../internal/storage/health_repository.go#L632). | The reconciliation transaction runs on every tick, even with no policies. The guarded upsert avoids rewriting identical inherited checks. Selection cost scales with enabled checks and their history, even if few are due. Ingested Agent evidence is excluded from Core scheduling when assignment or authorization fences apply. |
| Scheduled Core execution, per due check, limited by workers, per-destination admission and the check lease. | Claim transaction uses an insert/upsert into `health_check_leases` and a PostgreSQL source-row lock. Execution occurs outside a transaction. Result transaction locks/revalidates the target, inserts history, reads/upserts evaluation, computes current state and writes materialized state. Lease release is a separate autocommit delete. A successful associated run normally has **2 explicit transactions plus 1 release write**. [Claims](../internal/storage/health_policy_evaluation.go#L52), [result persistence](../internal/storage/health_repository.go#L717). | Recent-result, source, revision and lease checks prevent overlapping accepted measurement for the same check. A due item can be queued on another tick before a previous lease succeeds. The claim rejects it when appropriate. Skipped busy/cancelled execution avoids result insertion. Counter updates stop changing after thresholds saturate, but the evaluation upsert still executes. |
| Incident and alert evaluation, on state transition or explicit recovery verification. | Incident state, transitions, availability and event writes join the result transaction when triggered. Post-commit alert dispatch reads the incident and eligible policies/channels, reserves deduplication or delivery state and persists outcomes. Network delivery and bounded retries can occupy a worker after the result commits. [Health state and dispatch](../internal/storage/health_repository.go#L878), [alert engine](../internal/alerts/alert_engine.go), [alert store](../internal/storage/alert_repository.go). | Stable health still writes history and freshness. It does not produce a health-change event or re-open an incident just because a result arrived. Ordinary scheduled Agent ingestion has its own evidence path and does not execute this Core incident pipeline. |
| Operational settings reconciliation, one loop per Core every 5 s. | 1 R from `application_settings`, 2 s request context, in-memory compare/apply when the revision advances. [Settings watcher](../internal/storage/operational_settings.go#L234). | 17,280 reads/Core/day at the default cadence, including unchanged periods. No periodic database writes. |
| Retention dispatcher, immediately, 15 s idle/error cadence, 100 ms when more work is available. | Each idle pass opens a transaction, takes the cleanup lock, reads the schedule and looks for pending/running work. A due schedule reads dataset policies, may create jobs, updates next-run and records audit. First execution state commits separately. Each batch aggregates eligible history and deletes inside one transaction, guarded by policy revision, batch size, wall-time and terminal-state checks. [Worker](../internal/storage/cleanup.go#L246), [dataset and lock definitions](../internal/storage/retention.go). | At least 5,760 transactions/Core/day on idle cadence. Busy loops are bounded by batch, revision and time. Eligible aging depends on data retention and schedule. A final capped protected-row sample and audit add cost. Rollup and purge are maintenance work, separate from snapshot requests. |
| Discovery insights flush, normally every 15 s, one collector per Core. | Empty buffer does not persist. A nonempty batch transaction inserts/advances a receipt, upserts service/environment counters, purges old receipts. Identified consumers add a global admission row lock, a batched candidate read, optional global count for new relationships and batched upserts. [Collector](../internal/discovery/tracker.go), [batch](../internal/storage/discovery_activity.go#L14), [consumer admission](../internal/storage/discovery_consumers_write.go). | Fixed-capacity transient queue and pending-key bounds, replay receipts, 2 s normal flush timeout and backoff up to 30 s. Consumer cardinality and active writers matter more than requests alone. The admission update intentionally writes the lock row. Discovery serves responses before this persistence. |
| SSE or Connect event watch, one reader per client stream, initial read then 1 s ticks. | 1 R per tick using scoped `ListSince` over `events`, capped at 50 events per SSE read, no application write per tick. Event indexes include timestamp and environment. [SSE](../internal/api/sse_handler.go#L12), [Connect watch](../internal/api/event_handler.go#L35), [cursor query](../internal/storage/event_repository.go#L103). | One quiet browser tab can generate about 86,400 event reads/day. The query closes its rows before waiting for the next tick, so an idle stream does not pin a database connection. The stream still costs an HTTP connection, goroutine and periodic DB work. |
| TLS lifecycle worker, Core-managed credentials. | Hourly check, filesystem/certificate work when renewal is due and audit on lifecycle outcomes. Rotation/activation use timers or explicit operations. [TLS manager](../internal/servertls/manager.go#L309), [server audit](../internal/server/server.go#L248). | Infrequent compared with polling. Managed certificate configuration and transport operations are retained. |
| Health/readiness/metrics and administrative storage snapshot. | `/readyz` performs a bounded DB ping. Protected `/metrics` and `/version` run authorization, metrics also pings storage. Admin storage summary enumerates datasets and caches the result for five minutes under a process mutex. [Server endpoints](../internal/server/server.go#L345), [storage metrics](../internal/storage/admin_metrics.go), [admin cache](../internal/api/administration.go#L675). | Probe frequency is deployment-controlled. Concurrent admin storage misses serialize. Core runtime, query timings, pool stats and lock wait histograms are not exposed by this endpoint. |
| Credential cache expiry and provider sessions. | Lookup is on demand from authorized checks. Cache policy and binding/revision validation reads remain on relevant paths. In-memory TTL/capacity and expiry timers remove entries; concurrent misses coalesce with a bounded flight limit. Provider login/read are bounded and independently authorized. Audit on relevant credential actions uses a short bounded write. [Credential execution](../internal/health/credential_runtime.go), [cache](../internal/secrets/cache.go), [provider](../internal/secrets/infisical.go). | Default cache TTL is 300 s and default capacity 1,000. There is no periodic provider poll. Provider errors, cold misses, policy edits and a limited auth retry can affect execution workers. Discovery does not use this path. |

### On-demand data paths

| Boundary | Reads, writes and scaling |
| --- | --- |
| Authentication and scope | Token/user lookup, application-key lookup or session/user lookup validates live scope. Successful bearer and session paths synchronously attempt a timestamp update, with failure ignored by the credential lookup. Agent authentication instead uses `UPDATE … RETURNING` to accept an increasing replay sequence. Additional resource lookup depends on scope and operation. [Credential lookup](../internal/auth/repository.go#L176), [session lookup](../internal/auth/security.go#L182), [Agent session](../internal/storage/agents.go#L374), [scope enforcement](../internal/api/environment_authorization.go). |
| Catalog, primary assignments and endpoints | List filtered by environment uses deployments, membership, registry rows and eligible endpoints. Registration, edits, ownership changes, primary reassignment, soft deletion, category, network and other administration use explicit API transactions with validation and audit where applicable. Instance writes take the existing association lock and per-scope safeguards. Pending endpoint edits affect the database only on save; released migration 061 was a one-time data change. [Instance writes](../internal/storage/instance_repository.go), [runtime registration](../internal/storage/runtime_repository.go), [endpoint writes](../internal/storage/endpoint_repository.go), [primary schema](../internal/storage/migrations/060_primary_instances.sql). |
| Dashboard, health, availability, events and incidents | Console loads bounded paginated catalog, check list, readiness projections, incidents, events and availability; browser fans out across several APIs. Current-health lookups use the latest qualifying result, while status history uses time-windowed reads and rollups. Health-based catalog sorting/filtering has to compute health before pagination. Query and response size can therefore scale with the full requested scope. [Catalog projections](../internal/api/discovery_insights.go#L70), [status history](../internal/storage/service_status.go), [dashboard requests](../web/src/App.tsx#L600). |
| Audits, preferences, policies and operator actions | Audit middleware selects operations requiring evidence and applies a bounded write. Mutations that require atomic evidence create it in the same repository transaction. Preferences and configuration reads/writes are demand-driven except the watched settings paths above. Most lists paginate, but counts, preview queries, retention estimates and grouped lists can scan their full filter. [Audit middleware](../internal/auth/audit_middleware.go), [admin handlers](../internal/api/administration.go), [audit repository](../internal/storage/audit_repository.go). |

## 4. Agent polling, synchronization and execution queue

The Agent randomizes startup by up to 3 s. Its steady loop sleeps roughly 5–6 s. Heartbeats use a 15 s minimum, and schedule synchronization is 15 s by default with a 5–30 s override. Actual wall time includes request completion, loop rounding and jitter. Once a current schedule is applied, job polling uses the runtime interval (default 15 s, range 15–300 s) plus up to 1 s of jitter. Legacy or not-yet-synchronized clients can poll on each successful loop. Session tokens last two minutes and renew before expiry. Consecutive transport failures back off to one minute, and the loop honors `Retry-After`. Certificate renewal has a separate bounded jittered delay. Local schedule claiming is a one-second loop, but yields to manual work and the shared execution mutex. [Agent client](../cmd/alauda-agent/main_linux.go#L394), [scheduler/flush](../cmd/alauda-agent/schedule_linux.go), [wire defaults](../internal/agentwire/schedule.go#L13).

| Operation | Base SQL after authentication | Unchanged work and guarantees |
| --- | --- | --- |
| Accepted machine request | 1 W, `UPDATE monitoring_agents … RETURNING` advances sequence and loads the Agent view. Managed certificate auth adds an identity read. | A real replay fence. It cannot be replaced by a generic request cache or skipped for harmless-looking endpoints. |
| Heartbeat | 1 explicit transaction, 2 W and up to scope reads. The first W advances time, version and host. The second persists readiness, configuration revisions and encoded installed ceilings/capabilities. | The second W executes with identical configuration. The heartbeat time is intentionally fresh. The local loop also reads status and replaces its status file. An idle legacy/Restricted Agent still has a machine auth W and a 204 poll. |
| Empty ready current-schema poll | Auth W, persisted poll-window W, stale-pending `UPDATE` (usually zero rows), and one due-check query. Separate autocommit calls. | 1 R + 3 W statements, normally two Agent row changes and one zero-row operation. Checks/queue depend on `health_checks_agent_due`, `monitoring_requests_fifo`, owner/grant and revision filters. Stale rejection cannot be removed without an equivalent ownership/revision check at claim time. |
| Current schedule sync, zero checks | Auth W, poll-window W, candidate R; inside a transaction, autonomous update, issue delete, runtime settings R, four prune deletes, snapshot insert, grant insert and sync-status update. Approx. **2 R + 11 W**, counting zero-effect DML. | Builds and serializes the response even when the digest matches. The response omits check and network payload on a digest match, but a fresh expiring grant and receipt remain necessary. For each assigned check, the code re-resolves target, Agent view and authorization before the transaction, then locks/revalidates and updates the check's authority inside it. This is real per-check fan-out. |
| Acknowledge current schedule | Auth W plus one transaction with an unchanged-value Agent lock W, one join R and one applied-status W for a newly issued unchanged grant. Changed policy/revision adds delete/reinsert of check acknowledgment rows. | Duplicate same-issue/same-revision acknowledgments skip the final applied-state write. Changing the grant is distinct from changing its definitions. [Acknowledgment](../internal/storage/agent_acknowledgement.go#L15). |
| Queue activation | Queue create validates source/access and current ack, counts pending, inserts idempotent request and audit in one transaction. Poll rejects stale requests, resolves due checks, claims via guarded updates within a lease transaction. `jobs/start` persists running state before work. Cancel is an authorized state transition. | Queue limit is 32 pending per Agent and one active lease enforced by unique partial index. Requests have five-minute pending expiry; lease expiry/owner/revision predicates fence stale work. Idempotency key is scoped to the requester. [Requests](../internal/storage/execution_requests.go), [Agent leases](../internal/storage/agents.go#L645), [queue indexes](../internal/storage/migrations/058_agent_execution_requests.sql#L31). |
| Completion and replay | Agent reserves local durable capacity, persists a finished envelope and submits it. Core ingestion uses one locked transaction to validate identity, saved lease or grant, timestamp and exact evidence. Scheduled results insert job evidence and health history atomically; manual requested results update the job only. Agent acknowledges in a second local transaction, deleting outbox row and updating delivery/gap counter. | Core accepts exact duplicate evidence idempotently and rejects conflicting receipts. A lost start acknowledgment does not replay unknown work. Old requested jobs are pruned in bounded groups of 128 after seven days; scheduled grants and jobs use their distinct delayed-delivery windows. [Ingestion](../internal/storage/agent_schedule.go#L225), [local delivery](../internal/agentstate/store.go#L354). |

The Agent's local no-change paths still do work. `Status` reads the persisted schedule, outbox/counters and allocated database pages. Checking an empty outbox is a read each active loop. An idle due check starts an immediate transaction, reads the schedule and due rows, then rolls back without a claim. `Apply` reconstructs the schedule on `Unchanged` and stores a new grant document. It reads due IDs and issues one guarded due upsert per active check. This preserves stable due times but repeats validation and SQL. Local SQL and pool contention were reviewed statically; benchmark SQL traces below instrument only Core's database. [Local apply/claim](../internal/agentstate/store.go#L140).

**Capacity estimates.** At the nominal 15 s cadence, a ready Agent with no monitor assignments issues roughly four requests per cadence (heartbeat, sync, ack, poll). Base statements are about four to five reads and 20 write attempts per cadence, with actual rows written lower. That is about 0.27–0.33 R/s, 1.33 W statements/s and 115,200 write attempts/day per Agent, before certificate auth, slow-loop drift, configuration, results or token renewal. A Restricted legacy Agent polling every 5–6 s instead makes about 14,400–17,280 poll authentication writes/day, plus heartbeat and renewal writes. One hundred active ready Agents at these nominal rates would issue about 27–33 R/s and 133 W attempts/s before monitored checks. These estimates exclude transaction-control statements and should not be used as measured capacity limits.

## 5. Discovery and primary selection

For a successful unrestricted bearer resolve, the common SQL path has five reads and one write attempt. Authentication looks up the credential and touches last-use; discovery resolves environment and service separately; it projects current health for the service in that environment; and one membership/endpoint query reads deployment, memberships, owning service, enabled endpoints and primary flags. Scoped credentials can add authorization work. The final Go pass validates candidates and chooses the named instance, designated eligible primary or legacy candidate under the existing rules, then chooses the endpoint inside that instance. Serialization is after selection. Health freshness is read from the database rather than probing the target or calling a provider. Successful responses can enqueue batched insights. The normal successful read path does not synchronously write an audit row. [Resolver](../internal/api/public_contract.go#L528), [health projection](../internal/storage/health_status.go#L103), [credential touches](../internal/auth/repository.go#L176).

Relevant indexes include the unique service/environment deployment key, membership `(environment_id,instance_id)`, the partial endpoint instance index, the primary slot unique index and the ordered `idx_health_results_check_time_id`. The join reads the primary slot in the same result as candidate endpoints, so collection order does not decide an explicit assignment. Endpoint/instance naming and the primary-assignment backfill do not change the response transaction model. The old production issue was in health history access, not evidence of a slow primary-slot lookup. [Membership schema](../internal/storage/migrations/051_instance_environments.sql), [primary schema](../internal/storage/migrations/060_primary_instances.sql), [history index](../internal/storage/migrations/postgres/032_administration_indexes.sql).

At a constant 10 bearer lookups/s, the base path therefore estimates **50 reads/s and 10 credential touch attempts/s** (4.32 million reads and 864,000 touches/day), plus batched insights. For repeated checks of the same key, the credential update also concentrates work on one row. The audit did not directly time authorization, serialization and other Go-only resolver stages on production. Driver classes and HTTP end-to-end measurements are shown below. Subtracting totals does not isolate serialization because stages overlap across requests and include TLS, goroutine scheduling and result iteration.

## 6. Frontend polling and workload

| Surface | Observed or source-confirmed behavior |
| --- | --- |
| All signed-in views | App installs an event stream even outside Events. Catalog refresh includes environment/category/service data and loads deployment/instance/endpoint pages, monitor definitions and health. Home and operational views request incidents, events, availability and available administration summaries. App has a 30 s health timer with no visibility guard or single-flight protection. A matching Services page can request discovery metadata in parallel. The metadata request uses an abort signal, while health fetch uses a post-response cancellation/scope check. [App lifecycle](../web/src/App.tsx#L746). |
| Dashboard and Events | Event stream reuses the selected environment. Incoming events trigger a 250 ms debounced full catalog reload, even when only one event row changed. Initial operational hydration loads incidents, events and availability in parallel. Per-tab SSE amplifies DB reads even if the Network panel shows a single connection. [App stream and operational hydration](../web/src/App.tsx#L746). |
| Health | View initializes checks and provider options. The global app also requests monitor definitions and health projection. The browser captured two REST check-list starts plus the Connect check list on startup. The monitor detail five-second timer updates local age labels. [Health view](../web/src/components/ServiceHealthView.tsx). |
| Agents | List search debounces 250 ms. Detail, audit and history are fetched on selection and relevant revision changes. No fixed Agents list refresh interval was found. Pending enrollment is a separate three-second control action with abort cleanup. [Agents](../web/src/components/Agents.tsx#L243), [enrollment](../web/src/components/AgentEnrollment.tsx#L173). |
| Execution Queue | Visible pages refresh every 20 s, fetching the list and detail if selected; the initial fetch also gets Agent choices. Unmount clears the timer. Queue history performs a visible page query and state counts. [Queue view](../web/src/components/ExecutionQueue.tsx#L77). |
| Services | Initial/app-scoped list plus the visible page request. Detail loads consumers, dependencies, overview and availability. A 30 s App metadata refresh can retrigger dependent consumers/dependencies when the updated selected service object changes identity. [Services App effects](../web/src/App.tsx#L760), [relationships](../web/src/components/ServiceRelationshipsPanel.tsx). |
| Public/internal status, maintenance and other timers | Status snapshots refresh every 60 s when visible, with in-flight guard, 10 s deadline, visibility reload and separate local expiry timer. Maintenance tab reloads policy/status/schedule every 15 s. TLS activation has its own conditional probing. Secret provider and monitor countdown timers mostly repaint local age labels. [Status snapshots](../web/src/components/ServiceStatus.tsx#L165), [maintenance](../web/src/components/SettingsWorkspace.tsx#L1198), [TLS activation](../web/src/components/ServerTLSActivation.tsx). |

Ten open tabs at the base App cadence estimate up to 864,000 event reads and 28,800 health snapshot requests per day, excluding navigation, initial catalog loads, observed incidents and Services metadata refresh. Browser timer throttling, connection loss and closed sessions can lower the realized rate. The view/window tests used the actual built app and TLS APIs. The hidden test emulated the document visibility property without attempting to emulate the OS or Chromium timer throttling.

## 7. Production measurements

Two read-only PostgreSQL snapshots ran at 23:03:17.761 and 23:05:19.841 UTC, 122.08 seconds apart. PostgreSQL 17.5 reported `max_connections=100`, autovacuum on, counters enabled, I/O timing off and no `pg_stat_statements` extension or preload entry. The queries read existing statistics and metadata. No extension/configuration change, stats reset, production load test, maintenance write or production deployment was performed for this audit.

| Measure | Observed result |
| --- | --- |
| Interactive traffic | 18 GETs, all HTTP 200 in the sampled request log. Method/status logs are not route-labeled. |
| Transactions and tuples | 342 commits, no rollback delta, 24 inserted, 82 updated and six deleted tuples. Approximately 2.80 commits/s and 0.67 updated tuples/s. Database scope includes administration/probes and the snapshot sessions. |
| Locking and active sessions | Two other idle sessions at each point sample. No active lock or transaction age reported at either point and zero deadlock counter delta. Snapshot sampling cannot exclude transient waiting. |
| I/O counters | 30 relation blocks read and 201,152 shared-hits delta. Block hits count logical work, not disk I/O time. Temporary file count stayed 17 and the cumulative bytes stayed 703,168,512. |
| WAL | 287,090 bytes, 378 records and 52 full-page images added. `pg_stat_wal` is cluster-wide, so these are not attributable exclusively to Alauda. |
| Table size and maintenance | Health results and audit logs occupied about 162 MiB and 218 MiB at the first snapshot. `n_live_tup` and `n_dead_tup` are estimates/counters, not on-disk row counts. Health result and audit rows grew by six and twelve insert events; no auto-vacuum delta for these tables. Application keys had 16 updates and one additional autoanalyze. |
| Scan indicators | `health_checks` accrued 155 sequential scans and 1,029 tuples read sequentially. `idx_instances_deployment` gained 42,014 index scans while the live application served a small number of requests. These relation totals are consistent with repeated join probes, but do not identify a responsible statement. |
| Container | Two Docker snapshots showed 0.00% CPU at the instant sampled, 22.75 to 22.8 MiB container memory and 13 OS tasks. OS tasks are not Go goroutines. No ongoing production GC, mutex, goroutine, pool-wait or per-query latency series was available. There was no sampled Agent row activity. |

A separate trailing 20-minute request-log sample contained 134 successful GETs and zero 5xx responses. Server-side completion durations were 11.56 ms p50, 25.67 ms p95, and 50.70 ms p99. These are less specific than authenticated discovery probes since the request log does not identify routes.

The most expensive production query can be identified for the earlier incident from the captured plan and active query signatures. A present-day per-query total-time ranking is unavailable without existing statement stats or safe bounded instrumentation. The measured ranking below is from the fixtures, with production evidence shown separately. [Production and fixture evidence](performance-audit-results.json).

## 8. Controlled benchmarks

The [Go fixture](../internal/server/performance_audit_test.go) ran real Core API handlers and authentication over loopback TLS, with four Core workers, a 64-target queue, 10 s scheduler ticks, retention, and the standard asynchronous discovery collector. It used disposable databases, Chromium with the built frontend, and the public Agent protocol with temporary Agent state databases. Setup was outside the timing window. The fixture did not run the separate production operational-settings watcher, certificate renewal, or external provider traffic. The benchmark token is a fixture administrator bearer, while normal browser deployments use session cookies. The rates therefore bound request fan-out and compare workloads; they do not forecast production auth writes exactly.

Hardware was one Windows 11 Pro runner, AMD Ryzen 9 9950X3D, 32 logical processors and about 94 GiB RAM, with Go 1.26.12 and Node 24.22.1. PostgreSQL 16.15 was a dedicated local process with a private ephemeral port and isolated schema. SQLite was a temporary WAL database on that host. Runs for the two engines overlapped on the same host, and the short samples retain startup/first-use costs. Every phase used 24 services, 48 instances, 72 memberships and 96 endpoints across two environments. C/D/F/H used eight real loopback HTTP monitors. F/H seeded 4,000 historical results and ran at 8 discovery clients × 1 request/s. Other phases used one 1 request/s discovery probe. B/D tested four ready agents with no assigned remote checks, while G/H used four agents and one synchronized queued monitor with a bounded synthetic result. G/H drove the job poll at 5 s for a controlled stress case, faster than the deployed 15 s minimum. E/H ran six simultaneous Chromium screens. Browser phases ran 45 s and other phases 26 s, excluding fixture setup and including the final short flush.

| Case | Concurrent workload exercised |
| --- | --- |
| A | No agents or active monitors; steady low-rate discovery probe |
| B | Four ready agents, heartbeat, grant sync/ack and empty job polls, with no monitors |
| C | Eight enabled Core monitors and no agents |
| D | B and C together |
| E | Six real Chromium screens and their API/SSE traffic |
| F | Eight concurrent discovery clients over populated history, with the history-backed checks enabled |
| G | Agent request creation, claim, start, durable result and ingestion plus queue list polling |
| H | Browser, discovery, Core monitors, agents and queue combined |

The JSON evidence records HTTP group counts, p50/p95/p99, statement totals and latency, commits, pool wait counts and accumulated pool wait time, runtime CPU and heap samples, peak sampled goroutines, persisted result counts, pending/completed queue counts, and elapsed time. Counts denote driver-observed SQL **statement starts/completions**, not affected rows or I/O. Explicit `COMMIT` counts exclude independently autocommitted statements. Driver elapsed includes SQLite write-lock wait or PostgreSQL network/result processing, while the pool counters report time before a database connection is acquired. Times across concurrent statements can overlap. Short latency samples use nearest-rank quantiles. Windows profiling can charge subprocess waiting to `runtime.cgocall`, so that specific CPU profile is not interpreted as database CPU. [Go pool counter definitions](https://pkg.go.dev/database/sql#DBStats).

SQLite sampled `journal_mode=wal`, `busy_timeout=5000` ms and `wal_autocheckpoint=1000` pages. File length alone cannot distinguish new bytes written from space reused after a checkpoint. The fixture recorded WAL size at the beginning/end and ran one passive checkpoint only after the timing window. No SQLite BUSY/LOCKED profile events were observed in the reported runs. Short cumulative pool waits were visible under browser, monitor and discovery concurrency. Those waits do not establish storage-device contention. The checkpoint and temporary file measurements were fixture-only. [SQLite WAL and checkpoint behavior](https://sqlite.org/wal.html).

The supplementary SQLite C run measured eight consecutive-result pairs with a mean gap of 19.99 s and 20.04 s max, despite a 10 s configured check interval and 10 s scheduler tick. Eligibility uses the latest completed result timestamp. Work starting just after one tick can fail the next tick's due threshold and wait until the following scan. This is measured scheduler quantization on the fixture, not proof of dropped work. [Due target query](../internal/storage/health_repository.go#L632).

In the browser block profile, six idle event streams accounted for about 215 cumulative goroutine-seconds of waiting during the 45 s fixture. That is primarily the expected timer/context wait, not 215 seconds of SQL or CPU time. The mutex profile accumulated 243 ms, of which about 206 ms was fixture file-server MIME initialization. The Windows CPU profile largely sampled the Go test subprocess wait for Chromium and cannot support a CPU-hotspot attribution for Core. Phase runtime CPU, heap and GC counters are provided separately.

### Reproduction

Build the frontend using the existing lockfile and a supported Playwright installation for E/H. Point `PLAYWRIGHT_PACKAGE_ROOT` at the directory containing Playwright's `node_modules`, and optionally use `PLAYWRIGHT_CHROME_CHANNEL=chrome`. Run PostgreSQL fixtures as a local user able to start a disposable database. The runner initializes its own cluster and private credentials, uses only loopback, and shuts it down.

```powershell
$env:ALAUDA_AUDIT = "1"
$env:ALAUDA_AUDIT_ENGINE = "sqlite"
go test -tags "perf_audit sqlite_trace" ./internal/server -run "^TestPerformanceAudit$" -v -count=1
go test -tags "perf_audit sqlite_trace" ./internal/server -run "^TestPerformanceAuditPlans$" -v -count=1
python scripts/performance-audit-postgres.py "C:/Program Files/PostgreSQL/16/bin"
python scripts/performance-audit-postgres.py "C:/Program Files/PostgreSQL/16/bin" --plans
go test ./internal/storage -run "^$" -bench "^BenchmarkAgentPollingBurst$" -benchtime=3x -count=1
```

`ALAUDA_AUDIT_PHASES=F` runs the comparable discovery-heavy scenario. To compare revisions, use a detached worktree at the release tag, copy the three tagged Go audit files, then run F with the same test database settings. `ALAUDA_AUDIT_HIDDEN=1` emulates hidden state for Dashboard and Queue during the browser run. Go test `-blockprofile`, `-mutexprofile` and `-cpuprofile` collect bounded local profiles without any HTTP profile endpoint. Production counter interpretation follows the [PostgreSQL 17 monitoring statistics documentation](https://www.postgresql.org/docs/17/monitoring-stats.html).

<!-- bench-results:start -->

### Workload results

The main route in all rows is authenticated discovery. The larger request count in E/H includes browser activity in addition to the table's discovery probes. SQL rates include all instrumented Core traffic during the window. The separate SQL trace does not count browser completion as a SQL statement.

| Engine | Case | Discovery responses/s | p50 / p95 / p99 (ms) | SQL R / W per s | Explicit commits/s | Pool waits / total ms |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| sqlite | A | 1.0 | 1.1 / 14.5 / 16.1 | 5.3 / 1.4 | 0.27 | 0 / 0.0 |
| sqlite | B | 1.0 | 1.1 / 12.1 / 21.9 | 6.8 / 7.7 | 1.19 | 0 / 0.0 |
| sqlite | C | 1.0 | 1.2 / 5.3 / 10.6 | 8.3 / 4.5 | 1.50 | 23 / 10.0 |
| sqlite | D | 1.0 | 1.2 / 16.6 / 53.1 | 9.9 / 10.8 | 2.42 | 56 / 40.8 |
| sqlite | E | 1.0 | 1.2 / 8.4 / 10.9 | 35.3 / 4.4 | 0.24 | 478 / 50.9 |
| sqlite | F | 8.0 | 4.3 / 22.3 / 37.9 | 41.8 / 10.0 | 0.88 | 598 / 180.1 |
| sqlite | G | 1.0 | 1.2 / 30.7 / 31.5 | 15.8 / 13.8 | 1.81 | 0 / 0.0 |
| sqlite | H | 8.0 | 4.4 / 19.3 / 34.2 | 81.9 / 24.3 | 2.31 | 1892 / 594.8 |
| postgres | A | 1.0 | 4.0 / 25.7 / 144.9 | 5.4 / 1.4 | 0.27 | 0 / 0.0 |
| postgres | B | 1.0 | 14.3 / 26.5 / 92.5 | 6.9 / 7.7 | 1.19 | 0 / 0.0 |
| postgres | C | 1.0 | 15.3 / 20.8 / 129.1 | 9.7 / 4.5 | 1.50 | 0 / 0.0 |
| postgres | D | 1.0 | 16.3 / 59.4 / 94.8 | 11.2 / 10.8 | 2.42 | 0 / 0.0 |
| postgres | E | 1.0 | 4.8 / 23.3 / 126.5 | 35.4 / 4.4 | 0.24 | 0 / 0.0 |
| postgres | F | 8.0 | 54.9 / 112.9 / 174.6 | 42.9 / 10.0 | 0.88 | 0 / 0.0 |
| postgres | G | 1.0 | 4.4 / 32.3 / 59.4 | 16.2 / 13.8 | 1.81 | 0 / 0.0 |
| postgres | H | 8.0 | 61.8 / 81.9 / 102.0 | 82.9 / 24.3 | 2.31 | 0 / 0.0 |

All application probe traffic in A–H completed without HTTP 5xx. G completed six requested jobs per provider, and H completed nine per provider with none pending at the end. Mean H request-to-start delays were 9 ms on SQLite and 59 ms on PostgreSQL. In H, PostgreSQL used up to 21 concurrent checked-out connections and returned to two idle afterward. SQLite reached three sampled in-use connections of four. Neither run recorded an Agent-local pool wait in H. The fixture does not model delayed or offline Agent work.

H summed 3.26 runtime CPU seconds and 26 GC cycles on SQLite, versus 4.92 CPU seconds and 97 GC cycles on PostgreSQL. These counters cover the Go process, excluding PostgreSQL server CPU and Chromium. Peak sampled Go goroutines were 87 and 94. SQLite H traced 104 immediate transaction windows totaling 168.2 ms. WAL file length was 4,441,392 bytes before and 4,441,392 bytes afterward. The trailing passive checkpoint returned [0, 231, 231], in busy, log-frame, checkpointed-frame order.

PostgreSQL fixture F version comparison at the same 8 requests/s and 4,000 seeded results: v0.18.17 p50/p95/p99 62.3/148.8/172.3 ms, v0.18.18 54.9/112.9/174.6 ms. The full JSON reports cold-tail variability. The health SQL accumulated 4.93 s on the former and 3.38 s on the latter. The production incident magnitude remains distinct from this controlled fixture.

### Most expensive statements by cumulative impact

Ranked per engine using H, aggregated by SQL statement class. Group totals are inclusive driver-observed time, so they cannot be interpreted as nonoverlapping CPU duration. Full counts and additional statement groups are in the JSON evidence.

| Engine | Rank | Statement class | Calls | Total elapsed (ms) |
| --- | ---: | --- | ---: | ---: |
| PostgreSQL | 1 | `SELECT current_health` | 399 | 8065.7 |
| PostgreSQL | 2 | `SELECT health_checks` | 202 | 1768.8 |
| PostgreSQL | 3 | `UPDATE api_tokens` | 520 | 789.5 |
| PostgreSQL | 4 | `SELECT api_tokens` | 520 | 744.7 |
| PostgreSQL | 5 | `SELECT service_deployments` | 654 | 371.8 |
| PostgreSQL | 6 | `SELECT services` | 375 | 306.0 |
| SQLite | 1 | `UPDATE api_tokens` | 521 | 921.0 |
| SQLite | 2 | `SELECT health_results` | 9 | 149.0 |
| SQLite | 3 | `SELECT current_health` | 400 | 97.0 |
| SQLite | 4 | `BEGIN` | 104 | 96.0 |
| SQLite | 5 | `SELECT health_checks` | 159 | 58.0 |
| SQLite | 6 | `SELECT service_deployments` | 654 | 41.0 |

### Browser and query-plan evidence

| Browser screen | API starts in first 8 s | Additional API starts in the observed steady window |
| --- | ---: | ---: |
| Dashboard | 15 | 1 |
| Agents | 16 | 1 |
| Health | 18 | 1 |
| Queue | 17 | 2 |
| Services | 15 | 4 |
| Events | 15 | 1 |

The stream starts contribute one per screen to the startup counts, while the per-second server-side event reads are counted in SQL. In the supplemental browser run, switching Agents to Services kept the App-level stream and health timer and started the expected Service detail requests. With the emulated hidden state, Dashboard and Queue each still fetched health once during the steady window, while the Queue list did not perform its normal 20-second refresh.

The fixture plans show indexed membership and deployment lookups on both engines, an indexed ordered recent-result path, and additional sort/join work for due-monitor selection. SQLite materialized the scope view and used temporary sort structures in the due queries. PostgreSQL selected a mixture of index and nested-loop scans. The Agent due-query plan has a scoped candidate scan and a separate pending-job ordering subquery. Different table statistics can select a different physical plan.

The isolated existing SQLite poll-gate microbenchmark, with 16 worker goroutines and three bursts per size, measured p95 of 3.10, 1.05 and 1.04 ms at 100, 1,000 and 2,000 agents respectively. Those runs measured only the persisted poll gate without TLS, heartbeat, synchronization, local state, or queue handling. The counterintuitive lower p95 at higher sizes reflects batch warmup and sampling variation. It is not a fleet-size capacity claim.

[Fixture statistics, plan excerpts and browser traces](performance-audit-results.json).

<!-- bench-results:end -->

## 9. Confirmed bottlenecks and recent changes

1. **Discovery previously repeated history work on each lookup.** The captured production plan used `BitmapAnd` over the check and instance indexes, then a bitmap heap scan and sort inside the correlated latest-result query. During the incident, snapshots found 17 to 24 concurrently active health projection statements without lock wait events. v0.18.18 reuses service-scoped health loading and adds the ordered top-row probe with the same evidence predicates and fallback. Both changes contribute; the audit did not isolate their production benefits individually. [Old/new code](../internal/storage/health_status.go#L118), [resolver](../internal/api/public_contract.go#L602).
2. **Read traffic carries synchronous writes.** A bearer auth timestamp update appears once per successful discovery request. The combined SQLite trace ranks token touches above history reads by total time. Agent heartbeat and sync have separate writes for operationally distinct fields, but unchanged readiness and canonical configuration are still rewritten. A same-value update used as a lock is a contention point, not automatically dead code.
3. **A quiet UI creates database work and event bursts multiply it.** In a six-screen run every screen opened an SSE stream. The common health snapshot ran again at 30 seconds. The initial setup often fetched operational collections on screens that do not show them. Every received event can schedule a full catalog reload, with one debounce per tab. This explains multi-session amplification without relying on slow individual requests.
4. **Background query work can contend with the interactive path.** The scheduler scans candidates and reconciles policy before queueing, health writes aggregate state inside a transaction, and cleanup begins a transaction even when no job is ready. These share the request pool. SQLite fixture waits grew with combined work, while PostgreSQL opened more connections without Go pool waits under the tested limits.

### Revision review

| Revision or area | Source delta and interpretation |
| --- | --- |
| v0.18.12, Agent schedule and execution requests | Added explicit grant renewal/acknowledgment, durable local result delivery, queued request guards, persisted polling gates and queue UI. Increases request and transaction count compared with heartbeat plus legacy polling. The configured interval caps steady request polling, and local autonomous execution avoids a remote job lease for each scheduled probe. |
| v0.18.13 synchronized network policies | Agent schedule can rebuild scoped authorization snapshots and revalidate installed limits per authorized check. Network policy freshness adds work where central policies apply. Production had no Agents in the sample, so it does not explain the observed incident. |
| v0.18.15 primary instances and 051 multi-environment model | Stores primary per environment with stable instance/endpoint IDs. Discovery computes eligibility in a membership join with separate instance and endpoint preference. Environment scope views and wider membership can multiply join probes and health lookup scope; plan work needs representative counts. |
| v0.18.16–17 instance and endpoint editor | Adds editor and transactional batch handling on explicit saves. v0.18.17 migration 061 initialized eligible singleton primary assignments once. The slow health projection SQL was unchanged across v0.18.16 and v0.18.17. A causal link from migration or modal changes to the historical query-plan cost was not established. |
| v0.18.18 discovery | Limits health calculation to the requested service and uses the ordered result index first. The controlled PostgreSQL F comparison uses identical seeded history and client pacing. |
| Secret caching and history | Existing cache coalescing and TTL reduce provider traffic. Stored policy and credential authorization still apply on retrieval. Diagnostic payload contributes to history bytes; production table size and writes demonstrate why bounded history scans and cleanup matter. No provider-call delay was measured in production. |

## 10. Open hypotheses and measurement limits

- A larger deployment with fresh browser sessions, 100+ Agents, multi-environment grants or slow external targets could make row locks or available database connections the limiting factor. Current quiet production snapshots and bounded fixture load do not establish those limits.
- Per-statement timing and full runtime telemetry were unavailable in production. Server HTTP logs omit route and operation segments. A Go OpenTelemetry wrapper starts spans, but the current exporter is a stub and the wrapper has no DB-stage instrumentation. Existing production credentials used for discovery do not permit a live authenticated health-status probe. Restore and fixture checks cover that route. [Telemetry setup](../internal/telemetry/telemetry.go), [HTTP instrumentation](../internal/api/hardening_middleware.go).
- Session cookies, production secret provider adapters, managed Agent mTLS, real DNS/network errors, alert delivery, large cleanup backlog and multi-replica contention were source-reviewed but were not all exercised at load. The Agent loop was represented by current-protocol clients calling real endpoints and local state functions; the Linux daemon and executor were not themselves profiled in the Windows fixture.
- Agent-local pool waits were sampled in the fixture. Local per-statement duration and lock time were not traced. A local held-writer incident, disk slowdown, offline outbox saturation or fsync cost remains possible. The production database sample cannot resolve it.
- Production 404s from the earlier incident remain unclassified by method/status logs alone. Discovery can intentionally return 404 when a named instance, primary or endpoint has no eligible candidate under the requested policy. The 404 count must be analyzed using scoped route and error-code telemetry.

## 11. Prioritized optimization opportunities

| Priority and measured problem | Candidate and expected benefit | Consistency, durability, security and recovery contract | Regression evidence required |
| --- | --- | --- | --- |
| P0 · Per-query attribution missing in production | Add bounded, low-cardinality route/phase metrics for authentication, queue, health and response stages, plus Go pool open/in-use/idle and wait counters. Add scheduled delay, oldest pending/outbox and statement-duration histograms with fixed labels. Low-to-medium effort. | Keep diagnostics authenticated and fixed-cardinality. Exclude query text, route parameters, credentials and endpoint addresses. Instrumentation failure must not block traffic or grant a capability. | Tests for cardinality, redaction and unauthenticated access, and a repeatable overhead comparison with instrumentation off/on. Keep DB pool wait separate from SQL execution. |
| P1 · Bearer timestamp updates dominate SQLite time | Gate touch writes atomically by elapsed time per stored credential, using a documented bounded freshness window. The lookup still happens per accepted request. Low effort and potentially removes nearly all hot-key writes at high request rates. | Touch metadata may lag by the chosen window. Current revocation, role and environment checks stay synchronous. Concurrent processes must converge and restart must not bypass revocation. | Revoke during active traffic across two Core instances; rate bound under concurrent bearer calls; last-use monotonicity; denied auth records and audit preservation. |
| P1 · SSE 1 R/s/tab and redundant browser requests | Load only screen-relevant datasets, single-flight guarded refresh with cancellation, visibility-aware health polling, and coalesce event refresh to the affected scope. Consider one bounded Core event reader per authorized sharing group only after audit of isolation/replay. Medium effort. | Catch up from a verified cursor on return. Preserve per-stream authorization, ordering, replay and bounded resources. A poll error must retain truthful freshness. No cross-environment sharing that leaks events. | Browser foreground/hidden navigation, event burst and reconnect tests; duplicate counts; no request continuation after unmount except deliberate App-level stream; independent authorized environments. |
| P1 · PostgreSQL current-health and scheduler SQL dominate cumulative duration | Extend ordered-index use where evidence predicates allow it. Examine candidate list before full environment aggregation. Move inherited-policy reconcile off identical hot-path transactions only with revision triggers and bounded recovery. Medium effort, potential smaller DB work per request and tick. | Preserve per-service/per-environment health freshness, stored provenance, selection preference, leases, membership, and audit. Retain full recompute path for repair and hard-to-index eligibility. | PostgreSQL/SQLite EXPLAIN and workload F/H with realistic skew, stale evidence and reordered results. Verify unchanged primary semantics, monitor rename/revision, shared membership and second Core convergence. |
| P2 · Agent unchanged sync and empty queue polling generate write attempts | Separate definition revision comparison from short-lived grant renewal. Use an atomic conditional heartbeat metadata update where unchanged. Consider de-duplicating empty stale-rejection work into a guarded claim or bounded reconciliation. Evaluate existing runtime poll interval and jitter before tuning. Medium/high effort. | Grant freshness, replay fencing, revocation, local policy independence and result delivery must remain intact. Do not use content equality as authority. Preserve job idempotency, lease semantics and acknowledgments on loss/restart. Network/backoff changes must bound manual execution delay. | Adversarial stale approval/revocation tests, mixed Agent versions, absolute deadlines, invalid revisions, reconnect after outage, two consumers racing a lease, exact duplicate and conflicting result tests. |
| P2 · Health and maintenance write transactions share the pool | Guard saturated evaluation writes and narrow compare-and-write state updates. Separate pure read steps from short writer sections only where snapshot and concurrency proof holds. Quantify scheduler overlap and cleanup batches before changing pool or workers. Medium effort. | Persist every required observation and freshness marker. Keep durable transitions, audit and atomic rollup/purge. Any alternative row lock must retain multi-Core ordering and migration compatibility. | Busy/locked errors, crash/restart and rollback tests, bulk cleanup while interactive traffic runs, result/state/incident equality, multi-replica ownership tests. |
| P3 · Queue/retention and external secret contention lack production attribution | Add queue age, grant invalidation, slow batch and cache hit/miss timings. Explore safe result batching and existing cache tuning only when measured. No new service dependency assumed. | Preserve error reporting, hard eviction/capacity bounds, privacy, current authorization and binding revisions, durable per-result receipts and timeout isolation. No new fallback to expired secrets. | Outbox saturation, disk/network failures, duplicate delivery, redaction, revocation, TTL and missed acknowledgment. Demonstrate end-to-end freshness and replay parity before tuning rates. |

## 12. Proposed implementation phases

1. Capture a representative production baseline using approved bounded telemetry and replay the fixture on both providers. Separate read traffic from administrative maintenance and gather at least one busy and one idle window.
2. Address measured read-induced write amplification and browser fan-out independently. Compare deltas to the same version, schema, seeded history, rates and clock before extending the rollout. Keep the health query and primary semantics stable.
3. Use production timing and fixture profiles to choose scheduler or Agent work. Ship one controlled change per comparison, with paired safety and recovery tests. Keep pool, cadence and worker limits unchanged until a specific physical bottleneck is measured.

## 13. Regression and performance acceptance criteria

- Repeat A–H with at least three steady-state samples per scenario, plus uninstrumented baselines and an explicitly documented load ceiling. Compare p50/p95/p99 at equal completed rate, expected HTTP status and dataset. Treat an HTTP 500, timeout, or rejected valid execution as a regression. Repeat after restart and on both storage providers.
- For a discovery-path change, use the measured F/H p95s (112.9 ms and 81.9 ms) as reference values. A provisional outer guard is p95 below 150 ms on the documented runner and zero 5xx under the stated rates. Validate the guard over repeated runs before using it as a gate. Reject loss of membership boundaries, changed endpoint or primary ordering, or false healthy/unhealthy responses.
- For SQLite, record pool waits and busy errors separately. Require no busy/locked errors in the established scenarios and no increase in cumulative wait time at the same completed request rate. Preserve check result counts, queue completion and clean restart recovery.
- For any polling change, compare recurring reads/writes per live tab/Agent, startup counts, hidden behavior, progress after reconnect and queue start delay. A fair comparison preserves schedule coverage, pending-job state, audit counts and authorization.
- Monitor auth freshness, rescheduled checks, retention atomicity, discarded-result count, outbox saturation, revocations and previously guarded operations. Rollback must use the same durable state/protocol without replaying completed work or weakening independently enforced policy.

## 14. Optimization follow-up

The comparison used the v0.18.18 tag (188f24a) as the unchanged baseline. It reran the original A–H fixtures on file-backed SQLite and disposable PostgreSQL 16.15 with three samples for each version, engine and scenario. The fixture used a Windows 32-logical-CPU workstation, 24 services, 48 instances, 72 memberships and 96 endpoints. F and H seeded 4,000 observations across eight monitors, concentrating each monitor's history on one instance of its service. Runs lasted 26 seconds, or 45 seconds for E and H. The driver probe, request pacing, measurement boundary, Core pool and worker settings were held constant. Six Chromium sessions provided real requests for E and H. These are controlled fixture measurements and include Windows host contention.

### Changes and verification by phase

| Phase | Change | Functional and operational verification |
| --- | --- | --- |
| Credentials | Bearer tokens, application keys and sessions share a 60-second informational last-use window. A compare-and-update on the last observed persisted value allows only one competing writer to replace that value. Session expiration and revocation continue to use authoritative values on every request. | A shared-file test across two independent repositories exercised 100 authentications, stale concurrent writes and revocation. Isolated SQLite and PostgreSQL workload runs exercised bearer authentication. Idle, expired and revoked credential coverage remains in the existing authentication suite. |
| Runtime metrics | The existing protected scrape now exposes fixed route and phase histograms, bounded error/activity counters, Go database pool statistics, pending queue depth and age, and scheduler dispatch delay. | A cardinality test supplies arbitrary resource paths and error strings and verifies that the labels remain fixed. Pool acquisition pressure is reported independently as cumulative wait count and duration from `database/sql`. Timed `Query` calls measure initiation, while current-health timing includes row consumption. `Exec` includes acquisition and execution, and `QueryRow.Scan` has no per-statement histogram. |
| Browser reads | Route-owned data loading, bounded in-flight request sharing, per-consumer cancellation, and visible-tab health polling. Registry events invalidate the relevant catalog view and incident events refresh incident data. Monitor definitions load only where visible or needed for an explicit action. | Browser traces and frontend tests cover Health startup, navigation, stale response cancellation, event isolation, hidden polling and visibility recovery. Dashboard still refreshes the visible health snapshot every 30 seconds. |
| Event readers | SSE and Connect share one reader for an exact authorization scope and filter set. The events table remains the durable source. Reconnect resumes from the last event ID and checks that cursor in the same scope. | One, six and ten equivalent subscribers each caused three recurring SQL reads across three ticks on SQLite and PostgreSQL. The prior loop issued one query per subscriber on every tick. Tests cover slow subscribers, ordered equal-timestamp events, a writer on a second database connection, restart-style replay and cross-environment cursor rejection. |
| Current health | Resolve through the existing membership relation directly and skip latest-history probes for checks discarded by administrative eligibility. Keep the ordered latest-result probe, provenance fallback, evaluations and read-time freshness. | SQLite and PostgreSQL plans retain ordered health-result access. PostgreSQL uses fewer repeated membership/deployment joins. Existing materialized evaluations lack sufficient observation and provenance fields to replace the latest-result read for every case, so the request path retains the evidence lookup. Historical reporting continues to use its existing data. |
| Scheduler | Read a bounded scheduling horizon on the existing polling cadence. Dispatch within the horizon using an in-process due timer and recheck the persisted execution lease, revision and ownership before starting. | The isolated cadence run measured maximum observation gaps of 10.001, 15.000, 30.001 and 60.001 seconds on SQLite, and 10.002, 15.007, 30.002 and 60.001 seconds on PostgreSQL. The source and lease regression also exercises the same four intervals. This run uses the normal 10-second scheduler scan and short checks. Configurations with a slower global scan, a full queue or an occupied worker remain subject to scheduling delay. |
| Agent and maintenance | Keep the persisted replay fence and renew grants synchronously. Skip unchanged heartbeat metadata, avoid rewriting the already-autonomous flag while retaining the row lock, and retain unchanged local due rows. Avoid empty cleanup and no-policy reconciliation write transactions, and guard saturated counters. | In phase B, statements writing Agent rows fell from 96 to 88 per 26 seconds, with PostgreSQL actual affected rows following the same reduction. Total write attempts fell from 201 to 162, and explicit transactions from 31 to 26 per run. The remaining configuration checks, snapshot authority validation, queue polling, grant dispatch and pruning still run under their original guarantees. |

### Migration and resource bounds

Migration 062 adds a stream position to existing events, backfills in timestamp and ID order, and records the tail transactionally. SQLite and PostgreSQL assign positions in the event writer's transaction. Existing event IDs, list ordering and retention remain in place. Concurrent startup uses the existing migration lock and recheck. The backfill acquires schema/table locks and rewrites existing event positions. Subsequent PostgreSQL commits serialize at the event-position allocator when they insert events. SQLite uses its existing writer serialization. No database configuration changes are required.

Each Core allows up to 256 sharing scopes, 1,024 subscribers and 64 buffered events per subscriber. The recurring reader takes up to 50 events per one-second tick. Catch-up uses bounded pages. A slow consumer reconnects from its last delivered ID. If retention removed the anchor, the browser refreshes the durable list and resumes from the live tail. Sharing across Core replicas uses the durable position and table, with one reader per occupied scope on each replica. Connect can resume using the existing event ID in `Last-Event-ID`.

### Reproduction

Use the original A–H fixture instructions with `ALAUDA_AUDIT=1`, `ALAUDA_AUDIT_PHASES=ABCDEFGH` and the built frontend on both checkouts. Repeat three times against fresh fixture databases. For a paired comparison, run F from both builds in the same host window with the browser suites and build jobs stopped. Use `--plans`, `--cadence` and `--contracts` with [the PostgreSQL fixture wrapper](../scripts/performance-audit-postgres.py). The SQLite plan and cadence entry points are `TestPerformanceAuditPlans` and `TestPerformanceAuditCadence` with Go tags `perf_audit sqlite_trace`. Set `ALAUDA_AUDIT_HIDDEN=1` and `ALAUDA_AUDIT_RESUME=1` for the browser visibility run.

The baseline PostgreSQL H statement error reproduced in one of three original comparison samples and once per paired baseline sample. The enhanced driver trace classified these as `context canceled`, with no deadline exceeded and all 360 discovery requests returning 200 in each affected sample. The original audit did not capture an error identity. The reproduction establishes a cancellation path consistent with the old observation. The exact historical statement error remains unverified.

<!-- optimization-results:start -->

### Matched measurements

Each cell shows the median of three samples. SQL totals are statements issued per run. Times are milliseconds. The machine-readable evidence includes statement classes, individual latency percentiles, sample times, rates, CPU, memory, queue delay, browser traces and both query plans. [Before-and-after evidence](performance-optimization-results.json).

| Engine | Scenario | Reads before → after | Write attempts before → after | Explicit transactions before → after | Discovery p95 before → after |
| --- | --- | ---: | ---: | ---: | ---: |
| sqlite | A | 137 → 138 | 37 → 7 | 7 → 2 | 16.62 → 1.22 |
| sqlite | B | 177 → 186 | 201 → 162 | 31 → 26 | 14.44 → 1.76 |
| sqlite | C | 217 → 258 | 117 → 127 | 39 → 50 | 17.26 → 1.59 |
| sqlite | D | 257 → 306 | 281 → 282 | 63 → 74 | 24.57 → 1.56 |
| sqlite | E | 1,587 → 840 | 196 → 17 | 11 → 3 | 8.15 → 1.82 |
| sqlite | F | 1,087 → 1,134 | 259 → 88 | 23 → 34 | 14.71 → 32.92 |
| sqlite | G | 412 → 420 | 360 → 288 | 47 → 42 | 23.12 → 4.01 |
| sqlite | H | 3,682 → 3,026 | 1,092 → 606 | 104 → 128 | 22.36 → 10.29 |
| postgres | A | 140 → 138 | 37 → 7 | 7 → 2 | 22.73 → 6.40 |
| postgres | B | 180 → 186 | 201 → 162 | 31 → 26 | 24.60 → 26.05 |
| postgres | C | 252 → 306 | 117 → 127 | 39 → 50 | 22.22 → 7.27 |
| postgres | D | 292 → 354 | 281 → 282 | 63 → 74 | 23.08 → 16.43 |
| postgres | E | 1,592 → 840 | 196 → 17 | 11 → 3 | 27.04 → 10.54 |
| postgres | F | 1,106 → 1,160 | 259 → 88 | 23 → 34 | 79.34 → 236.32 |
| postgres | G | 422 → 427 | 360 → 288 | 47 → 42 | 60.12 → 34.84 |
| postgres | H | 3,744 → 3,081 | 1,102 → 606 | 108 → 128 | 106.39 → 238.39 |

| Workload | Engine | Discovery p50 / p95 / p99 before → after | Current-health driver time before → after |
| --- | --- | ---: | ---: |
| F · paired rerun | sqlite | 4.57 / 17.00 / 36.87 → 3.28 / 6.25 / 11.19 | 44.00 → 33.00 |
| F · paired rerun | postgres | 59.31 / 81.77 / 108.50 → 44.81 / 70.19 / 107.98 | 3,477.67 → 909.87 |
| H · combined | sqlite | 4.67 / 22.36 / 40.42 → 4.30 / 10.29 / 31.71 | 149.00 → 122.00 |
| H · combined | postgres | 65.38 / 106.39 / 276.36 → 49.27 / 238.39 / 2276.67 | 9,408.49 → 2,364.16 |
| H · paired rerun | postgres | 75.85 / 133.38 / 210.70 → 55.11 / 97.41 / 152.27 | 9,269.09 → 2,528.59 |

The initial F batch showed increased discovery tail latency on both engines. The paired rerun improved p95 on both engines at the same 208 completed discovery requests per sample. PostgreSQL F current-health driver time declined in both comparisons. SQLite driver timing excludes much of the work performed while stepping rows, so the SQLite latency and pool figures also matter. The three paired PostgreSQL optimized F p99s ranged from 88.75 to 196.58 ms.

The separate H batch with the final browser build showed a PostgreSQL tail regression. It completed 355 to 358 discovery requests per sample, versus 360 on the baseline. Queue and Agent traffic also saw tail spikes and the database pool recorded zero waits. Each paired rerun completed 360 discovery requests and the optimized p95 improved in all three pairs. The optimized p95 still reached 249.83 ms in one pair, above the provisional 150 ms gate. The cause of the unpaired spikes remains unverified, and the production latency gate remains open.

| Browser screen | Initial requests before → after | Steady requests before → after |
| --- | ---: | ---: |
| Dashboard | 15 → 11 | 1 → 1 |
| Agents | 16 → 4 | 1 → 0 |
| Health | 18 → 9 | 1 → 0 |
| Queue | 17 → 5 | 2 → 1 |
| Services | 15 → 14 | 4 → 2 |
| Events | 15 → 6 | 1 → 0 |

The Health screen issued one monitor-list request per startup, down from two REST requests plus one equivalent Connect request. The controlled hidden-tab run recorded zero recurring health snapshots in Dashboard and zero Queue refreshes while hidden. Each screen issued one refresh when visibility returned. Navigation from Agents to Services completed in the same browser run.

- sqlite: H credential touches fell from 520 to 0 per run. Event reads fell from 221 to 37. Pool waits went from 2068 to 653 and summed wait time from 1204.0 to 161.8 ms. Core CPU went from 4.88 to 7.02 seconds and final Go heap from 12.85 to 11.15 MiB.
- postgres: H credential touches fell from 520 to 0 per run. Event reads fell from 221 to 37. Pool waits went from 0 to 0 and summed wait time from 0.0 to 0.0 ms. Core CPU went from 8.95 to 8.22 seconds and final Go heap from 11.64 to 15.61 MiB.
- sqlite: H completed all nine submitted jobs in each optimized sample. Median mean queue start delay was 16 → 12 ms. C persisted 16 → 24 observations per run, with the median mean gap falling from 18.75 to 10.00 seconds.
- postgres: H completed all nine submitted jobs in each optimized sample. Median mean queue start delay was 62 → 58 ms. C persisted 16 → 24 observations per run, with the median mean gap falling from 19.79 to 10.01 seconds.

The optimized A–H samples recorded 0 unexpected HTTP 5xx/transport outcomes in the paced fixture clients and 0 current-health driver errors. The browser traces record their response status separately. The fixture cancels outstanding work at each measurement boundary.

### Remaining validation limits

- The tests use isolated Core processes and database connections. They cover persisted credential concurrency and event visibility across connections. They do not characterize PostgreSQL event allocator lock waits at production write rates.
- Agent idle rows written were measured at Core. Agent-local SQL statements and PostgreSQL server CPU were outside this instrumentation. Agent-local pool waits are included. The benchmark Agent clients use the real protocol and local state but do not profile the Linux daemon.
- The audit did not verify exact production tail latency, a large mixed fleet, event-retention cursor losses under load, or slow external secret providers. No production operation or database configuration change was made.
- The full serial Go suite, full Go suite against the disposable PostgreSQL server, focused Go race tests, 394 frontend tests, Core build, production frontend build and Git diff validation passed. Two earlier Windows-only parallel attempts hit temporary TLS-directory deletion races. Both affected TLS tests passed in the serial suite.

<!-- optimization-results:end -->

## 15. PostgreSQL discovery tail follow-up

Per-request fixture traces separated HTTP connection acquisition, handler time, PostgreSQL connection establishment and driver-observed query time. The previously optimized Core still inherited the Go default of two idle PostgreSQL connections. Eight concurrent discovery requests and the other combined-workload clients repeatedly borrowed more sessions than the pool retained. Across the three H baseline samples, median connection opens were 355 and median idle-limit closures were 354 in 45 seconds. The pool reported zero waits for an available connection.

The third baseline run captured a 372.7 ms discovery request. PostgreSQL connection establishment took 361.5 ms, and all SQL statements together took 7.8 ms. Another request took 262.1 ms, including 253.3 ms establishing the database connection. The traces identify repeated database session startup as the source of the reproduced spikes. The original audit samples had aggregate timings, so those individual historical requests cannot be classified retroactively.

Core now retains up to 12 idle PostgreSQL connections and makes idle sessions eligible for closure after one minute. This lets the pool reuse sessions through repeated bursts and releases the capacity during quiet periods. The existing active-connection policy, storage TLS validation and Discovery queries carry forward. The change requires no migration or database configuration update. The protected metrics endpoint reports idle-limit closures and idle-timeout closures separately. The new storage regression test opens 13 sessions through Core's PostgreSQL entry point, verifies that the pool retains 12, and verifies that the next burst reuses existing backend sessions.

| Scenario | Discovery p95 by run before | Discovery p95 by run after | Median p99 before → after | Median connection opens before → after |
| --- | ---: | ---: | ---: | ---: |
| H, combined | 79.3, 69.4, 112.8 ms | 9.2, 8.9, 9.7 ms | 110.9 → 101.5 ms | 355 → 11 |
| F, Discovery | 61.0, 76.2, 180.1 ms | 13.2, 12.8, 13.1 ms | 141.8 → 79.3 ms | 163 → 9 |

Each pair ran the two builds against separate disposable PostgreSQL 16.15 instances in the same Windows host window. Each H run completed 360 discovery requests and all nine queued jobs. Each F run completed 208 discovery requests. All six optimized runs passed the provisional 150 ms p95 gate, with zero unexpected HTTP 5xx responses or client transport failures. H queue-list p95 fell from 67.6 ms to 7.4 ms by sample median. The slowest fixed H requests still took up to 141.2 ms during the initial burst, when sessions opened for the first time.

The full Go suites passed with SQLite and with disposable PostgreSQL. The session-reuse regression also passed over verified TLS, alongside the existing protocol, certificate trust and hostname verification tests. The Core build, tagged benchmark build and Git diff validation passed.

The [per-request evidence and benchmark samples](performance-optimization-results.json) are under `postgres_tail_followup`. Use the existing PostgreSQL fixture launcher with `--phases HF` and the existing Chromium fixture settings. `ALAUDA_AUDIT_TIMING=1` captures request stages. Set `ALAUDA_AUDIT_POSTGRES_POOL=default` for the comparison arm using two retained idle connections. Omit it for the current Core policy. Those switches apply to the opt-in benchmark. The runs include startup and exercise a short synthetic burst pattern. A deployment can retain up to 12 idle sessions per Core replica, and cold bursts after idle expiry still pay for fresh sessions. [Storage capacity notes](STORAGE.md).
