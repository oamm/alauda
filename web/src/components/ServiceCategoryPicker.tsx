import type { Service, ServiceCategory } from "../api";
import { FormField, Select, SelectList } from "./ui";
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
  const selected = categories.some(({ id }) => id === value) ? value : "";
  const options = [
    ...(selected ? [] : [{ value: "", label: "Select a category" }]),
    ...categories.map((item) => ({
      value: item.id,
      label: item.name,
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
      <FormField label={label}>
        <SelectList
          options={options}
          disabled={disabled}
          searchLabel={categories.length > 12 ? "Search categories" : undefined}
          value={selected}
          onChange={(id) => {
            if (id) onChange(id);
          }}
        />
      </FormField>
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
  if (
    services.length <= 12 &&
    !services.some(({ category }) => Boolean(category))
  )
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
        disabled={disabled}
        searchLabel={services.length > 12 ? "Search services" : undefined}
        onChange={onChange}
        options={[
          { value: "", label: emptyLabel },
          ...services.map((service) => ({
            value: service.id,
            label: service.displayName || service.name,
            content: <ServiceIdentity service={service} />,
          })),
        ]}
      />
    </fieldset>
  );
}
