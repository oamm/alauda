import { useEffect, useState } from "react";
import { restRequest } from "../api";
import { FormField, Select } from "./ui";
import { SecretPicker, type SecretPickerItem } from "./SecretPicker";
import { errorText, send, settingsURL, useAdminData } from "./AdministrationUI";

type Selection = {
  credentialMappingId: string;
  usernameMappingId: string;
  credentialId: string;
  credentialRevision: string;
  groupId: string;
  usernameId: string;
  usernameRevision: string;
  usernameGroupId: string;
};
type Binding = Partial<Selection> & { revision: string };
type SecretChoice = {
  mappingId?: string;
  groupId?: string;
  groupName?: string;
  id: string;
  revision: string;
  role: string;
  name: string;
  operation: string;
  provider: string;
  secretName?: string;
  secretPath?: string;
  environmentScope?: string[];
  groupEnvironmentScope?: string[];
  providerEnvironment?: string;
  destination: { database?: string; environmentId?: string };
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
  credentialMappingId: "", usernameMappingId: "",
  credentialId: "", credentialRevision: "", groupId: "",
  usernameId: "", usernameRevision: "", usernameGroupId: "",
};
const token = (id: string, group = "", mapping = "") => id ? [group, id, mapping].join("/") : "";

export function useRegisteredCredentialBinding(checkId: string, revision = 0) {
  return useAdminData<BindingState>(checkId ? url + "/" + encodeURIComponent(checkId) : "", revision);
}

