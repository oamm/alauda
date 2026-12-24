import { FormField, Input, Select, Switch } from "./ui";
import {
  endpointKinds,
  getEndpointKindCapabilities,
  supportsEndpointPath,
  endpointPath,
  validateEndpoint,
  type EndpointFormValue,
  type EndpointErrors,
} from "../lib/endpoint-form";

export function EndpointEditor({
  value,
  onChange,
  existingNames = [],
  errors = {},
  disabled = false,
  primaryLocked = false,
}: {
  value: EndpointFormValue;
  onChange: (value: EndpointFormValue) => void;
  existingNames?: string[];
  errors?: EndpointErrors;
  disabled?: boolean;
  primaryLocked?: boolean;
}) {
  const validation = { ...validateEndpoint(value, existingNames), ...errors };
  const suggestedPort = getEndpointKindCapabilities(value.kind)?.suggestedPort;
  const change = (patch: Partial<EndpointFormValue>) =>
    onChange({ ...value, ...patch });
  return (
    <>
      <div className="instance-endpoint-fields">
        <FormField
          label="Endpoint name"
          hint="Unique within this instance."
          error={validation.name}
        >
          <Input
            required
            disabled={disabled}
            value={value.name}
            onChange={(event) => change({ name: event.target.value })}
          />
        </FormField>
        <FormField label="Endpoint type" error={validation.kind}>
          <Select
            disabled={disabled}
            value={value.kind}
            onChange={(event) =>
              change({
                kind: event.target.value,
                path: endpointPath(event.target.value, value.path),
              })
            }
          >
            {endpointKinds.map(([kind, text]) => (
              <option key={kind} value={kind}>
                {text}
              </option>
            ))}
          </Select>
        </FormField>
        <FormField
          label="Port"
          hint={suggestedPort ? `Typical port ${suggestedPort}.` : undefined}
          error={validation.port}
          className={
            supportsEndpointPath(value.kind)
              ? undefined
              : "instance-endpoint-port"
          }
        >
          <Input
            required
            disabled={disabled}
            type="number"
            min={1}
            max={65535}
            step={1}
            value={value.port || ""}
            onChange={(event) => change({ port: Number(event.target.value) })}
          />
        </FormField>
        {supportsEndpointPath(value.kind) ? (
          <FormField label="Path" error={validation.path}>
            <Input
              disabled={disabled}
              value={value.path}
              onChange={(event) => change({ path: event.target.value })}
            />
          </FormField>
        ) : null}
      </div>
      <div className="instance-endpoint-switches">
        <FormField
          label="Primary endpoint"
          error={validation.primary}
          hint={
            primaryLocked
              ? "A single registration endpoint is automatically primary."
              : undefined
          }
        >
          <Switch
            disabled={disabled || primaryLocked}
            checked={value.primary}
            onCheckedChange={(primary) => change({ primary })}
          />
        </FormField>
        <FormField label="Endpoint enabled" error={validation.enabled}>
          <Switch
            disabled={disabled}
            checked={value.enabled}
            onCheckedChange={(enabled) => change({ enabled })}
          />
        </FormField>
      </div>
    </>
  );
}
