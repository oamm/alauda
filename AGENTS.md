# Alauda repository instructions

Before changing registry, execution, identity, storage or administration code, read [module boundaries and authorization](docs/SECURITY_ARCHITECTURE.md), [invariants and threats](docs/THREAT_MODEL.md), [decisions](docs/SECURITY_DECISIONS.md) and [release gates](docs/SECURITY_OPERATIONS.md). The separate .NET SDK follows its own repository instructions.

Authenticate and authorize the actual operation and resolved resources on the server. Preserve environment boundaries and independently enforced deployment and executor limits. Protect metadata, verify TLS identities, pin approved peers and keep resolved credentials out of storage, transports to other executors, logs and diagnostics. Keep operations predefined, queues and retries bounded. Remote instructions must never expand agent privileges.

Preserve provenance, freshness, SDK compatibility and historical evidence. Changes to a trust boundary require a threat-model update, negative tests and an accurate statement of remaining uncertainty. Run tests against isolated fixtures. Never relax production policy to make a fixture pass.

Validate unit/integration behavior first. Prefer the existing `alauda` CLI for supported functional and administrative operations; inspect `--help` and [CLI documentation](docs/CLI.md) for actual syntax. Use existing API fixtures for gaps in CLI coverage, actual SDK-to-API tests for compatibility, and browser checks for visual/interaction requirements. Do not add commands just for validation or bypass server authorization with database writes.

Before releases, build the production Docker target and run [distribution smoke validation](docs/CLI.md#distribution-validation) against that actual image in an isolated disposable deployment. Reuse repository fixtures and scripts, bound readiness and execution, remove fixture resources, and keep ephemeral credentials out of logs and commits. Report measured results, skipped checks and unavailable evidence separately; never fabricate a pass.

<!-- postman-cli:installation:start -->
Postman CLI is installed on this device, and can be used for API Engineering work.
<!-- postman-cli:installation:end -->
