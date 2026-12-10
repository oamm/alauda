import { useEffect, useRef, useState, type ReactNode } from "react";
import {
  Ban,
  Check,
  CircleAlert,
  Clock,
  Copy,
  Download,
  FileText,
  Minus,
} from "lucide-react";
import type { ApplicationBuild } from "../api";
import { errorText, networkURL, send } from "./AdministrationUI";
import type { Connection, Decision } from "./NetworkSecurity";
import { Button, Tabs, TabsContent, TabsList, TabsTrigger } from "./ui";

export type EvaluationContext = {
  connection: Connection;
  environment: string;
  service: string;
  protocol: string;
  draft?: {
    name: string;
    action: string;
    enabled: boolean;
    revision?: number;
    retainedPublicScope?: boolean;
    scope: string;
    destination: string;
    protocol: string;
    source: string;
    expiresAt?: string;
  };
  savedCheckId?: string;
};

export type EvaluationEvidence = {
  context: EvaluationContext;
  result: Decision;
  timestamp: string;
  core?: ApplicationBuild;
};

export function useNetworkEvaluation(key: string, core?: ApplicationBuild) {
  const pending = useRef<{ key: string; controller: AbortController }>();
  const [answer, setAnswer] = useState<{
    key: string;
    evidence?: EvaluationEvidence;
    error?: string;
  }>();
  const [workingKey, setWorkingKey] = useState<string>();
  useEffect(
    () => () => {
      pending.current?.controller.abort();
      pending.current = undefined;
    },
    [],
  );
  useEffect(() => {
    if (pending.current && pending.current.key !== key) {
      pending.current.controller.abort();
      pending.current = undefined;
    }
    setAnswer((current) => (current?.key === key ? current : undefined));
    setWorkingKey((current) => (current === key ? current : undefined));
  }, [key]);

  async function evaluate(
    request: object,
    context: EvaluationContext | ((result: Decision) => EvaluationContext),
  ) {
    if (pending.current?.key === key) return;
    pending.current?.controller.abort();
    const controller = new AbortController();
    pending.current = { key, controller };
    setWorkingKey(key);
    setAnswer(undefined);
    const requestedAt = new Date().toISOString();
    try {
      const result = await send<Decision>(
        networkURL + "/evaluate",
        "POST",
        request,
        controller.signal,
      );
      if (
        controller.signal.aborted ||
        pending.current?.controller !== controller
      )
        return;
      setAnswer({
        key,
        evidence: {
          result,
          context: typeof context === "function" ? context(result) : context,
          core,
          timestamp: result.evaluatedAtUtc || requestedAt,
        },
      });
    } catch (error) {
      if (
        !controller.signal.aborted &&
        pending.current?.controller === controller
      ) {
        setAnswer({ key, error: errorText(error) });
      }
    } finally {
      if (pending.current?.controller === controller) {
        pending.current = undefined;
        setWorkingKey(undefined);
      }
    }
  }

  return {
    evaluate,
    evidence: answer?.key === key ? answer.evidence : undefined,
    error: answer?.key === key ? answer.error : undefined,
    working: workingKey === key,
  };
}

