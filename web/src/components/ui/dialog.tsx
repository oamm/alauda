import * as DialogPrimitive from "@radix-ui/react-dialog";
import { X } from "lucide-react";
import { cn } from "../../lib/utils";
import { ActionGroup } from "./layout";
import { IconButton, Button } from "./button";
import { useRef } from "react";

export const Dialog = DialogPrimitive.Root;
export const DialogTrigger = DialogPrimitive.Trigger;
export const DialogClose = DialogPrimitive.Close;
export const DialogTitle = DialogPrimitive.Title;
export const DialogDescription = DialogPrimitive.Description;

export function DialogContent({
  className,
  children,
  size = "md",
  placement = "center",
  density,
  onOpenAutoFocus,
  onCloseAutoFocus,
  ...props
}: React.ComponentPropsWithoutRef<typeof DialogPrimitive.Content> & {
  size?: "sm" | "md" | "lg";
  placement?: "center" | "right";
  density?: "compact";
}) {
  const opener = useRef<HTMLElement | null>(null);
  const content = useRef<HTMLDivElement>(null);
  // Capture the external opener before nested focus scopes or autoFocus fields move focus.
  const activeElement = document.activeElement;
  if (
    activeElement instanceof HTMLElement &&
    activeElement !== document.body &&
    !content.current?.contains(activeElement) &&
    !activeElement.closest('[role="menu"]')
  )
    opener.current = activeElement;
  return (
    <DialogPrimitive.Portal>
      <DialogPrimitive.Overlay className="alauda-dialog-overlay" />
      <DialogPrimitive.Content
        ref={content}
        onOpenAutoFocus={(event) => {
          onOpenAutoFocus?.(event);
        }}
        onCloseAutoFocus={(event) => {
          onCloseAutoFocus?.(event);
          if (
            !event.defaultPrevented &&
            opener.current?.isConnected &&
            opener.current !== document.body
          ) {
            event.preventDefault();
            opener.current.focus();
          }
        }}
        data-size={size}
        data-placement={placement}
        data-density={density}
        className={cn(
          "alauda-dialog fixed z-50 overflow-hidden border border-[var(--border)] bg-[var(--surface)] text-[var(--text)] shadow-[var(--shadow-dialog)] focus:outline-none",
          placement === "center"
            ? "left-1/2 top-1/2 -translate-x-1/2 -translate-y-1/2"
            : "right-0 top-0",
          className,
        )}
        {...props}
      >
        {children}
        <DialogPrimitive.Close asChild>
          <IconButton
            className="alauda-dialog-close"
            label="Close dialog"
            variant="ghost"
          >
            <X size={16} />
          </IconButton>
        </DialogPrimitive.Close>
      </DialogPrimitive.Content>
    </DialogPrimitive.Portal>
  );
}

export function DialogHeader({
  className,
  ...props
}: React.HTMLAttributes<HTMLDivElement>) {
  return (
    <div
      className={cn(
        "alauda-dialog-header min-w-0 break-words border-b border-[var(--border)]",
        className,
      )}
      {...props}
    />
  );
}
export function DialogBody({
  className,
  ...props
}: React.HTMLAttributes<HTMLDivElement>) {
  return (
    <div
      className={cn("alauda-dialog-body overflow-y-auto", className)}
      {...props}
    />
  );
}
export function DialogFooter({
  className,
  ...props
}: React.HTMLAttributes<HTMLDivElement>) {
  return (
    <div
      className={cn(
        "alauda-dialog-footer flex flex-wrap justify-end gap-2 border-t border-[var(--border)]",
        className,
      )}
      {...props}
    />
  );
}

export function ConfirmationDialog({
  title,
  description,
  pending,
  error,
  onCancel,
  onConfirm,
}: {
  title: string;
  description: string;
  pending: boolean;
  error?: string;
  onCancel: () => void;
  onConfirm: () => void;
}) {
  const cancel = useRef<HTMLButtonElement>(null);
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !pending) onCancel();
      }}
    >
      <DialogContent
        size="sm"
        onOpenAutoFocus={(event) => {
          event.preventDefault();
          cancel.current?.focus();
        }}
      >
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{description}</DialogDescription>
        </DialogHeader>
        {error ? (
          <DialogBody>
            <p role="alert" className="text-[var(--danger-text)]">
              {error}
            </p>
          </DialogBody>
        ) : null}
        <DialogFooter>
          <Button ref={cancel} onClick={onCancel} disabled={pending}>
            Cancel
          </Button>
          <Button variant="danger" onClick={onConfirm} loading={pending}>
            Delete
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export function DialogForm({
  inDialog,
  actions,
  children,
  className,
  ...props
}: React.FormHTMLAttributes<HTMLFormElement> & {
  inDialog?: boolean;
  actions: React.ReactNode;
}) {
  return (
    <form
      className={cn(inDialog ? undefined : "grid min-w-0 gap-4", className)}
      {...props}
    >
      {inDialog ? (
        <>
          <DialogBody className="grid min-w-0 gap-4">{children}</DialogBody>
          <DialogFooter>{actions}</DialogFooter>
        </>
      ) : (
        <>
          {children}
          <ActionGroup>{actions}</ActionGroup>
        </>
      )}
    </form>
  );
}
