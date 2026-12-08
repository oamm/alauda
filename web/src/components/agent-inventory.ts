import { useEffect, useState } from "react";
import { APIError, restRequest } from "../api";
import { errorText } from "./AdministrationUI";
import type { Agent, AgentIdentityMode } from "./Agents";

export const agentsURL = "/api/v1/settings/agents";

type InventoryPage = {
  enabled: boolean;
  coreUrl: string;
  serverCARequired?: boolean;
  serverUsesManagedCA?: boolean;
  certificateModes?: AgentIdentityMode[];
  enrollmentMinutes?: number;
  unavailableModes?: Partial<Record<AgentIdentityMode, string>>;
  enrollmentIssue?: string;
  permissions: Record<string, boolean>;
  agents: Agent[] | null;
  nextPageToken: string;
};

type Inventory = Omit<InventoryPage, "agents" | "nextPageToken"> & {
  agents: Agent[];
};

type InventoryState = {
  scope: string;
  revision: string;
  data?: Inventory;
  complete: boolean;
  error?: string;
  forbidden?: boolean;
};

export function useAgentInventory(
  environment: string,
  search: string,
  revision: string,
) {
  const scope = JSON.stringify([environment, search]);
  const [result, setResult] = useState<InventoryState>();
  useEffect(() => {
    const controller = new AbortController();
    let disposed = false;
    const timeout = window.setTimeout(() => controller.abort(), 15_000);
    async function load() {
      const agents = new Map<string, Agent>();
      let token = "";
      try {
        do {
          const query = new URLSearchParams({
            pageSize: "100",
            search,
            environment,
          });
          if (token) query.set("pageToken", token);
          const page = await restRequest<InventoryPage>(
            agentsURL + "?" + query,
            { signal: controller.signal },
          );
          controller.signal.throwIfAborted();
          for (const agent of page.agents ?? []) agents.set(agent.id, agent);
          const next = page.nextPageToken;
          if (
            next &&
            (!/^\d+$/.test(next) ||
              Number(next) <= Number(token) ||
              Number(next) > 1_000_000)
          ) {
            throw new Error("Core returned an invalid agent page.");
          }
          const complete = !next;
          token = next;
          const data = {
            enabled: page.enabled,
            coreUrl: page.coreUrl,
            serverCARequired: page.serverCARequired,
            serverUsesManagedCA: page.serverUsesManagedCA,
            certificateModes: page.certificateModes,
            unavailableModes: page.unavailableModes,
            enrollmentIssue: page.enrollmentIssue,
            enrollmentMinutes: page.enrollmentMinutes,
            permissions: page.permissions,
            agents: [...agents.values()],
          };
          setResult((previous) => {
            // A completed snapshot stays visible throughout a same-scope refresh.
            if (
              !complete &&
              previous?.scope === scope &&
              previous.complete &&
              previous.data
            ) {
              return {
                ...previous,
                data: {
                  ...previous.data,
                  enabled: data.enabled,
                  permissions: data.permissions,
                  coreUrl: data.coreUrl,
                },
              };
            }
            return { scope, revision, data, complete };
          });
        } while (token);
      } catch (failure) {
        if (disposed) return;
        const forbidden =
          failure instanceof APIError && [401, 403].includes(failure.status);
        const error = controller.signal.aborted
          ? "The agent inventory request timed out."
          : errorText(failure);
        setResult((previous) => ({
          scope,
          revision,
          error,
          forbidden,
          data:
            !forbidden && previous?.scope === scope ? previous.data : undefined,
          complete:
            !forbidden && previous?.scope === scope ? previous.complete : false,
        }));
      } finally {
        window.clearTimeout(timeout);
      }
    }
    void load();
    return () => {
      disposed = true;
      controller.abort();
      window.clearTimeout(timeout);
    };
  }, [environment, search, scope, revision]);
  const current = result?.scope === scope ? result : undefined;
  return {
    data: current?.data,
    complete: current?.complete ?? false,
    error: current?.revision === revision ? current.error : undefined,
    forbidden: current?.revision === revision && current.forbidden,
    loading:
      current?.revision !== revision || (!current.error && !current.complete),
  };
}

export type AgentFilter =
  | "all"
  | "online"
  | "offline"
  | "restricted"
  | "disabled"
  | "pending"
  | "revoked";

export function agentReadiness(agent: Agent) {
  return agent.enrollment === "Pending" &&
    agent.administrativeStatus === "Enabled"
    ? "Pending enrollment"
    : agent.readiness;
}

export function matchesAgent(agent: Agent, filter: AgentFilter) {
  if (filter === "all") return true;
  if (agent.inventoryStatus)
    return agent.inventoryStatus.toLowerCase() === filter;
  if (agent.administrativeStatus === "Revoked") return filter === "revoked";
  if (agent.administrativeStatus === "Disabled") return filter === "disabled";
  if (agent.enrollment === "Pending") return filter === "pending";
  if (agent.connectivity === "Offline") return filter === "offline";
  return (
    filter ===
    (agent.connectivity === "Online" && agent.readiness === "Ready"
      ? "online"
      : "restricted")
  );
}
