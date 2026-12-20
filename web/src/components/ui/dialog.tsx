import * as DialogPrimitive from "@radix-ui/react-dialog";
import { createPortal } from "react-dom";
import { Alert } from "./feedback";
import { X } from "lucide-react";
import { cn } from "../../lib/utils";
import { ActionGroup } from "./layout";
import { IconButton, Button } from "./button";
import {
  createContext,
  useContext,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import type { ButtonProps } from "./button";
import { ScrollArea } from "./scroll-area";

export const Dialog = DialogPrimitive.Root;
export const DialogTrigger = DialogPrimitive.Trigger;
export const DialogClose = DialogPrimitive.Close;
export const DialogTitle = DialogPrimitive.Title;
export const DialogDescription = DialogPrimitive.Description;

// Nested editors can report an operation without knowing which form owns the footer.
const FeedbackContext = createContext<{
  host: HTMLDivElement | null;
  setHost: (element: HTMLDivElement | null) => void;
} | null>(null);

export function DialogFeedback({
  title,
  message,
  children,
  details,
  focusInvalid = false,
  tone = "danger",
}: {
  title: string;
  message?: string;
  children?: React.ReactNode;
  details?: React.ReactNode;
  focusInvalid?: boolean;
  tone?: React.ComponentProps<typeof Alert>["tone"];
}) {
  const slot = useContext(FeedbackContext);
  const [expanded, setExpanded] = useState(false);
  const host = slot?.host;
  useLayoutEffect(() => {
    if (!focusInvalid || !host) return;
    const field = host
      .closest('[role="dialog"]')
      ?.querySelector<HTMLElement>('[aria-invalid="true"]:not(:disabled)');
    if (!field) return;
    field.closest("details")?.setAttribute("open", "");
    field.focus();
  }, [focusInvalid, host, message, title]);
  const long = !!message && message.length > 180;
  const notice = (
    <Alert title={title} tone={tone} className="alauda-operation-alert">
      {long ? message.slice(0, 175).trimEnd() + "…" : message}
      {children}
      {(long || details) && (
        <Button size="sm" variant="link" onClick={() => setExpanded(true)}>
          View details
        </Button>
      )}
      {expanded && (
        <Dialog open onOpenChange={setExpanded}>
          <DialogContent>
            <DialogHeader>
              <DialogTitle>{title}</DialogTitle>
              <DialogDescription>Operation details</DialogDescription>
            </DialogHeader>
            <DialogBody className="alauda-feedback-details">
              {message}
              {details}
            </DialogBody>
            <DialogFooter>
              <Button onClick={() => setExpanded(false)}>Close</Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </Alert>
  );
  return slot?.host ? createPortal(notice, slot.host) : notice;
}

type FormState = { dirty: boolean; saving: boolean };
const DismissContext = createContext<{
  request: (close: () => void) => void;
  register: (getState: () => FormState) => () => void;
} | null>(null);

export function useDialogFormState(state: FormState) {
  const context = useContext(DismissContext);
  const latest = useRef(state);
  latest.current = state;
  useEffect(() => context?.register(() => latest.current), [context?.register]);
}

export function DialogCancel({ onClick, ...props }: ButtonProps) {
  const dismiss = useContext(DismissContext);
  return (
    <Button
      {...props}
      onClick={(event) => {
        if (dismiss && onClick) dismiss.request(() => onClick(event));
        else onClick?.(event);
      }}
    />
  );
}

function formSnapshot(content: HTMLElement | null) {
  return JSON.stringify(
    Array.from(
      content?.querySelectorAll<HTMLElement>(
        'form input, form select, form textarea, form [role="switch"], form [role="checkbox"], form [data-dialog-value]',
      ) ?? [],
    )
      .filter(
        (field) =>
          field.closest('[role="dialog"]') === content &&
          !field.closest("[data-dialog-transient]"),
      )
      .map((field) => {
        if (
          field instanceof HTMLInputElement &&
          ["radio", "checkbox"].includes(field.type)
        )
          return field.checked;
        if (field instanceof HTMLSelectElement && field.multiple)
          return Array.from(field.selectedOptions, (option) => option.value);
        if (
          field instanceof HTMLInputElement ||
          field instanceof HTMLSelectElement ||
          field instanceof HTMLTextAreaElement
        )
          return field.value;
        return field.dataset.dialogValue ?? field.getAttribute("aria-checked");
      }),
  );
}

export function DialogContent({
  className,
  overlayClassName,
  children,
  size = "md",
  placement = "center",
  density,
  onOpenAutoFocus,
  onCloseAutoFocus,
  onEscapeKeyDown,
  onPointerDownOutside,
  onInteractOutside,
  dismissLocked = false,
  dismissDirty,
  formKey,
  ...props
}: React.ComponentPropsWithoutRef<typeof DialogPrimitive.Content> & {
  overlayClassName?: string;
  size?: "sm" | "md" | "lg";
  placement?: "center" | "right";
  density?: "compact";
  dismissLocked?: boolean;
  dismissDirty?: boolean;
  formKey?: string;
}) {
  const opener = useRef<HTMLElement | null>(null);
  const content = useRef<HTMLDivElement>(null);
  const [feedbackHost, setFeedbackHost] = useState<HTMLDivElement | null>(null);
  const [invalidField, setInvalidField] = useState<
    HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement
  >();
  const closer = useRef<HTMLButtonElement>(null);
  const explicitState = useRef<(() => FormState) | null>(null);
  const initialForm = useRef("[]");
  useLayoutEffect(() => {
    initialForm.current = formSnapshot(content.current);
  }, [formKey]);
  const [discard, setDiscard] = useState<(() => void) | null>(null);
  const register = useRef((getState: () => FormState) => {
    explicitState.current = getState;
    return () => {
      if (explicitState.current === getState) explicitState.current = null;
    };
  });
  function formState(): FormState {
    const registered = explicitState.current?.();
    return {
      dirty:
        registered?.dirty ??
        dismissDirty ??
        formSnapshot(content.current) !== initialForm.current,
      saving:
        dismissLocked ||
        (registered?.saving ??
          Boolean(
            content.current?.querySelector(
              'form [type="submit"][aria-busy="true"], form[data-dialog-saving="true"]',
            ),
          )),
    };
  }
  function request(close: () => void) {
    const { dirty, saving } = formState();
    if (saving) return;
    if (dirty) setDiscard(() => close);
    else close();
  }
  // Capture the external opener before nested focus scopes or autoFocus fields move focus.
  const activeElement = document.activeElement;
  if (
    activeElement instanceof HTMLElement &&
    activeElement !== document.body &&
    !opener.current &&
    !content.current?.contains(activeElement) &&
    !activeElement.closest('[role="menu"]')
  )
    opener.current = activeElement;
  return (
    <DialogPrimitive.Portal>
      <DialogPrimitive.Overlay className={cn("alauda-dialog-overlay", overlayClassName)} />
      <DialogPrimitive.Content
        ref={content}
        data-time-overlay-root=""
        onInvalidCapture={(event) => {
          const field = event.target;
          if (!(
            field instanceof HTMLInputElement ||
            field instanceof HTMLSelectElement ||
            field instanceof HTMLTextAreaElement
          ))
            return;
          if (field.form?.dataset.validationFeedback === "custom") return;
          if (
            field.closest('[role="dialog"]') !== content.current ||
            field.form?.querySelector(
              "input:invalid, select:invalid, textarea:invalid",
            ) !== field
          )
            return;
          field.closest("details")?.setAttribute("open", "");
          setInvalidField(field);
          field.focus();
        }}
        onChangeCapture={(event) => {
          if (
            invalidField &&
            event.target === invalidField &&
            invalidField.validity.valid
          )
            setInvalidField(undefined);
        }}
        onSubmitCapture={() => setInvalidField(undefined)}
        onPointerDownOutside={(event) => {
          event.preventDefault();
          onPointerDownOutside?.(event);
        }}
        onInteractOutside={(event) => {
          event.preventDefault();
          onInteractOutside?.(event);
        }}
        onEscapeKeyDown={(event) => {
          const { dirty, saving } = formState();
          if (dirty || saving) event.preventDefault();
          else onEscapeKeyDown?.(event);
        }}
        onOpenAutoFocus={(event) => {
          initialForm.current = formSnapshot(content.current);
          onOpenAutoFocus?.(event);
        }}
        onCloseAutoFocus={(event) => {
          onCloseAutoFocus?.(event);
          const trigger = opener.current;
          opener.current = null;
          if (
            !event.defaultPrevented &&
            trigger?.isConnected &&
            trigger !== document.body
          ) {
            event.preventDefault();
            trigger.focus();
          }
        }}
        data-size={size}
        data-placement={placement}
        data-density={density}
        className={cn(
          "alauda-dialog fixed z-50 border border-[var(--border)] bg-[var(--surface)] text-[var(--text)] shadow-[var(--shadow-dialog)] focus:outline-none",
          placement === "center"
            ? "left-1/2 top-1/2 -translate-x-1/2 -translate-y-1/2"
            : "right-0 top-0",
          className,
        )}
        {...props}
      >
        <DismissContext.Provider
          value={{ request, register: register.current }}
        >
          <FeedbackContext.Provider
            value={{ host: feedbackHost, setHost: setFeedbackHost }}
          >
            {children}
            {invalidField?.isConnected && !invalidField.validity.valid && (
              <DialogFeedback
                title={
                  "Check " +
                  (invalidField.labels?.[0]?.querySelector("span")
                    ?.textContent ??
                    (invalidField.name || "the highlighted field"))
                }
                message={invalidField.validationMessage}
              />
            )}
          </FeedbackContext.Provider>
          <DialogPrimitive.Close ref={closer} hidden tabIndex={-1} />
          <IconButton
            className="alauda-dialog-close"
            label="Close dialog"
            variant="ghost"
            onClick={() => request(() => closer.current?.click())}
          >
            <X size={16} />
          </IconButton>
          {discard && (
            <ConfirmationDialog
              title="Discard unsaved changes?"
              description="You have unsaved changes. Closing this window will discard your modifications."
              pending={false}
              cancelLabel="Continue editing"
              confirmLabel="Discard changes"
              onCancel={() => setDiscard(null)}
              onConfirm={() => {
                setDiscard(null);
                discard();
              }}
            />
          )}
        </DismissContext.Provider>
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
    <ScrollArea
      className="alauda-dialog-scroll"
      viewportClassName="alauda-dialog-viewport"
    >
      <div className={cn("alauda-dialog-body", className)} {...props} />
    </ScrollArea>
  );
}
export function DialogFooter({
  className,
  ...props
}: React.HTMLAttributes<HTMLDivElement>) {
  const slot = useContext(FeedbackContext);
  return (
    <>
      {slot && <div ref={slot.setHost} className="alauda-dialog-feedback" />}
      <div
        className={cn(
          "alauda-dialog-footer flex flex-wrap justify-end gap-2 border-t border-[var(--border)]",
          className,
        )}
        {...props}
      />
    </>
  );
}

export function ConfirmationDialog({
  title,
  description,
  pending,
  error,
  cancelLabel = "Cancel",
  confirmLabel = "Delete",
  onCancel,
  onConfirm,
}: {
  title: string;
  description: string;
  pending: boolean;
  error?: string;
  cancelLabel?: string;
  confirmLabel?: string;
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
        dismissLocked={pending}
        onOpenAutoFocus={(event) => {
          event.preventDefault();
          cancel.current?.focus();
        }}
      >
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{description}</DialogDescription>
        </DialogHeader>
        {error && <DialogFeedback title={title + " failed"} message={error} />}
        <DialogFooter>
          <Button ref={cancel} onClick={onCancel} disabled={pending}>
            {cancelLabel}
          </Button>
          <Button variant="danger" onClick={onConfirm} loading={pending}>
            {confirmLabel}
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
