import { ShieldCheck, ShieldAlert, KeyRound } from "lucide-react";
import { useEffect, useRef, useState, type FormEvent } from "react";
import {
  Choice,
  date,
  errorText,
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
  DialogFooter,
  DialogHeader,
  DialogTitle,
  FormField,
  Input,
  Switch,
} from "./ui";

export const providers = settingsURL + "/secret-providers";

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
};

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
      return "Connected";
    case "SecretProviderDisabled":
      return "Disabled";
    case "ProviderAuthenticationNotVerified":
      return "Not verified";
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

const emptyCredentials = { clientId: "", clientSecret: "", accessToken: "" };
const methods = { UniversalAuth: "Universal Auth", TokenAuth: "Token Auth" };
const toOptions = (values: string[]) =>
  values.map((value) => ({ value, label: value }));

export function providerHosting(endpoint: string) {
  return [
    "https://app.infisical.com",
    "https://us.infisical.com",
    "https://eu.infisical.com",
  ].includes(endpoint)
    ? "Cloud"
    : "Self-hosted";
}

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
}) {
  const [draft, setDraft] = useState(initial);
  const [sourceOverride, setSource] = useState<Provider["credentialSource"]>();
  const source =
    sourceOverride ??
    initial.credentialSource ??
    (initial.id || !directProfiles.length ? "Deployment" : "Direct");
  const [methodOverride, setMethod] = useState("");
  const method =
    methodOverride ||
    draft.authenticationMethod ||
    directProfiles[0]?.authenticationMethod ||
    "UniversalAuth";
  const [hostingOverride, setHosting] = useState("");
  const hosting =
    hostingOverride ||
    providerHosting(
      initial.endpoint ||
        directProfiles.find((p) => p.authenticationMethod === method)
          ?.endpoint ||
        "",
    );
  const [credentials, setCredentials] = useState(emptyCredentials);
  const [replacement, setReplacement] = useState(false);
  const [error, setError] = useState("");
  const [test, setTest] = useState<{
    snapshot: string;
    result: ConnectionTest;
  }>();
  const [operation, setOperation] = useState<"test" | "save">();
  const pending = useRef<AbortController | null>(null);
  const form = useRef<HTMLFormElement>(null);
  useEffect(() => () => pending.current?.abort(), []);

  const direct = source === "Direct";
  const candidates = direct
    ? directProfiles.filter(
        (p) =>
          p.authenticationMethod === method &&
          providerHosting(p.endpoint) === hosting,
      )
    : profiles;
  const selected =
    candidates.find((p) => p.id === draft.profileId) ??
    (direct && !draft.profileId && candidates.length === 1
      ? candidates[0]
      : undefined);
  const permittedPath =
    !selected?.allowedSecretPaths?.length ||
    selected.allowedSecretPaths.some(
      (root) =>
        root === "/" ||
        draft.pathScope === root ||
        draft.pathScope.startsWith(root + "/"),
    );
  const canReuse =
    !!initial.id &&
    initial.credentialSource === "Direct" &&
    selected?.id === initial.profileId &&
    selected.endpoint === initial.endpoint &&
    method === initial.authenticationMethod &&
    draft.environmentId === initial.environmentId &&
    draft.providerEnvironment === initial.providerEnvironment &&
    draft.projectId === initial.projectId &&
    draft.pathScope === initial.pathScope;
  const enterCredentials = direct && (!canReuse || replacement);
  const valid =
    !!selected &&
    permittedPath &&
    !profileError &&
    !loading &&
    (!enterCredentials ||
      (method === "TokenAuth"
        ? !!credentials.accessToken
        : !!credentials.clientId && !!credentials.clientSecret));
  const snapshot = JSON.stringify([
    draft,
    source,
    selected?.id,
    selected?.endpoint,
    selected?.authenticationMethod,
  ]);
  const tested = test?.snapshot === snapshot ? test.result : undefined;
  const busy = !!operation;
  function resetTest() {
    setTest(undefined);
    setError("");
  }
  function change(patch: Partial<Provider>) {
    setDraft((current) => ({ ...current, ...patch }));
    resetTest();
  }
  function resetCredentialSelection(patch: Partial<Provider> = {}) {
    setCredentials(emptyCredentials);
    setReplacement(false);
    change({
      profileId: "",
      endpoint: "",
      environmentId: "",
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
  async function submit(kind: "test" | "save", event?: FormEvent) {
    event?.preventDefault();
    if (
      pending.current ||
      !selected ||
      !valid ||
      !form.current?.reportValidity()
    )
      return;
    const controller = new AbortController();
    pending.current = controller;
    resetTest();
    setOperation(kind);
    const input = {
      ...draft,
      profileId: selected.id,
      endpoint: selected.endpoint,
      authenticationMethod: selected.authenticationMethod || "UniversalAuth",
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
        setError(
          direct
            ? "Unable to apply this connection. Review the authorized origin, scope, and credential configuration."
            : errorText(failure),
        );
      }
    } finally {
      pending.current = null;
      if (!controller.signal.aborted) setOperation(undefined);
    }
  }

  const scopedEnvironments = environments.filter(
    (e) =>
      !selected?.allowedEnvironments?.length ||
      selected.allowedEnvironments.includes(e.id),
  );
  const allowedProjects = selected?.allowedProjects ?? [];
  const allowedEnvironments = selected?.allowedProviderEnvironments ?? [];
  const unavailable = inventory.filter(
    (profile) =>
      !profile.usable &&
      (profile.id === draft.profileId ||
        !profile.id ||
        !!profile.direct === direct),
  );
  const directMethods = Array.from(
    new Set(
      directProfiles.map((p) => p.authenticationMethod || "UniversalAuth"),
    ),
  );
  function secretField(label: string, key: keyof typeof credentials) {
    return (
      <FormField label={label}>
        <Input
          type="password"
          data-dialog-transient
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
      open
      onOpenChange={(open) => {
        if (!open) close();
      }}
    >
      <DialogContent
        className="secret-provider-dialog"
        size="lg"
        dismissDirty={draft !== initial || credentials !== emptyCredentials}
        dismissLocked={busy}
      >
        <DialogHeader>
          <DialogTitle>
            {draft.id ? "Edit secret provider" : "Add secret provider"}
          </DialogTitle>
          <DialogDescription>
            Connect Infisical for authenticated health checks.
          </DialogDescription>
        </DialogHeader>
        <form ref={form} onSubmit={(event) => void submit("save", event)}>
          <DialogBody className="secret-editor-body">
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
                  Enabled
                </label>
              </div>
              <div className="secret-editor-columns">
                <section className="secret-section">
                  <h3>General information</h3>
                  <Field
                    label="Display name"
                    required
                    value={draft.name}
                    maxLength={100}
                    set={(name) => change({ name })}
                  />
                  <Field
                    label="Description"
                    placeholder="Optional"
                    value={draft.description}
                    maxLength={500}
                    set={(description) => change({ description })}
                  />
                  {direct ? (
                    <Choice
                      label="Hosting"
                      value={hosting}
                      required
                      choices={toOptions(
                        Array.from(
                          new Set(
                            directProfiles
                              .filter((p) => p.authenticationMethod === method)
                              .map((p) => providerHosting(p.endpoint)),
                          ),
                        ),
                      )}
                      set={(value) => {
                        setHosting(value);
                        resetCredentialSelection();
                      }}
                    />
                  ) : (
                    <FormField label="Hosting">
                      <Input
                        readOnly
                        value={
                          selected ? providerHosting(selected.endpoint) : ""
                        }
                      />
                    </FormField>
                  )}
                  <FormField
                    label="Provider URL"
                    hint={
                      direct
                        ? "Restricted to HTTPS origins authorized by your deployment."
                        : "Inherited from the deployment authentication profile."
                    }
                  >
                    <Input
                      value={selected?.endpoint ?? ""}
                      placeholder="Select an authorized connection"
                      readOnly
                    />
                  </FormField>
                </section>
                <section className="secret-section">
                  <h3>
                    <KeyRound size={16} aria-hidden="true" /> Authentication
                  </h3>
                  <Choice
                    label="Credential source"
                    value={source}
                    required
                    choices={[
                      ...(directProfiles.length || direct
                        ? [{ value: "Direct", label: "Configure credentials" }]
                        : []),
                      {
                        value: "Deployment",
                        label: "Use deployment credentials",
                      },
                    ]}
                    set={(value) => {
                      if (value !== "Direct" && value !== "Deployment") return;
                      setSource(value);
                      setMethod("");
                      setHosting("");
                      resetCredentialSelection({
                        authenticationMethod: undefined,
                      });
                    }}
                  />
                  {!directProfiles.length && (
                    <p className="admin-secondary">
                      Direct configuration requires an authorized connection,
                      encrypted custody, and trusted HTTPS at Core.
                    </p>
                  )}
                  {direct && directMethods.length ? (
                    <Choice
                      label="Authentication method"
                      value={method}
                      required
                      choices={directMethods.map((value) => ({
                        value,
                        label: methods[value as keyof typeof methods] ?? value,
                      }))}
                      set={(value) => {
                        setMethod(value);
                        setHosting("");
                        resetCredentialSelection();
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
                  <Choice
                    label={
                      direct
                        ? "Authorized Infisical connection"
                        : "Deployment authentication profile"
                    }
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
                    set={(id) => resetCredentialSelection({ profileId: id })}
                  />
                  {profileError && (
                    <Alert title="Credentials unavailable" tone="danger">
                      {profileError}
                    </Alert>
                  )}
                  {!loading &&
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
                              Authorize an Infisical connection in your Alauda
                              Core deployment before registering this provider.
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
                  {selected && (
                    <details>
                      <summary>Deployment access restrictions</summary>
                      <ProfileScope profile={selected} />
                    </details>
                  )}
                  {direct && selected && canReuse && (
                    <div className="secret-inline">
                      <small className="admin-secondary">
                        Credentials configured
                      </small>
                      <Button
                        variant="link"
                        onClick={() => {
                          setReplacement(!replacement);
                          setCredentials(emptyCredentials);
                          resetTest();
                        }}
                      >
                        {replacement
                          ? "Cancel replacement"
                          : "Replace credentials"}
                      </Button>
                    </div>
                  )}
                  {selected &&
                    enterCredentials &&
                    (method === "TokenAuth" ? (
                      secretField("Access token", "accessToken")
                    ) : (
                      <>
                        {secretField("Client ID", "clientId")}
                        {secretField("Client secret", "clientSecret")}
                      </>
                    ))}
                </section>
              </div>
              <section className="secret-section secret-editor-scope">
                <div className="secret-scope-heading">
                  <h3>
                    <ShieldCheck size={16} aria-hidden="true" /> Access scope
                  </h3>
                  <small className="admin-secondary">
                    Execution scope · Alauda Core
                  </small>
                </div>
                <div className="secret-form-grid">
                  <Choice
                    label="Alauda environment"
                    required
                    placeholder="Select registry environment"
                    value={draft.environmentId}
                    choices={scopedEnvironments.map((e) => ({
                      value: e.id,
                      label: e.name,
                    }))}
                    set={(environmentId) => change({ environmentId })}
                  />
                  {allowedEnvironments.length ? (
                    <Choice
                      label="Infisical environment"
                      required
                      placeholder="Select a secret environment"
                      value={draft.providerEnvironment ?? ""}
                      choices={toOptions(allowedEnvironments)}
                      set={(providerEnvironment) =>
                        change({ providerEnvironment })
                      }
                    />
                  ) : (
                    <Field
                      label="Infisical environment"
                      value={draft.providerEnvironment ?? ""}
                      placeholder="Example: dev"
                      set={(providerEnvironment) =>
                        change({ providerEnvironment })
                      }
                    />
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
                  <FormField
                    label="Allowed secret path"
                    hint={
                      draft.pathScope === "/"
                        ? "The root path allows every folder in this project and environment."
                        : "Choose the narrowest folder containing the required secrets."
                    }
                    error={
                      permittedPath || !draft.pathScope
                        ? undefined
                        : "Enter a path within the deployment’s allowed paths."
                    }
                  >
                    <Input
                      required
                      value={draft.pathScope}
                      placeholder="/monitoring"
                      onChange={(e) => change({ pathScope: e.target.value })}
                    />
                  </FormField>
                </div>
              </section>
              <details className="secret-advanced">
                <summary>Advanced settings</summary>
                <div className="secret-form-grid">
                  <FormField label="Request timeout (seconds)">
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
                  <FormField label="Maximum retries">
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
            {error && (
              <Alert
                title="Provider configuration could not be applied"
                tone="danger"
              >
                {error}
              </Alert>
            )}
            {tested && <ConnectionDetails result={tested} />}
            <p className="secret-inline admin-secondary">
              <ShieldCheck size={16} aria-hidden="true" />
              {direct
                ? "Infisical identity credentials are encrypted at rest. Retrieved service secrets are never stored."
                : "Retrieved service secrets are never stored in Alauda."}
            </p>
          </DialogBody>
          <DialogFooter className="secret-provider-footer">
            <span role="status">
              <State
                value={
                  operation === "test"
                    ? "Testing"
                    : tested
                      ? connectionState(tested.result)
                      : "Not verified"
                }
              />
            </span>
            <div className="secret-actions">
              <DialogCancel onClick={close} disabled={busy}>
                Cancel
              </DialogCancel>
              <Button
                variant="secondary"
                disabled={!valid || busy || !draft.enabled}
                loading={operation === "test"}
                onClick={() => void submit("test")}
              >
                Test connection
              </Button>
              <Button
                variant="primary"
                type="submit"
                disabled={!valid || busy}
                loading={operation === "save"}
              >
                Save provider
              </Button>
            </div>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
