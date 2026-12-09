import { useEffect, useState } from "react";
import { restRequest } from "../api";
import { FormField, Select } from "./ui";
import { Choice, errorText, send, settingsURL, useAdminData } from "./AdministrationUI";

type Selection = {
  credentialId: string;
  credentialRevision: string;
  groupId: string;
  usernameId: string;
  usernameRevision: string;
  usernameGroupId: string;
};
type Binding = Partial<Selection> & { revision: string };
type SecretChoice = {
  groupId?: string;
  groupName?: string;
  id: string;
  revision: string;
  role: string;
  name: string;
  operation: string;
  provider: string;
  destination: { database?: string };
};
type BindingState = {
  choices?: SecretChoice[];
  binding: Binding;
  stale: boolean;
  configurationRevision: string;
  checkUpdatedAt: string;
};
const url = settingsURL + "/secret-bindings";
const empty: Selection = {
  credentialId: "", credentialRevision: "", groupId: "",
  usernameId: "", usernameRevision: "", usernameGroupId: "",
};
const token = (id: string, group = "") => id ? group + "/" + id : "";

export function useRegisteredCredentialBinding(checkId: string, revision = 0) {
  return useAdminData<BindingState>(checkId ? url + "/" + encodeURIComponent(checkId) : "", revision);
}

export function useCheckCredentials(checkId: string, input: object, active: boolean, wasExternal: boolean) {
  const saved = useRegisteredCredentialBinding(active || wasExternal ? checkId : "");
  const [override, setOverride] = useState<Selection>();
  const original = saved.data?.binding;
  const selection = override ?? {
    credentialId: original?.credentialId || "",
    credentialRevision: original?.credentialRevision || "",
    groupId: original?.groupId || "",
    usernameId: original?.usernameId || "",
    usernameRevision: original?.usernameRevision || "",
    usernameGroupId: original?.usernameGroupId || "",
  };
  const query = active ? JSON.stringify(input) : "";
  const [result, setResult] = useState<{ query: string; items: SecretChoice[]; error?: string }>();
  useEffect(() => {
    if (!query) return;
    const abort = new AbortController();
    send<{ items: SecretChoice[] }>(url + "/choices", "POST", JSON.parse(query), abort.signal).then(
      (r) => { if (!abort.signal.aborted) setResult({ query, items: r.items }); },
      (e) => { if (!abort.signal.aborted) setResult({ query, items: [], error: errorText(e) }); },
    );
    return () => abort.abort();
  }, [query]);
  const choices = result?.query === query ? result.items : [];
  const passwordChoices = choices.filter((item) => item.role === "credential");
  const current = passwordChoices.find((item) =>
    item.id === selection.credentialId && (item.groupId || "") === selection.groupId && item.revision === selection.credentialRevision,
  );
  const operation = (current ?? passwordChoices[0])?.operation;
  const requiresUsername = operation === "HttpsBasic" || operation === "PostgresSelectOne";
  const users = choices.filter((item) =>
    item.role === "username" && item.operation === operation && item.destination.database === (current ?? passwordChoices[0])?.destination.database,
  );
  const selectedUser = users.some((item) =>
    item.id === selection.usernameId && (item.groupId || "") === selection.usernameGroupId && item.revision === selection.usernameRevision,
  );
  useEffect(() => {
    if (current && selection.usernameId && !users.length && result?.query === query && !result?.error)
      setOverride({ ...selection, usernameId: "", usernameRevision: "", usernameGroupId: "" });
  }, [current, selection, users.length, result, query]);
  const valid = Boolean(current && (selection.usernameId ? selectedUser : !requiresUsername));
  function set(role: "credential" | "username", id: string, group = "") {
    const item = choices.find((candidate) => candidate.id === id && (candidate.groupId || "") === group && candidate.role === role);
    if (role === "credential")
      setOverride({ ...selection, credentialId: item?.id ?? "", credentialRevision: item?.revision ?? "", groupId: item?.groupId ?? "" });
    else
      setOverride({ ...selection, usernameId: item?.id ?? "", usernameRevision: item?.revision ?? "", usernameGroupId: item?.groupId ?? "" });
  }
  async function persist(id: string, mode: string, wasExternal: boolean) {
    if (mode !== "ExternalSecretProvider" && !wasExternal) return;
    if (mode === "ExternalSecretProvider" && !valid)
      throw new Error("Select eligible secrets for the current operation.");
    const state = await restRequest<BindingState>(url + "/" + id);
    if ((checkId && !saved.data) || (state.binding.revision || "") !== (saved.data?.binding.revision || ""))
      throw new Error("The credential binding changed. Reopen this check to review it.");
    if (mode === "ExternalSecretProvider")
      await send(url + "/" + id, "PUT", {
        ...selection,
        revision: state.binding.revision || "",
        configurationRevision: state.configurationRevision,
        checkUpdatedAt: state.checkUpdatedAt,
      });
    else if (state.binding.revision)
      await send(url + "/" + id, "DELETE", { revision: state.binding.revision });
  }
  return {
    selection,
    reset: () => setOverride({ ...empty }),
    dirty: !!override && (Object.keys(empty) as (keyof Selection)[]).some((key) => override[key] !== (original?.[key] || "")),
    choices,
    passwordChoices,
    current,
    operation,
    users,
    selectedUser,
    requiresUsername,
    set,
    valid,
    persist,
    stale: saved.data?.stale,
    error: result?.query === query ? result.error : undefined,
    loading: active && result?.query !== query,
  };
}

