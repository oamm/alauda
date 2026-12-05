import { Activity } from "lucide-react";
import type { HealthDiagnostic, HealthPreview } from "../api";
import { formatTimestamp } from "../utils/format";
import {
  Button,
  ExecutionStatus,
  HealthStatus,
  StatusIndicator,
  resolveStatus,
} from "./ui";

const stageLabels: Record<string, string> = {
  ConfigurationValidation: "Configuration validation",
  ExecutionSourceValidation: "Execution source validation",
  SecurityPolicy: "Security policy",
  DnsResolution: "DNS resolution",
  ResolvedAddressPolicy: "Resolved address policy",
  TcpConnectivity: "TCP connectivity",
  ProtocolValidation: "Protocol validation",
  FinalHealthEvaluation: "Health evaluation",
};

const actions: Record<string, string> = {
  ReviewEffectivePolicy:
    "Review the effective outbound connection policy for this environment and destination.",
  ReviewConnectivity:
    "Verify network routing, firewall rules and whether the service is listening on the configured port.",
  ReviewDns:
    "Verify that this name resolves from the configured executor and that the expected record exists.",
  ReviewProtocol:
    "Verify the selected protocol, transport security and expected response against the monitored endpoint.",
  ReviewAuthenticationRequirements:
    "Use a check that works without credentials, or report application health from the service that owns the credentials.",
  ReviewConfiguration:
    "Correct the highlighted configuration fields and run a new test.",
  ReviewExecutor:
    "Verify the availability and capacity of the configured executor before retrying.",
};

const policyReasons: Record<string, string> = {
  NoMatchingAllowRule: "No configured network allows this address.",
  ExplicitDenyRule:
    "A built-in restriction explicitly denies this destination.",
  AddressRangeDenied: "A built-in restriction denies this address range.",
  PortNotAllowed: "The port is outside the configured port allowlist.",
  PolicyConfigurationError:
    "The outbound policy could not be applied. Review the Core configuration.",
};

export function diagnosticFromMetadata(
  metadata?: Record<string, string>,
): HealthDiagnostic | undefined {
  if (!metadata?.diagnostics) return;
  try {
    const result = JSON.parse(metadata.diagnostics) as HealthDiagnostic;
    if (
      result?.executionId &&
      Array.isArray(result.stages) &&
      result.target &&
      result.executionSource
    )
      return result;
  } catch {
    // Historical results without a supported diagnostic remain readable.
  }
  return undefined;
}

export function diagnosticTarget(host?: string, port?: string | number) {
  if (!host) return "";
  if (!port) return host;
  return `${host.includes(":") ? `[${host}]` : host}:${port}`;
}

export function DiagnosticStatus({
  diagnostic,
}: {
  diagnostic: Pick<HealthDiagnostic, "reasonCode" | "executionStatus"> & {
    message?: string;
  };
}) {
  const status = resolveStatus("diagnostic", diagnostic.reasonCode);
  const selected =
    status.label === diagnostic.reasonCode
      ? diagnostic.executionStatus
      : diagnostic.reasonCode;
  return (
    <span
      title={
        diagnostic.reasonCode === "PolicyDenied"
          ? "Connectivity has not been verified because the effective security policy denied this destination."
          : diagnostic.message
      }
    >
      <StatusIndicator domain="diagnostic" status={selected} />
    </span>
  );
}

export function HealthExecutionStatus({
  result,
}: {
  result: { success: boolean; metadata?: Record<string, string> };
}) {
  const diagnostic = diagnosticFromMetadata(result.metadata);
  if (diagnostic && diagnostic.executionStatus !== "Passed")
    return <DiagnosticStatus diagnostic={diagnostic} />;
  return (
    <ExecutionStatus
      success={result.success}
      normalizedStatus={result.metadata?.status}
    />
  );
}

const summaryStages = new Set([
  "SecurityPolicy",
  "DnsResolution",
  "TcpConnectivity",
  "ProtocolValidation",
]);

