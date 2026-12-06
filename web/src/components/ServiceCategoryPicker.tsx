import { useState } from "react";
import type { Service, ServiceCategory } from "../api";
import { FormField, SearchInput, Select, SelectList } from "./ui";
import { ServiceCategoryIcon, ServiceIdentity } from "./ServiceCategoryIcon";

export function ServiceCategoryPicker({
  categories,
  value,
  onChange,
  disabled,
  label = "Category",
}: {
  categories: ServiceCategory[];
  value: string;
  onChange: (value: string) => void;
  disabled?: boolean;
  label?: string;
}) {
  const [query, setQuery] = useState("");
  const selected = categories.some(({ id }) => id === value) ? value : "";
  const search = query.trim().toLowerCase();
  const filtered = categories.filter(
    (item) => item.id === selected || item.name.toLowerCase().includes(search),
  );
  const options = [
    ...(selected ? [] : [{ value: "", content: "Select a category" }]),
    ...filtered.map((item) => ({
      value: item.id,
      content: (
        <span className="service-category-label">
          <ServiceCategoryIcon category={item} />
          {item.name}
        </span>
      ),
    })),
  ];
  if (!categories.length)
    return <p className="service-category-muted">No categories available.</p>;
  return (
    <fieldset disabled={disabled} className="service-category-picker">
      {categories.length > 16 && (
        <SearchInput
          data-dialog-transient=""
          aria-label="Search categories"
          placeholder="Search categories…"
          value={query}
          onChange={(event) => setQuery(event.target.value)}
        />
      )}
      <FormField label={label}>
        <SelectList
          options={options}
          value={selected}
          onChange={(id) => {
            if (id) onChange(id);
          }}
        />
      </FormField>
      {search &&
        !categories.some((item) =>
          item.name.toLowerCase().includes(search),
        ) && (
          <p className="service-category-muted" role="status">
            No matching categories.
          </p>
        )}
    </fieldset>
  );
}

export function ServiceIdentityPicker({
  services,
  value,
  onChange,
  disabled,
  emptyLabel = "All services",
}: {
  services: Service[];
  value: string;
  onChange: (value: string) => void;
  disabled?: boolean;
  emptyLabel?: string;
}) {
  if (!services.some(({ category }) => Boolean(category)))
    return (
      <Select
        value={value}
        disabled={disabled}
        onChange={(event) => onChange(event.target.value)}
      >
        <option value="">{emptyLabel}</option>
        {services.map((service) => (
          <option value={service.id} key={service.id}>
            {service.displayName || service.name}
          </option>
        ))}
      </Select>
    );
  return (
    <fieldset disabled={disabled} className="service-category-picker">
      <SelectList
        value={value}
        onChange={onChange}
        options={[
          { value: "", content: emptyLabel },
          ...services.map((service) => ({
            value: service.id,
            content: <ServiceIdentity service={service} />,
          })),
        ]}
      />
    </fieldset>
  );
}