function choiceOptions(choices: SecretChoice[]) {
  return choices.map((item) => ({
    value: token(item.id, item.groupId),
    label: item.groupName ? item.groupName + " / " + item.name : item.name + (item.provider ? " · " + item.provider : ""),
  }));
}

export function CredentialFields({ binding, mode, change, disabled, directAvailable, externalAvailable }: {
  binding: ReturnType<typeof useCheckCredentials>;
  mode: string;
  change: (value: string) => void;
  disabled: boolean;
  directAvailable?: boolean;
  externalAvailable?: boolean;
}) {
  const operation = binding.operation;
  function select(role: "credential" | "username", value: string) {
    const [group, id] = value.split("/");
    binding.set(role, id || "", group);
  }
  const missingPassword = binding.selection.credentialId && !binding.current;
  const missingUser = binding.selection.usernameId && !binding.selectedUser;
  return <section className="health-form-section" aria-label="Authentication">
    <h3>Authentication</h3>
    <FormField label="Credential source">
      <Select value={mode} disabled={disabled} onChange={(event) => { binding.reset(); change(event.target.value); }}>
        <option value="None">None</option>
        {(directAvailable || mode === "Direct") && <option value="Direct" disabled={!directAvailable}>Direct credentials</option>}
        <option value="ExternalSecretProvider" disabled={!externalAvailable}>Registered secrets</option>
      </Select>
    </FormField>
    {mode === "ExternalSecretProvider" && <>
      <Choice label={operation === "HttpsBearer" ? "Bearer token" : operation === "HttpsApiKey" ? "API key" : "Password / credential"}
        disabled={disabled || binding.loading} placeholder="Select a secret"
        value={missingPassword ? "stale" : token(binding.selection.credentialId, binding.selection.groupId)}
        set={(value) => select("credential", value)}
        choices={[...(missingPassword ? [{ value: "stale", label: "Review previous selection", disabled: true }] : []), ...choiceOptions(binding.passwordChoices)]} />
      {(binding.users.length > 0 || binding.selection.usernameId || binding.requiresUsername) && <Choice
        label={binding.requiresUsername ? "Username (required)" : "Username (optional)"}
        disabled={disabled || binding.loading} placeholder="Select a secret"
        value={missingUser ? "stale" : token(binding.selection.usernameId, binding.selection.usernameGroupId)}
        set={(value) => select("username", value)}
        choices={[...(missingUser ? [{ value: "stale", label: "Review previous selection", disabled: true }] : []), ...choiceOptions(binding.users)]} />}
      {(binding.loading || binding.error || !binding.passwordChoices.length || binding.stale) && <p className="health-form-description" role="status">
        {binding.error || (binding.loading ? "Checking eligible secrets…" : binding.stale ? "The binding has changed. Review the selected secrets and save again." :
          "No eligible secrets for this target and operation.")}
      </p>}
    </>}
  </section>;
}
