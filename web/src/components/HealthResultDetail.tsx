import type { HealthResultRecord } from "../api";
import { formatDateTime } from "../lib/date-format";
import {
  DiagnosticStages,
  HealthDiagnosticDetails,
  HealthExecutionStatus,
  diagnosticFromMetadata,
  diagnosticTarget,
} from "./HealthDiagnostics";
import {
  Button,
  DefinitionList,
  DialogBody,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Drawer,
  DrawerContent,
  Inline,
  Section,
  StatusIndicator,
} from "./ui";

function kindName(kind: number) {
  return ["", "HTTP", "HTTPS", "gRPC", "TCP", "UDP", "PostgreSQL", "Redis", "Custom"][kind] || "";
}
export function typeName(type: string) {
  return type.replace("HEALTH_CHECK_TYPE_", "");
}
export function duration(value: number | null) {
  return value == null ? "—" : `${value} ms`;
}
export function TargetSummary({ result }: { result: HealthResultRecord }) {
  const endpointTarget = !!result.endpointId && !!result.endpoint;
  const kind = kindName(result.kind);
  const port = result.port > 0 ? result.port : null;
  const standalone = !result.instanceId && !result.serviceId;
  return (
    <div className="health-target">
      <div className="health-target-scope">
        {[standalone ? "Standalone" : result.service, result.environment]
          .filter(Boolean)
          .join(" · ")}
      </div>
      <div className="health-target-instance">{result.instance}</div>
      <div className="health-target-detail">
        {endpointTarget
          ? [result.endpoint, [kind, port ? `:${port}` : ""].filter(Boolean).join(" ")]
              .filter(Boolean)
              .join(" — ")
          : diagnosticTarget(result.address, port ?? undefined) ||
            (standalone ? "Destination unavailable" : "Instance target")}
      </div>
    </div>
  );
}