export function DiagnosticStages({
  stages,
  compact,
}: {
  stages?: HealthDiagnostic["stages"];
  compact?: boolean;
}) {
  const rows =
    stages ??
    Object.keys(stageLabels).map((name) => ({ name, status: "NotExecuted" }));
  return (
    <dl className="health-stage-list">
      {rows
        .filter(
          ({ name, status }) =>
            !compact ||
            summaryStages.has(name) ||
            status === "Denied" ||
            (name === "ExecutionSourceValidation" && status === "Failed"),
        )
        .map(({ name, status }) => (
          <div key={name}>
            <dt>{stageLabels[name] ?? name}</dt>
            <dd>
              <StatusIndicator domain="diagnostic" status={status} />
            </dd>
          </div>
        ))}
    </dl>
  );
}

export function HealthDiagnosticDetails({
  diagnostic,
}: {
  diagnostic?: HealthDiagnostic;
}) {
  if (!diagnostic)
    return <p>Detailed diagnostics are not available for this execution.</p>;
  return (
    <details className="health-diagnostic-technical">
      <summary>Technical details</summary>
      <dl className="health-diagnostic-metadata">
        <div>
          <dt>Checked at</dt>
          <dd>{formatTimestamp(diagnostic.checkedAt)}</dd>
        </div>
        <div>
          <dt>Total duration</dt>
          <dd>{diagnostic.durationMs} ms</dd>
        </div>
        <div>
          <dt>Execution ID</dt>
          <dd>{diagnostic.executionId}</dd>
        </div>
        {diagnostic.configurationId && (
          <div>
            <dt>Configuration ID</dt>
            <dd>{diagnostic.configurationId}</dd>
          </div>
        )}
        <div>
          <dt>Diagnostic code</dt>
          <dd>{diagnostic.reasonCode}</dd>
        </div>
        {diagnostic.message && (
          <div>
            <dt>Message</dt>
            <dd>{diagnostic.message.slice(0, 500)}</dd>
          </div>
        )}
        {diagnostic.stages.map((stage) => (
          <div key={stage.name}>
            <dt>{stageLabels[stage.name] ?? stage.name}</dt>
            <dd>
              {resolveStatus("diagnostic", stage.status).label}
              {stage.durationMs != null && ` · ${stage.durationMs} ms`}
              {stage.reasonCode && ` · ${stage.reasonCode}`}
            </dd>
          </div>
        ))}
      </dl>
    </details>
  );
}