function presentation(result: Decision) {
  const staticOutcome =
    result.evaluationMode === "validate-destination"
      ? undefined
      : result.staticOutcome;
  const [title, explanation, outcome, policy] = (() => {
    if (result.dnsStatus === "Failed")
      return [
        "DNS resolution failed",
        result.message,
        "blocked",
        result.candidateRuleId ? "Matched (Allow)" : "Requires DNS evidence",
      ];
    if (result.reasonCode === "EvaluationCapacity")
      return [
        "Evaluation unavailable",
        result.message,
        "notice",
        "Not evaluated",
      ];
    if (result.destinationSecurity === "Passed")
      return [
        "Destination validation passed",
        result.message,
        "match",
        "Matched (Allow)",
      ];
    if (
      result.matchedRuleId === "system:protected" ||
      staticOutcome === "ProtectedDestination"
    )
      return [
        "Blocked by system protection",
        result.message,
        "blocked",
        "Not applicable",
      ];
    if (
      result.reasonCode === "ExplicitDenyRule" ||
      staticOutcome === "ExplicitDeny"
    )
      return ["Explicitly denied", result.message, "blocked", "Matched (Deny)"];
    if (
      result.reasonCode === "NoMatchingAllowRule" ||
      staticOutcome === "NoMatchingAllow"
    )
      return [
        "No matching authorization",
        result.message,
        "blocked",
        "Not matched",
      ];
    if (result.decision === "Denied")
      return ["Blocked by policy", result.message, "blocked", "Denied"];
    if (staticOutcome === "ResolverOnly")
      return [
        "DNS question permitted",
        "The deployment permits this DNS question. The lookup was not performed.",
        "notice",
        "Not applicable",
      ];
    if (
      staticOutcome === "MatchingAllow" ||
      result.candidateRuleId ||
      result.decision === "Allowed"
    )
      return [
        result.draftMatched
          ? "Draft Allow policy matches"
          : "Matching Allow policy found",
        "The configured policy matches this connection. Destination addresses have not been validated.",
        "notice",
        "Matched (Allow)",
      ];
    if (
      staticOutcome === "AddressEvidenceRequired" ||
      result.decision === "Indeterminate"
    )
      return [
        "Requires DNS evidence",
        "An applicable IP or CIDR rule can only be evaluated after DNS resolution.",
        "notice",
        "Requires DNS evidence",
      ];
    return [
      "Evaluation failed",
      "The server did not return a recognized policy outcome.",
      "blocked",
      "Not evaluated",
    ];
  })();
  const transport = result.trace?.find(
    (stage) => stage.layer === "Transport security requirements",
  );
  const stages: [string, string][] = [
    ["Policy matching", policy],
    ["DNS resolution", result.dnsStatus ?? "Not performed"],
    ["Destination security", result.destinationSecurity ?? "Not evaluated"],
    ["Network connectivity", "Not tested"],
    [
      "Transport and TLS",
      transport?.status === "Denied" ? "Denied" : "Not tested",
    ],
    ["Authentication and protocol", "Not tested"],
  ];
  return { title, explanation, outcome, stages };
}

function snapshotFields(evidence: EvaluationEvidence): [string, string][] {
  const { context, result } = evidence;
  return [
    ["Destination", result.destination?.host || context.connection.host],
    ["Protocol", context.protocol],
    [
      "Port",
      String(
        (result.destination?.port ?? context.connection.port) ||
          "System resolver",
      ),
    ],
    ["Environment", context.environment],
    ["Service", context.service],
    [
      "Execution source",
      result.executionSource || context.connection.executionSource,
    ],
    ...(result.assignedAgent ? [
      ["Assigned Agent", `${result.assignedAgent.name} (${result.assignedAgent.id})`],
      ["Agent hostname", result.assignedAgent.hostname || "Not reported"],
      ["Agent readiness", result.assignedAgent.readiness],
    ] as [string, string][] : []),
    [
      "Evaluation type",
      result.hypothetical
        ? "Draft evaluation — unsaved changes"
        : context.savedCheckId
          ? "Saved health check"
          : "Manual configuration",
    ],
    [
      "Evaluation mode",
      result.evaluationMode === "validate-destination"
        ? "Validate destination"
        : "Policy only",
    ],
    ["Policy revision", result.policyVersion || "Unavailable"],
  ];
}

const safeLine = (value?: string) =>
  (value ?? "")
    .replace(/[\p{Cc}\p{Zl}\p{Zp}\u202a-\u202e\u2066-\u2069]/gu, " ")
    .trim();
const asLines = (rows: [string, string][]) =>
  rows.map(([key, value]) => key + ": " + safeLine(value));

function matchingRule(result: Decision) {
  return result.matchedRuleName || result.candidateRuleName || "None";
}

function traceLines(result: Decision) {
  return [
    ...(result.trace || []).flatMap((stage) => [
      safeLine(stage.layer) + " — " + safeLine(stage.status),
      ...[stage.message, stage.origin, stage.matchingRule]
        .filter((value): value is string => Boolean(value))
        .map((value) => "  " + safeLine(value)),
    ]),
    ...(result.ruleDiagnostics || []).flatMap((rule) => [
      "",
      safeLine(rule.ruleName) +
        " — " +
        safeLine(rule.action) +
        (rule.matched ? " (matched)" : " (not matched)"),
      ...rule.attributes.map(
        (attribute) =>
          "  " +
          asLines([
            [
              attribute.attribute,
              [
                attribute.status,
                "Expected: " + attribute.expected,
                "Requested: " + attribute.requested,
              ].join(" / "),
            ],
          ])[0],
      ),
    ]),
  ];
}

