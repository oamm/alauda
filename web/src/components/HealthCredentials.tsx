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
    groupCount?: number;
    enabledReferenceCount?: number;
  }>();
  useEffect(() => {
    if (!query) return;
    const abort = new AbortController();
    send<{
      items: Choice[];
      groupCount?: number;
      enabledReferenceCount?: number;
    }>(url + "/choices", "POST", JSON.parse(query), abort.signal).then(
      (r) => {
        if (!abort.signal.aborted) setResult({ query, ...r });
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
      (c.groupId || "") === groupId &&
      c.id === selection.credentialId &&
      c.revision === selection.credentialRevision,
  );
  const groupContext = choices.find(
    (c) => c.groupId === groupId && c.role === "credential",
  );
  const users = choices.filter(
    (c) =>
      c.role === "username" &&
      (c.groupId || "") === (groupContext?.groupId || current?.groupId || "") &&
      c.operation === (groupContext?.operation || current?.operation) &&
      c.destination.database ===
        (groupContext || current)?.destination.database,
  );
  useEffect(() => {
    if (
      !active ||
      result?.query !== query ||
      result.error ||
      !selection.usernameId
    )
      return;
    if (
      current &&
      !users.some(
        (c) =>
          c.id === selection.usernameId &&
          c.revision === selection.usernameRevision,
      )
    )
      setOverride({ ...selection, usernameId: "", usernameRevision: "" });
  }, [active, query, result, current, users, selection]);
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
      ...selection,
      [role + "Id"]: id,
      [role + "Revision"]: c?.revision ?? "",
    });
  };
  async function persist(id: string, mode: string, wasExternal: boolean) {
    if (mode !== "ExternalSecretProvider" && !wasExternal) return;
    if (mode === "ExternalSecretProvider" && !valid)
      throw new Error(
        "Select eligible references for the current group and operation.",
      );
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
    groupContext,
    current,
    users,
    valid,
    persist,
    stale: saved.data?.stale,
    error: result?.query === query ? result.error : undefined,
    emptyMessage:
      result?.query === query && result.groupCount === 0
        ? "No secret groups configured. Create a group in Secret Groups."
        : result?.query === query && result.enabledReferenceCount === 0
          ? "No enabled group references. Enable a group and its references."
          : "No eligible enabled references. Check group and provider state, environment mappings and execution authorization.",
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
  const [legacy, setLegacy] = useState(false);
  const legacyMode = legacy || (!!binding.current && !binding.current.groupId);
  const available = binding.choices.filter(
    (c) =>
      c.role === "credential" &&
      (legacyMode
        ? !c.groupId
        : !!binding.groupId && c.groupId === binding.groupId),
  );
  const groups = [
    ...new Map(
      binding.choices
        .filter((c) => c.role === "credential" && c.groupId)
        .map((c) => [c.groupId!, c.groupName! + " \u00b7 " + c.provider]),
    ).entries(),
  ];
  return (
    <section className="health-form-section" aria-label="Authentication">
      <h3>Authentication</h3>
      <FormField label="Authentication mode">
        <Select
          value={
            mode === "ExternalSecretProvider" && legacyMode ? "Legacy" : mode
          }
          disabled={disabled}
          onChange={(e) => {
            setLegacy(e.target.value === "Legacy");
            binding.selectGroup("");
            change(
              e.target.value === "Legacy"
                ? "ExternalSecretProvider"
                : e.target.value,
            );
          }}
        >
          <option value="None">None</option>
          <option value="ExternalSecretProvider" disabled={!operational}>
            Secret group
          </option>
          <option value="Legacy" disabled={!operational}>
            Legacy credential approval
          </option>
        </Select>
      </FormField>
      {mode === "ExternalSecretProvider" && operational ? (
        <>
          {!legacyMode && (
            <FormField label="Secret group (required)">
              <Select
                disabled={disabled || binding.loading}
                value={binding.groupId}
                onChange={(e) => binding.selectGroup(e.target.value)}
              >
                <option value="">Select a secret group</option>
                {groups.map(([id, name]) => (
                  <option key={id} value={id}>
                    {name}
                  </option>
                ))}
              </Select>
            </FormField>
          )}
          <FormField
            label={
              (binding.groupContext || binding.current)?.operation ===
              "HttpsBearer"
                ? "Bearer token"
                : (binding.groupContext || binding.current)?.operation ===
                    "HttpsApiKey"
                  ? "API key"
                  : "Password / credential (required)"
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
              (binding.groupContext || binding.current)?.operation ?? "",
            )) && (
            <FormField
              label={
                ["HttpsBasic", "PostgresSelectOne"].includes(
                  (binding.groupContext || binding.current)?.operation ?? "",
                )
                  ? "Username (required)"
                  : "Username (optional)"
              }
            >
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
                  ? binding.emptyMessage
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
          {binding.groupContext && (
            <p className="health-form-description" role="status">
              {binding.groupContext.groupName} {"\u00b7"}{" "}
              {binding.groupContext.provider}
              <br />
              {context?.environment ??
                binding.groupContext.destination.environmentId}{" "}
              {"\u2192"} {binding.groupContext.providerEnvironment}
              {" \u00b7 "}
              {available.length} enabled references
            </p>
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
