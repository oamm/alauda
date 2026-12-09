import { useEffect, useState } from "react";
import { Activity, Database, Globe, Network, Radio } from "lucide-react";
import type { HealthCheckRecord } from "../api";
import { diagnosticTarget } from "../components/HealthDiagnostics";
import { ActionMenu, FormField, Select } from "../components/ui";

export const monitorStates = [
  "healthy",
  "degraded",
  "unhealthy",
  "unknown",
  "pending",
  "disabled",
] as const;

export function monitorType(type: string) {
  const name = type.replace("HEALTH_CHECK_TYPE_", "");
  return (
    (
      {
        POSTGRES: "PostgreSQL",
        MYSQL: "MySQL",
        SQL_SERVER: "SQL Server",
        REDIS: "Redis",
        MONGODB: "MongoDB",
        KAFKA: "Kafka",
        RABBITMQ: "RabbitMQ",
      } as Record<string, string>
    )[name] || name
  );
}
export function TypeIcon({ type }: { type: string }) {
  const name = monitorType(type);
  const Icon = /HTTP/.test(name)
    ? Globe
    : /PostgreSQL|Redis|MongoDB|SQL/.test(name)
      ? Database
      : /Kafka|RabbitMQ|NATS/.test(name)
        ? Radio
        : /DNS|TCP|TLS/.test(name)
          ? Network
          : Activity;
  return <Icon className="monitor-type-icon" size={18} aria-hidden="true" />;
}
export function monitorAddress(item: HealthCheckRecord) {
  return diagnosticTarget(item.address, item.port);
}
export function currentState(item: HealthCheckRecord) {
  return (
    item.monitorStatus ??
    (!item.enabled ? "disabled" : item.latestResultAt ? "unknown" : "pending")
  );
}
export function MonitorChoice({
  label,
  value,
  onChange,
  options,
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  options: [string, string][];
}) {
  return (
    <FormField label={label}>
      <Select value={value} onChange={(event) => onChange(event.target.value)}>
        {options.map(([id, name]) => (
          <option key={id} value={id}>
            {name}
          </option>
        ))}
      </Select>
    </FormField>
  );
}

export function useMonitorData<T>(
  key: string,
  load: (signal: AbortSignal) => Promise<T>,
  revision: number,
) {
  const [request, setRequest] = useState<{
    key: string;
    revision: number;
    data?: T;
    error?: string;
  }>();
  useEffect(() => {
    if (!key) return;
    const controller = new AbortController();
    load(controller.signal)
      .then((data) => {
        if (!controller.signal.aborted) setRequest({ key, revision, data });
      })
      .catch((error) => {
        if (!controller.signal.aborted)
          setRequest({
            key,
            revision,
            error: error instanceof Error ? error.message : "Request failed.",
          });
      });
    return () => controller.abort();
  }, [key, revision]);
  const current = request?.key === key ? request : undefined;
  return {
    data: current?.data,
    error: current?.revision === revision ? current.error : undefined,
    loading: Boolean(key && current?.revision !== revision),
  };
}

export type MonitorOperations = {
  canWrite: boolean;
  canExecute: boolean;
  busy: string;
  open: (id: string) => void;
  edit: (item: HealthCheckRecord) => void;
  run: (item: HealthCheckRecord) => void;
  toggle: (item: HealthCheckRecord) => void;
  remove: (item: HealthCheckRecord) => void;
};
export function canRun(item: HealthCheckRecord, ops: MonitorOperations) {
  return (
    ops.canExecute &&
    currentState(item) !== "disabled" &&
    item.executionSource !== "Agent"
  );
}
export function MonitorActions({
  item,
  ops,
  detail = false,
}: {
  item: HealthCheckRecord;
  ops: MonitorOperations;
  detail?: boolean;
}) {
  const items = [
    ...(!detail
      ? [{ label: "View details", onSelect: () => ops.open(item.id) }]
      : []),
    ...(!detail && canRun(item, ops)
      ? [
          {
            label: "Run now",
            disabled: !!ops.busy,
            onSelect: () => ops.run(item),
          },
        ]
      : []),
    ...(!detail && ops.canWrite
      ? [
          {
            label: "Edit",
            disabled: !!ops.busy,
            onSelect: () => ops.edit(item),
          },
        ]
      : []),
    ...(ops.canWrite
      ? [
          {
            label: item.enabled ? "Disable" : "Enable",
            disabled: !!ops.busy,
            onSelect: () => ops.toggle(item),
          },
          {
            label: "Delete",
            destructive: true,
            disabled: !!ops.busy,
            onSelect: () => ops.remove(item),
          },
        ]
      : []),
  ];
  return items.length ? (
    <ActionMenu label={`Actions for ${item.name}`} items={items} />
  ) : null;
}
