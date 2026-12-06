import { useEffect, useState, type ReactNode } from "react";
import {
  CircleCheck,
  CircleDashed,
  CircleHelp,
  CircleX,
  LoaderCircle,
  Lock,
  PauseCircle,
  ShieldAlert,
  TriangleAlert,
} from "lucide-react";
import { APIError, restRequest } from "../api";
import {
  Alert,
  Button,
  DialogBody,
  FormField,
  Input,
  Select,
  Skeleton,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "./ui";
import "./administration.css";

export const networkURL = "/api/v1/security/network-policies";
export const settingsURL = "/api/v1/settings";
export const maintenanceURL = settingsURL + "/maintenance";
export type Option = { value: string; label: string };
export type Page<T> = { items: T[]; nextPageToken: string };
export const options = (...labels: string[]) =>
  labels.map((label) => ({ value: label, label }));
export const errorText = (error: unknown) =>
  error instanceof Error ? error.message : "Request failed.";
export const date = (value?: string) =>
  value ? new Date(value).toLocaleString() : "Not available";
export const micros = (value?: number) =>
  value ? date(new Date(value / 1000).toISOString()) : "Not available";

export function send<T>(
  path: string,
  method: string,
  body: object,
  signal?: AbortSignal,
) {
  return restRequest<T>(path, { method, body: JSON.stringify(body), signal });
}

export function useAdminData<T>(path: string, revision = 0, keepPrevious = false) {
  const [result, setResult] = useState<{
    data?: T;
    error?: string;
    status?: number;
    path: string;
    revision: number;
  }>();
  useEffect(() => {
    if (!path) return;
    const controller = new AbortController();
    restRequest<T>(path, { signal: controller.signal }).then(
      (data) => {
        if (!controller.signal.aborted) setResult({ data, path, revision });
      },
      (error: unknown) => {
        if (!controller.signal.aborted) {
          const status = error instanceof APIError ? error.status : undefined;
          setResult(previous => ({
            error: errorText(error), status, path, revision,
            data: keepPrevious && previous?.path === path && ![401, 403, 404].includes(status ?? 0) ? previous.data : undefined,
          }));
        }
      },
    );
    return () => controller.abort();
  }, [path, revision, keepPrevious]);
  const current =
    result?.path === path && result.revision === revision ? result : undefined;
  return {
    data: current?.data ?? (keepPrevious && result?.path === path && !current ? result.data : undefined),
    error: current?.error,
    status: current?.status,
    loading: Boolean(path && !current),
  };
}

export function useAdminPage<T>(
  path: string,
  filters: Record<string, string>,
  revision?: number,
) {
  const key = JSON.stringify(filters);
  const [size, setSize] = useState("25");
  const [position, setPosition] = useState({ key, tokens: [""] });
  const tokens = position.key === key ? position.tokens : [""];
  const query = new URLSearchParams(
    Object.entries(filters).filter(([, value]) => value),
  );
  query.set("pageSize", size);
  if (tokens[tokens.length - 1])
    query.set("pageToken", tokens[tokens.length - 1]);
  const result = useAdminData<Page<T>>(path ? path + "?" + query : "", revision);
  const pagination = (
    <div className="admin-pagination">
      <Choice
        label="Rows per page"
        value={size}
        choices={options("25", "50", "100")}
        set={(value) => {
          setSize(value);
          setPosition({ key, tokens: [""] });
        }}
      />
      <div className="admin-actions">
        <Button
          size="sm"
          disabled={tokens.length === 1}
          onClick={() => setPosition({ key, tokens: tokens.slice(0, -1) })}
        >
          Previous
        </Button>
        <Button
          size="sm"
          disabled={!result.data?.nextPageToken}
          onClick={() =>
            setPosition({
              key,
              tokens: [...tokens, result.data!.nextPageToken],
            })
          }
        >
          Next
        </Button>
      </div>
    </div>
  );
  return { ...result, pagination: result.data?.items.length ? pagination : null };
}

export function Choice({
  label,
  value,
  choices,
  set,
  placeholder,
  required,
  disabled,
}: {
  label: string;
  value: string;
  choices: Option[];
  set: (v: string) => void;
  placeholder?: string;
  required?: boolean;
  disabled?: boolean;
}) {
  return (
    <FormField label={label}>
      <Select
        value={value}
        required={required}
        disabled={disabled}
        onChange={(e) => set(e.target.value)}
      >
        {placeholder !== undefined && (
          <option value="" disabled={required}>
            {placeholder}
          </option>
        )}
        {choices.map((o) => (
          <option key={o.value} value={o.value}>
            {o.label}
          </option>
        ))}
      </Select>
    </FormField>
  );
}

export function Field({
  label,
  value,
  set,
  type = "text",
  required,
  placeholder,
  disabled,
  maxLength,
}: {
  label: string;
  value: string | number;
  set: (v: string) => void;
  type?: string;
  required?: boolean;
  placeholder?: string;
  disabled?: boolean;
  maxLength?: number;
}) {
  return (
    <FormField label={label}>
      <Input
        type={type}
        value={value}
        onChange={(e) => set(e.target.value)}
        required={required}
        placeholder={placeholder}
        disabled={disabled}
        maxLength={maxLength}
      />
    </FormField>
  );
}

export function Metrics({
  items,
}: {
  items: { label: string; value: ReactNode; note?: ReactNode }[];
}) {
  return (
    <div className="admin-metrics" data-count={items.length}>
      {items.map(({ label, value, note }) => (
        <div className="admin-metric" key={label}>
          <span>{label}</span>
          <strong>{value}</strong>
          {note && <small>{note}</small>}
        </div>
      ))}
    </div>
  );
}

export function State({ value }: { value: string }) {
  const [Icon, tone] =
    value === "Protected"
      ? [Lock, "neutral"]
      : ["Allow", "Allowed", "Completed", "Active","Approved","Connected","Passed"].includes(value)
        ? [CircleCheck, "success"]
        : ["Deny", "Denied", "Failed","Authentication failed","Connection failed","Unavailable"].includes(value)
          ? [CircleX, "danger"]
          : ["Running", "Testing"].includes(value)
            ? [LoaderCircle, "info"]
            : value === "Not configured"
              ? [CircleDashed, "neutral"]
              : ["Access denied", "Credentials unavailable"].includes(value)
                ? [TriangleAlert, "warning"]
                : ["Not verified", "Configured"].includes(value)
                  ? [CircleHelp, "info"]
            : ["Paused", "Disabled", "Skipped"].includes(value)
              ? [PauseCircle, "neutral"]
              : [
                    "Expired",
                    "Invalid configuration",
                    "Approval required",
                    "Indeterminate",
                    "Blocked",
                    "Partially completed",
                  ].includes(value)
                ? [ShieldAlert, "warning"]
                : [CircleHelp, "neutral"];
  return (
    <span className="admin-state" data-tone={tone}>
      <Icon size={16} aria-hidden="true" />
      {value}
    </span>
  );
}

export function AdminTable({
  label,
  columns,
  rows,
  error,
  loading,
  empty = "No records found.",
}: {
  label: string;
  columns: string[];
  rows: ReactNode[][];
  error?: string;
  loading?: boolean;
  empty?: ReactNode;
}) {
  if (error)
    return (
      <Alert tone="danger" title="Data unavailable">
        {error}
      </Alert>
    );
  if (loading)
    return (
      <Skeleton
        className="h-24"
        aria-label={`Loading ${label.toLowerCase()}`}
      />
    );
  return (
    <Table aria-label={label} className="admin-table">
      <TableHeader>
        <TableRow>
          {columns.map((value, i) => (
            <TableHead key={i}>{value}</TableHead>
          ))}
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.length ? (
          rows.map((row, i) => (
            <TableRow key={i}>
              {row.map((item, j) => (
                <TableCell key={j}>{item}</TableCell>
              ))}
            </TableRow>
          ))
        ) : (
          <TableRow>
            <TableCell colSpan={columns.length}>{empty}</TableCell>
          </TableRow>
        )}
      </TableBody>
    </Table>
  );
}

export function SplitEditor({
  configuration,
  preview,
}: {
  configuration: ReactNode;
  preview: ReactNode;
}) {
  return (
    <DialogBody className="admin-editor-body">
      <div className="admin-editor">
        <div className="admin-editor-config">{configuration}</div>
        <div className="admin-editor-preview">{preview}</div>
      </div>
    </DialogBody>
  );
}

export function DetailsList({ items }: { items: [string, ReactNode][] }) {
  return (
    <dl className="admin-details">
      {items.map(([label, value]) => (
        <div key={label}>
          <dt>{label}</dt>
          <dd>{value ?? "Not available"}</dd>
        </div>
      ))}
    </dl>
  );
}