export function evaluationSummary(evidence: EvaluationEvidence) {
  const { result } = evidence;
  const view = presentation(result);
  return asLines([
    ...snapshotFields(evidence),
    ["Outcome", view.title],
    ["Matching rule", matchingRule(result)],
    ...view.stages.filter(
      ([name]) =>
        name === "DNS resolution" ||
        name === "Destination security" ||
        name === "Network connectivity",
    ),
  ]).join("\n");
}

export function evaluationReport(evidence: EvaluationEvidence) {
  const { result, context, timestamp, core } = evidence;
  const view = presentation(result);
  const draft =
    context.draft && result.hypothetical
      ? [
          "",
          "CANDIDATE RULE",
          ...asLines([
            ["Rule name", context.draft.name],
            ["Action", context.draft.action],
            ["Status", context.draft.enabled ? "Enabled" : "Disabled"],
            ["Rule scope", context.draft.scope],
            ["Destination", context.draft.destination],
            ["Protocol", context.draft.protocol],
            ["Execution source", context.draft.source],
            ["Expiration (UTC)", context.draft.expiresAt || "None"],
            [
              "Operation",
              context.draft.revision
                ? "Replacement of rule version " + context.draft.revision
                : "Proposed addition",
            ],
            ...(context.draft.retainedPublicScope
              ? [
                  ["Migrated address scope", "Public addresses only"] as [
                    string,
                    string,
                  ],
                ]
              : []),
          ]),
        ]
      : [];
  return [
    "ALAUDA NETWORK DIAGNOSTICS",
    "Evaluated (UTC): " + safeLine(timestamp),
    ...(core
      ? asLines([
          ["Alauda Core version", core.version],
          ["Build revision", core.commit || "Unavailable"],
        ])
      : []),
    "",
    "EVALUATION CONTEXT",
    ...asLines(snapshotFields(evidence)),
    ...draft,
    "",
    "OUTCOME",
    view.title,
    safeLine(view.explanation),
    ...asLines([
      ["Decision", result.decision],
      ["Reason code", result.reasonCode],
      ["Policy origin", result.policyOrigin || "Unavailable"],
      ["Matching rule", matchingRule(result)],
      [
        "Matched rule ID",
        result.matchedRuleId || result.candidateRuleId || "None",
      ],
      [
        "Rejected address",
        result.decision === "Denied"
          ? result.resolvedAddress || "Not available"
          : "Not applicable",
      ],
      ["Setting", result.setting || "Not applicable"],
    ]),
    "",
    "STAGE RESULTS",
    ...asLines(view.stages),
    "",
    "ADDRESS VALIDATION",
    ...(result.addresses?.length
      ? result.addresses.flatMap((address) => [
          "",
          safeLine(address.address) + " — " + safeLine(address.decision),
          ...asLines([
            ["Reason", address.reasonCode],
            ["Rule", address.matchedRuleName || "None"],
            ["Rule ID", address.matchedRuleId || "None"],
            ["Origin", address.policyOrigin || "Unavailable"],
            ["Restriction", address.setting || "Not applicable"],
          ]).map((line) => "  " + line),
          "  " + safeLine(address.message),
        ])
      : ["No address evidence was returned."]),
    "",
    "EXECUTION EVIDENCE",
    "No connection to the destination service was attempted. No TLS, authentication or application operation was performed.",
    ...(result.pendingRuntimeValidations || []).map(
      (item) => "- " + safeLine(item),
    ),
    "",
    "EVALUATION TRACE",
    ...traceLines(result),
    ...(result.recommendedResolution
      ? ["", "RECOMMENDED ACTION", safeLine(result.recommendedResolution)]
      : []),
    "",
  ].join("\n");
}

