import { environmentIdsForInstance } from "../lib/instance-environments";
import { Plus, Trash2 } from "lucide-react";
import { useEffect, useState } from "react";
import {
  listEnvironmentTopology,
  type Environment,
  type ServiceDeployment,
  type ServiceInstance,
} from "../api";
import { environmentTier } from "../lib/environment-form";
import { EnvironmentDeletionDialog } from "./EnvironmentDeletionDialog";
import { EnvironmentForm } from "./EnvironmentForm";
import {
  Alert,
  ActionMenu,
  Button,
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  EmptyState,
  FilterBar,
  FormField,
  ContextualAction,
  notify,
  DialogDescription,
  SearchInput,
  Select,
  Skeleton,
  StatusIndicator,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  Workspace,
} from "./ui";

export function EnvironmentsWorkspace(props: {
  canDelete?: boolean;
  onDeleted?: (id: string) => Promise<void>;
  environments: Environment[];
  loading: boolean;
  error?: string;
  selectedEnvironmentId: string;
  onSaved: (environment: Environment, created: boolean) => Promise<void>;
  onViewServices: (environmentId: string) => void;
}) {
  const [deleting, setDeleting] = useState<Environment>();
  const [editor, setEditor] = useState<Environment | "new">();
  const [search, setSearch] = useState("");
  const [status, setStatus] = useState("all");
  const [counts, setCounts] = useState<{
    deployments: ServiceDeployment[];
    instances: ServiceInstance[];
  }>();
  const [countsError, setCountsError] = useState("");
  const [reload, setReload] = useState(0);
  useEffect(() => {
    let active = true;
    setCounts(undefined);
    setCountsError("");
    listEnvironmentTopology()
      .then((data) => {
        if (active) setCounts(data);
      })
      .catch((e) => {
        if (active)
          setCountsError(
            e instanceof Error ? e.message : "Resource counts could not load.",
          );
      });
    return () => {
      active = false;
    };
  }, [reload]);
  const rows = props.environments.filter(
    (e) =>
      (status === "all" || (status === "enabled") === e.enabled) &&
      [e.name, e.key, e.tier, e.description]
        .join(" ")
        .toLowerCase()
        .includes(search.toLowerCase().trim()),
  );
  const resourceCounts = (environment: Environment) => {
    if (!counts)
      return {
        services: countsError ? "Unavailable" : "Loading",
        instances: countsError ? "Unavailable" : "Loading",
      };
    const deployments = counts.deployments.filter(
      (d) => d.environmentId === environment.id,
    );
    return {
      services: new Set(deployments.map((d) => d.serviceId)).size,
      instances: counts.instances.filter((i) => environmentIdsForInstance(i, counts.deployments).includes(environment.id)).length,
    };
  };
  const actions = (environment: Environment) => (
    <ActionMenu
      label={`Actions for ${environment.name}`}
      items={[
        ...(props.canDelete && props.onDeleted
          ? [
              {
                label: "Delete environment",
                icon: Trash2,
                destructive: true,
                onSelect: () => setDeleting(environment),
              },
            ]
          : []),
        { label: "Edit environment", onSelect: () => setEditor(environment) },
        {
          label: "View services",
          onSelect: () => props.onViewServices(environment.id),
        },
      ]}
    />
  );
  return (
    <div className="grid min-w-0 gap-4">
      <ContextualAction
        label="Create environment"
        icon={Plus}
        onClick={() => setEditor("new")}
      />
      {props.error ? (
        <Alert tone="danger" title="Environments unavailable">
          {props.error}
        </Alert>
      ) : null}
      <Workspace>
        {props.environments.length ? (
          <FilterBar compact>
            <FormField label="Search">
              <SearchInput
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="Search environments"
              />
            </FormField>
            <FormField label="Status">
              <Select
                value={status}
                onChange={(e) => setStatus(e.target.value)}
              >
                <option value="all">All statuses</option>
                <option value="enabled">Enabled</option>
                <option value="disabled">Disabled</option>
              </Select>
            </FormField>
          </FilterBar>
        ) : null}
        {countsError ? (
          <Alert tone="warning" title="Resource counts unavailable">
            {countsError}
            <Button
              size="sm"
              variant="ghost"
              onClick={() => setReload((r) => r + 1)}
            >
              Retry counts
            </Button>
          </Alert>
        ) : null}
        {props.loading ? (
          <Skeleton className="m-3 h-20" />
        ) : !rows.length ? (
          <EmptyState
            title={
              props.environments.length
                ? "No environments match"
                : "No environments yet"
            }
            description={
              props.environments.length
                ? "Try changing the search or status filter."
                : "Create an environment to organize services and operational data."
            }
            action={
              props.environments.length ? (
                <Button
                  variant="ghost"
                  onClick={() => {
                    setSearch("");
                    setStatus("all");
                  }}
                >
                  Reset filters
                </Button>
              ) : undefined
            }
          />
        ) : (
          <Table aria-label="Environments">
            <TableHeader>
              <TableRow>
                <TableHead className="w-1/3">Name</TableHead>
                <TableHead>Tier</TableHead>
                <TableHead numeric>Services</TableHead>
                <TableHead numeric>Instances</TableHead>
                <TableHead>Status</TableHead>
                <TableHead className="w-16">
                  <span className="sr-only">Actions</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((environment) => {
                const count = resourceCounts(environment);
                return (
                  <TableRow
                    key={environment.id}
                    className={
                      environment.id === props.selectedEnvironmentId
                        ? "bg-[var(--surface-muted)]"
                        : ""
                    }
                  >
                    <TableCell>
                      <strong
                        className="font-medium alauda-truncate"
                        title={environment.name}
                      >
                        {environment.name}
                      </strong>
                      <div className="break-words text-xs text-[var(--text-muted)]">
                        <code>{environment.key}</code>
                        {environment.description
                          ? ` · ${environment.description}`
                          : ""}
                      </div>
                    </TableCell>
                    <TableCell>{environmentTier(environment.tier)}</TableCell>
                    <TableCell numeric>{count.services}</TableCell>
                    <TableCell numeric>{count.instances}</TableCell>
                    <TableCell>
                      <StatusIndicator
                        domain="configuration"
                        status={environment.enabled ? "enabled" : "disabled"}
                      />
                    </TableCell>
                    <TableCell>{actions(environment)}</TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </Workspace>
      {deleting && props.onDeleted && (
        <EnvironmentDeletionDialog
          environment={deleting}
          environments={props.environments}
          onCancel={() => setDeleting(undefined)}
          onDeleted={async (id) => {
            await props.onDeleted!(id);
            setDeleting(undefined);
            setReload((n) => n + 1);
            notify.success("Environment deleted", deleting.name);
          }}
        />
      )}
      <Dialog
        open={!!editor}
        onOpenChange={(open) => {
          if (!open) setEditor(undefined);
        }}
      >
        <DialogContent size="md">
          <DialogHeader>
            <DialogTitle>
              {editor === "new" ? "Create environment" : "Edit environment"}
            </DialogTitle>
            <DialogDescription>
              Configure the name, scope, and status of the environment.
            </DialogDescription>
          </DialogHeader>
          {editor ? (
            <EnvironmentForm
              inDialog
              key={editor === "new" ? "new" : editor.id}
              environment={editor === "new" ? undefined : editor}
              environments={props.environments}
              onCancel={() => setEditor(undefined)}
              onSaved={async (environment) => {
                const created = editor === "new";
                setEditor(undefined);
                notify.success(
                  created ? "Environment created" : "Environment updated",
                  environment.name,
                );
                try {
                  await props.onSaved(environment, created);
                  setReload((r) => r + 1);
                } catch {
                  notify.warning(
                    "Environment saved",
                    "Refresh to load the latest environment data.",
                  );
                }
              }}
            />
          ) : null}
        </DialogContent>
      </Dialog>
    </div>
  );
}
