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
import { DetailsList, errorText, networkURL, send } from "./AdministrationUI";
import type { Connection, Decision } from "./NetworkSecurity";
import { Button } from "./ui";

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
  const [title, explanation, outcome, policy] = (() => {
    switch (result.staticOutcome) {
      case "ProtectedDestination":
        return [
          "Blocked by system protection",
          result.message,
          "blocked",
          "Not applicable",
        ];
      case "ExplicitDeny":
        return [
          "Explicitly denied",
          "An applicable Deny rule prevents this connection.",
          "blocked",
          "Matched (Deny)",
        ];
      case "NoMatchingAllow":
        return [
          "No matching authorization",
          result.message,
          "blocked",
          "Not matched",
        ];
      case "Denied":
        return [
          "Blocked by policy",
          result.message,
          "blocked",
          "Not applicable",
        ];
      case "ResolverOnly":
        return [
          "DNS question permitted",
          "The deployment grants use of the Core resolver. The lookup has not been tested.",
          "match",
          "Not applicable",
        ];
      case "AddressEvidenceRequired":
        return [
          "Runtime validation required",
          "An applicable IP or CIDR Allow can only be evaluated after DNS resolution.",
          "pending",
          "Requires DNS evidence",
        ];
      case "MatchingAllow":
        return [
          result.draftMatched
            ? "Draft Allow policy matches"
            : "Matching Allow policy found",
          "Runtime validation is required. No network connection has been attempted.",
          "match",
          "Matched (Allow)",
        ];
    }
    // Older Core responses and saved transport denials carry the same reason codes.
    if (result.matchedRuleId === "system:protected")
      return [
        "Blocked by system protection",
        result.message,
        "blocked",
        "Not applicable",
      ];
    if (result.reasonCode === "ExplicitDenyRule")
      return ["Explicitly denied", result.message, "blocked", "Matched (Deny)"];
    if (result.reasonCode === "NoMatchingAllowRule")
      return [
        "No matching authorization",
        result.message,
        "blocked",
        "Not matched",
      ];
    if (result.decision === "Denied")
      return ["Blocked by policy", result.message, "blocked", "Not applicable"];
    if (
      result.candidateRuleId ||
      result.decision === "Allowed" ||
      result.staticPolicyMatch === "Matched"
    ) {
      return [
        "Matching Allow policy found",
        "Runtime validation is required. No network connection has been attempted.",
        "match",
        "Matched (Allow)",
      ];
    }
    if (result.decision === "Indeterminate")
      return [
        "Runtime validation required",
        result.message,
        "pending",
        "Requires DNS evidence",
      ];
    return [
      "Evaluation failed",
      "The server did not return a recognized policy outcome.",
      "blocked",
      "Not tested",
    ];
  })();
  const transport = result.trace?.find(
    (stage) => stage.layer === "Transport security requirements",
  );
  const stages: [string, string][] = [
    ["Policy matching", policy],
    [
      "Runtime security validation",
      outcome === "blocked" ? "Not applicable" : "Pending",
    ],
    ["Network connectivity", "Not tested"],
    [
      "Transport and TLS",
      transport?.status === "Denied" ? "Failed" : "Not tested",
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
    ["Port", String(context.connection.port || "System resolver")],
    ["Environment", context.environment],
    ["Service", context.service],
    [
      "Execution source",
      result.executionSource || context.connection.executionSource,
    ],
    [
      "Evaluation type",
      result.hypothetical
        ? "Draft evaluation — unsaved changes"
        : "Persisted policy evaluation",
    ],
    ["Policy revision", result.policyVersion || "Unavailable"],
  ];
}

const safeLine = (value: string) =>
  value.replace(/[\p{Cc}\p{Zl}\p{Zp}\u202a-\u202e\u2066-\u2069]/gu, " ").trim();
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
    ["Runtime security validation", view.stages[1][1]],
    ["DNS lookup", "Not tested"],
    ["Network connectivity", view.stages[2][1]],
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
    "Alauda network policy evaluation",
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
      ["Setting", result.setting || "Not applicable"],
    ]),
    "",
    "STAGE RESULTS",
    ...asLines(view.stages),
    "",
    "RUNTIME EVIDENCE",
    "No DNS lookup or network connection was attempted.",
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
            : status === "Failed" || status === "Not matched"
              ? CircleAlert
              : status === "Pending" || status === "Requires DNS evidence"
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
  const [details, setDetails] = useState(false);
  const [feedback, setFeedback] = useState("");
  const detailsHeading = useRef<HTMLHeadingElement>(null);
  const detailsButton = useRef<HTMLButtonElement>(null);
  const returnFocus = useRef(false);
  const view = presentation(evidence.result);
  const Icon =
    view.outcome === "match" ? Check : view.outcome === "blocked" ? Ban : Clock;
  useEffect(() => {
    if (details) detailsHeading.current?.focus();
    else if (returnFocus.current) detailsButton.current?.focus();
  }, [details]);

  async function copy() {
    try {
      await navigator.clipboard.writeText(evaluationSummary(evidence));
      setFeedback("Evaluation summary copied.");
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

  if (details) {
    return (
      <section
        className="network-diagnostic-report"
        aria-label="Technical diagnostic report"
      >
        <div className="network-evaluation-heading">
          <h4 tabIndex={-1} ref={detailsHeading}>
            Technical diagnostic report
          </h4>
          <Button
            type="button"
            size="sm"
            onClick={() => {
              returnFocus.current = true;
              setDetails(false);
            }}
          >
            Back to result
          </Button>
        </div>
        <DetailsList items={snapshotFields(evidence)} />
        <DetailsList
          items={[
            ["Outcome", view.title],
            ["Matching rule", matchingRule(evidence.result)],
            ["Decision reason", <code>{evidence.result.reasonCode}</code>],
            ["Setting", evidence.result.setting],
          ]}
        />
        <StageTable stages={view.stages} />
        <p className="admin-secondary">
          No DNS lookup or network connection was attempted.
        </p>
        {evidence.result.recommendedResolution && (
          <p className="admin-secondary">
            {evidence.result.recommendedResolution}
          </p>
        )}
        <h4>Policy evaluation trace</h4>
        <pre tabIndex={0} aria-label="Policy evaluation trace">
          {traceLines(evidence.result).join("\n") ||
            "No policy trace was returned."}
        </pre>
      </section>
    );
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
      <StageTable stages={view.stages} />
      {evidence.result.policyVersion && (
        <p className="network-policy-revision">
          Evaluated at policy revision{" "}
          <strong>{evidence.result.policyVersion}</strong>
        </p>
      )}
      <div className="network-diagnostic-actions">
        <Button
          ref={detailsButton}
          type="button"
          size="sm"
          onClick={() => setDetails(true)}
        >
          <FileText size={15} aria-hidden="true" />
          View details
        </Button>
        <Button type="button" size="sm" onClick={() => void copy()}>
          <Copy size={15} aria-hidden="true" />
          Copy summary
        </Button>
        <Button type="button" size="sm" onClick={download}>
          <Download size={15} aria-hidden="true" />
          Download TXT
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
