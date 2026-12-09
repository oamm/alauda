import { useEffect, useState } from "react";
import { restRequest } from "../api";
import { FormField, Select } from "./ui";
import { Choice as OptionChoice, errorText, send, settingsURL, useAdminData } from "./AdministrationUI";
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
  disabled,
  directAvailable,
  externalAvailable,
}: {
  binding: ReturnType<typeof useCheckCredentials>;
  mode: string;
  change: (s: string) => void;
  disabled: boolean;
  directAvailable?: boolean;
  externalAvailable?: boolean;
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
      <FormField label="Credential source">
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
          {(directAvailable || mode === "Direct") && (
            <option value="Direct" disabled={!directAvailable}>
              Direct credentials
            </option>
          )}
          <option value="ExternalSecretProvider" disabled={!externalAvailable}>
            Secret Provider
          </option>
          {legacyMode && binding.current && (
            <option value="Legacy" disabled={!externalAvailable}>
              Existing approved references
            </option>
          )}
        </Select>
      </FormField>
      {mode === "ExternalSecretProvider" ? (
        <>
          {!legacyMode && (
            <OptionChoice
              label="Secret group (required)"
              disabled={disabled || binding.loading}
              value={binding.groupId}
              set={binding.selectGroup}
              placeholder="Select a secret group"
              choices={groups.map(([id, name]) => ({ value: id, label: name }))}
            />
          )}
          <OptionChoice
            label={
              (binding.groupContext || binding.current)?.operation ===
              "HttpsBearer"
                ? "Bearer token"
                : (binding.groupContext || binding.current)?.operation ===
                    "HttpsApiKey"
                  ? "API key"
                  : "Password / credential (required)"
            }
            disabled={disabled || binding.loading}
            placeholder="Select a reference"
            value={
              binding.selection.credentialId && !binding.current
                ? "stale"
                : binding.selection.credentialId
            }
            set={(id) => binding.set("credential", id)}
            choices={[
              ...(binding.selection.credentialId && !binding.current
                ? [
                    {
                      value: "stale",
                      label: "Review previous selection",
                      disabled: true,
                    },
                  ]
                : []),
              ...available.map((item) => ({
                value: item.id,
                label: item.name,
              })),
            ]}
          />
          {(binding.users.length > 0 ||
            binding.selection.usernameId ||
            ["HttpsBasic", "PostgresSelectOne"].includes(
              (binding.groupContext || binding.current)?.operation ?? "",
            )) && (
            <OptionChoice
              label={
                ["HttpsBasic", "PostgresSelectOne"].includes(
                  (binding.groupContext || binding.current)?.operation ?? "",
                )
                  ? "Username (required)"
                  : "Username (optional)"
              }
              disabled={disabled}
              value={binding.selection.usernameId}
              set={(id) => binding.set("username", id)}
              placeholder="Select username reference"
              choices={binding.users.map((item) => ({
                value: item.id,
                label: item.name,
              }))}
            />
          )}
          {(binding.loading ||
            binding.error ||
            !available.length ||
            binding.stale) && (
            <p className="health-form-description" role="status">
              {binding.error ||
                (binding.loading
                  ? "Checking approved references…"
                  : binding.stale
                    ? "The previous approval changed. Review the references and save again."
                    : binding.emptyMessage)}
            </p>
          )}
          {binding.current && !binding.valid && (
            <p className="health-form-description">
              Review the username mapping for this operation.
            </p>
          )}
        </>
      ) : null}
    </section>
  );
}
