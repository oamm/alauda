import { WorkspaceShell } from "../test/WorkspaceShell";
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import axe from "axe-core";
import { HealthResultsPage } from "./HealthResultsPage";
import { HealthCheckDialog, HealthCheckForm } from "./HealthCheckForm";
import type {
  HealthCheck,
  HealthResultRecord,
  ServiceInstance,
  ServiceDeployment,
  Service,
  Environment,
  Endpoint,
} from "../api";
import {
  healthCheckDefaults,
  healthCheckSchema,
} from "../lib/health-check-form";

const instance = {
  id: "i1",
  name: "node-01",
  deploymentId: "d1",
  address: "localhost",
  port: 8080,
  enabled: true,
} as ServiceInstance;
const endpoint = {
  id: "e1",
  name: "default",
  instanceId: "i1",
  kind: "HTTP",
  port: 8080,
  path: "/",
  enabled: true,
  primary: true,
} as Endpoint;
const check = {
  id: "c1",
  ...healthCheckDefaults({ instanceId: "i1", endpointId: "e1" }),
  metadata: { path: "/healthz", expectedStatus: "200-299" },
} as HealthCheck;
const context = {
  instances: [instance],
  endpoints: [endpoint],
  checks: [check],
  deployments: [
    { id: "d1", serviceId: "s1", environmentId: "env1" } as ServiceDeployment,
  ],
  services: [{ id: "s1", name: "lynx", displayName: "Lynx" } as Service],
  environments: [{ id: "env1", name: "Production" } as Environment],
};
const result: HealthResultRecord = {
  id: "r1",
  timestamp: "2026-10-07T15:04:00Z",
  serviceId: "s1",
  service: "Lynx",
  environmentId: "env1",
  environment: "Production",
  instanceId: "i1",
  instance: "node-01",
  endpointId: "e1",
  endpoint: "default",
  kind: 1,
  port: 8080,
  address: "localhost",
  checkId: "c1",
  check: "readiness",
  type: "HEALTH_CHECK_TYPE_HTTP",
  path: "/healthz",
  expectedStatus: "200-299",
  success: false,
  latencyMs: null,
  statusCode: null,
  errorType: "invalid_target",
  errorMessage: "Port must be greater than 0",
};
const response = (value: unknown, status = 200) =>
  new Response(JSON.stringify(value), {
    status,
    headers: { "Content-Type": "application/json" },
  });
const mutations = () =>
  vi.mocked(fetch).mock.calls.filter(([, init]) => init?.method === "POST");

function diagnosticPreview(
  reasonCode: string,
  executionStatus: string,
  target = "192.168.0.109",
) {
  return {
    status: executionStatus === "Passed" ? "Healthy" : "Unknown",
    reasonCode,
    executionSource: "Core",
    verificationLevel: "None",
    durationMs: 1,
    diagnostics: {
      healthStatus: executionStatus === "Passed" ? "Healthy" : "Unknown",
      executionStatus,
      reasonCode,
      message: "Bounded detail.",
      target: { host: target, port: 5432 },
      executionSource: { type: "Core", name: "Alauda Core" },
      networkReachability: "NotVerified",
      verificationLevel: "None",
      durationMs: 1,
      networkLatencyMs: null,
      stages: [
        { name: "SecurityPolicy", status: "Denied" },
        { name: "TcpConnectivity", status: "NotExecuted" },
      ],
      policy: {
        decision: "Denied",
        reasonCode: "NoMatchingAllowRule",
        setting: "health.allowedNetworks",
      },
      checkedAt: "2026-12-04T20:00:00Z",
      recommendedActionCode: "ReviewEffectivePolicy",
      executionId: "test-result-1",
    },
  };
}

