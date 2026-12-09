import { useRef, useState } from "react";
import { Plus } from "lucide-react";
import {
  getHealthCheck,
  updateHealthCheck,
  type Endpoint,
  type Environment,
  type HealthCheck,
  type HealthStateView,
  type Service,
  type ServiceCategory,
  type ServiceDeployment,
  type ServiceInstance,
} from "../api";
import { HealthCheckDialog } from "../components/HealthCheckForm";
import { Alert, ContextualAction } from "../components/ui";
import { MonitorCatalog } from "./MonitorCatalog";
import { MonitorDetail } from "./MonitorDetail";
import { MonitoringCoverage } from "./MonitoringCoverage";
import type { MonitorOperations } from "./monitor-ui";
import "./health-workspace.css";

export type HealthView = "monitors" | "coverage" | "results";
const sections = {
  monitors: "Monitors",
  coverage: "Coverage",
  results: "Results",
} as const;

export function HealthNavigation({
  view,
  environmentId,
  onNavigate,
}: {
  view: HealthView;
  environmentId: string;
  onNavigate: (view: HealthView) => void;
}) {
  const scope = environmentId
    ? "?" + new URLSearchParams({ environmentId })
    : "";
  return (
    <nav aria-label="Health views" className="health-view-nav">
      {(Object.keys(sections) as HealthView[]).map((id) => (
        <a
          key={id}
          href={"/health/" + id + scope}
          aria-current={id === view ? "page" : undefined}
          onClick={(event) => {
            if (
              event.metaKey ||
              event.ctrlKey ||
              event.altKey ||
              event.shiftKey
            )
              return;
            event.preventDefault();
            onNavigate(id);
          }}
        >
          {sections[id]}
        </a>
      ))}
    </nav>
  );
}

export type HealthWorkspaceProps = {
  view: "monitors" | "coverage" | "detail";
  monitorId?: string;
  instances: ServiceInstance[];
  healthStates: HealthStateView[];
  healthChecks: HealthCheck[];
  endpoints: Endpoint[];
  services: Service[];
  categories: ServiceCategory[];
  deployments: ServiceDeployment[];
  environments: Environment[];
  selectedEnvironmentId: string;
  coverageError?: string;
  loading?: boolean;
  canWrite: boolean;
  canExecute: boolean;
  canReadCredentialBindings?: boolean;
  refreshVersion: number;
  onRun: (id: string) => Promise<void>;
  onDelete: (check: HealthCheck) => void;
  onSaved: () => Promise<void>;
  onMonitor: (id: string) => void;
  onBack: () => void;
  onResults: (id: string) => void;
  onServiceHealth: (serviceId: string, environmentId: string) => void;
  onServiceInstances?: (serviceId: string, environmentId: string) => void;
  onAssociatedMonitors: (instanceId: string, serviceId?: string) => void;
};
type Association = {
  instance: ServiceInstance;
  service?: Service;
  environment?: Environment;
};

export function HealthWorkspace(props: HealthWorkspaceProps) {
  const [editor, edit] = useState<HealthCheck | "new">();
  const [association, setAssociation] = useState<Association>();
  const [busy, setBusy] = useState("");
  const inFlight = useRef(false);
  const [error, setError] = useState("");
  const url = new URLSearchParams(window.location.search);
  function configure(row?: Association) {
    setAssociation(row);
    edit("new");
  }
  async function action(work: () => Promise<void>, label: string) {
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(label);
    setError("");
    try {
      await work();
    } catch (failure) {
      setError(
        failure instanceof Error
          ? failure.message
          : "Monitor operation failed.",
      );
    } finally {
      inFlight.current = false;
      setBusy("");
    }
  }
  const ops: MonitorOperations = {
    canWrite: props.canWrite,
    canExecute: props.canExecute,
    busy,
    open: props.onMonitor,
    edit: (item) => {
      void action(async () => edit(await getHealthCheck(item.id)), "edit");
    },
    run: (item) => {
      void action(() => props.onRun(item.id), item.id);
    },
    toggle: (item) => {
      void action(async () => {
        const check = await getHealthCheck(item.id);
        await updateHealthCheck({
          id: check.id,
          enabled: !check.enabled,
          intervalSeconds: check.intervalSeconds,
          timeoutSeconds: check.timeoutSeconds,
          failuresBeforeUnhealthy: check.failuresBeforeUnhealthy,
          successesBeforeHealthy: check.successesBeforeHealthy,
          description: check.description ?? "",
        });
        await props.onSaved();
      }, "toggle");
    },
    remove: props.onDelete,
  };
  const endpoint =
    association &&
    props.endpoints.find(
      (item) =>
        item.instanceId === association.instance.id &&
        item.primary &&
        item.enabled,
    );
  return (
    <div className="health-workspace">
      {props.view === "monitors" && props.canWrite && (
        <ContextualAction
          label="Create health check"
          icon={Plus}
          onClick={() => configure()}
        />
      )}
      {error && (
        <Alert tone="danger" title="Monitor operation failed">
          {error}
        </Alert>
      )}
      {props.view === "coverage" ? (
        <MonitoringCoverage props={props} onConfigure={configure} />
      ) : props.view === "detail" ? (
        <MonitorDetail props={props} ops={ops} />
      ) : (
        <MonitorCatalog props={props} ops={ops} />
      )}
      {editor && (
        <HealthCheckDialog
          key={
            editor === "new" ? (association?.instance.id ?? "new") : editor.id
          }
          instances={props.instances}
          endpoints={props.endpoints}
          services={props.services}
          environments={props.environments}
          deployments={props.deployments}
          check={editor === "new" ? undefined : editor}
          serviceId={
            editor === "new"
              ? (association?.service?.id ?? url.get("serviceId") ?? undefined)
              : undefined
          }
          instanceId={editor === "new" ? association?.instance.id : undefined}
          endpointId={editor === "new" ? endpoint?.id : undefined}
          environmentId={
            editor === "new"
              ? (association?.environment?.id ?? props.selectedEnvironmentId)
              : undefined
          }
          onCancel={() => edit(undefined)}
          onSaved={async () => {
            edit(undefined);
            await props.onSaved();
          }}
        />
      )}
    </div>
  );
}
