import {
  ShieldCheck,
  ShieldAlert,
  KeyRound,
  LockKeyhole,
  Server,
  Settings2,
  Plus,
  ArrowRight,
  Trash2,
} from "lucide-react";
import { useContext, useEffect, useRef, useState, type FormEvent } from "react";
import { NetworkRuleDialog, PolicyAccess, PolicyEvaluatorDialog, type Connection } from "./NetworkSecurity";
import { APIError } from "../api";
import {
  Choice,
  date,
  Field,
  send,
  settingsURL,
  State,
} from "./AdministrationUI";
import {
  InfisicalMark,
  ProfileScope,
  profileReason,
  type DeploymentProfile,
} from "./SecretProviderSetup";
import {
  Alert,
  Button,
  Dialog,
  DialogBody,
  DialogCancel,
  DialogContent,
  DialogDescription,
  DialogFeedback,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  FormField,
  Input,
  PasswordInput,
  Switch,
} from "./ui";

export const providers = settingsURL + "/secret-providers";
export const runtimeProfileId = "@application";

export type EnvironmentMapping = {
  environmentId: string;
  providerEnvironment: string;
};
export type Provider = {
  id: string;
  name: string;
  description: string;
  profileId: string;
  credentialSource?: "Direct" | "Deployment";
  authenticationMethod?: string;
  referenceCount?: number;
  endpoint: string;
  executionSource: string;
  environmentId: string;
  environmentMappings?: EnvironmentMapping[];
  projectId: string;
  providerEnvironment?: string;
  pathScope: string;
  timeoutSeconds: number;
  maxRetries: number;
  enabled: boolean;
  revision: number;
  verification?: string;
  lastVerifiedAt?: string;
  lastSuccessfulAt?: string;
  credentialStatus?: string;
  credentialRevision?: number;
  credentialsUpdatedAt?: string;
};

export function providerMappings(p: Provider): EnvironmentMapping[] {
  return (
    p.environmentMappings ??
    (p.environmentId
      ? [
          {
            environmentId: p.environmentId,
            providerEnvironment: p.providerEnvironment ?? "",
          },
        ]
      : [])
  );
}

export function providerInput(p: Provider) {
  const {
    id,
    name,
    description,
    profileId,
    credentialSource,
    authenticationMethod,
    endpoint,
    executionSource,
    environmentMappings,
    projectId,

    timeoutSeconds,
    maxRetries,
    enabled,
    revision,
  } = p;
  return {
    id,
    name,
    description,
    profileId,
    credentialSource,
    authenticationMethod,
    endpoint,
    executionSource,
    environmentMappings: environmentMappings ?? providerMappings(p),
    projectId,

    timeoutSeconds,
    maxRetries,
    enabled,
    revision,
  };
}

export const newProvider: Provider = {
  id: "",
  name: "",
  description: "",
  profileId: "",
  endpoint: "",
  executionSource: "Core",
  environmentId: "",
  projectId: "",
  providerEnvironment: "",
  pathScope: "",
  timeoutSeconds: 5,
  maxRetries: 1,
  enabled: true,
  revision: 0,
};

export type ConnectionTest = {
  blockedEnvironmentIds?: string[];
  policyDiagnostics?: {
    policyVersion?: string;
    protocol?: string;
    executionSource?: string;
    resolvedAddress?: string;
    environmentId: string;
    host: string;
    port: number;
    reasonCode: string;
    message: string;
    configurationProperty?: string;
    matchedRuleId?: string;
  }[];
  result: string;
  provider: string;
  destination?: string;
  executionScope: string;
  durationMs: number;
  verifiedAt: string;
  recommendedAction: string;
  stages: { name: string; status: string }[];
};

export function connectionState(code: string) {
  switch (code) {
    case "Passed":
    case "Connected":
      return "Verified";
    case "SecretProviderDisabled":
      return "Disabled";
    case "ProviderAuthenticationNotVerified":
    case "Connectivity verified":
      return "Connectivity verified";
    case "ProviderCredentialsUnavailable":
      return "Credentials unavailable";
    case "AuthenticationProfileUnavailable":
      return "Unavailable";
    case "SecretProviderConfigurationInvalid":
      return "Invalid configuration";
    case "SecretProviderAuthenticationFailed":
    case "SecretAccessDenied":
      return "Access denied";
    case "SecretBindingDenied":
      return "Blocked";
    default:
      return "Connection failed";
  }
}

export function verificationState(code?: string) {
  if (!code) return "Not verified";
  if (code === "Passed" || code === "Connected") return "Verified";
  if (
    code === "ProviderAuthenticationNotVerified" ||
    code === "Connectivity verified"
  )
    return "Connectivity verified";
  return "Failed";
}

