import { Cloud, LockKeyhole } from "lucide-react";
import { SelectList } from "./ui";
import type { ComponentProps } from "react";

export type SecretPickerItem = {
  id: string;
  name: string;
  source?: "Local" | "External";
  provider?: string;
  detail?: string;
  scope?: string;
  disabled?: boolean;
};

export function SecretPicker({ items, grouped = true, ...props }: Omit<ComponentProps<typeof SelectList>, "options" | "groups"> & {
  items: readonly SecretPickerItem[];
  grouped?: boolean;
}) {
  const names = new Map<string, number>();
  for (const item of items) names.set(item.name, (names.get(item.name) ?? 0) + 1);
  const sections = new Map<string, NonNullable<ComponentProps<typeof SelectList>["options"]>[number][]>();
  for (const item of items) {
    const origin = item.source === "Local" ? "Local secrets" : item.provider ? `External secrets ? ${item.provider}` : "External secrets";
    const label = grouped && item.source ? origin : "";
    const Icon = item.source === "Local" ? LockKeyhole : Cloud;
    const duplicate = (names.get(item.name) ?? 0) > 1;
    const reference = duplicate ? item.id.split("/").filter(Boolean).pop()?.slice(0, 8) : undefined;
    const details = [item.detail, item.scope, reference].filter(Boolean).join(" \u00b7 ");
    const row = {
      value: item.id,
      label: item.name,
      searchText: [item.name, label, details].filter(Boolean).join(" "),
      disabled: item.disabled,
      triggerContent: duplicate ? [item.name, item.provider, reference].filter(Boolean).join(" \u00b7 ") : item.name,
      content: <span className="inline-flex items-center gap-2">
        {item.source && <Icon size={14} className="shrink-0" aria-hidden="true" />}
        <span className="grid">
          <span>{item.name}</span>
          {details && <small className="admin-secondary">{details}</small>}
        </span>
      </span>,
    };
    const section = sections.get(label) ?? [];
    section.push(row);
    sections.set(label, section);
  }
  return <SelectList searchLabel="Search secrets" {...props}
    options={sections.get("")}
    groups={[...sections].filter(([label]) => label).map(([label, options]) => ({ label, options }))} />;
}