describe("Health check dialog", () => {
  it("protects edits from backdrop and Escape and confirms Cancel and X", async () => {
    const close = vi.fn();
    render(
      <HealthCheckDialog
        {...context}
        check={check}
        onSaved={vi.fn()}
        onCancel={close}
      />,
    );
    const dialog = screen.getByRole("dialog", { name: "Edit health check" });
    fireEvent.pointerDown(document.querySelector(".alauda-dialog-overlay")!);
    expect(close).not.toHaveBeenCalled();
    const interval = within(dialog).getByLabelText("Interval (seconds)");
    fireEvent.change(interval, { target: { value: "31" } });
    fireEvent.keyDown(interval, { key: "Escape" });
    expect(
      screen.queryByRole("dialog", { name: "Discard unsaved changes?" }),
    ).not.toBeInTheDocument();
    expect(close).not.toHaveBeenCalled();
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    const confirm = await screen.findByRole("dialog", {
      name: "Discard unsaved changes?",
    });
    fireEvent.click(
      within(confirm).getByRole("button", { name: "Continue editing" }),
    );
    expect(interval).toHaveValue(31);
    fireEvent.click(
      within(dialog).getByRole("button", { name: "Close dialog" }),
    );
    fireEvent.click(
      await screen.findByRole("button", { name: "Discard changes" }),
    );
    expect(close).toHaveBeenCalledTimes(1);
  });

  it("keeps a policy result separate from edits and marks it stale only when effective settings change", async () => {
    vi.mocked(fetch).mockImplementation(async (input) =>
      input.toString().endsWith("/health/providers")
        ? response({ providers: [] })
        : response(diagnosticPreview("PolicyDenied", "Blocked")),
    );
    const close = vi.fn();
    render(
      <HealthCheckDialog
        {...context}
        check={check}
        onSaved={vi.fn()}
        onCancel={close}
      />,
    );
    expect(screen.queryByRole("region", { name: "Test diagnostics" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Test check" }));
    expect(
      await screen.findByText("Connection blocked by security policy"),
    ).toBeVisible();
    expect(
      screen.getByText(/Network reachability could not be determined/),
    ).toBeVisible();
    expect(screen.getByText("Not measured")).toBeVisible();
    expect(
      screen.getByText("Technical details").parentElement,
    ).not.toHaveAttribute("open");
    expect(mutations()).toHaveLength(1);
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(close).toHaveBeenCalledTimes(1);
    fireEvent.change(screen.getByLabelText("Timeout (seconds)"), {
      target: { value: "5" },
    });
    expect(screen.getByText("Stale")).toBeVisible();
    expect(screen.getByText(/Configuration changed/)).toBeVisible();
  });

  it("ignores a canceled response even if it resolves after a later test", async () => {
    const replies: ((value: Response) => void)[] = [];
    vi.mocked(fetch).mockImplementation((input) =>
      input.toString().endsWith("/health/providers")
        ? Promise.resolve(response({ providers: [] }))
        : new Promise((resolve) => replies.push(resolve)),
    );
    render(
      <HealthCheckDialog
        {...context}
        check={check}
        onSaved={vi.fn()}
        onCancel={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByRole("button", { name: "Test check" }));
    expect(screen.getByText("Running")).toBeVisible();
    expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Cancel test" }));
    expect(mutations()[0][1]?.signal?.aborted).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: "Test check" }));
    await act(async () =>
      replies[1](
        response(
          diagnosticPreview("ConnectionTimeout", "Failed", "new.example"),
        ),
      ),
    );
    expect(screen.getByText("Connection timed out")).toBeVisible();
    await act(async () =>
      replies[0](
        response(diagnosticPreview("PolicyDenied", "Blocked", "old.example")),
      ),
    );
    expect(
      screen.queryByText("Connection blocked by security policy"),
    ).not.toBeInTheDocument();
    expect(
      screen.getByText("new.example:5432", { selector: "dd" }),
    ).toBeVisible();
  });
});

beforeEach(() => {
  window.history.replaceState({}, "", "/health/results");
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) =>
      input.toString().includes("/api/v1/health/results")
        ? response({
            results: [result],
            nextPageToken: new URL(
              input.toString(),
              window.location.origin,
            ).searchParams.has("pageToken")
              ? ""
              : "25",
          })
        : response({
            healthCheck: {
              ...check,
              ...JSON.parse(String(init?.body || "{}")),
            },
          }),
    ),
  );
});
afterEach(() => {
  vi.restoreAllMocks();
  localStorage.removeItem("alauda.time-zone");
  vi.unstubAllGlobals();
  window.history.replaceState({}, "", "/dashboard");
});

