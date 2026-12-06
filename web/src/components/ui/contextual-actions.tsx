import { createContext, useContext } from "react";
import { createPortal } from "react-dom";
import type { LucideIcon } from "lucide-react";
import { Button, type ButtonProps } from "./button";
import { Tooltip } from "./tooltip";

export const ContextualActionsContext = createContext<HTMLDivElement | null>(
  null,
);

type ContextualActionProps = Pick<
  ButtonProps,
  "variant" | "disabled" | "loading" | "onClick"
> & {
  label: string;
  icon: LucideIcon;
};

export function ContextualAction({
  label,
  icon: Icon,
  variant = "primary",
  ...props
}: ContextualActionProps) {
  const target = useContext(ContextualActionsContext);
  if (!target) return null;

  return createPortal(
    <Tooltip label={label}>
      <Button
        className="alauda-contextual-action"
        aria-label={label}
        variant={variant}
        {...props}
      >
        {!props.loading ? <Icon size={16} aria-hidden="true" /> : null}
        <span>{label}</span>
      </Button>
    </Tooltip>,
    target,
  );
}
