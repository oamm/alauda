import { Choice, options } from "./AdministrationUI";
import { FormField, MultiSelect } from "./ui";

export type SecretScope = { environmentId?: string; environmentIds?: string[] };
export type ScopeSelection = { mode: "all" | "selected"; ids: string[] };
type EnvironmentOption = { id: string; name: string; enabled: boolean };

export function readSecretScope(scope?: SecretScope): ScopeSelection {
  const ids = scope?.environmentIds ?? (scope?.environmentId ? [scope.environmentId] : []);
  return { mode: ids.length ? "selected" : "all", ids };
}

export function secretScopeInput(scope: ScopeSelection): SecretScope {
  if (scope.mode === "all") return { environmentId: "" };
  if (scope.ids.length === 1) return { environmentId: scope.ids[0] };
  return { environmentIds: scope.ids };
}

export function scopeIncludes(available: SecretScope, required: ScopeSelection): boolean {
  const scope = readSecretScope(available);
  return scope.mode === "all" ||
    required.mode === "selected" && required.ids.length > 0 && required.ids.every((id) => scope.ids.includes(id));
}

export function scopeLabel(scope: SecretScope, environments: readonly EnvironmentOption[], global = "All environments"): string {
  const { ids } = readSecretScope(scope);
  return ids.length ? ids.map((id) => environments.find((item) => item.id === id)?.name ?? id).join(", ") : global;
}

export function SecretEnvironmentScope({ scope, change, environments, disabled }: {
  scope: ScopeSelection;
  change: (scope: ScopeSelection) => void;
  environments: readonly EnvironmentOption[];
  disabled?: boolean;
}) {
  const selected = scope.mode === "selected";
  return <div className="grid min-w-0 gap-2">
    <Choice label="Environment scope" value={selected ? "Selected environments" : "All environments"}
      choices={options("All environments", "Selected environments")} disabled={disabled}
      set={(value) => change(value === "Selected environments" ? { mode: "selected", ids: scope.ids } : { mode: "all", ids: [] })} />
    {selected && <FormField label="Environments" error={!scope.ids.length ? "Select at least one environment." : undefined}>
      <MultiSelect value={scope.ids} onValueChange={(ids) => change({ mode: "selected", ids })}
        placeholder="Select environments" searchLabel="Search environments" disabled={disabled}
        options={environments.filter(({ id, enabled }) => enabled || scope.ids.includes(id)).map(({ id, name, enabled }) =>
          ({ value: id, label: enabled ? name : name + " (disabled)" }))} />
    </FormField>}
  </div>;
}
