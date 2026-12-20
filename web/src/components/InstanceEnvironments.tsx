import type { Environment } from "../api";
import { Badge, FormField, MultiSelect } from "./ui";

export function InstanceEnvironmentPicker({ environments, value, onChange, disabled }: {
  environments: Environment[];
  value: string[];
  onChange: (ids: string[]) => void;
  disabled?: boolean;
}) {
  return (
    <FormField label="Environments" hint={value.length > 1 ? "Shared across " + value.length + " environments." : value.length === 1 ? "1 environment selected." : undefined}>
      <MultiSelect aria-label="Environments" value={value} onValueChange={onChange} disabled={disabled}
        placeholder="Select environments" searchLabel={environments.length > 8 ? "Search environments" : undefined}
        options={environments.map(({ id, name, enabled }) => ({ value: id, label: name, disabled: !enabled && !value.includes(id) }))} />
    </FormField>
  );
}

export function InstanceEnvironmentTags({ ids, environments, expanded = false }: {
  ids: string[];
  environments: Environment[];
  expanded?: boolean;
}) {
  const names = ids.map((id) => environments.find((environment) => environment.id === id)?.name ?? id);
  return <span className="flex flex-wrap gap-1" title={names.join(", ")}>
    {names.slice(0, expanded ? names.length : 2).map((name, index) => <Badge key={ids[index]}>{name}</Badge>)}
    {!expanded && names.length > 2 && <span aria-label={names.slice(2).join(", ")}><Badge>+{names.length - 2}</Badge></span>}
  </span>;
}
