import { useEffect, useState } from "react";
import { restRequest } from "../api";
import { FormField, Select } from "./ui";
import { errorText, send, settingsURL, useAdminData } from "./AdministrationUI";
type Selection = {
  credentialId: string;
  credentialRevision: string;
  usernameId: string;
  usernameRevision: string;
};
type Binding = Selection & { revision: string };
type Choice = {
  providerEnvironment?: string;
  groupId?: string;
  groupName?: string;
  id: string;
  revision: string;
  role: string;
  name: string;
  operation: string;
  provider: string;
  destination: {
    database?: string;
    environmentId?: string;
    host?: string;
    port?: number;
    operation?: string;
    executionSource?: string;
    protocol?: string;
  };
};
type BindingState = {
  binding: Binding;
  stale: boolean;
  configurationRevision: string;
  checkUpdatedAt: string;
};
const url = settingsURL + "/secret-bindings";
const empty: Selection = {
  credentialId: "",
  credentialRevision: "",
  usernameId: "",
  usernameRevision: "",
};
export function useCheckCredentials(
  checkId: string,
  input: object,
  active: boolean,
  wasExternal: boolean,
) {
  const saved = useAdminData<BindingState>(
    checkId && (active || wasExternal) ? url + "/" + checkId : "",
  );
  const [override, setOverride] = useState<Selection>();
  const original = saved.data?.binding;
  const selection = override ?? {
    credentialId: original?.credentialId || "",
    credentialRevision: original?.credentialRevision || "",
    usernameId: original?.usernameId || "",
    usernameRevision: original?.usernameRevision || "",
  };
  const query = active ? JSON.stringify(input) : "";
  const [result, setResult] = useState<{
    query: string;
    items: Choice[];
    error?: string;
  }>();
  useEffect(() => {
    if (!query) return;
    const abort = new AbortController();
    send<{ items: Choice[] }>(
      url + "/choices",
      "POST",
      JSON.parse(query),
      abort.signal,
    ).then(
      (r) => {
        if (!abort.signal.aborted) setResult({ query, items: r.items });
      },
      (e) => {
        if (!abort.signal.aborted)
          setResult({ query, items: [], error: errorText(e) });
      },
    );
    return () => abort.abort();
  }, [query]);
  const choices = result?.query === query ? result.items : [];
  const [groupOverride, setGroupOverride] = useState<string>();
  const groupId =
    groupOverride ??
    choices.find(
      (c) => c.role === "credential" && c.id === selection.credentialId,
    )?.groupId ??
    "";
  const current = choices.find(
    (c) =>
      c.role === "credential" &&
      c.id === selection.credentialId &&
      c.revision === selection.credentialRevision,
  );
  const users = choices.filter(
    (c) =>
      c.role === "username" &&
      (c.groupId || "") === (current?.groupId || "") &&
      c.operation === current?.operation &&
      c.destination.database === current.destination.database,
  );
  const valid = Boolean(
    current &&
    (!selection.usernameId ||
      users.some(
        (c) =>
          c.id === selection.usernameId &&
          c.revision === selection.usernameRevision,
      )) &&
    (!["HttpsBasic", "PostgresSelectOne"].includes(current.operation) ||
      selection.usernameId),
  );
  const set = (role: "credential" | "username", id: string) => {
    const c = choices.find((c) => c.id === id && c.role === role);
    setOverride({
      ...(role === "credential"
        ? { ...selection, usernameId: "", usernameRevision: "" }
        : selection),
      [role + "Id"]: id,
      [role + "Revision"]: c?.revision ?? "",
    });
  };
  async function persist(id: string, mode: string, wasExternal: boolean) {
    if (mode !== "ExternalSecretProvider" && !wasExternal) return;
    const state = await restRequest<BindingState>(url + "/" + id);
    if (
      (checkId && !saved.data) ||
      (state.binding.revision || "") !== (saved.data?.binding.revision || "")
    )
      throw new Error(
        "The credential binding changed. Reopen this check to review it.",
      );
    if (mode === "ExternalSecretProvider")
      await send(url + "/" + id, "PUT", {
        ...selection,
        revision: state.binding.revision || "",
        configurationRevision: state.configurationRevision,
        checkUpdatedAt: state.checkUpdatedAt,
      });
    else if (state.binding.revision)
      await send(url + "/" + id, "DELETE", {
        revision: state.binding.revision,
      });
  }
  return {
    selection,
    groupId,
    selectGroup: (id: string) => {
      setGroupOverride(id);
      setOverride({ ...empty });
    },
    dirty:
      !!override &&
      (Object.keys(empty) as (keyof Selection)[]).some(
        (key) => override[key] !== (saved.data?.binding[key] || ""),
      ),
    set,
    choices,
    current,
    users,
    valid,
    persist,
    stale: saved.data?.stale,
    error: result?.query === query ? result.error : undefined,
    loading: active && result?.query !== query,
  };
}
export function CredentialFields({
  binding,
  mode,
  change,
  operational,
  disabled,
  context,
}: {
  binding: ReturnType<typeof useCheckCredentials>;
  mode: string;
  change: (s: string) => void;
  operational: boolean;
  disabled: boolean;
  context?: { service?: string; environment?: string };
}) {
  const available = binding.choices.filter(
    (c) => c.role === "credential" && (c.groupId || "") === binding.groupId,
  );
  const groups = [
    ...new Map(
      binding.choices
        .filter((c) => c.role === "credential" && c.groupId)
        .map((c) => [c.groupId!, c.groupName!]),
    ).entries(),
  ];
  return (
    <section className="health-form-section" aria-label="Authentication">
      <h3>Authentication</h3>
      <FormField label="Authentication mode">
        <Select
          value={mode}
          disabled={disabled}
          onChange={(e) => change(e.target.value)}
        >
          <option value="None">None</option>
          <option value="ExternalSecretProvider" disabled={!operational}>
            Secret group
          </option>
        </Select>
      </FormField>
      {mode === "ExternalSecretProvider" && operational ? (
        <>
          <FormField label="Secret group">
            <Select
              disabled={disabled || binding.loading}
              value={binding.groupId}
              onChange={(e) => binding.selectGroup(e.target.value)}
            >
              <option value="">Select group or legacy approval</option>
              {groups.map(([id, name]) => (
                <option key={id} value={id}>
                  {name}
                </option>
              ))}
            </Select>
          </FormField>
          <FormField
            label={
              binding.current?.operation === "HttpsBearer"
                ? "Bearer token"
                : binding.current?.operation === "HttpsApiKey"
                  ? "API key"
                  : "Password / credential"
            }
          >
            <Select
              disabled={disabled || binding.loading}
              value={
                binding.selection.credentialId && !binding.current
                  ? "stale"
                  : binding.selection.credentialId
              }
              onChange={(e) => binding.set("credential", e.target.value)}
            >
              <option value="">Select a reference</option>
              {binding.selection.credentialId && !binding.current && (
                <option value="stale" disabled>
                  Review previous selection
                </option>
              )}
              {available.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </Select>
          </FormField>
          {(binding.users.length > 0 ||
            binding.selection.usernameId ||
            ["HttpsBasic", "PostgresSelectOne"].includes(
              binding.current?.operation ?? "",
            )) && (
            <FormField label="Username reference">
              <Select
                disabled={disabled}
                value={binding.selection.usernameId}
                onChange={(e) => binding.set("username", e.target.value)}
              >
                <option value="">Select username reference</option>
                {binding.users.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.name}
                  </option>
                ))}
              </Select>
            </FormField>
          )}
          <p className="health-form-description">
            {binding.error ||
              (binding.loading
                ? "Checking approved references…"
                : !available.length
                  ? "No eligible references match this environment, destination and operation. Check group state, provider mappings and verified TLS."
                  : binding.stale
                    ? "The previous approval changed. Review the references and save again."
                    : (binding.current
                        ? binding.current.provider + " · Alauda Core. "
                        : "") +
                      "Credentials are resolved only during execution; saving authorizes only this exact operation.")}
          </p>
          {binding.groupId && !binding.selection.credentialId && (
            <p className="health-form-description" role="status">
              Select references for this group. Changing groups clears the
              previous credential mappings.
            </p>
          )}
          {binding.current && (
            <div className="health-form-wide credential-consumption">
              <h3>Credential consumption</h3>
              <p>
                {context?.environment ??
                  binding.current.destination.environmentId}{" "}
                →{" "}
                {binding.current.providerEnvironment ??
                  "Mapped provider environment"}
              </p>
              <dl>
                <div>
                  <dt>Service</dt>
                  <dd>{context?.service ?? "Registered service"}</dd>
                </div>
                <div>
                  <dt>Environment</dt>
                  <dd>
                    {context?.environment ??
                      binding.current.destination.environmentId}
                  </dd>
                </div>
                <div>
                  <dt>Destination</dt>
                  <dd>
                    {binding.current.destination.host}:
                    {binding.current.destination.port}
                  </dd>
                </div>
                <div>
                  <dt>Operation</dt>
                  <dd>{binding.current.operation}</dd>
                </div>
                <div>
                  <dt>Executor</dt>
                  <dd>Alauda Core</dd>
                </div>
                <div>
                  <dt>Transport</dt>
                  <dd>Verified TLS required</dd>
                </div>
              </dl>
              <p>
                Credentials may only be used for this authorized operation.
                Target, environment or secret location changes require
                reauthorization.
              </p>
            </div>
          )}
          {binding.current && !binding.valid && (
            <p className="health-form-description">
              Review the username mapping for this operation.
            </p>
          )}
        </>
      ) : (
        !operational && (
          <p className="health-form-description">
            This objective runs without retrieving secrets.
          </p>
        )
      )}
    </section>
  );
}