function StageTable({ stages }: { stages: [string, string][] }) {
  return (
    <table className="network-stage-table">
      <thead>
        <tr>
          <th scope="col">Stage</th>
          <th scope="col">Result</th>
        </tr>
      </thead>
      <tbody>
        {stages.map(([stage, status]) => {
          const Icon = status.startsWith("Matched")
            ? status.includes("Deny")
              ? Ban
              : Check
            : status === "Passed"
              ? Check
              : status === "Failed" ||
                  status === "Not matched" ||
                  status === "Denied"
                ? CircleAlert
                : status === "Requires DNS evidence"
                  ? Clock
                  : Minus;
          return (
            <tr key={stage}>
              <th scope="row">{stage}</th>
              <td>
                <span data-status={status}>
                  <Icon size={15} aria-hidden="true" />
                  {status}
                </span>
              </td>
            </tr>
          );
        })}
      </tbody>
    </table>
  );
}

export function NetworkEvaluationResult({
  evidence,
  children,
}: {
  evidence: EvaluationEvidence;
  children?: ReactNode;
}) {
  const [feedback, setFeedback] = useState("");
  const view = presentation(evidence.result);
  const Icon =
    view.outcome === "match"
      ? Check
      : view.outcome === "blocked"
        ? Ban
        : CircleAlert;

  async function copy(kind: "summary" | "diagnostics") {
    try {
      await navigator.clipboard.writeText(
        kind === "summary"
          ? evaluationSummary(evidence)
          : evaluationReport(evidence),
      );
      setFeedback("Evaluation " + kind + " copied.");
    } catch {
      setFeedback(
        "Clipboard unavailable. Download the TXT report to save the evaluation.",
      );
    }
  }

  function download() {
    const blob = new Blob([evaluationReport(evidence)], {
      type: "text/plain;charset=utf-8",
    });
    const url = URL.createObjectURL(blob);
    const link = document.createElement("a");
    const timestamp = evidence.timestamp
      .replace(/[-:]/g, "")
      .replace(/\.\d+Z$/, "Z");
    link.href = url;
    link.download = "alauda-network-evaluation-" + timestamp + ".txt";
    document.body.append(link);
    link.click();
    link.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  return (
    <div className="network-evaluation-result">
      {evidence.result.hypothetical && (
        <p className="network-draft-label">
          Draft evaluation — unsaved changes
        </p>
      )}
      <div
        className="network-evaluation-outcome"
        data-outcome={view.outcome}
        role="status"
      >
        <Icon size={19} aria-hidden="true" />
        <div>
          <h4>{view.title}</h4>
          <p>{view.explanation}</p>
        </div>
      </div>
      <p className="network-policy-revision">
        {matchingRule(evidence.result) !== "None" && (
          <span>
            Rule <strong>{matchingRule(evidence.result)}</strong>
          </span>
        )}
        {evidence.result.policyVersion && (
          <span>
            Policy revision <strong>{evidence.result.policyVersion}</strong>
          </span>
        )}
      </p>
      <Tabs defaultValue="summary">
        <TabsList aria-label="Result view" className="network-result-tabs">
          <TabsTrigger value="summary">Summary</TabsTrigger>
          <TabsTrigger value="diagnostics">Diagnostics</TabsTrigger>
        </TabsList>
        <div className="network-result-viewport">
          <TabsContent value="summary">
            <StageTable stages={view.stages} />
          </TabsContent>
          <TabsContent value="diagnostics">
            <pre tabIndex={0} aria-label="Technical diagnostic report">
              {evaluationReport(evidence)}
            </pre>
          </TabsContent>
        </div>
      </Tabs>
      <div className="network-diagnostic-actions">
        <Button type="button" size="sm" onClick={() => void copy("summary")}>
          <Copy size={15} aria-hidden="true" /> Copy summary
        </Button>
        <Button
          type="button"
          size="sm"
          onClick={() => void copy("diagnostics")}
        >
          <FileText size={15} aria-hidden="true" /> Copy diagnostics
        </Button>
        <Button type="button" size="sm" onClick={download}>
          <Download size={15} aria-hidden="true" /> Download TXT
        </Button>
      </div>
      {feedback && (
        <p className="admin-secondary" role="status">
          {feedback}
        </p>
      )}
      {children}
    </div>
  );
}