export function useCheckCredentials(checkId: string, input: object, active: boolean, wasExternal: boolean) {
  const saved = useRegisteredCredentialBinding(active || wasExternal ? checkId : "");
  const [override, setOverride] = useState<Selection>();
  const [sourceOverride, setSource] = useState<"registered" | "group">();
  const [groupOverride, setGroup] = useState<string>();
  const original = saved.data?.binding;
  const selection = override ?? {
    credentialMappingId: original?.credentialMappingId || "",
    usernameMappingId: original?.usernameMappingId || "",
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
  const savedGroups = new Set([original?.groupId, original?.usernameGroupId].filter(Boolean));
  const savedGroup = original?.groupId || original?.usernameGroupId || "";
  const mixed = savedGroups.size > 1 || !!original?.usernameId && (original.usernameGroupId || "") !== (original.groupId || "");
  const source = sourceOverride ?? (mixed ? "previous" : savedGroup ? "group" : "registered");
  const groupId = groupOverride ?? savedGroup;
  const groups = [...new Map(choices.filter((item) => item.groupId).map((item) =>
    [item.groupId!, { id: item.groupId!, name: item.groupName || item.groupId!, scope: item.groupEnvironmentScope ?? [] }],
  )).values()];
  const eligible = choices.filter((item) => source === "previous" ||
    (source === "group" ? !!groupId && item.groupId === groupId : !item.groupId));
  const passwordChoices = eligible.filter((item) => item.role === "credential");
  const current = passwordChoices.find((item) =>
    item.id === selection.credentialId && (item.groupId || "") === selection.groupId && item.revision === selection.credentialRevision && (item.mappingId || "") === selection.credentialMappingId,
  );
  const operation = (current ?? passwordChoices[0] ?? choices[0])?.operation;
  const requiresUsername = operation === "HttpsBasic" || operation === "PostgresSelectOne";
  const users = eligible.filter((item) =>
    item.role === "username" && item.operation === operation && item.destination.database === (current ?? passwordChoices[0])?.destination.database,
  );
  const selectedUser = users.some((item) =>
    item.id === selection.usernameId && (item.groupId || "") === selection.usernameGroupId && item.revision === selection.usernameRevision && (item.mappingId || "") === selection.usernameMappingId,
  );
  const valid = Boolean(current && (selection.usernameId ? selectedUser : !requiresUsername));
  function set(role: "credential" | "username", id: string, group = "", mapping = "") {
    const item = eligible.find((candidate) => candidate.id === id && (candidate.groupId || "") === group && candidate.role === role && (candidate.mappingId || "") === mapping);
    if (role === "credential")
      setOverride({ ...selection, credentialId: item?.id ?? "", credentialMappingId: item?.mappingId ?? "", credentialRevision: item?.revision ?? "", groupId: item?.groupId ?? "" });
    else
      setOverride({ ...selection, usernameId: item?.id ?? "", usernameMappingId: item?.mappingId ?? "", usernameRevision: item?.revision ?? "", usernameGroupId: item?.groupId ?? "" });
  }
  function chooseGroup(id: string) {
    setGroup(id);
    const unique = (role: string, names: string[]) => {
      const matching = choices.filter((item) => item.groupId === id && item.role === role && names.includes(item.name.toLowerCase()));
      return matching.length === 1 ? matching[0] : undefined;
    };
    const credential = unique("credential", operation === "HttpsBearer" ? ["bearer", "token"] :
      operation === "HttpsApiKey" ? ["api-key", "api_key", "apikey"] : ["password"]);
    const user = unique("username", ["username"]);
    setOverride({
      credentialId: credential?.id ?? "", credentialMappingId: credential?.mappingId ?? "", credentialRevision: credential?.revision ?? "", groupId: credential?.groupId ?? "",
      usernameId: user?.id ?? "", usernameMappingId: user?.mappingId ?? "", usernameRevision: user?.revision ?? "", usernameGroupId: user?.groupId ?? "",
    });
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
    source,
    groupId,
    groups,
    chooseGroup,
    chooseSource: (next: "registered" | "group") => {
      setSource(next);
      setGroup("");
      setOverride({ ...empty });
    },
    reset: () => { setOverride({ ...empty }); setGroup(""); },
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

function pickerItems(choices: SecretChoice[], environments: ReadonlyMap<string, string>): SecretPickerItem[] {
  return choices.map((item) => ({
    id: token(item.id, item.groupId, item.mappingId),
    name: item.name,
    source: item.provider === "Local" ? "Local" : "External",
    provider: item.provider,
    detail: [item.groupName, item.secretPath, item.secretName].filter(Boolean).join(" ? "),
    scope: item.environmentScope?.map((id) => environments.get(id) ?? id).join(", ") ||
      (item.providerEnvironment ? `Provider environment ${item.providerEnvironment}` : "All environments"),
  }));
}

export function CredentialFields({ binding, mode, change, disabled, directAvailable, externalAvailable, noAuthenticationAvailable, environments }: {
  binding: ReturnType<typeof useCheckCredentials>;
  mode: string;
  change: (value: string) => void;
  disabled: boolean;
  directAvailable?: boolean;
  externalAvailable?: boolean;
  noAuthenticationAvailable: boolean;
  environments: ReadonlyMap<string, string>;
}) {
  const operation = binding.operation;
  const credentialMode = mode === "ExternalSecretProvider" ? binding.source : mode;
  function select(role: "credential" | "username", value: string) {
    const [group, id, mapping] = value.split("/");
    binding.set(role, id || "", group, mapping);
  }
  const missingPassword = binding.selection.credentialId && !binding.current;
  const missingUser = binding.selection.usernameId && !binding.selectedUser;
  const groupItems = binding.groups.map(({ scope, ...group }) => ({
    ...group, scope: scope.length ? scope.map((id) => environments.get(id) ?? id).join(", ") : "All environments",
  }));
  if (binding.groupId && !groupItems.some(({ id }) => id === binding.groupId))
    groupItems.unshift({ id: binding.groupId, name: "Review previous group", scope: "" });
  const groupMode = credentialMode === "group";
  return <section className="health-form-section" aria-label="Authentication">
    <h3>Authentication</h3>
    <FormField label="Credential source">
      <Select value={credentialMode} disabled={disabled} onChange={(event) => {
        const source = event.target.value;
        if (source === "registered" || source === "group") {
          binding.chooseSource(source);
          change("ExternalSecretProvider");
        } else {
          binding.reset();
          change(source);
        }
      }}>
        {(noAuthenticationAvailable || mode === "None") && <option disabled={!noAuthenticationAvailable} value="None">No authentication</option>}
        {(directAvailable || mode === "Direct") && <option value="Direct" disabled={!directAvailable}>Inline credentials</option>}
        {(externalAvailable || credentialMode === "registered") && <option value="registered" disabled={!externalAvailable}>Registered secrets</option>}
        {(externalAvailable || groupMode) && <option value="group" disabled={!externalAvailable}>Secret group</option>}
        {credentialMode === "previous" && <option value="previous">Existing credential mappings</option>}
      </Select>
    </FormField>
    {mode === "ExternalSecretProvider" && <>
      {groupMode && <FormField label="Secret group">
        <SecretPicker grouped={false} searchLabel="Search groups" placeholder="Select a group" items={groupItems}
          value={binding.groupId} onChange={binding.chooseGroup} disabled={disabled || binding.loading} />
      </FormField>}
      {(!groupMode || binding.groupId) && <>
        {(binding.users.length > 0 || binding.selection.usernameId || binding.requiresUsername) && <FormField label={binding.requiresUsername ? "Username" : "Username (optional)"}>
          <SecretPicker grouped={!groupMode} searchLabel={groupMode ? "Search aliases" : "Search secrets"}
            disabled={disabled || binding.loading} placeholder={groupMode ? "Select an alias" : "Select a secret"}
            value={missingUser ? "stale" : token(binding.selection.usernameId, binding.selection.usernameGroupId, binding.selection.usernameMappingId)}
            onChange={(value) => select("username", value)}
            items={[...(missingUser ? [{ id: "stale", name: "Review previous selection", disabled: true }] : []),
              ...(!binding.requiresUsername ? [{ id: "", name: "No username" }] : []), ...pickerItems(binding.users, environments)]} />
        </FormField>}
        <FormField label={operation === "HttpsBearer" ? "Bearer token" : operation === "HttpsApiKey" ? "API key" : "Password"}>
          <SecretPicker grouped={!groupMode} searchLabel={groupMode ? "Search aliases" : "Search secrets"}
            disabled={disabled || binding.loading} placeholder={groupMode ? "Select an alias" : "Select a secret"}
            value={missingPassword ? "stale" : token(binding.selection.credentialId, binding.selection.groupId, binding.selection.credentialMappingId)}
            onChange={(value) => select("credential", value)}
            items={[...(missingPassword ? [{ id: "stale", name: "Review previous selection", disabled: true }] : []),
              ...pickerItems(binding.passwordChoices, environments)]} />
        </FormField>
      </>}
      {(binding.loading || binding.error || binding.stale || !binding.passwordChoices.length && (!groupMode || binding.groupId || !groupItems.length)) && <p className="health-form-description" role="status">
        {binding.error || (binding.loading ? "Checking eligible secrets?" : binding.stale ? "The binding has changed. Review the selected secrets and save again." :
          "No eligible references for this target and operation.")}
      </p>}
    </>}
  </section>;
}
