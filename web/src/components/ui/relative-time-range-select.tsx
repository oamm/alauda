import { quickRanges, type Preset } from "../../lib/time-range";
import { Select } from "./controls";

export function RelativeTimeRangeSelect({
  label,
  value,
  presets,
  onChange,
}: {
  label: string;
  value: string;
  presets: readonly Preset[];
  onChange: (value: string) => void;
}) {
  return (
    <Select
      aria-label={label}
      value={value}
      onChange={(event) => onChange(event.target.value)}
    >
      <option value="">All time</option>
      {quickRanges
        .filter(({ id }) => presets.includes(id))
        .map(({ id, label: presetLabel }) => (
          <option key={id} value={id}>
            {presetLabel}
          </option>
        ))}
    </Select>
  );
}
