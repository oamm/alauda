import * as CheckboxPrimitive from "@radix-ui/react-checkbox";
import * as SwitchPrimitive from "@radix-ui/react-switch";
import { Check, ChevronDown } from "lucide-react";
import { forwardRef, useId, type SelectHTMLAttributes } from "react";
import { cn } from "../../lib/utils";
import { useFieldControl } from "./form";

export function Checkbox({
  className,
  ...props
}: React.ComponentPropsWithoutRef<typeof CheckboxPrimitive.Root>) {
  const field = useFieldControl(props);
  return (
    <CheckboxPrimitive.Root
      {...props}
      {...field}
      className={cn("alauda-checkbox", className)}
    >
      <CheckboxPrimitive.Indicator>
        <Check size={12} aria-hidden="true" />
      </CheckboxPrimitive.Indicator>
    </CheckboxPrimitive.Root>
  );
}

export function Switch({
  className,
  ...props
}: React.ComponentPropsWithoutRef<typeof SwitchPrimitive.Root>) {
  const field = useFieldControl(props);
  return (
    <SwitchPrimitive.Root
      {...props}
      {...field}
      className={cn("alauda-switch", className)}
    >
      <SwitchPrimitive.Thumb className="alauda-switch-thumb" />
    </SwitchPrimitive.Root>
  );
}

export const Select = forwardRef<
  HTMLSelectElement,
  SelectHTMLAttributes<HTMLSelectElement>
>(({ className, ...props }, ref) => {
  const field = useFieldControl(props);
  return (
    <div className="alauda-select-wrap">
      <select
        {...props}
        {...field}
        ref={ref}
        className={cn("alauda-control alauda-select", className)}
      />
      <ChevronDown size={14} aria-hidden="true" />
    </div>
  );
});
Select.displayName = "Select";

export function RadioGroup({
  options,
  value,
  onValueChange,
  name,
  disabled,
  ...props
}: {
  options: Array<{ value: string; label: string; disabled?: boolean }>;
  value: string;
  onValueChange: (value: string) => void;
  name?: string;
  disabled?: boolean;
  id?: string;
  "aria-label"?: string;
}) {
  const generatedName = useId();
  const field = useFieldControl(props);
  return (
    <div
      {...props}
      {...field}
      role="radiogroup"
      className="alauda-choice-group"
    >
      {options.map((option) => (
        <label key={option.value} className="alauda-choice">
          <input
            className="alauda-radio"
            type="radio"
            name={name ?? generatedName}
            value={option.value}
            checked={value === option.value}
            disabled={disabled || option.disabled}
            onChange={() => onValueChange(option.value)}
          />
          {option.label}
        </label>
      ))}
    </div>
  );
}
