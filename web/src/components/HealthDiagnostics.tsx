import { useContext, useEffect, useState } from "react";
import { healthOperationLabels } from "../lib/health-check-form";
import { Activity } from "lucide-react";
import type { HealthDiagnostic, HealthPreview } from "../api";
import { NetworkRuleDialog, PolicyAccess, PolicyEvaluatorDialog, type Connection, type Decision } from "./NetworkSecurity";
import { errorText, networkURL, send, State } from "./AdministrationUI";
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
  DestinationAuthorization:"Destination authorization",
  SecretResolution:"Secret resolution",
  ServiceAuthentication:"Service authentication",
  DnsResolution: "DNS resolution",
  ResolvedAddressPolicy: "Resolved address policy",
  TcpConnectivity: "TCP connectivity",
  TlsValidation: "TLS validation",
  ProtocolValidation: "Protocol validation",
  ResultValidation: "Result validation",
  OperationalValidation: "Operational validation",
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
  NoMatchingAllowRule: "No active outbound policy allows this destination.",
  DeploymentNetworkDenied: "A historical deployment restriction denied this address.",
  PolicyUnavailable: "The current network policy could not be obtained.",
  ExplicitDenyRule:
    "An explicit policy denies this destination.",
  AddressRangeDenied: "A built-in restriction denies this address range.",
  ConnectedPeerMismatch: "The connected peer differed from the authorized endpoint. Alauda closed the connection.",
  ResolvedAddressDenied: "A DNS answer fell outside the address space authorized by the matching rule.",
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
  let address = host.trim();
  if (/^[a-z][a-z0-9+.-]*:\/\//i.test(address)) {
    try {
      const url = new URL(address);
      address = url.hostname;
    } catch {
      return "";
    }
  } else {
    address = address.split(/[/?#]/, 1)[0].split("@").pop() ?? "";
    if (/\s|=/.test(address)) return "";
  }
  if (!address || !port) return address;
  return `${address.includes(":") && !address.startsWith("[") ? `[${address}]` : address}:${port}`;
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
  result: { success: boolean; errorType?: string; metadata?: Record<string, string> };
}) {
  const diagnostic = diagnosticFromMetadata(result.metadata);
  const reason = diagnostic?.reasonCode || result.metadata?.reasonCode || result.errorType || "";
  const code = reason.replace(/[^a-z0-9]/gi, "").toLowerCase();
  if (code === "policydenied") return <StatusIndicator domain="diagnostic" status="policydenied" />;
  if (/^secret|^providercredentials|^authenticationprofileunavailable/.test(code)) {
    return <StatusIndicator domain="diagnostic" status="blocked" label="Credential resolution failed" />;
  }
  if (code === "credentialrejected" || code === "authenticationfailed" || code === "authorizationdenied") {
    return <StatusIndicator domain="diagnostic" status="failed" label="Authentication failed" />;
  }
  if (code.startsWith("tls") && code !== "tlsavailable") {
    return <StatusIndicator domain="diagnostic" status="failed" label="TLS validation failed" />;
  }
  if (code && resolveStatus("diagnostic", code).label !== code && !result.success) {
    return <StatusIndicator domain="diagnostic" status={code} />;
  }
  if (diagnostic?.evidence && diagnostic.evidence.verificationObjective !== "Legacy")
    return <StatusIndicator domain="evidence" status={diagnostic.evidence.checkOutcome} />;
  if (diagnostic && diagnostic.executionStatus !== "Passed")
    return <DiagnosticStatus diagnostic={diagnostic} />;
  return <ExecutionStatus success={result.success} normalizedStatus={result.metadata?.status} />;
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
  const rows: HealthDiagnostic["stages"] =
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
        .map(({ name, status, durationMs, reasonCode }) => (
          <div key={name}>
            <dt>{stageLabels[name] ?? name}</dt>
            <dd>
              <StatusIndicator domain="diagnostic" status={status} />
              {durationMs != null && <small>{durationMs} ms</small>}
              {reasonCode && <small>{reasonCode}</small>}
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
  const [copyStatus,setCopyStatus] = useState("");
  if (!diagnostic)
    return <p>Detailed diagnostics are not available for this execution.</p>;
  return (
    <details className="health-diagnostic-technical">
      <summary>Technical details</summary>
      <Button size="sm" variant="ghost" onClick={async () => {
        try { await navigator.clipboard.writeText(JSON.stringify(diagnostic,null,2));setCopyStatus("Copied"); }
        catch { setCopyStatus("Clipboard unavailable"); }
      }}>Copy details</Button>
      <span role="status">{copyStatus}</span>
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
        {diagnostic.policy?.connectedPeerVerification && <div><dt>Connected peer verification</dt><dd>{diagnostic.policy.connectedPeerVerification}</dd></div>}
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
              {stage.credentialResolutions?.map(({ role, refresh, resolution }, index) => <p key={`${role}-${index}`}>
                {refresh && "Retry · "}{role === "username" ? "Username" : "Credential"} · {resolution.source === "MemoryCache" ? "Memory cache" : resolution.source === "LocalCustody" ? "Local custody" : "Provider"} · {resolution.outcome}
                {resolution.providerOutcome && ` · ${resolution.providerOutcome}`}
                {resolution.coalesced && " · Shared provider request"}
                {resolution.ageSeconds != null && ` · Age ${resolution.ageSeconds}s`}
                {resolution.expiresInSeconds != null && ` · Expires in ${resolution.expiresInSeconds}s`}
              </p>)}
              {stage.credentialRefresh && <div>
                <p>Initial authentication · {stage.credentialRefresh.initialAuthentication}</p>
                <p>Cache invalidated · {stage.credentialRefresh.cacheInvalidated ? "Yes" : "No"}</p>
                <p>Refresh · {stage.credentialRefresh.resolution}</p>
                <p>Authentication retry · {stage.credentialRefresh.authenticationRetry}</p>
              </div>}
            </dd>
          </div>
        ))}
      </dl>
    </details>
  );
}

