import { useEffect, useState } from "react";
import { Check, Clipboard, Eye, EyeOff } from "lucide-react";
import { APIError, restRequest } from "../api";
import type { Agent, AgentIdentityMode } from "./Agents";
import { agentsURL } from "./agent-inventory";
import { Alert, Button, FormField, Input, StatusIndicator } from "./ui";

export function enrollmentOrigin(raw: string) {
  try {
    if (/[\s?#\\]/.test(raw)) return;
    const url = new URL(raw);
    if (
      url.protocol === "https:" &&
      !url.username &&
      !url.password &&
      url.pathname === "/"
    )
      return url.origin;
  } catch {
    return undefined;
  }
  return undefined;
}

function needsConfirmation(raw: string) {
  const origin = enrollmentOrigin(raw);
  if (!origin) return true;
  const host = new URL(origin).hostname;
  return (
    host === "localhost" ||
    host.endsWith(".localhost") ||
    /^127\./.test(host) ||
    host === "[::1]" ||
    (!host.includes(".") && !host.startsWith("["))
  );
}

export const shellQuote = (value: string) =>
  "'" + value.replace(/'/g, "'\"'\"'") + "'";

export function agentJoinCommand({
  core,
  mode,
  token,
  ca,
  certificate,
  key,
}: {
  core: string;
  mode: AgentIdentityMode;
  token?: string;
  ca?: string;
  certificate?: string;
  key?: string;
}) {
  const args = ["sudo alauda-agent"];
  if (mode === "External") {
    if (!certificate || !key) return;
    args.push(
      "enroll-external",
      "--core",
      shellQuote(core),
      "--certificate",
      shellQuote(certificate),
      "--key",
      shellQuote(key),
    );
  } else {
    if (!token) return;
    args.push("join", "--core", shellQuote(core));
    if (mode === "Managed") args.push("--managed");
    args.push("--token", shellQuote(token));
  }
  if (ca) args.push("--server-ca", shellQuote(ca));
  return args.join(" ");
}

const localPath = (value: string) =>
  value.startsWith("/") && !/[\r\n]/.test(value) && !value.includes("\0");

export function AgentEnrollment({
  id,
  name,
  environment,
  mode,
  advertisedCore,
  requiresCA,
  token,
  expires,
  busy,
  clearToken,
  onConnected,
  regenerate,
}: {
  id: string;
  name: string;
  environment: string;
  mode: AgentIdentityMode;
  advertisedCore: string;
  requiresCA: boolean;
  token: string;
  expires: number;
  busy: boolean;
  clearToken: () => void;
  onConnected: () => void;
  regenerate?: () => void;
}) {
  const [url, setURL] = useState(advertisedCore);
  const [confirmedOrigin, setConfirmedOrigin] = useState(false);
  const [ca, setCA] = useState("");
  const [certificate, setCertificate] = useState("");
  const [key, setKey] = useState("");
  const [visible, setVisible] = useState(false);
  const [copied, setCopied] = useState<"" | "token" | "command">("");
  const [error, setError] = useState("");
  const [now, setNow] = useState(Date.now);
  const [view, setView] = useState<Agent>();
  const [failure, setFailure] = useState("");
  const [pollError, setPollError] = useState("");
  const connected = view?.connectivity === "Online" && !!view.lastHeartbeat;
  const accepted = mode === "External" || view?.enrollment === "Consumed";
  const remaining = expires ? Math.max(0, Math.ceil(expires - now / 1000)) : 0;
  const expired =
    !accepted &&
    (view?.enrollment === "Expired" || (!!expires && remaining === 0));
  const terminal = connected || expired || !!failure;

  useEffect(() => {
    if (terminal) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [terminal]);
  useEffect(() => {
    if (expired || accepted || failure) clearToken();
  }, [expired, accepted, failure, clearToken]);
  useEffect(() => {
    if (connected) onConnected();
  }, [connected, onConnected]);
  useEffect(() => {
    if (terminal) return;
    const controller = new AbortController();
    const deadline = Math.max(Date.now() + 5 * 60_000, expires * 1000 + 60_000);
    let timer: number | undefined;
    async function poll() {
      if (Date.now() > deadline) {
        setPollError(
          "Automatic refresh ended. Open agent details to check current connectivity.",
        );
        return;
      }
      try {
        const agent = await restRequest<Agent>(agentsURL + "/" + id, {
          signal: AbortSignal.any([
            controller.signal,
            AbortSignal.timeout(4000),
          ]),
        });
        if (controller.signal.aborted) return;
        setView(agent);
        setPollError("");
        if (
          agent.administrativeStatus !== "Enabled" ||
          agent.enrollment === "Revoked"
        ) {
          setFailure(
            agent.administrativeStatus === "Disabled"
              ? "Agent disabled"
              : "Enrollment revoked",
          );
          return;
        }
      } catch (err) {
        if (controller.signal.aborted) return;
        if (err instanceof APIError && [401, 403, 404].includes(err.status)) {
          setFailure("Enrollment status unavailable");
          return;
        }
        setPollError("Unable to reach Core. Checking again.");
      }
      if (!controller.signal.aborted) timer = window.setTimeout(poll, 3000);
    }
    void poll();
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [id, expires, terminal]);
  useEffect(() => {
    if (!copied) return;
    const timer = window.setTimeout(() => setCopied(""), 1800);
    return () => window.clearTimeout(timer);
  }, [copied]);

  const origin = enrollmentOrigin(url);
  const originReady = origin && (!needsConfirmation(url) || confirmedOrigin);
  const pathsReady =
    (!requiresCA || localPath(ca)) &&
    (!ca || localPath(ca)) &&
    (mode !== "External" || (localPath(certificate) && localPath(key)));
  const command =
    !terminal && originReady && pathsReady
      ? agentJoinCommand({ core: origin, mode, token, ca, certificate, key })
      : undefined;
  async function copy(value: string, kind: "token" | "command") {
    setError("");
    try {
      await navigator.clipboard.writeText(value);
      setCopied(kind);
    } catch {
      setError(
        "Clipboard unavailable. Select the revealed text to copy it manually.",
      );
    }
  }
  const phase = connected
    ? "Agent connected"
    : failure ||
      (expired
        ? "Token expired"
        : accepted
          ? "Waiting for authenticated heartbeat"
          : "Waiting for enrollment");
  return (
    <>
      <dl className="agent-enrollment-summary">
        <div>
          <dt>Agent name</dt>
          <dd>{name}</dd>
        </div>
        <div>
          <dt>Environment</dt>
          <dd>{environment}</dd>
        </div>
      </dl>
      <section className="agent-enrollment-section">
        <h3>1. Install the agent</h3>
        <p>
          Install and start the Linux agent on the target machine before
          joining.{" "}
          <a
            href="https://github.com/oamm/alauda/releases/latest"
            target="_blank"
            rel="noopener"
          >
            Open official release artifacts
          </a>
          .
        </p>
      </section>
      {!connected && !failure && (
        <section className="agent-enrollment-section">
          <h3>2. Connect to Alauda Core</h3>
          <div className="agent-enrollment-fields">
            <FormField
              label="Agent-accessible Core URL"
              hint="Enter the trusted HTTPS origin the target machine can reach."
              error={
                url && !origin
                  ? "Use an HTTPS origin without a path or credentials."
                  : undefined
              }
            >
              <Input
                value={url}
                onChange={(e) => {
                  setURL(e.target.value);
                  setConfirmedOrigin(false);
                }}
                type="url"
                spellCheck={false}
              />
            </FormField>
            <FormField
              label="Core CA file on the agent"
              hint={
                requiresCA
                  ? "Provision the trusted public Core CA, then enter its absolute path on the agent."
                  : "For private Core CAs, enter the absolute path of the provisioned CA file."
              }
              error={
                ca && !localPath(ca) ? "Use an absolute Linux path." : undefined
              }
            >
              <Input
                value={ca}
                onChange={(e) => setCA(e.target.value)}
                spellCheck={false}
              />
            </FormField>
            {mode === "External" && (
              <>
                <FormField label="Client certificate path">
                  <Input
                    value={certificate}
                    onChange={(e) => setCertificate(e.target.value)}
                  />
                </FormField>
                <FormField label="Client key path">
                  <Input value={key} onChange={(e) => setKey(e.target.value)} />
                </FormField>
              </>
            )}
          </div>
          {origin && needsConfirmation(url) && (
            <label className="agent-inline-check">
              <input
                type="checkbox"
                checked={confirmedOrigin}
                onChange={(e) => setConfirmedOrigin(e.target.checked)}
              />
              The agent can reach this local or short hostname.
            </label>
          )}
          <div className="agent-join-terminal">
            <div>
              <span>Join command</span>
              <Button
                size="sm"
                disabled={!command}
                onClick={() => command && void copy(command, "command")}
              >
                {copied === "command" ? (
                  <>
                    <Check size={14} /> Copied
                  </>
                ) : (
                  <>
                    <Clipboard size={14} /> Copy command
                  </>
                )}
              </Button>
            </div>
            <pre tabIndex={0}>
              <code>
                {command
                  ? visible || !token
                    ? command
                    : command.replace(shellQuote(token), shellQuote("••••••••"))
                  : expired
                    ? "Generate a new token to continue."
                    : accepted && mode !== "External"
                      ? "The token has been consumed."
                      : "Complete the connection fields to generate a command."}
              </code>
            </pre>
          </div>
          {token && !expired && (
            <div className="agent-token-section">
              <FormField label="Enrollment token">
                <Input
                  readOnly
                  type={visible ? "text" : "password"}
                  value={token}
                  autoComplete="off"
                />
              </FormField>
              <div className="agent-enrollment-actions">
                <Button size="sm" onClick={() => setVisible((value) => !value)}>
                  {visible ? <EyeOff size={14} /> : <Eye size={14} />}
                  {visible ? "Hide token" : "Show token"}
                </Button>
                <Button size="sm" onClick={() => void copy(token, "token")}>
                  {copied === "token" ? "Copied" : "Copy token"}
                </Button>
              </div>
              <p>
                Expires {new Date(expires * 1000).toLocaleString()} ·{" "}
                {Math.floor(remaining / 60)}:
                {String(remaining % 60).padStart(2, "0")} remaining.
              </p>
              <p>
                This token works once. Inline arguments can appear in shell
                history and process listings. Use <code>--token-stdin</code>{" "}
                with protected input when that exposure matters.
              </p>
            </div>
          )}
        </section>
      )}
      <section className="agent-enrollment-progress" role="status">
        <StatusIndicator
          domain={connected ? "connectivity" : "administration"}
          status={
            connected ? "Online" : failure || expired ? "Failed" : "Running"
          }
          label={phase}
        />
        {accepted && !connected && mode !== "External" && (
          <p>
            Enrollment accepted. Core is waiting for the authenticated agent to
            send its first heartbeat.
          </p>
        )}
        {connected && (
          <p>
            Core received an authenticated heartbeat. Execution readiness is
            shown in agent details.
          </p>
        )}
        {pollError && <p>{pollError}</p>}
        {expired && regenerate && (
          <Button size="sm" onClick={regenerate} disabled={busy}>
            Generate new token
          </Button>
        )}
      </section>
      {error && (
        <Alert tone="warning" title="Copy unavailable">
          {error}
        </Alert>
      )}
    </>
  );
}
