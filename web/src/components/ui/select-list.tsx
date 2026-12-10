import * as Popover from "@radix-ui/react-popover";
import { Check, ChevronDown } from "lucide-react";
import {
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from "react";
import { cn } from "../../lib/utils";
import { useFieldControl } from "./form";
import "./select-list.css";

export type SelectOption = {
  value: string;
  label?: string;
  searchText?: string;
  triggerContent?: ReactNode;
  content?: ReactNode;
  disabled?: boolean;
};
export type SelectGroup = { label: string; options: readonly SelectOption[] };

type PickerProps = {
  options?: readonly SelectOption[];
  groups?: readonly SelectGroup[];
  placeholder?: string;
  searchLabel?: string;
  onSearchChange?: (value: string) => void;
  emptyMessage?: string;
  disabled?: boolean;
  className?: string;
  id?: string;
  "aria-label"?: string;
};

type SelectListProps = PickerProps & {
  value: string;
  onChange: (value: string) => void;
};
type MultiSelectProps = PickerProps & {
  value: string[];
  onValueChange: (value: string[]) => void;
};

export function SelectList({ value, onChange, ...props }: SelectListProps) {
  return <OptionPicker {...props} value={[value]} onSelect={onChange} />;
}

export function MultiSelect({
  value,
  onValueChange,
  placeholder = "Select options",
  ...props
}: MultiSelectProps) {
  return (
    <OptionPicker
      {...props}
      multiple
      value={value}
      onSelect={(choice) =>
        onValueChange(
          value.includes(choice)
            ? value.filter((item) => item !== choice)
            : [...value, choice],
        )
      }
      placeholder={placeholder}
    />
  );
}

function OptionPicker({
  options = [],
  groups = [],
  value,
  onSelect,
  multiple = false,
  placeholder = "No options",
  searchLabel,
  onSearchChange,
  emptyMessage = "No matching options",
  disabled,
  className,
  ...props
}: PickerProps & {
  value: readonly string[];
  onSelect: (value: string) => void;
  multiple?: boolean;
}) {
  const id = useId();
  const valueId = id + "-value";
  const listId = id + "-list";
  const field = useFieldControl({ ...props, "aria-describedby": valueId });
  const trigger = useRef<HTMLButtonElement>(null);
  const search = useRef<HTMLInputElement>(null);
  const viewport = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);
  const [filter, setFilter] = useState("");
  const [activeValue, setActiveValue] = useState<string>();
  const [keyboardScroll, setKeyboardScroll] = useState(false);

  const sections = [
    ...(options.length ? [{ label: "", options }] : []),
    ...groups,
  ];
  const all = sections.flatMap((section) => section.options);
  const indexes = new Map(all.map((option, index) => [option, index]));
  const query = filter.trim().toLocaleLowerCase();
  const visible = sections
    .map((section) => ({
      ...section,
      options: section.options.filter(
        (option) =>
          !query ||
          (
            option.searchText ??
            option.label ??
            (typeof option.content === "string" ? option.content : "")
          )
            .toLocaleLowerCase()
            .includes(query),
      ),
    }))
    .filter((section) => section.options.length);
  const enabled = visible
    .flatMap((section) => section.options)
    .filter((option) => !option.disabled);
  const active =
    enabled.find((option) => option.value === activeValue) ??
    enabled.find((option) => value.includes(option.value)) ??
    enabled[0];
  const optionId = (option: SelectOption) =>
    id + "-option-" + indexes.get(option);
  const activeId = active ? optionId(active) : undefined;

  useLayoutEffect(() => {
    if (!open || !keyboardScroll || !activeId || !viewport.current) return;
    const frame = viewport.current;
    const node = document.getElementById(activeId);
    if (!node) return;
    const bounds = frame.getBoundingClientRect();
    const row = node.getBoundingClientRect();
    const header =
      search.current?.parentElement?.getBoundingClientRect().height ?? 0;
    if (row.top < bounds.top + header)
      frame.scrollTop += row.top - bounds.top - header;
    else if (row.bottom > bounds.bottom)
      frame.scrollTop += row.bottom - bounds.bottom;
  }, [open, activeId, keyboardScroll]);

  function changeOpen(next: boolean) {
    setOpen(next);
    setActiveValue(undefined);
    setKeyboardScroll(next);
    if (!next) {
      setFilter("");
      onSearchChange?.("");
    }
  }

  function finish() {
    changeOpen(false);
    trigger.current?.focus({ preventScroll: true });
  }

  function select(option: SelectOption) {
    if (option.disabled) return;
    onSelect(option.value);
    if (!multiple) finish();
    else setActiveValue(option.value);
  }

  function navigate(event: KeyboardEvent<HTMLElement>) {
    if (disabled || (!open && !all.length && !onSearchChange)) return;
    switch (event.key) {
      case "ArrowDown":
      case "ArrowUp": {
        if (!open) changeOpen(true);
        else {
          const current = active ? enabled.indexOf(active) : -1;
          const next = current + (event.key === "ArrowDown" ? 1 : -1);
          setKeyboardScroll(true);
          setActiveValue(
            enabled[Math.min(enabled.length - 1, Math.max(0, next))]?.value,
          );
        }
        break;
      }
      case "Home":
      case "End":
        if (event.target === search.current && filter) return;
        if (!open) changeOpen(true);
        setKeyboardScroll(true);
        setActiveValue(
          enabled[event.key === "Home" ? 0 : enabled.length - 1]?.value,
        );
        break;
      case " ":
      case "Enter":
        if (!open || (event.key === " " && event.target === search.current))
          return;
        if (active) select(active);
        break;
      case "Escape":
        if (!open) return;
        finish();
        break;
      case "Tab":
        if (open) finish();
        return;
      default:
        return;
    }
    event.preventDefault();
  }

  const selected = all.filter((option) => value.includes(option.value));
  const label = (option: SelectOption) => option.content ?? option.label;
  return (
    <Popover.Root open={open} onOpenChange={changeOpen}>
      <Popover.Trigger
        ref={trigger}
        {...props}
        {...field}
        type="button"
        role={multiple ? undefined : "combobox"}
        disabled={disabled || (all.length === 0 && !onSearchChange)}
        aria-haspopup="listbox"
        aria-controls={open ? listId : undefined}
        aria-activedescendant={
          open && !searchLabel && !multiple ? activeId : undefined
        }
        data-dialog-value={value.join(",")}
        className={cn("alauda-control alauda-picker-trigger", className)}
        onKeyDown={navigate}
      >
        <span id={valueId} className="alauda-picker-value">
          {multiple
            ? selected.length
              ? selected.map((option) => option.label).join(", ")
              : placeholder
            : selected[0]
              ? selected[0].triggerContent ?? label(selected[0])
              : placeholder}
        </span>
        <ChevronDown size={14} aria-hidden="true" />
      </Popover.Trigger>
      <Popover.Portal
        container={trigger.current?.closest<HTMLElement>(".alauda-dialog")}
      >
        <Popover.Content
          role="group"
          align="start"
          sideOffset={4}
          collisionPadding={8}
          className="alauda-options alauda-picker"
          onOpenAutoFocus={(event) => {
            event.preventDefault();
            (search.current ?? (multiple ? list.current : null))?.focus({
              preventScroll: true,
            });
          }}
          onCloseAutoFocus={(event) => event.preventDefault()}
          onEscapeKeyDown={(event) => {
            event.preventDefault();
            finish();
          }}
        >
          <div
            ref={viewport}
            className="alauda-picker-viewport"
            onKeyDown={navigate}
          >
            {searchLabel && (
              <div className="alauda-picker-search">
                <input
                  ref={search}
                  type="search"
                  role="combobox"
                  aria-label={searchLabel}
                  aria-controls={listId}
                  aria-expanded={true}
                  aria-autocomplete="list"
                  aria-activedescendant={activeId}
                  placeholder={searchLabel + "…"}
                  className="alauda-control"
                  value={filter}
                  onChange={(event) => {
                    setFilter(event.target.value);
                    onSearchChange?.(event.target.value);
                    setActiveValue(undefined);
                    setKeyboardScroll(false);
                    if (viewport.current) viewport.current.scrollTop = 0;
                  }}
                />
              </div>
            )}
            <div
              id={listId}
              ref={list}
              role="listbox"
              tabIndex={multiple && !searchLabel ? -1 : undefined}
              aria-label={
                props["aria-label"] ??
                (field["aria-labelledby"] ? undefined : "Options")
              }
              aria-labelledby={field["aria-labelledby"]}
              aria-activedescendant={
                multiple && !searchLabel ? activeId : undefined
              }
              aria-multiselectable={multiple || undefined}
            >
              {visible.map((section, index) => {
                const headingId = id + "-group-" + index;
                return (
                  <div
                    key={section.label || `ungrouped-${index}`}
                    role={section.label ? "group" : undefined}
                    aria-labelledby={section.label ? headingId : undefined}
                    className={
                      section.label ? "alauda-picker-group" : undefined
                    }
                  >
                    {section.label && (
                      <div id={headingId} className="alauda-picker-heading">
                        {section.label}
                      </div>
                    )}
                    {section.options.map((option) => {
                      const picked = value.includes(option.value);
                      return (
                        <div
                          key={option.value}
                          id={optionId(option)}
                          role="option"
                          aria-selected={picked}
                          aria-disabled={option.disabled || undefined}
                          data-highlighted={active === option ? "" : undefined}
                          data-keyboard={
                            keyboardScroll &&
                            activeValue !== undefined &&
                            active === option
                              ? ""
                              : undefined
                          }
                          className="alauda-picker-option"
                          onPointerDown={(event) => {
                            if (event.pointerType === "mouse")
                              event.preventDefault();
                          }}
                          onPointerMove={(event) => {
                            if (
                              event.pointerType === "mouse" &&
                              !option.disabled
                            ) {
                              setKeyboardScroll(false);
                              setActiveValue(option.value);
                            }
                          }}
                          onClick={() => select(option)}
                        >
                          {multiple && <span className="alauda-picker-checkbox" aria-hidden="true">
                            {picked && <Check size={12} />}
                          </span>}
                          <span className={multiple ? "flex-1" : undefined}>{label(option)}</span>
                          {!multiple && picked && (
                            <Check
                              size={14}
                              className="alauda-picker-check"
                              aria-hidden="true"
                            />
                          )}
                        </div>
                      );
                    })}
                  </div>
                );
              })}
            </div>
            {!visible.length && (
              <p className="alauda-picker-empty" role="status">
                {emptyMessage}
              </p>
            )}
          </div>
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