export function ConnectionDetails({ result }: { result: ConnectionTest }) {
  return (
    <section
      className="secret-section secret-connection-result"
      aria-label="Connection test result"
    >
      <div className="admin-heading">
        <h3>{result.provider} verification</h3>
        <State value={connectionState(result.result)} />
      </div>
      <p className="admin-secondary">
        {[
          result.destination,
          result.executionScope,
          result.durationMs === undefined ? "" : `${result.durationMs} ms`,
          date(result.verifiedAt),
        ]
          .filter(Boolean)
          .join(" · ")}
      </p>
      <dl className="secret-stage-list">
        {result.stages?.map((stage) => (
          <div key={stage.name}>
            <dt>{stage.name}</dt>
            <dd>
              <State value={stage.status} />
            </dd>
          </div>
        ))}
      </dl>
      {result.result !== "Passed" && (
        <p>
          <code>{result.result}</code>
        </p>
      )}
      <p>{result.recommendedAction}</p>
    </section>
  );
}

export function ProviderPolicyFeedback({
  blocked,
  environments,
  endpoint,
  runtime,
  diagnostics,
}: {
  blocked: string[];
  environments: { id: string; name: string }[];
  endpoint: string;
  runtime: boolean;
  diagnostics?: string[];
}) {
  const catalog = useContext(PolicyAccess);
  const [evaluation, setEvaluation] = useState<Connection>();
  const [draft, setDraft] = useState<Connection>();
  const [saved, setSaved] = useState(false);
  const affected = blocked.map(
    (id) => environments.find((env) => env.id === id)?.name ?? id,
  );

  // Core reports only mappings rejected by the policy check for this validated origin.
  const origin = new URL(endpoint);
  const guidance = diagnostics?.length
    ? diagnostics[0]
    : runtime
      ? "An applicable Secret provider HTTPS Allow rule is required for this destination. Deployment network limits and Deny rules still apply."
      : "Review the effective outbound policy and deployment network limits for this destination.";
  const summary =
    affected.length <= 3
      ? affected.join(", ")
      : affected.slice(0, 2).join(", ") + ` (+${affected.length - 2})`;
  return (
    <>
    <DialogFeedback
      title="Connection blocked by network policy"
      details={
        <>
          {diagnostics?.length ? (
            <ul>
              {diagnostics.map((value, i) => (
                <li key={i}>{value}</li>
              ))}
            </ul>
          ) : (
            <p>{guidance}</p>
          )}
          <p>
            {origin.hostname} · Port {origin.port || "443"} · Alauda Core
          </p>
          <ul aria-label="Affected environments">
            {affected.map((env, i) => (
              <li key={blocked[i]}>{env}</li>
            ))}
          </ul>
        </>
      }
    >
      <p className="secret-policy-guidance">{guidance.length > 175 ? guidance.slice(0, 170) + "…" : guidance}</p>
      <p className="secret-policy-target">
        {origin.hostname} · Port {origin.port || "443"} · Alauda Core
      </p>
      <p className="secret-policy-target">Affected environments: {summary}</p>
      {catalog ? blocked.map((environmentId, index) => <Button key={environmentId} size="sm" variant="link" onClick={() => setEvaluation({
        host: origin.hostname.replace(/^\[|\]$/g, ""), port: Number(origin.port || 443), protocol: "secret-provider-https",
        environmentId, serviceId: "*", executionSource: "Core",
      })}>Evaluate authorization for {affected[index]}</Button>) : <p>A policy administrator must review this destination's authorization.</p>}
      {saved && <p role="status">Authorization saved. Run the provider connection test again to verify connectivity and credentials. The rule remains saved if you cancel provider editing; manage it in Network policies.</p>}
      <Button asChild size="sm" variant="link">
        <a
          href="/network/network-policies"
          target="_blank"
          rel="noopener noreferrer"
        >
          Review network policies
          <span className="sr-only"> (opens in a new tab)</span>
        </a>
      </Button>
    </DialogFeedback>
    {evaluation && catalog && <PolicyEvaluatorDialog catalog={catalog} initial={evaluation} onClose={() => setEvaluation(undefined)} actions={{create: (input) => { setEvaluation(undefined); setDraft(input); }}} />}
    {draft && catalog && <NetworkRuleDialog catalog={catalog} mode="create" initial={{
      name: `Provider ${draft.host}`, action: "Allow", destinationType: draft.host.includes(":") || /^\d+(\.\d+){3}$/.test(draft.host) ? "IP" : "Hostname",
      destination: draft.host, ports: String(draft.port), protocol: draft.protocol, environmentId: draft.environmentId,
      serviceId: "*", executionSource: "Core", enabled: true,
    }} onClose={() => setDraft(undefined)} onSaved={() => { setDraft(undefined); setSaved(true); }} />}
    </>
  );
}

const emptyCredentials = { clientId: "", clientSecret: "", accessToken: "" };
const methods = { UniversalAuth: "Universal Auth", TokenAuth: "Token Auth" };
const toOptions = (values: string[]) =>
  values.map((value) => ({ value, label: value }));

export function ProviderEditor({
  initial,
  profiles,
  directProfiles = [],
  inventory,
  profileError,
  loading,
  environments,
  onGuide,
  onClose,
  onSaved,
  registrationAvailable = directProfiles.length > 0,
  runtimeDirect = false,
  registrationExplanation,
  suspended = false,
  replaceOnly = false,
}: {
  initial: Provider;
  profiles: DeploymentProfile[];
  directProfiles?: DeploymentProfile[];
  inventory: DeploymentProfile[];
  profileError?: string;
  loading: boolean;
  environments: { id: string; name: string }[];
  onGuide: () => void;
  onClose: () => void;
  onSaved: () => void;
  registrationAvailable?: boolean;
  runtimeDirect?: boolean;
  registrationExplanation?: string;
  suspended?: boolean;
  replaceOnly?: boolean;
}) {
  const [draft, setDraft] = useState(() => ({
    ...initial,
    environmentMappings: providerMappings(initial),
  }));
  const mappings = draft.environmentMappings;
  const mappingError = (row: EnvironmentMapping, index: number) => {
    if (!row.environmentId || !row.providerEnvironment)
      return "Choose an environment and enter its Infisical identifier.";
    if (
      mappings.some(
        (m, i) => i !== index && m.environmentId === row.environmentId,
      )
    )
      return "This Alauda environment is already mapped.";
    if (!scopedEnvironments.some((e) => e.id === row.environmentId))
      return "Choose an available Alauda environment.";
    if (!/^[A-Za-z0-9_-][A-Za-z0-9_.-]{0,127}$/.test(row.providerEnvironment))
      return "Enter a valid Infisical environment identifier.";
    if (
      selected?.allowedProviderEnvironments?.length &&
      !selected.allowedProviderEnvironments.includes(row.providerEnvironment)
    )
      return "Outside the deployment’s permitted environments.";
    return "";
  };
  function updateMapping(index: number, patch: Partial<EnvironmentMapping>) {
    change({
      environmentMappings: mappings.map((m, i) =>
        i === index ? { ...m, ...patch } : m,
      ),
    });
  }
  const [sourceOverride, setSource] = useState<Provider["credentialSource"]>();
  const source =
    sourceOverride ??
    initial.credentialSource ??
    (initial.id ||
    (!registrationAvailable &&
      (profiles.length || inventory.some((p) => !p.direct)))
      ? "Deployment"
      : "Direct");
  const [methodOverride, setMethod] = useState("");
  const method =
    methodOverride ||
    draft.authenticationMethod ||
    directProfiles[0]?.authenticationMethod ||
    "UniversalAuth";
  const [credentials, setCredentials] = useState(emptyCredentials);
  const [replacement, setReplacement] = useState(replaceOnly);
  const [error, setError] = useState<{
    kind: "test" | "save";
    message: string;
    blocked?: string[];
    diagnostics?: string[];
  }>();
  const [test, setTest] = useState<{
    snapshot: string;
    result: ConnectionTest;
  }>();
  const [operation, setOperation] = useState<"test" | "save">();
  const pending = useRef<AbortController | null>(null);
  const form = useRef<HTMLFormElement>(null);
  useEffect(() => () => pending.current?.abort(), []);

  const direct = source === "Direct";
  const runtime =
    direct &&
    runtimeDirect &&
    (!draft.profileId || draft.profileId === runtimeProfileId);
  const candidates = direct
    ? directProfiles.filter((p) => p.authenticationMethod === method)
    : profiles;
  const selected = runtime
    ? undefined
    : (candidates.find((p) => p.id === draft.profileId) ??
      (direct && !draft.profileId && candidates.length === 1
        ? candidates[0]
        : undefined));
  const endpoint = runtime ? draft.endpoint.trim() : selected?.endpoint;
  const profileId = runtime ? runtimeProfileId : selected?.id;
  let validOrigin = false;
  if (runtime && endpoint) {
    try {
      const url = new URL(endpoint);
      validOrigin =
        url.protocol === "https:" && /^https:\/\/[^/?#@\\]+$/.test(endpoint);
    } catch {
      validOrigin = false;
    }
  }
  const scopedEnvironments = environments.filter(
    (e) =>
      !selected?.allowedEnvironments?.length ||
      selected.allowedEnvironments.includes(e.id),
  );
  const canReuse =
    !!initial.id &&
    initial.credentialSource === "Direct" &&
    profileId === initial.profileId &&
    endpoint === initial.endpoint &&
    method === initial.authenticationMethod &&
    draft.projectId === initial.projectId &&
    draft.pathScope === initial.pathScope;
  const enterCredentials =
    direct &&
    (!canReuse ||
      replacement ||
      initial.credentialStatus === "Not configured" ||
      initial.credentialStatus === "Credentials unavailable");
  const focusedReplacement = replacement && canReuse;
  const valid =
    (runtime ? validOrigin : !!selected) &&
    mappings.length > 0 &&
    mappings.every((m, i) => !mappingError(m, i)) &&
    !profileError &&
    !loading &&
    (!enterCredentials ||
      (registrationAvailable &&
        (method === "TokenAuth"
          ? !!credentials.accessToken
          : !!credentials.clientId && !!credentials.clientSecret)));
  const snapshot = JSON.stringify([
    draft.projectId,
    mappings,
    draft.enabled,
    draft.timeoutSeconds,
    draft.maxRetries,
    source,
    profileId,
    endpoint,
    runtime ? method : selected?.authenticationMethod,
  ]);
  const tested = test?.snapshot === snapshot ? test.result : undefined;
  const pristine =
    JSON.stringify(draft) ===
      JSON.stringify({
        ...initial,
        environmentMappings: providerMappings(initial),
      }) &&
    !sourceOverride &&
    !methodOverride &&
    !Object.values(credentials).some(Boolean) &&
    !replacement;
  const savedVerification =
    pristine &&
    initial.lastVerifiedAt &&
    Date.now() - Date.parse(initial.lastVerifiedAt) <= 300000
      ? verificationState(initial.verification)
      : "Not verified";
  const busy = !!operation;
  function resetTest() {
    setTest(undefined);
    setError(undefined);
  }
  function change(patch: Partial<Provider>) {
    setDraft((current) => ({
      ...current,
      ...patch,
      environmentMappings:
        patch.environmentMappings ?? current.environmentMappings,
    }));
    if (
      Object.keys(patch).some((key) => key !== "name" && key !== "description")
    )
      resetTest();
  }
  function resetCredentialSelection(patch: Partial<Provider> = {}) {
    setCredentials(emptyCredentials);
    setReplacement(false);
    change({
      profileId: "",
      endpoint: "",
      projectId: "",
      providerEnvironment: "",
      pathScope: "",
      ...patch,
    });
  }
  function close() {
    pending.current?.abort();
    setCredentials(emptyCredentials);
    onClose();
  }
  function cancel() {
    if (focusedReplacement && !replaceOnly) {
      setReplacement(false);
      setCredentials(emptyCredentials);
      resetTest();
    } else {
      close();
    }
  }
  async function submit(kind: "test" | "save", event?: FormEvent) {
    event?.preventDefault();
    if (pending.current || !valid || !form.current?.reportValidity()) return;
    const controller = new AbortController();
    pending.current = controller;
    setError(undefined);
    if (kind === "test") setTest(undefined);
    setOperation(kind);
    const input = {
      ...providerInput(draft),
      profileId,
      endpoint,
      authenticationMethod:
        (runtime ? method : selected?.authenticationMethod) || "UniversalAuth",
      credentialSource: source,
      ...(enterCredentials ? { credentials } : {}),
    };
    try {
      if (kind === "test") {
        const result = await send<ConnectionTest>(
          providers + "/test",
          "POST",
          input,
          controller.signal,
        );
        if (!controller.signal.aborted) setTest({ snapshot, result });
      } else {
        await send(
          providers + (draft.id ? "/" + draft.id : ""),
          draft.id ? "PUT" : "POST",
          input,
          controller.signal,
        );
        if (!controller.signal.aborted) {
          setCredentials(emptyCredentials);
          onSaved();
        }
      }
    } catch (failure) {
      if (!controller.signal.aborted) {
        setError({
          kind,
          message:
            failure instanceof APIError && failure.code
              ? failure.message
              : "Core could not complete the request. Check the connection and try again.",
          diagnostics:
            failure instanceof APIError
              ? failure.fields.networkPolicy
              : undefined,
          blocked:
            failure instanceof APIError &&
            failure.code === "SecretBindingDenied"
              ? failure.fields.blockedEnvironmentIds
              : undefined,
        });
      }
    } finally {
      pending.current = null;
      if (!controller.signal.aborted) setOperation(undefined);
    }
  }

  const failedTest =
    !error && tested && verificationState(tested.result) === "Failed"
      ? tested
      : undefined;
  const blocked = error?.blocked ?? failedTest?.blockedEnvironmentIds;
  const allowedProjects = selected?.allowedProjects ?? [];

  const unavailable = inventory.filter(
    (profile) =>
      !profile.usable &&
      (profile.id === draft.profileId ||
        !profile.id ||
        !!profile.direct === direct),
  );
  const directMethods = runtime
    ? Object.keys(methods)
    : Array.from(
        new Set(
          directProfiles.map((p) => p.authenticationMethod || "UniversalAuth"),
        ),
      );
  function secretField(label: string, key: keyof typeof credentials) {
    return (
      <FormField label={label} key={key}>
        <PasswordInput
          data-dialog-transient
          disabled={!registrationAvailable}
          autoComplete="new-password"
          required
          value={credentials[key]}
          onChange={(event) => {
            setCredentials({ ...credentials, [key]: event.target.value });
            resetTest();
          }}
        />
      </FormField>
    );
  }
  return (
    <Dialog
      open={!suspended}
      onOpenChange={(open) => {
        if (!open) cancel();
      }}
    >
      <DialogContent
        className={
          focusedReplacement
            ? "secret-replacement-dialog"
            : "secret-provider-dialog"
        }
        size={focusedReplacement ? undefined : "lg"}
        dismissDirty={false}
        dismissLocked={busy}
      >
        <DialogHeader>
          <DialogTitle>
            {focusedReplacement
              ? "Replace credentials"
              : draft.id
                ? "Edit secret provider"
                : "Add secret provider"}
          </DialogTitle>
          <DialogDescription>
            {focusedReplacement
              ? `Update authentication credentials for ${draft.name}.`
              : "Connect Infisical for authenticated health checks."}
          </DialogDescription>
        </DialogHeader>
        <form ref={form} onSubmit={(event) => void submit("save", event)}>
          <DialogBody className="secret-editor-body">
            {focusedReplacement ? (
              <fieldset className="secret-editor-fields" disabled={busy}>
                <dl className="secret-profile-scope">
                  <div>
                    <dt>Provider</dt>
                    <dd>{draft.name}</dd>
                  </div>
                  <div>
                    <dt>Authentication</dt>
                    <dd>{methods[method as keyof typeof methods]}</dd>
                  </div>
                  <div>
                    <dt>Authorized destination</dt>
                    <dd>{endpoint}</dd>
                  </div>
                </dl>
                <p className="secret-notice">
                  Existing credentials remain active until the replacement is
                  successfully validated and saved.
                </p>
                <p className="admin-secondary">
                  After replacement, reapprove affected secret references and
                  update their health check bindings.
                </p>
                {method === "TokenAuth" ? (
                  secretField("Access token", "accessToken")
                ) : (
                  <>
                    {secretField("Client ID", "clientId")}
                    {secretField("Client secret", "clientSecret")}
                  </>
                )}
                {method === "TokenAuth" && (
                  <p className="admin-secondary">
                    This test checks HTTPS connectivity. Verify token access
                    with an approved secret reference after saving.
                  </p>
                )}
              </fieldset>
            ) : (
              <fieldset className="secret-editor-fields" disabled={busy}>
                <div className="secret-provider-identity">
                  <InfisicalMark />
                  <div className="secret-name">
                    <strong>Infisical</strong>
                    <small>Cloud &amp; self-hosted secret management</small>
                  </div>
                  <label className="secret-inline secret-enabled">
                    <Switch
                      checked={draft.enabled}
                      onCheckedChange={(enabled) => change({ enabled })}
                    />{" "}
                    {draft.enabled ? "Enabled" : "Disabled"}
                  </label>
                </div>
                <div className="secret-editor-columns">
                  <section className="secret-section">
                    <h3>
                      <Server size={16} aria-hidden="true" /> Connection
                    </h3>
                    <Field
                      label="Display name"
                      required
                      value={draft.name}
                      maxLength={100}
                      set={(name) => change({ name })}
                    />
                    {runtime ? (
                      <FormField
                        label="Infisical server URL"
                        error={
                          draft.endpoint && !validOrigin
                            ? "Enter an HTTPS origin with a hostname and optional port."
                            : undefined
                        }
                        hint="The HTTPS origin must match a Secret provider HTTPS Allow rule for this environment."
                      >
                        <Input
                          required
                          type="url"
                          value={draft.endpoint}
                          placeholder="https://app.infisical.com"
                          onChange={(event) =>
                            change({ endpoint: event.target.value })
                          }
                        />
                      </FormField>
                    ) : direct ? (
                      <Choice
                        label="Provider URL"
                        required
                        placeholder="Select an authorized HTTPS origin"
                        value={selected?.id ?? ""}
                        choices={candidates.map((p) => ({
                          value: p.id,
                          label: candidates.some(
                            (other) =>
                              other.id !== p.id &&
                              other.endpoint === p.endpoint,
                          )
                            ? `${p.endpoint} · ${p.name}`
                            : p.endpoint,
                        }))}
                        set={(profileId) =>
                          resetCredentialSelection({ profileId })
                        }
                      />
                    ) : (
                      <FormField
                        label="Provider URL"
                        hint="Inherited from the deployment authentication profile."
                      >
                        <Input
                          value={selected?.endpoint ?? ""}
                          placeholder="Select an authorized connection"
                          readOnly
                        />
                      </FormField>
                    )}
                    {allowedProjects.length ? (
                      <Choice
                        label="Infisical project ID"
                        required
                        placeholder="Select a project"
                        value={draft.projectId}
                        choices={toOptions(allowedProjects)}
                        set={(projectId) => change({ projectId })}
                      />
                    ) : (
                      <Field
                        label="Infisical project ID"
                        required
                        value={draft.projectId}
                        set={(projectId) => change({ projectId })}
                      />
                    )}
                    <Field
                      label="Description"
                      placeholder="Optional"
                      value={draft.description}
                      maxLength={500}
                      set={(description) => change({ description })}
                    />
                  </section>
                  <section className="secret-section">
                    <h3>
                      <KeyRound size={16} aria-hidden="true" /> Authentication
                    </h3>
                    {(registrationAvailable || direct) &&
                    (profiles.length > 0 ||
                      inventory.some((p) => !p.direct) ||
                      !direct) ? (
                      <Choice
                        label="Credential source"
                        value={source}
                        required
                        choices={[
                          {
                            value: "Direct",
                            label: "Configure credentials",
                            disabled: !registrationAvailable && !direct,
                          },
                          {
                            value: "Deployment",
                            label: "Use deployment credentials",
                          },
                        ]}
                        set={(value) => {
                          if (value !== "Direct" && value !== "Deployment")
                            return;
                          setSource(value);
                          setMethod("");
                          resetCredentialSelection({
                            authenticationMethod: undefined,
                          });
                        }}
                      />
                    ) : (
                      <FormField label="Credential source">
                        <Input
                          readOnly
                          value={
                            direct
                              ? "Configure credentials"
                              : "Deployment credentials"
                          }
                        />
                      </FormField>
                    )}

                    {!registrationAvailable && (
                      <p className="admin-secondary">
                        {registrationExplanation ??
                          "Direct configuration requires an authorized connection, encrypted custody, and trusted HTTPS at Core."}
                      </p>
                    )}
                    {direct && directMethods.length > 1 ? (
                      <Choice
                        label="Authentication method"
                        value={method}
                        required
                        choices={directMethods.map((value) => ({
                          value,
                          label:
                            methods[value as keyof typeof methods] ?? value,
                        }))}
                        set={(value) => {
                          setMethod(value);
                          if (runtime) {
                            setCredentials(emptyCredentials);
                            resetTest();
                          } else resetCredentialSelection();
                        }}
                      />
                    ) : (
                      <FormField label="Authentication method">
                        <Input
                          readOnly
                          value={
                            methods[
                              (direct
                                ? method
                                : (selected?.authenticationMethod ??
                                  "UniversalAuth")) as keyof typeof methods
                            ] ?? ""
                          }
                        />
                      </FormField>
                    )}
                    {!direct && (
                      <Choice
                        label="Deployment authentication profile"
                        placeholder={
                          loading
                            ? "Loading credentials..."
                            : candidates.length
                              ? "Select an authorized connection"
                              : "No credentials available"
                        }
                        disabled={!candidates.length}
                        required
                        value={selected?.id ?? ""}
                        choices={candidates.map((p) => ({
                          value: p.id,
                          label: p.name,
                        }))}
                        set={(id) =>
                          resetCredentialSelection({ profileId: id })
                        }
                      />
                    )}
                    {profileError && (
                      <Alert title="Credentials unavailable" tone="danger">
                        {profileError}
                      </Alert>
                    )}
                    {!runtime &&
                      !loading &&
                      (!candidates.length ||
                        (unavailable.length > 0 && !selected)) &&
                      !profileError && (
                        <div className="secret-notice">
                          <ShieldAlert size={16} aria-hidden="true" />
                          <div>
                            <strong>
                              {candidates.length
                                ? "Some deployment credentials are unavailable"
                                : "No authentication profiles available"}
                            </strong>
                            {!unavailable.length && (
                              <p>
                                {direct
                                  ? "Direct registration is unavailable under the current credential policy."
                                  : "Choose Configure credentials or review optional deployment profiles."}
                              </p>
                            )}
                            {unavailable.map((profile, index) => (
                              <p key={profile.id || index}>
                                {profile.id ? profile.name + " · " : ""}
                                {profileReason(profile) || profile.status}
                              </p>
                            ))}
                            <Button variant="link" onClick={onGuide}>
                              View setup instructions
                            </Button>
                          </div>
                        </div>
                      )}
                    {direct && canReuse && !enterCredentials && (
                      <div className="secret-notice secret-stored-credentials">
                        <LockKeyhole size={16} aria-hidden="true" />
                        <div>
                          <strong>Stored credentials</strong>
                          <dl className="secret-profile-scope">
                            {(method === "TokenAuth"
                              ? ["Access token"]
                              : ["Client ID", "Client secret"]
                            ).map((label) => (
                              <div key={label}>
                                <dt>{label}</dt>
                                <dd>Configured</dd>
                              </div>
                            ))}
                            {initial.credentialsUpdatedAt && (
                              <div>
                                <dt>Last updated</dt>
                                <dd>{date(initial.credentialsUpdatedAt)}</dd>
                              </div>
                            )}
                          </dl>
                          <Button
                            variant="secondary"
                            size="sm"
                            disabled={!registrationAvailable}
                            onClick={() => {
                              setReplacement(!replacement);
                              setCredentials(emptyCredentials);
                              resetTest();
                            }}
                          >
                            Replace credentials
                          </Button>
                        </div>
                      </div>
                    )}
                    {(runtime || selected) &&
                      enterCredentials &&
                      method === "TokenAuth" && (
                        <p className="admin-secondary">
                          Connection testing checks HTTPS connectivity. Verify
                          token access with an approved secret reference after
                          saving.
                        </p>
                      )}
                    {(runtime || selected) &&
                      enterCredentials &&
                      registrationAvailable &&
                      (method === "TokenAuth" ? (
                        secretField("Access token", "accessToken")
                      ) : (
                        <>
                          {secretField("Client ID", "clientId")}
                          {secretField("Client secret", "clientSecret")}
                        </>
                      ))}
                    <p className="secret-inline admin-secondary">
                      <ShieldCheck size={16} aria-hidden="true" />
                      {direct
                        ? "Credentials are encrypted at rest and cannot be retrieved after saving."
                        : "Retrieved service secrets are never stored in Alauda."}
                    </p>
                  </section>
                </div>
                <section
                  className="secret-section secret-editor-scope"
                  aria-label="Environment mappings"
                >
                  <div className="secret-scope-heading">
                    <div>
                      <h3>Environment mappings</h3>
                      <p className="admin-secondary">
                        Associate Alauda environments with their corresponding
                        Infisical environments.
                      </p>
                    </div>
                    <Button
                      variant="secondary"
                      size="sm"
                      disabled={mappings.length >= scopedEnvironments.length}
                      onClick={() =>
                        change({
                          environmentMappings: [
                            ...mappings,
                            { environmentId: "", providerEnvironment: "" },
                          ],
                        })
                      }
                    >
                      <Plus size={15} /> Add mapping
                    </Button>
                  </div>
                  {mappings.length === 0 && (
                    <p className="secret-mapping-empty">
                      No environments mapped.
                    </p>
                  )}
                  {mappings.length > 0 && (
                    <table
                      className="secret-mapping-table"
                      aria-label="Provider environment mappings"
                    >
                      <thead>
                        <tr>
                          <th>Alauda environment</th>
                          <th aria-label="maps to" />
                          <th>Infisical environment</th>
                          <th aria-label="Actions" />
                        </tr>
                      </thead>
                      <tbody>
                        {mappings.map((row, index) => (
                          <tr className="secret-mapping-row" key={index}>
                            <td>
                              <Choice
                                label="Alauda environment"
                                required
                                placeholder="Select environment"
                                value={row.environmentId}
                                choices={scopedEnvironments
                                  .filter(
                                    (e) =>
                                      !mappings.some(
                                        (m, i) =>
                                          i !== index &&
                                          m.environmentId === e.id,
                                      ),
                                  )
                                  .map((e) => ({ value: e.id, label: e.name }))}
                                set={(environmentId) =>
                                  updateMapping(index, { environmentId })
                                }
                              />
                            </td>
                            <td className="mapping-arrow-cell">
                              <ArrowRight
                                size={15}
                                aria-hidden="true"
                                className="mapping-arrow"
                              />
                            </td>
                            <td>
                              <Field
                                label="Infisical environment"
                                required
                                value={row.providerEnvironment}
                                placeholder="e.g. dev"
                                set={(providerEnvironment) =>
                                  updateMapping(index, { providerEnvironment })
                                }
                              />
                              {mappingError(row, index) && (
                                <small className="secret-mapping-error">
                                  {mappingError(row, index)}
                                </small>
                              )}
                            </td>
                            <td className="mapping-action">
                              <Button
                                variant="ghost"
                                size="sm"
                                aria-label={`Remove mapping ${index + 1}`}
                                title="Remove mapping"
                                onClick={() =>
                                  change({
                                    environmentMappings: mappings.filter(
                                      (_, i) => i !== index,
                                    ),
                                  })
                                }
                              >
                                <Trash2 size={16} />
                              </Button>
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  )}
                  <small className="admin-secondary">
                    Only explicitly mapped environments can use this provider.
                  </small>
                </section>
                <details className="secret-advanced">
                  <summary>
                    <Settings2 size={15} aria-hidden="true" /> Advanced settings
                  </summary>
                  {selected && (
                    <section className="secret-section">
                      <h3>Deployment access restrictions</h3>
                      <ProfileScope profile={selected} />
                    </section>
                  )}
                  <div className="secret-form-grid">
                    <FormField
                      label="Request timeout (seconds)"
                      error={
                        Number.isInteger(draft.timeoutSeconds) &&
                        draft.timeoutSeconds >= 1 &&
                        draft.timeoutSeconds <= 30
                          ? undefined
                          : "Enter a whole number from 1 to 30."
                      }
                    >
                      <Input
                        type="number"
                        min={1}
                        max={30}
                        value={draft.timeoutSeconds}
                        onChange={(e) =>
                          change({ timeoutSeconds: Number(e.target.value) })
                        }
                      />
                    </FormField>
                    <FormField
                      label="Maximum retries"
                      error={
                        Number.isInteger(draft.maxRetries) &&
                        draft.maxRetries >= 0 &&
                        draft.maxRetries <= 2
                          ? undefined
                          : "Enter a whole number from 0 to 2."
                      }
                    >
                      <Input
                        type="number"
                        min={0}
                        max={2}
                        value={draft.maxRetries}
                        onChange={(e) =>
                          change({ maxRetries: Number(e.target.value) })
                        }
                      />
                    </FormField>
                  </div>
                </details>
              </fieldset>
            )}
            {tested && !failedTest && !error && (
              <details>
                <summary>Verification details</summary>
                <ConnectionDetails result={tested} />
              </details>
            )}
          </DialogBody>
          {blocked?.length && endpoint ? (
            <ProviderPolicyFeedback
              blocked={blocked}
              environments={environments}
              endpoint={endpoint}
              runtime={runtime}
              diagnostics={
                error?.diagnostics ??
                failedTest?.policyDiagnostics?.map(
                  (d) =>
                    `${environments.find((e) => e.id === d.environmentId)?.name ?? d.environmentId}: ${d.reasonCode}. ${d.message} ${d.configurationProperty ?? ""} ${d.matchedRuleId ?? ""} ${d.resolvedAddress ? `Resolved: ${d.resolvedAddress}.` : ""} ${d.policyVersion ? `Policy revision ${d.policyVersion}.` : ""}`,
                )
              }
            />
          ) : error || failedTest ? (
            <DialogFeedback
              title={
                error?.kind === "save"
                  ? "Unable to save provider"
                  : failedTest?.stages?.some(
                        (stage) =>
                          stage.name === "Security policy" &&
                          stage.status === "Blocked",
                      )
                    ? "Connection blocked by network policy"
                    : "Connection test failed"
              }
              message={error?.message ?? failedTest?.recommendedAction}
              details={failedTest && <ConnectionDetails result={failedTest} />}
            />
          ) : null}
          <DialogFooter className="secret-provider-footer">
            <span role="status" className="secret-name">
              <State
                value={
                  operation === "test"
                    ? "Testing"
                    : error?.kind === "test"
                      ? "Failed"
                      : tested
                        ? verificationState(tested.result)
                        : savedVerification
                }
              />
              {tested?.result === "Passed" && (
                <small>
                  Machine identity authenticated. Environment and secret access
                  are verified separately.
                </small>
              )}
              {!!draft.id && !!initial.referenceCount && (
                <small>
                  Saving requires reapproval of dependent references and
                  bindings.
                </small>
              )}
            </span>
            <div className="secret-actions">
              <DialogCancel onClick={cancel} disabled={busy}>
                Cancel
              </DialogCancel>
              <Button
                variant="secondary"
                disabled={
                  !valid || busy || (!draft.enabled && !enterCredentials)
                }
                loading={operation === "test"}
                onClick={() => void submit("test")}
              >
                {focusedReplacement ? "Test credentials" : "Test connection"}
              </Button>
              <Button
                variant="primary"
                type="submit"
                disabled={!valid || busy}
                loading={operation === "save"}
              >
                {focusedReplacement
                  ? "Replace credentials"
                  : draft.id
                    ? "Save changes"
                    : "Add provider"}
              </Button>
            </div>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
