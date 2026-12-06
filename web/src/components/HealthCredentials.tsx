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
  id: string;
  revision: string;
  role: string;
  name: string;
  operation: string;
  provider: string;
  destination: { database?: string };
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
  const current = choices.find(
    (c) =>
      c.id === selection.credentialId &&
      c.revision === selection.credentialRevision,
  );
  const users = choices.filter(
    (c) =>
      c.role === "username" &&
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
    const c = choices.find((c) => c.id === id);
    setOverride({
      ...selection,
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
}: {
  binding: ReturnType<typeof useCheckCredentials>;
  mode: string;
  change: (s: string) => void;
  operational: boolean;
  disabled: boolean;
}) {
  const available = binding.choices.filter((c) => c.role === "credential");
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
            External secret provider
          </option>
        </Select>
      </FormField>
      {mode === "ExternalSecretProvider" && operational ? (
        <>
          <FormField label="Credential reference">
            <Select
              disabled={disabled || binding.loading}
              value={
                binding.selection.credentialId && !binding.current
                  ? "stale"
                  : binding.selection.credentialId
              }
              onChange={(e) => binding.set("credential", e.target.value)}
            >
              <option value="">Select an approved reference</option>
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
                  ? "No approved references match this service, environment, destination and operation. Review Secret Providers in Settings."
                  : binding.stale
                    ? "The previous approval changed. Review the references and save again."
                    : (binding.current
                        ? binding.current.provider + " · Alauda Core. "
                        : "") +
                      "Credentials are resolved only during execution.")}
          </p>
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
