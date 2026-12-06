import { Slot } from "@radix-ui/react-slot";
import { forwardRef, type ButtonHTMLAttributes } from "react";
import { LoaderCircle } from "lucide-react";
import { cn } from "../../lib/utils";
import { Tooltip } from "./tooltip";

export interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: "primary" | "secondary" | "ghost" | "danger" | "link";
  size?: "sm" | "md" | "lg";
  asChild?: boolean;
  loading?: boolean;
}

export const Button = forwardRef<HTMLButtonElement, ButtonProps>(
  (
    {
      asChild = false,
      className,
      loading = false,
      children,
      disabled,
      variant = "secondary",
      size = "md",
      type = "button",
      ...props
    },
    ref,
  ) => {
    const Comp = asChild ? Slot : "button";
    return (
      <Comp
        ref={ref}
        aria-busy={loading || undefined}
        className={cn("alauda-button", className)}
        data-variant={variant}
        data-size={size}
        type={type}
        disabled={disabled || loading}
        {...props}
      >
        {loading && !asChild ? (
          <>
            <LoaderCircle
              size={16}
              aria-hidden="true"
              className="alauda-spinner"
            />
            {children || "Working…"}
          </>
        ) : (
          children
        )}
      </Comp>
    );
  },
);
Button.displayName = "Button";

export const IconButton = forwardRef<
  HTMLButtonElement,
  ButtonProps & {
    label: string;
    tooltipSide?: React.ComponentProps<typeof Tooltip>["side"];
  }
>(function IconButton(
  { label, className, size = "sm", tooltipSide, ...props },
  ref,
) {
  return (
    <Tooltip label={props.title ?? label} side={tooltipSide}>
      <Button
        ref={ref}
        {...props}
        aria-label={label}
        title={undefined}
        className={cn("alauda-icon-button", className)}
        size={size}
      />
    </Tooltip>
  );
});