export function ResultDetail(props: {
  displayZone: string;
  result?: HealthResultRecord;
  onClose: () => void;
  onService?: (id: string, environmentId: string) => void;
  onInstance?: (id: string, serviceId: string, environmentId: string) => void;
  onCheck?: (id: string) => void;
}) {
  const result = props.result;
  if (!result) return null;
  const diagnostic = diagnosticFromMetadata(result.metadata);
  return (
    <Drawer open onOpenChange={(open) => !open && props.onClose()}>
      <DrawerContent size="lg" density="compact">
        <DialogHeader>
          <div className="alauda-detail-dialog-heading">
            <div>
              <DialogTitle>{result.check}</DialogTitle>
              <DialogDescription>
                Execution result and target information.
              </DialogDescription>
              <p className="mt-1 text-xs text-[var(--text-muted)]">
                {[
                  result.service || (!result.instanceId ? "Standalone" : ""),
                  result.environment,
                  result.instance,
                ]
                  .filter(Boolean)
                  .join(" · ")}
              </p>
            </div>
            <HealthExecutionStatus result={result} />
          </div>
        </DialogHeader>
        <DialogBody>
          <div className="alauda-detail-stack">
            <Section title="Execution" divider={false}>
              <DefinitionList>
                <dt>Timestamp</dt>
                <dd>
                  {formatDateTime(result.timestamp, props.displayZone, true)} ·{" "}
                  {props.displayZone}
                </dd>
                <dt>Result</dt>
                <dd>
                  <HealthExecutionStatus result={result} />
                </dd>
                <dt>Duration</dt>
                <dd
                  className={
                    result.latencyMs == null
                      ? "text-[var(--text-muted)]"
                      : undefined
                  }
                >
                  {duration(diagnostic?.durationMs ?? result.latencyMs)}
                </dd>
                {diagnostic && (
                  <>
                    <dt>Executed from</dt>
                    <dd>{diagnostic.executionSource.name}</dd>
                    <dt>Verification level</dt>
                    <dd>
                      {diagnostic.evidence?.verificationLevel ??
                        diagnostic.verificationLevel}
                    </dd>
                    {diagnostic.evidence && (
                      <>
                        <dt>Operational health</dt>
                        <dd>
                          <StatusIndicator
                            domain="evidence"
                            status={diagnostic.evidence.operationalHealth}
                          />
                        </dd>
                        <dt>Protocol availability</dt>
                        <dd>
                          <StatusIndicator
                            domain="evidence"
                            status={diagnostic.evidence.protocolAvailability}
                          />
                        </dd>
                      </>
                    )}
                    <dt>Network latency</dt>
                    <dd>
                      {diagnostic.networkLatencyMs == null
                        ? "Not measured"
                        : `${diagnostic.networkLatencyMs} ms`}
                    </dd>
                  </>
                )}
              </DefinitionList>
            </Section>
            <Section title="Target">
              <DefinitionList>
                <dt>Association</dt>
                <dd>
                  {result.service ||
                    (!result.instanceId
                      ? "Standalone"
                      : "Registered infrastructure")}
                </dd>
                <dt>Environment</dt>
                <dd>{result.environment}</dd>
                {result.instance && (
                  <>
                    <dt>Instance</dt>
                    <dd>{result.instance}</dd>
                  </>
                )}
                {result.endpoint && (
                  <>
                    <dt>Endpoint</dt>
                    <dd>{result.endpoint}</dd>
                  </>
                )}
                <dt>Address</dt>
                <dd>
                  {diagnosticTarget(
                    diagnostic?.target.host,
                    diagnostic?.target.port,
                  ) ||
                    diagnosticTarget(result.address, result.port) ||
                    "Unavailable"}
                </dd>
                {result.port > 0 && (
                  <>
                    <dt>Port</dt>
                    <dd>{result.port}</dd>
                  </>
                )}
                {result.path && (
                  <>
                    <dt>Path</dt>
                    <dd>{result.path.split(/[?#]/, 1)[0]}</dd>
                  </>
                )}
              </DefinitionList>
            </Section>
            <Section title="Monitor">
              <DefinitionList>
                <dt>Name</dt>
                <dd>{result.check}</dd>
                <dt>Type</dt>
                <dd>{typeName(result.type)}</dd>
                <dt>Expected status</dt>
                <dd>{result.expectedStatus || "Not specified"}</dd>
              </DefinitionList>
            </Section>
            {diagnostic ? (
              <Section title="Execution stages">
                <DiagnosticStages stages={diagnostic.stages} />
                <HealthDiagnosticDetails diagnostic={diagnostic} />
              </Section>
            ) : !result.success ? (
              <Section title="Failure">
                <DefinitionList>
                  <dt>Reason</dt>
                  <dd>{result.errorType || "Failed execution"}</dd>
                  <dt>Diagnostic</dt>
                  <dd className="break-words">
                    {result.errorMessage || "No diagnostic message recorded."}
                  </dd>
                </DefinitionList>
                <HealthDiagnosticDetails />
              </Section>
            ) : (
              <HealthDiagnosticDetails />
            )}
          </div>
        </DialogBody>
        <DialogFooter>
          <Inline>
            {props.onCheck ? (
              <Button
                size="sm"
                variant="secondary"
                onClick={() => props.onCheck?.(result.checkId)}
              >
                View monitor
              </Button>
            ) : null}
            {props.onInstance && result.instanceId ? (
              <Button
                size="sm"
                variant="secondary"
                onClick={() =>
                  props.onInstance?.(
                    result.instanceId,
                    result.serviceId,
                    result.environmentId,
                  )
                }
              >
                View instance
              </Button>
            ) : null}
            {props.onService && result.serviceId ? (
              <Button
                size="sm"
                variant="secondary"
                onClick={() =>
                  props.onService?.(result.serviceId, result.environmentId)
                }
              >
                View service
              </Button>
            ) : null}
            <Button size="sm" onClick={props.onClose}>
              Close
            </Button>
          </Inline>
        </DialogFooter>
      </DrawerContent>
    </Drawer>
  );
}