describe("Health result history", () => {
  it("offers accessible progressive disclosure of advanced mobile filters", async () => {
    render(<HealthResultsPage {...context} onBack={vi.fn()} />);
    await screen.findByRole("table", { name: "Health result history" });
    const toggle = screen.getByRole("button", { name: "More filters" });
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    expect(
      document.getElementById(toggle.getAttribute("aria-controls")!),
    ).toHaveAttribute("data-expanded", "true");
  });
  it("queries every filter on the server and keeps dates/shareable state in the URL", async () => {
    window.history.replaceState(
      {},
      "",
      "/health/results?from=2026-10-01T10:00:00Z&to=2026-10-08T10:00:00Z",
    );
    render(<HealthResultsPage {...context} onBack={vi.fn()} />);
    await screen.findByRole("table", { name: "Health result history" });
    for (const [label, value] of [
      ["Service", "s1"],
      ["Environment", "env1"],
      ["Instance", "i1"],
      ["Endpoint", "e1"],
      ["Monitor", "c1"],
      ["Monitor type", "HEALTH_CHECK_TYPE_HTTP"],
      ["Result status", "unhealthy"],
      ["Result", "Failed"],
      ["Order", "oldest"],
    ])
      fireEvent.change(screen.getByLabelText(label), { target: { value } });
    fireEvent.change(screen.getByLabelText("Port"), {
      target: { value: "8080" },
    });
    await waitFor(() => {
      const url = new URL(
        vi
          .mocked(fetch)
          .mock.calls[vi.mocked(fetch).mock.calls.length - 1][0].toString(),
        window.location.origin,
      );
      expect(Object.fromEntries(url.searchParams)).toMatchObject({
        serviceId: "s1",
        environmentId: "env1",
        instanceId: "i1",
        endpointId: "e1",
        checkId: "c1",
        port: "8080",
        status: "unhealthy",
        outcome: "Failed",
        type: "HEALTH_CHECK_TYPE_HTTP",
        sort: "oldest",
        from: "2026-10-01T10:00:00.000Z",
        to: "2026-10-08T10:00:00.000Z",
      });
    });
    expect(new URLSearchParams(window.location.search).get("from")).toMatch(
      /Z$/,
    );
    fireEvent.click(screen.getByRole("button", { name: "Clear all" }));
    expect(window.location.search).toBe("");
    await screen.findByRole("table", { name: "Health result history" });
  });
  it("applies one relative query, preserves the environment, and reanchors on refresh", async () => {
    window.history.replaceState(
      {},
      "",
      "/health/results?status=healthy&pageToken=25",
    );
    const props = { ...context, onBack: vi.fn(), environmentId: "env1" };
    const { rerender } = render(<HealthResultsPage {...props} />);
    await screen.findByRole("table", { name: "Health result history" });
    const calls = () =>
      vi
        .mocked(fetch)
        .mock.calls.map(
          ([url]) => new URL(String(url), location.origin).searchParams,
        );
    const before = calls().length;
    fireEvent.click(
      screen.getByRole("button", { name: "Time range: All time" }),
    );
    fireEvent.click(
      await screen.findByRole("button", { name: "Last 24 hours" }),
    );
    await screen.findByRole("table", { name: "Health result history" });
    expect(calls()).toHaveLength(before + 1);
    expect(new URLSearchParams(location.search).get("timeRange")).toBe("24h");
    const [last] = calls().slice(-1);
    expect(last.get("timeRange")).toBeNull();
    expect(last.get("pageToken")).toBeNull();
    expect(last.get("environmentId")).toBe("env1");
    expect(last.get("status")).toBe("healthy");
    expect(Date.parse(last.get("to")!) - Date.parse(last.get("from")!)).toBe(
      86400000,
    );
    const next = new Date(Date.parse(last.get("to")!) + 3600000);
    vi.setSystemTime(next);
    try {
      rerender(<HealthResultsPage {...props} refreshRevision={1} />);
      await waitFor(() =>
        expect(calls().slice(-1)[0]?.get("to")).toBe(next.toISOString()),
      );
    } finally {
      vi.setSystemTime(vi.getRealSystemTime());
    }
  });

  it("keeps absolute edits local until apply and cancels without querying", async () => {
    window.history.replaceState(
      {},
      "",
      "/health/results?from=2026-10-01T10:00:45Z&to=2026-10-08T10:00:00Z&timeZone=utc",
    );
    render(<HealthResultsPage {...context} onBack={vi.fn()} />);
    await screen.findByRole("table", { name: "Health result history" });
    const trigger = screen.getByRole("button", {
      name: /Time range:.*10:00:45/,
    });
    const before = vi.mocked(fetch).mock.calls.length;
    fireEvent.click(trigger);
    fireEvent.change(screen.getByLabelText("Time zone"), {
      target: { value: "local" },
    });
    expect(vi.mocked(fetch).mock.calls).toHaveLength(before);
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(new URLSearchParams(location.search).get("timeZone")).toBe("utc");
    fireEvent.click(trigger);
    fireEvent.change(screen.getByLabelText("Time zone"), {
      target: { value: "local" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Apply range" }));
    await waitFor(() =>
      expect(vi.mocked(fetch).mock.calls).toHaveLength(before + 1),
    );
    const params = new URLSearchParams(location.search);
    expect(params.get("from")).toBe("2026-10-01T10:00:45.000Z");
    expect(params.get("to")).toBe("2026-10-08T10:00:00.000Z");
    expect(localStorage.getItem("alauda.time-zone")).toBe("local");
  });
  it("restores filters on entry and browser navigation, uses bounded server pages", async () => {
    window.history.replaceState(
      {},
      "",
      "/health/results?serviceId=s1&port=8080&sort=oldest&pageSize=25",
    );
    render(<HealthResultsPage {...context} onBack={vi.fn()} />);
    await screen.findByRole("table", { name: "Health result history" });
    expect(screen.getByLabelText("Port")).toHaveValue(8080);
    fireEvent.click(screen.getByRole("button", { name: "Next" }));
    await waitFor(() => expect(screen.getByText("Page 2")).toBeInTheDocument());
    expect(new URLSearchParams(window.location.search).get("pageToken")).toBe(
      "25",
    );
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Next" })).toBeDisabled(),
    );
    fireEvent.change(screen.getByLabelText("Rows per page"), {
      target: { value: "50" },
    });
    expect(window.location.search).not.toContain("pageToken");
    window.history.replaceState({}, "", "/health/results?status=healthy");
    fireEvent(window, new PopStateEvent("popstate"));
    expect(screen.getByLabelText("Result status")).toHaveValue("healthy");
  });
  it("provides structured result details and an accessible compact filter/table surface", async () => {
    const { container } = render(
      <WorkspaceShell view="health" context="Results">
        <HealthResultsPage {...context} onBack={vi.fn()} />
      </WorkspaceShell>,
    );
    const table = await screen.findByRole("table", {
      name: "Health result history",
    });
    expect(table).toHaveTextContent("Production");
    expect(table).toHaveTextContent("Not recorded");
    fireEvent.click(
      within(table).getByRole("button", {
        name: "View health result details",
      }),
    );
    const drawer = screen.getByRole("dialog", { name: "readiness" });
    expect(drawer).toHaveTextContent("Reason");
    expect(drawer).toHaveTextContent("Port must be greater than 0");
    expect(
      (
        await axe.run(drawer, {
          runOnly: { type: "tag", values: ["wcag2a", "wcag2aa"] },
        })
      ).violations,
    ).toEqual([]);
    fireEvent.keyDown(drawer, { key: "Escape" });
    await waitFor(() =>
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
    );
    expect(container.querySelectorAll("h1")).toHaveLength(1);
  });
  it("handles no matches, invalid dates and API failure without an empty-page crash", async () => {
    vi.mocked(fetch).mockImplementation(async () =>
      response({ results: [], nextPageToken: "" }),
    );
    render(<HealthResultsPage {...context} onBack={vi.fn()} />);
    await screen.findByText(/No health checks have produced results yet/);
    fireEvent.change(screen.getByLabelText("Port"), {
      target: { value: "9999" },
    });
    await screen.findByText("Try changing the selected filters or date range.");
    window.history.replaceState({}, "", "/health/results?from=bad");
    fireEvent(window, new PopStateEvent("popstate"));
    await screen.findByText("Enter valid dates.");
    vi.mocked(fetch).mockResolvedValue(response({}));
    window.history.replaceState({}, "", "/health/results");
    fireEvent(window, new PopStateEvent("popstate"));
    await screen.findByText(
      "Invalid health results response. Refresh or try again later.",
    );
  });
});

describe("Canonical health-check editor", () => {
  it("keeps stored inline credentials on an unrelated edit and requests replacement for changed recipient settings", async () => {
    const saved = { ...check, type: "HEALTH_CHECK_TYPE_POSTGRES",
      metadata: { authenticationMode: "Direct", operation: "postgres-readiness", tlsMode: "verify-full" } };
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const url = input.toString();
      if (url.endsWith("/health/providers")) return response({
        directAuthenticationAvailable: true,
        directCredentialSettingsFields: ["authenticationMode", "tlsMode"],
        providers: [{ id: "postgres", type: saved.type, name: "PostgreSQL",
          verificationLevel: "Protocol", defaultOperation: "postgres-connect",
          fields: [{ key: "tlsMode", options: ["disable", "require", "verify-ca", "verify-full"] }] }],
      });
      if (url.includes("/security/health-credentials/")) return response({ configured: true });
      if (init?.method === "POST") return response({ healthCheck: saved });
      return response({});
    });
    const onSaved = vi.fn();
    render(<HealthCheckForm {...context} check={saved} onSaved={onSaved} onCancel={vi.fn()} />);
    expect(await screen.findByLabelText("Stored credentials")).toHaveValue("keep");
    expect(screen.queryByLabelText("Password")).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("TLS mode"), { target: { value: "require" } });
    expect(screen.getByLabelText("Password")).toHaveValue("");
    fireEvent.change(screen.getByLabelText("TLS mode"), { target: { value: "verify-full" } });
    expect(screen.getByLabelText("Stored credentials")).toHaveValue("keep");
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(onSaved).toHaveBeenCalled());
    expect(vi.mocked(fetch).mock.calls.filter(([url, request]) =>
      url.toString().includes("/security/health-credentials/") && request?.method && request.method !== "GET",
    )).toHaveLength(0);
  });

  it("configures a fixed cluster-health operation without sending an editable HTTP request", async () => {
    vi.mocked(fetch).mockImplementation(async (input) => {
      if (input.toString().endsWith("/health/providers")) return response({ providers: [{
        id: "http", name: "REST API", type: "HEALTH_CHECK_TYPE_HTTP", category: "Applications",
        defaultOperation: "http-request", operations: ["http-request", "opensearch-cluster-health"],
        fields: [{key: "path"}, {key: "expectedStatus"}, {key: "httpMethod"}],
        operationDetails: [{id: "opensearch-cluster-health", name: "OpenSearch cluster health", category: "Readiness",
          description: "Checks cluster health", path: "/_cluster/health", httpPort: 9200,
          parameter: {key: "acceptedClusterHealth", label: "Accepted cluster health", options: ["green", "yellow"], default: "green"}}],
      }] });
      return response(diagnosticPreview("Success", "Passed"));
    });
    render(<HealthCheckForm {...context} environmentId="env1" onSaved={vi.fn()} onCancel={vi.fn()} />);
    fireEvent.change(await screen.findByLabelText("Operation"), {target: {value: "opensearch-cluster-health"}});
    expect(screen.getByLabelText("HTTP path")).toHaveAttribute("readonly");
    expect(screen.getByLabelText("HTTP path")).toHaveValue("/_cluster/health");
    expect(screen.queryByLabelText("Method")).not.toBeInTheDocument();
    expect(screen.queryByLabelText("Expected status")).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Hostname, IP address or URL"), {target: {value: "search.example.test"}});
    fireEvent.change(screen.getByLabelText("Accepted cluster health"), {target: {value: "yellow"}});
    fireEvent.click(screen.getByRole("button", {name: "Test check"}));
    await waitFor(() => expect(mutations()).toHaveLength(1));
    const payload = JSON.parse(String(mutations()[0][1]?.body));
    expect(payload.directTarget).toEqual({environmentId: "env1", address: "search.example.test", port: 9200});
    expect(payload.metadata).toEqual({operation: "opensearch-cluster-health", acceptedClusterHealth: "yellow"});
  });

  it.each(["redis", "https", "postgres"])("opens an existing authenticated %s check before provider metadata arrives", async (id) => {
    vi.mocked(fetch).mockImplementation(async (input) => {
      if (input.toString().endsWith("/health/providers")) return response({
        externalAuthenticationAvailable: true,
        providers: [{ id, name: id, type: `HEALTH_CHECK_TYPE_${id.toUpperCase()}`, fields: [],
          defaultOperation: id === "redis" ? "redis-ping" : id === "postgres" ? "postgres-connect" : "http-request" }],
      });
      return response({ binding: {}, items: [], configurationRevision: "revision", checkUpdatedAt: "now" });
    });
    render(<HealthCheckForm {...context} check={{ ...check, type: `HEALTH_CHECK_TYPE_${id.toUpperCase()}`,
      metadata: { operation: id === "redis" ? "redis-ping" : id === "postgres" ? "postgres-readiness" : "http-request",
        authenticationMode: "ExternalSecretProvider", tlsMode: "verify-full" } }}
      onSaved={vi.fn()} onCancel={vi.fn()} />);
    expect(await screen.findByLabelText("Password")).toBeVisible();
    expect(screen.getByLabelText("Credential source")).toHaveValue("registered");
  });

  it("shows the TLS floor, restricts weak modes, and reveals trust only for verification modes", async () => {
    vi.mocked(fetch).mockImplementation(async () => response({
      minimumTLSMode: "require",
      providers: [{
        id: "postgres",
        type: "HEALTH_CHECK_TYPE_POSTGRES",
        name: "PostgreSQL",
        category: "Databases",
        verificationLevel: "Protocol",
        defaultOperation: "postgres-connect",
        operations: ["connect", "tls-handshake", "postgres-connect", "postgres-readiness"],
        fields: [{ key: "tlsMode", options: ["disable", "require", "verify-ca", "verify-full"] }],
      }],
    }));
    render(<HealthCheckForm {...context} initialInstanceId="i1" onSaved={vi.fn()} onCancel={vi.fn()} />);
    fireEvent.click(screen.getByRole("combobox", { name: "Type" }));
    fireEvent.click(await screen.findByRole("option", { name: "PostgreSQL" }));
    const mode = await screen.findByLabelText("TLS mode");
    expect(mode).toHaveValue("verify-full");
    expect(screen.getByRole("option", { name: "Disabled (deployment minimum)" })).toBeDisabled();
    expect(screen.getByText(/uses executor trust roots/)).toBeVisible();
    fireEvent.change(mode, { target: { value: "require" } });
    expect(screen.queryByText(/uses executor trust roots/)).not.toBeInTheDocument();
    expect(screen.getByText(/server certificate and identity remain unverified/)).toBeVisible();
  });

  it.each([false, true])("keeps the selected PostgreSQL transport when the credential source changes (editing %s)", async (editing) => {
    vi.mocked(fetch).mockImplementation(async (input) => {
      if (input.toString().endsWith("/health/providers")) return response({
        minimumTLSMode: "disable",
        directAuthenticationAvailable: true,
        externalAuthenticationAvailable: true,
        providers: [{ id: "postgres", type: "HEALTH_CHECK_TYPE_POSTGRES", name: "PostgreSQL",
          verificationLevel: "Protocol", defaultOperation: "postgres-connect",
          fields: [{ key: "tlsMode", options: ["disable", "require", "verify-ca", "verify-full"] }] }],
      });
      return response({ items: [], binding: {} });
    });
    render(<HealthCheckForm {...context} initialInstanceId="i1"
      check={editing ? { ...check, type: "HEALTH_CHECK_TYPE_POSTGRES", metadata: { tlsMode: "disable" } } : undefined}
      onSaved={vi.fn()} onCancel={vi.fn()} />);
    if (!editing) {
      fireEvent.click(screen.getByRole("combobox", { name: "Type" }));
      fireEvent.click(await screen.findByRole("option", { name: "PostgreSQL" }));
    }
    const mode = await screen.findByLabelText("TLS mode");
    fireEvent.change(mode, { target: { value: "disable" } });
    for (const source of ["Direct", "registered", "group"]) {
      fireEvent.change(screen.getByLabelText("Credential source"), { target: { value: source } });
      expect(mode).toHaveValue("disable");
      expect(screen.getByText("Connection traffic and authentication data may be exposed to network interception.")).toBeVisible();
      for (const label of ["Disabled", "Required", "Verify CA", "Verify full"]) {
        expect(screen.getByRole("option", { name: label })).toBeEnabled();
      }
    }
  });

  it("renders provider-specific controls and tests settings without saving a check", async () => {
    vi.mocked(fetch).mockImplementation(async (input) => {
      const url = input.toString();
      if (url.endsWith("/health/providers")) {
        const base = {
          intervalSeconds: 30,
          timeoutSeconds: 5,
          failureThreshold: 3,
          recoveryThreshold: 2,
        };
        return response({
          providers: [
            {
              ...base,
              id: "http",
              type: "HEALTH_CHECK_TYPE_HTTP",
              name: "REST API",
              category: "Applications",
              fields: [],
            },
            {
              ...base,
              id: "tcp",
              type: "HEALTH_CHECK_TYPE_TCP",
              name: "Custom TCP",
              category: "Network & Security",
              suggestedName: "tcp-ready",
              fields: [],
            },
            {
              ...base,
              id: "redis",
              type: "HEALTH_CHECK_TYPE_REDIS",
              name: "Redis",
              category: "Databases",
              suggestedName: "redis-ready",
              fields: [
                {
                  key: "tlsMode",
                  label: "TLS mode",
                  options: ["disable", "require", "verify-ca", "verify-full"],
                  default: "verify-full",
                },
              ],
            },
          ],
        });
      }
      return response({
        status: "Unknown",
        reasonCode: "AuthenticationRequired",
        executionSource: "Core",
        verificationLevel: "Protocol",
        durationMs: 3,
        message: "The server requires authentication.",
      });
    });
    const onSaved = vi.fn();
    render(
      <HealthCheckForm
        {...context}
        initialInstanceId="i1"
        onSaved={onSaved}
        onCancel={vi.fn()}
      />,
    );
    const type = screen.getByRole("combobox", { name: "Type" });
    fireEvent.click(type);
    await screen.findByRole("option", { name: "Redis" });
    fireEvent.click(screen.getByRole("option", { name: "Custom TCP" }));
    expect(screen.queryByLabelText("Path")).not.toBeInTheDocument();
    expect(screen.queryByLabelText("Expected status")).not.toBeInTheDocument();
    fireEvent.click(type);
    fireEvent.click(screen.getByRole("option", { name: "Redis" }));
    expect(screen.getByLabelText("TLS mode")).toHaveValue("verify-full");
    expect(screen.queryByLabelText(/password/i)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Test check" }));
    await screen.findByText(/Unknown · AuthenticationRequired/);
    expect(mutations()).toHaveLength(1);
    expect(mutations()[0][0].toString()).toContain("/health/test/run");
    expect(onSaved).not.toHaveBeenCalled();
  });

  it("edits mutable settings on an existing unsupported-executor type without rewriting its configuration", async () => {
    const onSaved = vi.fn();
    render(
      <HealthCheckForm
        {...context}
        check={{ ...check, type: "HEALTH_CHECK_TYPE_HEARTBEAT" }}
        onSaved={onSaved}
        onCancel={vi.fn()}
      />,
    );
    expect(screen.getByRole("combobox", { name: "Type" })).toHaveAttribute("data-dialog-value",
      "HEALTH_CHECK_TYPE_HEARTBEAT",
    );
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(onSaved).toHaveBeenCalled());
    expect(JSON.parse(String(mutations()[0][1]?.body))).not.toHaveProperty(
      "type",
    );
  });
  it("keeps the shared form labeled and accessible in a scoped surface", async () => {
    const { container } = render(
      <HealthCheckForm
        {...context}
        serviceId="s1"
        environmentId="env1"
        instanceId="i1"
        onSaved={vi.fn()}
        onCancel={vi.fn()}
      />,
    );
    expect(screen.queryByLabelText("Service")).not.toBeInTheDocument();
    expect(screen.queryByLabelText("Environment")).not.toBeInTheDocument();
    expect(screen.queryByLabelText("Instance")).not.toBeInTheDocument();
    expect(
      (
        await axe.run(container, {
          runOnly: { type: "tag", values: ["wcag2a", "wcag2aa"] },
        })
      ).violations,
    ).toEqual([]);
  });

  it("selects registered endpoints by ID while displaying their names and types", async () => {
    const pool = { ...endpoint, kind: "POSTGRES", name: "pgbouncer", port: 6432, path: "" };
    const direct = { ...pool, id: "e2", name: "postgres-direct", port: 5432 };
    render(
      <HealthCheckForm
        {...context}
        endpoints={[pool, direct]}
        check={check}
        onSaved={vi.fn()}
        onCancel={vi.fn()}
      />,
    );
    const selector = screen.getByRole("combobox", { name: "Endpoint" });
    expect(selector).toHaveTextContent("pgbouncer — PostgreSQL :6432");
    fireEvent.click(selector);
    fireEvent.click(await screen.findByRole("option", { name: "postgres-direct — PostgreSQL :5432" }));
    expect(screen.getByRole("combobox", { name: "Endpoint" })).toHaveTextContent("postgres-direct — PostgreSQL :5432");
  });
  it.each(["http", "https"])("requires synchronization before an Agent can execute a new %s monitor", async (scheme) => {
    const onSaved = vi.fn();
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const url = String(input);
      if (url.includes("/options/checks?")) return response({canAssign: true, agents: [{
        id: "runner", name: "Lynx", environmentIds: ["env1"], connectivity: "Offline", readiness: "Disconnected",
        httpSupported: true, assignedCheck: "existing-tcp", assignedChecks: ["existing-tcp"],
      }]});
      if (url.endsWith("/CreateHealthCheck"))
        return response({healthCheck: {...JSON.parse(String(init?.body)), id: "new-check"}});
      return response({agentAdministration: true, providers: [{
        id: "http", type: "HEALTH_CHECK_TYPE_HTTP", name: "REST API (HTTP)", fields: [],
        operations: ["http-request"], operationDetails: [{id: "http-request", agentSupported: true, agentCapability: "http"}],
        defaultOperation: "http-request",
      }]});
    });
    render(<HealthCheckForm {...context} environmentId="env1" onSaved={onSaved} onCancel={vi.fn()} />);
    await screen.findByRole("option", {name: "Lynx / Offline / Disconnected"});
    fireEvent.change(screen.getByLabelText("Execution source"), {target: {value: "runner"}});
    fireEvent.change(screen.getByLabelText("Hostname, IP address or URL"), {target: {value: `${scheme}://lynx-aml-sentinel.lynx/ready`}});
    fireEvent.blur(screen.getByLabelText("Hostname, IP address or URL"));
    expect(screen.getByRole("button", {name: "Request execution"})).toBeDisabled();
    expect(screen.queryByRole("button", {name: "Test check"})).not.toBeInTheDocument();
    expect(screen.getByText(/Save this health check before it can be synchronized/)).toBeVisible();
    expect(mutations()).toHaveLength(0);
    fireEvent.click(screen.getByRole("button", {name: "Create health check"}));
    await waitFor(() => expect(onSaved).toHaveBeenCalled());
    expect(JSON.parse(String(mutations()[0][1]?.body))).toMatchObject({agentId: "runner"});
  });
  it("suggests the RabbitMQ port for the selected operation and TLS mode", async () => {
    vi.mocked(fetch).mockImplementation(async () => response({
      providers: [{
        id: "rabbitmq",
        type: "HEALTH_CHECK_TYPE_RABBITMQ",
        name: "RabbitMQ",
        category: "Messaging",
        defaultOperation: "connect",
        operations: ["connect", "amqp-handshake"],
        suggestedPorts: [5672, 5671],
        fields: [{ key: "tlsMode", options: ["disable", "require", "verify-ca", "verify-full"] }],
      }],
    }));
    render(<HealthCheckForm {...context} environmentId="env1" onSaved={vi.fn()} onCancel={vi.fn()} />);
    fireEvent.click(screen.getByRole("combobox", { name: "Type" }));
    fireEvent.click(await screen.findByRole("option", { name: "RabbitMQ" }));
    const port = screen.getByLabelText("Port");
    expect(port).toHaveAttribute("placeholder", "5672");
    fireEvent.change(screen.getByLabelText("Operation"), { target: { value: "amqp-handshake" } });
    expect(port).toHaveAttribute("placeholder", "5671");
    fireEvent.change(port, { target: { value: "15671" } });
    fireEvent.change(screen.getByLabelText("TLS mode"), { target: { value: "disable" } });
    expect(port).toHaveAttribute("placeholder", "5672");
    expect(port).toHaveValue(15671);
  });

  it("uses the selected environment and the same direct target for testing and creating", async () => {
    const onSaved = vi.fn();
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const url = input.toString();
      if (url.endsWith("/health/test/run")) return response(diagnosticPreview("Success", "Passed"));
      if (url.endsWith("/CreateHealthCheck")) return response({ healthCheck: { ...JSON.parse(String(init?.body)), id: "standalone" } });
      return response({ providers: [] });
    });
    render(<HealthCheckForm {...context} environmentId="env1" onSaved={onSaved} onCancel={vi.fn()} />);
    expect(screen.getByLabelText("Target source")).toHaveValue("direct");
    expect(screen.getByLabelText("Environment")).toHaveValue("env1");
    expect(screen.queryByLabelText("Service")).not.toBeInTheDocument();
    expect(screen.queryByLabelText("Instance")).not.toBeInTheDocument();
    const host = screen.getByLabelText("Hostname, IP address or URL");
    fireEvent.change(host, { target: { value: "https://monitor.example.test:8443/ready" } });
    fireEvent.blur(host);
    expect(host).toHaveValue("monitor.example.test");
    expect(screen.getByLabelText("Port")).toHaveValue(8443);
    fireEvent.click(screen.getByRole("button", { name: "Test check" }));
    await waitFor(() => expect(mutations()).toHaveLength(1));
    expect(onSaved).not.toHaveBeenCalled();
    await waitFor(() => expect(screen.getByRole("button", { name: "Create health check" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "Create health check" }));
    await waitFor(() => expect(onSaved).toHaveBeenCalled());
    for (const [, init] of mutations()) {
      const payload = JSON.parse(String(init?.body));
      expect(payload.directTarget).toEqual({ environmentId: "env1", address: "monitor.example.test", port: 8443, path: "/ready" });
      expect(payload.instanceId).toBeFalsy();
      expect(payload.endpointId).toBeFalsy();
      expect(payload.metadata.scheme).toBe("https");
    }
  });
  it.each([false, true])(
    "uses the same defaults and create contract in global/scoped context (%s)",
    async (scoped) => {
      const onSaved = vi.fn();
      render(
        <HealthCheckForm
          {...context}
          serviceId={scoped ? "s1" : undefined}
          environmentId={scoped ? "env1" : undefined}
          initialInstanceId="i1"
          onSaved={onSaved}
          onCancel={vi.fn()}
        />,
      );
      expect(screen.getByLabelText("Check name")).toHaveValue("readiness");
      expect(screen.getByLabelText("Interval (seconds)")).toHaveValue(10);
      expect(screen.getByRole("switch", { name: "Enabled" })).toBeChecked();
      expect(screen.queryByLabelText("Service") !== null).toBe(!scoped);
      fireEvent.change(screen.getByLabelText("Endpoint"), {
        target: { value: "e1" },
      });
      fireEvent.click(
        screen.getByRole("button", { name: "Create health check" }),
      );
      await waitFor(() => expect(onSaved).toHaveBeenCalled());
      expect(JSON.parse(String(mutations()[0][1]?.body))).toMatchObject({
        instanceId: "i1",
        endpointId: "e1",
        name: "readiness",
        enabled: true,
        intervalSeconds: 10,
        timeoutSeconds: 3,
        metadata: { path: "/healthz", expectedStatus: "200-299" },
      });
    },
  );
  it("locks known instance context and keeps update-only fields editable", async () => {
    const onSaved = vi.fn();
    render(
      <HealthCheckForm
        {...context}
        check={check}
        instanceId="i1"
        onSaved={onSaved}
        onCancel={vi.fn()}
      />,
    );
    expect(screen.queryByLabelText("Instance")).not.toBeInTheDocument();
    expect(screen.getByLabelText("Check name")).toHaveAttribute("readonly");
    expect(screen.getByLabelText("Endpoint")).toBeEnabled();
    fireEvent.change(screen.getByLabelText("Interval (seconds)"), {
      target: { value: "30" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(onSaved).toHaveBeenCalled());
    const payload = JSON.parse(String(mutations()[0][1]?.body));
    expect(payload).toMatchObject({ id: "c1", intervalSeconds: 30 });
    expect(payload).not.toHaveProperty("instanceId");
    expect(payload).not.toHaveProperty("metadata");
  });
  it("validates names/targets/statuses and shows backend failure with health-only retry", async () => {
    vi.mocked(fetch).mockImplementation(async () =>
      response({ code: "already_exists" }, 409),
    );
    render(
      <HealthCheckForm
        {...context}
        initialInstanceId="i1"
        onSaved={vi.fn()}
        onCancel={vi.fn()}
      />,
    );
    fireEvent.change(screen.getByLabelText("Check name"), {
      target: { value: "" },
    });
    fireEvent.submit(
      screen
        .getByRole("button", { name: "Create health check" })
        .closest("form")!,
    );
    expect(screen.getByText("Check name is required.")).toBeInTheDocument();
    expect(mutations()).toHaveLength(0);
    fireEvent.change(screen.getByLabelText("Check name"), {
      target: { value: "ready" },
    });
    fireEvent.click(
      screen.getByRole("button", { name: "Create health check" }),
    );
    await screen.findByText(
      "A check with this name already exists on this instance.",
    );
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(mutations()).toHaveLength(2));
    expect(
      healthCheckSchema.safeParse(
        healthCheckDefaults({ instanceId: "i1", expectedStatus: "599-200" }),
      ).success,
    ).toBe(false);
  });
  it("does not recreate a check when the post-save refresh fails", async () => {
    render(
      <HealthCheckForm
        {...context}
        initialInstanceId="i1"
        onSaved={async () => {
          throw new Error("refresh");
        }}
        onCancel={vi.fn()}
      />,
    );
    fireEvent.click(
      screen.getByRole("button", { name: "Create health check" }),
    );
    await screen.findByText(
      /Health check saved, but the view could not refresh/,
    );
    expect(
      screen.queryByRole("button", { name: "Retry" }),
    ).not.toBeInTheDocument();
    fireEvent.click(
      screen.getByRole("button", { name: "Create health check" }),
    );
    expect(mutations()).toHaveLength(1);
  });
  it("disables target selection while saving", async () => {
    let resolve!: (value: Response) => void;
    vi.mocked(fetch).mockImplementation((input) =>
      input.toString().endsWith("/health/providers")
        ? Promise.resolve(response({ providers: [] }))
        : new Promise((r) => {
            resolve = r;
          }),
    );
    render(
      <HealthCheckForm
        {...context}
        initialInstanceId="i1"
        onSaved={vi.fn()}
        onCancel={vi.fn()}
      />,
    );
    fireEvent.click(
      screen.getByRole("button", { name: "Create health check" }),
    );
    expect(screen.getByLabelText("Instance")).toBeDisabled();
    expect(screen.getByLabelText("Service")).toBeDisabled();
    await act(async () => resolve(response({ healthCheck: check })));
    expect(
      screen.getByRole("button", { name: "Create health check" }),
    ).not.toHaveAttribute("aria-busy", "true");
  });
});
