import { useEffect, useState } from "react";
import { Check, Clipboard, Eye, EyeOff, Lock } from "lucide-react";
import { APIError, restRequest } from "../api";
import type { Agent, AgentIdentityMode } from "./Agents";
import { agentsURL } from "./agent-inventory";
import { Button, DialogFeedback, FormField, Input, StatusIndicator } from "./ui";

export function enrollmentOrigin(raw: string) {
  try {
    if (
      !raw.startsWith("https://") ||
      /[\s?#%\\]/.test(raw) ||
      raw.split("/").some((part) => part === "." || part === "..")
    )
      return;
    const url = new URL(raw);
    if (
      url.protocol === "https:" &&
      !url.username &&
      !url.password &&
      /^\/(?:[a-zA-Z0-9_~-][a-zA-Z0-9._~-]*(?:\/[a-zA-Z0-9_~-][a-zA-Z0-9._~-]*)*\/?)?$/.test(
        url.pathname,
      )
    )
      return raw.replace(/\/$/, "");
  } catch {
    return undefined;
  }
  return undefined;
}

export function EnrollmentCoreURL({ url }: { url: string }) {
  const [copyState, setCopyState] = useState("");
  const endpoint = enrollmentOrigin(url);
  const local =
    endpoint &&
    /^(localhost|.*\.localhost|127\..*|\[::1\])$/i.test(
      new URL(endpoint).hostname,
    );
  return (
    <FormField
      label="Core URL"
      hint={
        copyState ||
        (!endpoint
          ? "Configure agents.coreUrl with a trusted HTTPS endpoint in the deployment."
          : local
            ? "This is a loopback address. For a remote host, configure agents.coreUrl with a reachable HTTPS endpoint."
            : undefined)
      }
    >
      <div className="agent-core-url">
        <Lock size={15} aria-hidden="true" />
        <Input readOnly value={url} aria-label="Core URL" />
        <Button
          type="button"
          size="sm"
          disabled={!url}
          aria-label="Copy Core URL"
          onClick={async () => {
            try {
              await navigator.clipboard.writeText(url);
              setCopyState("Core URL copied.");
            } catch {
              setCopyState("Select the Core URL to copy it manually.");
            }
          }}
        >
          <Clipboard size={14} />
        </Button>
      </div>
    </FormField>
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
  stdin = false,
}: {
  core: string;
  mode: AgentIdentityMode;
  token?: string;
  ca?: string;
  certificate?: string;
  key?: string;
  stdin?: boolean;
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
    if (!token && !stdin) return;
    args.push("join", "--core", shellQuote(core));
    if (mode === "Managed") args.push("--managed");
    if (stdin) args.push("--token-stdin");
    else if (token) args.push("--token", shellQuote(token));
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
  managedServerCA,
  token,
  expires,
  busy,
  clearToken,
  onConnected,
  onEnrolled,
  regenerate,
}: {
  id: string;
  name: string;
  environment: string | string[];
  mode: AgentIdentityMode;
  advertisedCore: string;
  managedServerCA: boolean;
  token: string;
  expires: number;
  busy: boolean;
  clearToken: () => void;
  onConnected: () => void;
  onEnrolled?: () => void;
  regenerate?: () => void;
}) {
  const [useFile, setUseFile] = useState(managedServerCA);
  const [ca, setCA] = useState("/etc/alauda-agent/core-ca.crt");
  const [stdin, setStdin] = useState(false);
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
    if (accepted && !connected && mode !== "External") onEnrolled?.();
    if (connected) onConnected();
  }, [accepted, connected, mode, onEnrolled, onConnected]);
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

  const origin = enrollmentOrigin(advertisedCore);
  const prerequisite = !origin
    ? "Configure agents.coreUrl with a trusted HTTPS endpoint in the deployment."
    : useFile && !localPath(ca)
      ? "Enter the absolute path of the trusted public Core CA on the agent."
      : mode === "External" && !localPath(certificate)
        ? "Enter the absolute path of the provisioned client certificate chain."
        : mode === "External" && !localPath(key)
          ? "Enter the absolute path of its private key on the target server."
          : "";
  const command =
    !terminal &&
    origin &&
    !prerequisite &&
    (mode === "External" || (token && !accepted))
      ? agentJoinCommand({
          core: origin,
          mode,
          token,
          ca: useFile ? ca : undefined,
          certificate,
          key,
          stdin,
        })
      : undefined;
  async function copy(value: string, kind: "token" | "command") {
    setError("");
    if (
      mode !== "External" &&
      (accepted || !expires || Date.now() >= expires * 1000)
    )
      return;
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
      <dl className="agent-enrollment-summary agent-connection-summary">
        <div>
          <dt>Agent name</dt>
          <dd>{name}</dd>
        </div>
        <div>
          <dt>Environments</dt>
          <dd className="agent-chips">
            {[environment].flat().map((env, i) => (
              <span key={i}>{env}</span>
            ))}
          </dd>
        </div>
        <div>
          <dt>Authentication</dt>
          <dd>
            {mode === "Managed"
              ? "Managed certificates"
              : mode === "External"
                ? "External certificates"
                : "Legacy credential"}
          </dd>
        </div>
      </dl>
      <section className="agent-enrollment-section">
        <h3>1. Install the agent</h3>
        <p>
          Download and{" "}
          <a
            href="https://github.com/oamm/alauda/blob/main/docs/AGENT.md#install-an-official-release"
            target="_blank"
            rel="noopener"
          >
            verify the release installer
          </a>
          , then run <code>sudo bash install.sh</code> on the target Linux
          server.{" "}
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
                      : prerequisite ||
                        "Generate an enrollment token to continue."}
              </code>
            </pre>
          </div>
          <div className="agent-enrollment-fields">
            <label className="agent-inline-check">
              <input
                type="checkbox"
                checked={useFile}
                onChange={(e) => setUseFile(e.target.checked)}
              />
              Use a private Core CA file
            </label>
            {useFile && (
              <FormField
                label="Core CA file on the agent"
                hint="Provision the verified public CA at this absolute path before joining."
              >
                <Input value={ca} onChange={(e) => setCA(e.target.value)} />
              </FormField>
            )}
            {managedServerCA && (
              <p>
                For direct TLS to Core, provision its managed public CA on the
                target host.{" "}
                {useFile
                  ? "Use the file above."
                  : "Install it in the operating system trust store."}{" "}
                An administrator can{" "}
                <a href="/api/v1/settings/tls/ca" download>
                  download the public Core CA
                </a>{" "}
                over trusted HTTPS.
              </p>
            )}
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
          {mode !== "External" && !accepted && !expired && (
            <label className="agent-inline-check">
              <input
                type="checkbox"
                checked={stdin}
                onChange={(e) => setStdin(e.target.checked)}
              />
              Read the token from protected standard input
            </label>
          )}
          {token && !expired && !accepted && (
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
                Single use. Inline tokens may appear in shell history and process listings.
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
        <DialogFeedback title="Copy unavailable" message={error} />
      )}
    </>
  );
}
