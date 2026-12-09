import * as Popover from "@radix-ui/react-popover";
import { Check, ChevronDown } from "lucide-react";
import { useId, useLayoutEffect, useState, type ReactNode } from "react";
import { useFieldControl } from "./form";

export function SelectList({
  options,
  value,
  onChange,
}: {
  options: ReadonlyArray<{ value: string; content: ReactNode }>;
  value: string;
  onChange: (value: string) => void;
}) {
  const id = useId();
  const valueId = `${id}-value`;
  const field = useFieldControl({ "aria-describedby": valueId });
  const [open, setOpen] = useState(false);
  const [portalContainer, setPortalContainer] = useState<HTMLElement | null>(null);
  const [active, setActive] = useState(0);
  const selected = Math.max(
    0,
    options.findIndex((option) => option.value === value),
  );
  const activeId = open && options[active] ? `${id}-${active}` : undefined;

  useLayoutEffect(() => {
    if (activeId) {
      document.getElementById(activeId)?.scrollIntoView?.({ block: "nearest" });
    }
  }, [activeId]);

  function select(index: number) {
    const option = options[index];
    if (!option) return;
    setOpen(false);
    onChange(option.value);
  }

  return (
    <Popover.Root
      open={open}
      onOpenChange={(next) => {
        if (next) setActive(selected);
        setOpen(next);
      }}
    >
      <Popover.Trigger
        ref={(node) => setPortalContainer(node?.closest<HTMLElement>('[role="dialog"]') ?? null)}
        {...field}
        type="button"
        disabled={options.length === 0}
        role="combobox"
        data-dialog-value={value}
        aria-haspopup="listbox"
        aria-activedescendant={activeId}
        className="alauda-control alauda-select-list-trigger"
        onKeyDown={(event) => {
          if (!options.length) return;
          switch (event.key) {
            case "ArrowDown":
            case "ArrowUp": {
              const step = event.key === "ArrowDown" ? 1 : -1;
              setActive(
                open
                  ? Math.min(options.length - 1, Math.max(0, active + step))
                  : selected,
              );
              setOpen(true);
              break;
            }
            case "Home":
            case "End":
              setActive(event.key === "Home" ? 0 : options.length - 1);
              setOpen(true);
              break;
            case "Enter":
            case " ":
              if (!open) return;
              select(active);
              break;
            case "Escape":
              if (!open) return;
              setOpen(false);
              break;
            case "Tab":
              if (open) setOpen(false);
              return;
            default:
              return;
          }
          event.preventDefault();
        }}
      >
        <span id={valueId} className="alauda-select-list-value">
          {options[selected]?.content ?? "No options"}
        </span>
        <ChevronDown size={14} aria-hidden="true" />
      </Popover.Trigger>
      <Popover.Portal container={portalContainer}>
        <Popover.Content
          role="listbox"
          aria-labelledby={field["aria-labelledby"]}
          align="start"
          sideOffset={4}
          collisionPadding={8}
          className="alauda-options alauda-select-list"
          onOpenAutoFocus={(event) => event.preventDefault()}
          onCloseAutoFocus={(event) => event.preventDefault()}
        >
          {options.map((option, index) => (
            <div
              key={option.value}
              id={`${id}-${index}`}
              role="option"
              aria-selected={selected === index}
              data-highlighted={active === index ? "" : undefined}
              className="alauda-select-list-option"
              onPointerDown={(event) => event.preventDefault()}
              onPointerMove={(event) => {
                if (event.pointerType === "mouse") setActive(index);
              }}
              onClick={() => select(index)}
            >
              {option.content}
              {selected === index && (
                <Check
                  size={14}
                  className="alauda-select-list-check"
                  aria-hidden="true"
                />
              )}
            </div>
          ))}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