export function TestDiagnostics({
  preview,
  serviceName,
  target,
  timeout,
  running,
  runningLabel,
  requestedSource,
  stale,
  error,
  onCancel,
}: {
  preview?: HealthPreview;
  serviceName?: string;
  target: string;
  timeout: number;
  running: boolean;
  runningLabel?: string;
  requestedSource?: string;
  stale: boolean;
  error: string;
  onCancel: () => void;
}) {
  const diagnostic = preview?.diagnostics;
  const effectiveTarget = diagnostic
    ? diagnosticTarget(diagnostic.target.host, diagnostic.target.port)
    : target;
  const source = diagnostic?.executionSource.name ?? (preview?.executionSource === "Core" ? "Alauda Core" : "Not executed");
  const requested = diagnostic?.requestedExecutionSource?.name ?? requestedSource;
  const policyDenied = diagnostic?.reasonCode === "PolicyDenied";
  const timedOut = diagnostic?.reasonCode === "ConnectionTimeout";
  if (diagnostic?.evidence && diagnostic.executionSource.type !== "None" && !running && !stale && !error)
    return <EvidenceDiagnostics diagnostic={diagnostic} target={effectiveTarget} serviceName={serviceName} />;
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
                label={runningLabel}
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
              {diagnostic?.healthStatus && <HealthStatus status={diagnostic.healthStatus} />}
              {diagnostic?.executionSource.type === "None" && diagnostic.message && <p>{diagnostic.message}</p>}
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
          {requested && <div><dt>Requested executor</dt><dd>{requested}</dd></div>}
          <div>
            <dt>Actual executor</dt>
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
            {policyDenied && !stale && <HealthPolicyActions key={diagnostic.executionId} diagnostic={diagnostic} />}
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

function HealthPolicyActions({diagnostic}: {diagnostic:HealthDiagnostic}){
  const catalog=useContext(PolicyAccess);
  const [show,setShow]=useState<"rule"|"evaluate">();
  const [evaluation,setEvaluation]=useState<Decision>();
  const [error,setError]=useState("");
  const [busy,setBusy]=useState(false);
  const policy=diagnostic.policy;
  const {host,port,protocol}=diagnostic.target;
  const {environmentId,serviceId}=diagnostic;
  const source=diagnostic.executionSource.type;
  const canEvaluate=Boolean(catalog&&host&&port&&protocol&&environmentId&&serviceId&&source==="Core");
  const connection:Connection={host:host??"",port:port??0,protocol:protocol??"",environmentId:environmentId??"",serviceId:serviceId??"",executionSource:source};
  useEffect(()=>{setEvaluation(undefined);setError("");},[diagnostic.executionId]);
  async function onSaved(){
    setShow(undefined);setBusy(true);setError("");
    try {setEvaluation(await send<Decision>(networkURL+"/evaluate","POST",connection));}
    catch(error){setError(errorText(error));}
    finally{setBusy(false);}
  }
  return <div className="admin-stack">
    <dl className="health-diagnostic-metadata">
      <div><dt>Environment</dt><dd>{catalog?.environments.find(item=>item.id===environmentId)?.name??environmentId??"Unknown"}</dd></div>
      <div><dt>Service</dt><dd>{catalog?.services.find(item=>item.id===serviceId)?.displayName??serviceId??"Unknown"}</dd></div>
      <div><dt>Effective policy</dt><dd>{policy?.decision}</dd></div>
      <div><dt>Diagnostic reason</dt><dd>{policy?.reasonCode}</dd></div>
      <div><dt>Policy origin</dt><dd>{policy?.policyOrigin??"Unknown"}</dd></div>
      {policy?.matchedRuleName&&<div><dt>Matching rule</dt><dd>{policy.matchedRuleName}</dd></div>}
      {policy?.policyVersion&&<div><dt>Policy version</dt><dd>{policy.policyVersion}</dd></div>}
      <div><dt>Network reachability</dt><dd>Not verified</dd></div>
    </dl>
    {canEvaluate && catalog && <>
      <div className="admin-actions flex-wrap">
        <Button asChild size="sm" variant="link"><a target="_blank" rel="noopener noreferrer" href={"/network/network-policies?destination="+encodeURIComponent(connection.host)}>Review network policies</a></Button>
        {policy?.reasonCode==="NoMatchingAllowRule" && policy.policyOrigin!=="Deployment" && !evaluation && <Button size="sm" onClick={()=>setShow("rule")}>Create authorization rule</Button>}
        <Button size="sm" onClick={()=>setShow("evaluate")}>Evaluate policy</Button>
      </div>
      {busy&&<p role="status">Authorization saved. Evaluating the effective policy.</p>}
      {evaluation&&<div role="status"><State value={evaluation.decision}/> {evaluation.message} Run Test check to verify connectivity.</div>}
      {error&&<p role="alert">Authorization saved. {error}</p>}
      {show==="rule"&&<NetworkRuleDialog catalog={catalog} mode="create" initial={{
        destinationType:connection.host.includes(":")||/^\d+\.\d+\.\d+\.\d+$/.test(connection.host)?"IP":"Hostname",
        destination:connection.host,ports:String(connection.port),protocol:connection.protocol,environmentId:connection.environmentId,
        executionSource:source,serviceId:connection.serviceId,name:`${connection.protocol} ${connection.host}`,
      }} onClose={()=>setShow(undefined)} onSaved={()=>void onSaved()}/>}
      {show==="evaluate"&&<PolicyEvaluatorDialog initial={connection} catalog={catalog} onClose={()=>setShow(undefined)}/>}
    </>}
  </div>;
}

export const objectiveLabels: Record<string,string> = {
  NetworkReachability:"Network reachability",
  SecureConnectivity:"Secure connectivity",
  ProtocolAvailability:"Protocol availability",
  OperationalHealth:"Operational health",
  DNSResolution:"DNS resolution",
  Legacy:"Legacy behavior",
};

function TransportEvidence({ evidence }: { evidence: NonNullable<HealthDiagnostic["evidence"]> }) {
  const mode = evidence.tlsMode;
  if (!mode) return null;
  const passed = evidence.tlsValidation === "Passed";
  const reducedTrust = mode !== "verify-full";
  const label = mode === "disable" ? "TLS disabled" :
    passed ? mode === "verify-full" ? "TLS verified" :
      mode === "verify-ca" ? "TLS encrypted ? CA verified" : "TLS encrypted ? identity unverified" :
      "TLS " + (evidence.tlsValidation === "Failed" || evidence.tlsValidation === "Timeout" ? "failed" : "not executed");
  return <p className={reducedTrust && (passed || mode === "disable") ? "health-transport-warning" : undefined}>
    {label}
  </p>;
}

function EvidenceDiagnostics({diagnostic,target,serviceName}: {diagnostic:HealthDiagnostic;target:string;serviceName?:string}){
  const evidence=diagnostic.evidence!;
  const evidenceStages = {
    DNS:"DnsResolution", TCP:"TcpConnectivity", TLS:"TlsValidation",
    Protocol:"ProtocolValidation", Operational:"OperationalValidation",
  };
  const ms=(value?: number | null)=>value==null?"Not measured":value===0?"<1 ms":String(value)+" ms";
  const auth=evidence.authenticationRequired;
  return <section className="health-diagnostics" aria-label="Test diagnostics">
    <div className="health-evidence-heading">
      <h3><Activity size={16} aria-hidden="true"/> {serviceName || diagnostic.target.protocol?.toUpperCase() || "Test diagnostics"}</h3>
      <StatusIndicator domain="evidence" status={evidence.checkOutcome}/>
    </div>
    <code>{target}</code>
    <p>{diagnostic.requestedExecutionSource && <>Requested executor {diagnostic.requestedExecutionSource.name} ? </>}Actual executor {diagnostic.executionSource.name} {evidence.operation ? " \u00b7 " + (evidence.operationName || healthOperationLabels[evidence.operation] || evidence.operation) : evidence.verificationObjective ? " \u00b7 " + (objectiveLabels[evidence.verificationObjective] || evidence.verificationObjective) : ""}</p>
    <TransportEvidence evidence={evidence} />
    <dl className="health-evidence-grid" aria-label="Observed evidence">
      <div><dt>Reachability</dt><dd><StatusIndicator domain="evidence" status={evidence.reachability}/></dd></div>
      <div><dt>Protocol availability</dt><dd><StatusIndicator domain="evidence" status={evidence.protocolAvailability}/></dd></div>
      <div><dt>Operational health</dt><dd><StatusIndicator domain="evidence" status={evidence.operationalHealth}/></dd></div>
      <div><dt>TCP latency</dt><dd>{ms(diagnostic.networkLatencyMs)}</dd></div>
      <div><dt>DNS resolution</dt><dd>{ms(diagnostic.stages.find(s=>s.name==="DnsResolution")?.durationMs)}</dd></div>
      <div><dt>Total duration</dt><dd>{ms(diagnostic.durationMs)}</dd></div>
    </dl>
    <div>
      <h4>Verification level {"\u00b7"} {evidence.verificationLevel}</h4>
      <ul className="health-evidence-levels">
        {Object.entries(evidenceStages).map(([level,name])=>{
          const stage=diagnostic.stages.find(item=>item.name===name);
          const status=evidence.verifiedCapabilities.includes(level)?(level === "TLS" && evidence.tlsMode && evidence.tlsMode !== "verify-full" ? "Encrypted" : "Verified"):
            resolveStatus("diagnostic",stage?.status??"NotExecuted").label;
          return <li key={level}><strong>{level}</strong> <span>{status}</span></li>;
        })}
      </ul>
    </div>
    {auth ? <div className="health-evidence-notice">
      <h4>Authentication required</h4>
      <p>The service is reachable and responds using the expected protocol. Authentication is required to verify operational health.</p>
      <p>Configure credentials for this check or report health from the application.</p>
    </div>: diagnostic.message && <div><h4>{resolveStatus("diagnostic",evidence.diagnosticCode).label}</h4><p>{diagnostic.message}</p></div>}
    {diagnostic.credentialDiagnostic?.recommendedAction&&<p>{diagnostic.credentialDiagnostic.recommendedAction}</p>}
    {evidence.diagnosticCode==="PolicyDenied"&&diagnostic.policy?.reasonCode!=="TransportPolicyDenied"&&<HealthPolicyActions key={diagnostic.executionId} diagnostic={diagnostic}/>}
    <div><h4>Execution stages</h4>
      <DiagnosticStages stages={diagnostic.stages.filter(stage=>stage.status!=="NotApplicable" &&
        (stage.status!=="NotExecuted" || Boolean(stage.reasonCode)))}/>
    </div>
    <HealthDiagnosticDetails diagnostic={diagnostic}/>
  </section>;
}
