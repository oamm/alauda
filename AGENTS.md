# Alauda repository instructions

Before changing registry, execution, identity, storage or administration code, read [module boundaries and authorization](docs/SECURITY_ARCHITECTURE.md), [invariants and threats](docs/THREAT_MODEL.md), [decisions](docs/SECURITY_DECISIONS.md) and [release gates](docs/SECURITY_OPERATIONS.md). The separate .NET SDK follows its own repository instructions.

Authenticate and authorize the actual operation and resolved resources on the server. Preserve environment boundaries and independently enforced deployment and executor limits. Protect metadata, verify TLS identities, pin approved peers and keep resolved credentials out of storage, transports to other executors, logs and diagnostics. Keep operations predefined, queues and retries bounded. Remote instructions must never expand agent privileges.

Preserve provenance, freshness, SDK compatibility and historical evidence. Changes to a trust boundary require a threat-model update, negative tests and an accurate statement of remaining uncertainty. Run tests against isolated fixtures. Never relax production policy to make a fixture pass.

<!-- postman-cli:installation:start -->
Postman CLI is installed on this device, and can be used for API Engineering work.
<!-- postman-cli:installation:end -->