export function TestDiagnostics({
  preview,
  target,
  timeout,
  running,
  stale,
  error,
  onCancel,
}: {
  preview?: HealthPreview;
  target: string;
  timeout: number;
  running: boolean;
  stale: boolean;
  error: string;
  onCancel: () => void;
}) {
  const diagnostic = preview?.diagnostics;
  const effectiveTarget = diagnostic
    ? diagnosticTarget(diagnostic.target.host, diagnostic.target.port)
    : target;
  const source = diagnostic?.executionSource.name ?? "Alauda Core";
  const policyDenied = diagnostic?.reasonCode === "PolicyDenied";
  const timedOut = diagnostic?.reasonCode === "ConnectionTimeout";
  const explanation = policyDenied
    ? "Network reachability could not be determined because the destination is blocked by the effective security policy."
    : diagnostic?.networkReachability === "Reachable"
      ? `A TCP connection was established from ${source}. Verification level: ${diagnostic.verificationLevel}.`
      : diagnostic?.networkReachability === "ConnectionFailed"
        ? `The TCP connection attempt from ${source} failed.`
        : "Network reachability was not verified by this execution.";
  return (
    <section className="health-diagnostics" aria-label="Test diagnostics">
      <h3>
        <Activity size={16} aria-hidden="true" /> Test diagnostics
      </h3>
      <div className="health-diagnostic-summary">
        <div aria-live="polite" aria-atomic="true">
          {running ? (
            <>
              <StatusIndicator
                domain="diagnostic"
                status="Running"
                className="health-diagnostic-running"
              />
              <Button size="sm" variant="ghost" onClick={onCancel}>
                Cancel test
              </Button>
            </>
          ) : error ? (
            <>
              <StatusIndicator
                domain="diagnostic"
                status="InvalidConfiguration"
                label="Test could not start"
              />
              <p>{error.slice(0, 250)}</p>
            </>
          ) : preview ? (
            <>
              {stale && (
                <>
                  <StatusIndicator domain="diagnostic" status="Stale" />
                  <p>
                    Configuration changed. Run a new test to verify the current
                    settings.
                  </p>
                </>
              )}
              <strong>
                {policyDenied ? (
                  <StatusIndicator
                    domain="diagnostic"
                    status="PolicyDenied"
                    label="Connection blocked by security policy"
                  />
                ) : timedOut ? (
                  <StatusIndicator
                    domain="diagnostic"
                    status="ConnectionTimeout"
                  />
                ) : diagnostic?.executionStatus === "Passed" ? (
                  <StatusIndicator
                    domain="diagnostic"
                    status="Passed"
                    label="Health check passed"
                  />
                ) : diagnostic ? (
                  <DiagnosticStatus diagnostic={diagnostic} />
                ) : (
                  `${preview.status} · ${preview.reasonCode}`
                )}
              </strong>
              {diagnostic && <HealthStatus status={diagnostic.healthStatus} />}
              {policyDenied && (
                <p>
                  The effective security policy prevents {source} from
                  connecting to this destination.
                </p>
              )}
              {timedOut && (
                <p>
                  {source} could not establish a TCP connection to{" "}
                  {effectiveTarget} within {timeout} seconds.
                </p>
              )}
              {!diagnostic && preview.message && (
                <p>{preview.message.slice(0, 200)}</p>
              )}
            </>
          ) : (
            <>
              <Activity size={24} aria-hidden="true" />
              <strong>No test executed</strong>
              <p>
                Run a test to verify this configuration and inspect
                connectivity, security policies and protocol responses.
              </p>
            </>
          )}
        </div>
        <dl className="health-diagnostic-metadata">
          <div>
            <dt>Target</dt>
            <dd className="font-mono">
              {effectiveTarget || "Select a target"}
            </dd>
          </div>
          <div>
            <dt>Executed from</dt>
            <dd>{source}</dd>
          </div>
          {diagnostic && !running && (
            <>
              <div>
                <dt>Network latency</dt>
                <dd>
                  {diagnostic.networkLatencyMs == null
                    ? "Not measured"
                    : `${diagnostic.networkLatencyMs} ms`}
                </dd>
              </div>
              {diagnostic.executionStatus === "Passed" && (
                <div>
                  <dt>Checked at</dt>
                  <dd>{formatTimestamp(diagnostic.checkedAt)}</dd>
                </div>
              )}
            </>
          )}
        </dl>
      </div>
      <div>
        <h4>Execution stages</h4>
        <DiagnosticStages
          compact
          stages={running ? undefined : diagnostic?.stages}
        />
      </div>
      {diagnostic && !running && !error && (
        <>
          <div>
            <h4>Explanation</h4>
            <p>{explanation}</p>
            {policyDenied && diagnostic.policy && (
              <p>
                {policyReasons[diagnostic.policy.reasonCode]}{" "}
                {diagnostic.policy.setting && (
                  <code>{diagnostic.policy.setting}</code>
                )}
              </p>
            )}
          </div>
          {diagnostic.recommendedActionCode && (
            <div>
              <h4>Recommended action</h4>
              <p>{actions[diagnostic.recommendedActionCode]}</p>
            </div>
          )}
          <HealthDiagnosticDetails diagnostic={diagnostic} />
        </>
      )}
      {preview && !diagnostic && <HealthDiagnosticDetails />}
    </section>
  );
}
