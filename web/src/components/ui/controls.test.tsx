import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { Select } from "./controls";
import { FormField } from "./form";
import { SelectList } from "./select-list";

it("keeps the shared select in the native form contract", () => {
  const onChange = vi.fn();
  render(
    <form aria-label="Deployment">
      <FormField label="Environment" hint="Applies to this deployment">
        <Select
          name="environment"
          defaultValue="dev"
          required
          onChange={onChange}
        >
          <option value="dev">Development</option>
          <option value="prod">Production</option>
          <option disabled value="retired">
            Retired
          </option>
        </Select>
      </FormField>
    </form>,
  );
  const select = screen.getByRole<HTMLSelectElement>("combobox", {
    name: "Environment",
  });
  expect(select).toHaveAccessibleDescription("Applies to this deployment");
  expect(select).toBeRequired();
  expect(screen.getByRole("option", { name: "Retired" })).toBeDisabled();
  fireEvent.change(select, { target: { value: "prod" } });
  expect(onChange).toHaveBeenCalledOnce();
  expect(
    new FormData(screen.getByRole<HTMLFormElement>("form")).get("environment"),
  ).toBe("prod");
});

it("moves the active option without committing and closes on Escape", () => {
  const onChange = vi.fn();
  render(
    <FormField label="Health">
      <SelectList
        options={[
          { value: "", content: "All statuses" },
          { value: "healthy", content: "Healthy" },
        ]}
        value=""
        onChange={onChange}
      />
    </FormField>,
  );
  const trigger = screen.getByRole("combobox", { name: "Health" });
  trigger.focus();
  fireEvent.keyDown(trigger, { key: "ArrowDown" });
  fireEvent.keyDown(trigger, { key: "ArrowDown" });
  expect(screen.getByRole("listbox")).toHaveAttribute(
    "id",
    trigger.getAttribute("aria-controls"),
  );
  expect(screen.getByRole("option", { name: "Healthy" })).toHaveAttribute(
    "id",
    trigger.getAttribute("aria-activedescendant"),
  );
  expect(onChange).not.toHaveBeenCalled();
  fireEvent.keyDown(trigger, { key: "Escape" });
  expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
  expect(trigger).toHaveFocus();
  fireEvent.keyDown(trigger, { key: "End" });
  fireEvent.keyDown(trigger, { key: "Enter" });
  expect(onChange).toHaveBeenCalledWith("healthy");
});

it("keeps an empty option list safe and unavailable", () => {
  render(
    <FormField label="Health">
      <SelectList options={[]} value="" onChange={vi.fn()} />
    </FormField>,
  );
  const trigger = screen.getByRole("combobox", { name: "Health" });
  expect(trigger).toBeDisabled();
  expect(trigger).toHaveAccessibleDescription("No options");
});

it("filters groups and commits the original value while skipping disabled options", async () => {
  const onChange = vi.fn();
  render(
    <FormField label="Type">
      <SelectList
        value="http"
        searchLabel="Search type"
        onChange={onChange}
        groups={[
          {
            label: "Applications",
            options: [{ value: "http", label: "HTTP" }],
          },
          {
            label: "Databases",
            options: [
              { value: "old", label: "SQL retired", disabled: true },
              { value: "pg", label: "PostgreSQL" },
            ],
          },
        ]}
      />
    </FormField>,
  );
  fireEvent.click(screen.getByRole("combobox", { name: "Type" }));
  const search = screen.getByRole("combobox", { name: "Search type" });
  expect(search).toHaveFocus();
  fireEvent.change(search, { target: { value: "sql" } });
  expect(
    screen.queryByRole("group", { name: "Applications" }),
  ).not.toBeInTheDocument();
  expect(screen.getByRole("option", { name: "SQL retired" })).toHaveAttribute(
    "aria-disabled",
    "true",
  );
  fireEvent.keyDown(search, { key: "Enter" });
  expect(onChange).toHaveBeenCalledOnce();
  expect(onChange).toHaveBeenCalledWith("pg");
});
