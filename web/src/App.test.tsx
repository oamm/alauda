import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import axe from "axe-core";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import App from "./App";
import { mockResponse } from "./test/fixtures";

let catalogEvent: ((event: MessageEvent) => void) | undefined;

class MockEventSource {
  onerror: (() => void) | null = null;

  constructor(public url: string) {}

  addEventListener(type: string, callback: (event: MessageEvent) => void) {
    if (type === "registry-event") catalogEvent = callback;
  }

  close() {}
}

describe("App", () => {
  it("keeps the services catalog available when Connect returns numeric endpoint kinds", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      if (!input.toString().endsWith("/ListEndpoints")) return original(input, init);
      return Response.json({
        endpoints: [
          { id: "known-kind", instanceId: "inst-1", name: "broker", kind: 9, port: 5672 },
          { id: "unknown-kind", instanceId: "inst-1", name: "legacy", kind: 99, port: 9000 },
          { id: "missing-kind", instanceId: "inst-1", name: "unspecified", port: 9001 },
          { id: "named-kind", instanceId: "inst-1", name: "healthz", kind: "ENDPOINT_KIND_HTTP", port: 8080 },
        ],
      });
    });

    window.history.replaceState({}, "", "/services");
    render(<App />);

    await screen.findByRole("list", { name: "Services catalog" });
    fireEvent.click(screen.getByRole("button", { name: "Open service details" }));
    fireEvent.click(screen.getByRole("link", { name: "Instances" }));
    fireEvent.click(await screen.findByRole("button", { name: "View details for checkout-a" }));
    const drawer = within(await screen.findByRole("dialog", { name: "checkout-a" }));
    expect(drawer.getByRole("row", { name: /broker.*AMQP/ })).toBeInTheDocument();
    expect(drawer.getByRole("row", { name: /legacy.*Unknown \(99\)/ })).toBeInTheDocument();
    expect(drawer.getByRole("row", { name: /unspecified.*Unspecified/i })).toBeInTheDocument();
    expect(drawer.getByRole("row", { name: /healthz.*HTTP/ })).toBeInTheDocument();
  });

  it.each([23, 103])("loads instances and endpoints for %i services by page", async (size) => {
    const records = Array.from({ length: size }, (_, index) => ({
      service: { id: `svc-${index}`, name: `service-${index}` },
      deployment: { id: `dep-${index}`, serviceId: `svc-${index}`, environmentId: "env-1" },
      instance: { id: `inst-${index}`, deploymentId: `dep-${index}`, name: `node-${index}`, address: "192.0.2.10", enabled: true },
      endpoint: { id: `end-${index}`, instanceId: `inst-${index}`, name: `http-${index}`, kind: "ENDPOINT_KIND_HTTP", port: 8080, enabled: true },
    }));
    const lists = {
      ListDeployments: { field: "deployments", items: records.map(({ deployment }) => deployment) },
      ListInstances: { field: "instances", items: records.map(({ instance }) => instance) },
      ListEndpoints: { field: "endpoints", items: records.map(({ endpoint }) => endpoint) },
    };
    const calls: [string, number][] = [];
    const original = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const path = input.toString();
      if (path.startsWith("/api/v1/services?")) {
        return Response.json({ services: records.map(({ service }) => service) });
      }
      const list = path.split("/").pop() as keyof typeof lists;
      if (!Object.prototype.hasOwnProperty.call(lists, list)) return original(input, init);
      const { field, items } = lists[list];
      const body = JSON.parse(String(init?.body));
      expect(body.deploymentId).toBeUndefined();
      expect(body.instanceId).toBeUndefined();
      const offset = Number(body.pagination.pageToken ?? 0);
      const end = offset + body.pagination.pageSize;
      calls.push([list, offset]);
      return Response.json({
        [field]: items.slice(offset, end),
        pagination: { nextPageToken: end < size ? String(end) : "" },
      });
    });
    const last = size - 1;
    window.history.replaceState({}, "", `/services/svc-${last}/instances`);
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: `View details for node-${last}` }));
    const drawer = await screen.findByRole("dialog", { name: `node-${last}` });
    expect(within(drawer).getByRole("button", { name: `Edit endpoint http-${last}` })).toBeInTheDocument();
    for (const list of Object.keys(lists)) {
      expect(calls.filter(([name]) => name === list).map(([, offset]) => offset))
        .toEqual(size <= 100 ? [0] : [0, 100]);
    }
  });

  it("keeps instance counts and detail scoped to the selected environment", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const path = input.toString();
      if (path.startsWith("/api/v1/environments?")) {
        const { environments } = mockResponse(path, init) as { environments: unknown[] };
        return Response.json({ environments: [...environments,
          { id: "env-stage", key: "stage", name: "Staging", enabled: true },
        ] });
      }
      if (path.endsWith("/ListDeployments")) {
        const { deployments } = mockResponse(path, init) as { deployments: unknown[] };
        return Response.json({ deployments: [...deployments,
          { id: "dep-stage", serviceId: "svc-1", environmentId: "env-stage" },
        ] });
      }
      if (path.endsWith("/ListInstances")) {
        const { instances } = mockResponse(path, init) as { instances: unknown[] };
        return Response.json({ instances: [...instances,
          { id: "inst-stage", deploymentId: "dep-stage", name: "checkout-stage", address: "192.0.2.20", enabled: true },
        ] });
      }
      return original(input, init);
    });
    window.history.replaceState({}, "", "/services/svc-1/instances");
    render(<App />);
    const stageInstance = await screen.findByRole("button", { name: "View details for checkout-stage" });
    fireEvent.change(screen.getByRole("combobox", { name: "Environment selector" }), {
      target: { value: "env-1" },
    });
    await waitFor(() => expect(stageInstance).not.toBeInTheDocument());
    await screen.findByRole("button", { name: "View details for checkout-a" });
    expect(screen.queryByRole("list", { name: "Services catalog" })).not.toBeInTheDocument();
    expect(screen.getByRole("group", { name: "Service scope" })).toHaveTextContent("1 instance");
    expect(window.location.search).toBe("?environmentId=env-1");
  });

  it.each([0, 1, 11, 50, 100, 1000, 10000])(
    "loads %i services through existing API cursors and renders at most one explorer page",
    async (size) => {
      const catalogPages: number[] = [];
      const services = Array.from({ length: size }, (_, index) => ({
        id: `fixture-${index + 1}`,
        name: `fixture-${index + 1}`,
        displayName: `Service ${String(index + 1).padStart(5, "0")}`,
      }));
      const original = vi.mocked(fetch).getMockImplementation()!;
      vi.mocked(fetch).mockImplementation(async (input, init) => {
        const url = new URL(input.toString(), "http://localhost");
        if (url.pathname !== "/api/v1/services") return original(input, init);
        const offset = Number(url.searchParams.get("pageToken") ?? 0);
        const limit = Number(url.searchParams.get("pageSize"));
        catalogPages.push(offset);
        return new Response(JSON.stringify({
          services: services.slice(offset, offset + limit),
          nextPageToken: offset + limit < size ? String(offset + limit) : "",
        }));
      });
      window.history.replaceState({}, "", "/services");
      render(<App />);
      if (size === 0) expect(await screen.findByText("No services registered")).toBeInTheDocument();
      else {
        const list = await screen.findByRole("list", { name: "Services catalog" });
        expect(within(list).getAllByRole("listitem")).toHaveLength(Math.min(size, 50));
        expect(within(list).queryByRole("checkbox")).not.toBeInTheDocument();
      }
      expect(screen.getByLabelText(`${size} ${size === 1 ? "service" : "services"}`)).toBeInTheDocument();
      expect(catalogPages).toHaveLength(Math.max(1, Math.ceil(size / 100)));
      if (size <= 50) {
        expect(screen.queryByRole("navigation", { name: "Pagination" })).not.toBeInTheDocument();
      } else {
        const pagination = screen.getByRole("navigation", { name: "Pagination" });
        expect(within(pagination).getByRole("button", { name: "Previous page" })).toBeDisabled();
        fireEvent.click(within(pagination).getByRole("button", { name: "Next page" }));
        expect(pagination).toHaveTextContent(`51–100 of ${size.toLocaleString()}`);
        const requestsBeforeSearch = vi.mocked(fetch).mock.calls.length;
        fireEvent.change(screen.getByRole("searchbox", { name: "Search services" }), {
          target: { value: services[size - 1].displayName },
        });
        expect(screen.getByRole("button", { name: services[size - 1].displayName })).toBeInTheDocument();
        expect(screen.queryByRole("navigation", { name: "Pagination" })).not.toBeInTheDocument();
        expect(vi.mocked(fetch).mock.calls).toHaveLength(requestsBeforeSearch);
      }
    },
  );

  it("keeps detail open through filters and keeps bulk selection separate from navigation", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    const services = [
      { id: "svc-1", name: "main", displayName: "Opened service", tags: { team: "payments" } },
      ...Array.from({ length: 52 }, (_, index) => ({
        id: `batch-${index}`, name: `node-${index}`,
        displayName: index < 2 ? "Same service name" : `Service ${String(index).padStart(2, "0")}`,
        tags: { team: "operations" },
      })),
    ];
    vi.mocked(fetch).mockImplementation(async (input, init) => input.toString().startsWith("/api/v1/services?")
      ? new Response(JSON.stringify({ services })) : original(input, init));
    window.history.replaceState({}, "", "/services");
    render(<App />);
    const list = await screen.findByRole("list", { name: "Services catalog" });
    const detail = screen.getByRole("region", { name: "Service summary" });
    const opened = within(list).getByRole("button", { name: "Opened service" });
    expect(opened).toHaveAttribute("aria-current", "true");
    const duplicate = within(list).getByRole("button", { name: /Same service name · node-0 · batch-0/ });
    act(() => opened.focus());
    fireEvent.keyDown(opened, { key: "ArrowDown" });
    expect(duplicate).toHaveFocus();

    fireEvent.click(screen.getByRole("button", { name: "Selection mode" }));
    const firstDuplicate = within(list).getByRole("checkbox", { name: /node-0/ });
    fireEvent.click(firstDuplicate);
    expect(firstDuplicate).toBeChecked();
    expect(detail).toHaveTextContent("Opened service");
    fireEvent.click(screen.getByRole("button", { name: "Select all" }));
    expect(screen.getByText("50 selected")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Next page" }));
    expect(screen.getByText("0 selected")).toBeInTheDocument();
    expect(within(list).getAllByRole("checkbox")).toHaveLength(3);
    fireEvent.keyDown(within(list).getAllByRole("checkbox")[0], { key: "Escape" });
    expect(within(list).queryByRole("checkbox")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Filters" }));
    const filters = screen.getByRole("dialog", { name: "Filters" });
    fireEvent.change(within(filters).getByRole("textbox", { name: "Filter by tag" }), { target: { value: "operations" } });
    fireEvent.click(within(filters).getByRole("combobox", { name: "Health" }));
    fireEvent.click(await screen.findByRole("option", { name: "Unknown" }));
    fireEvent.click(within(filters).getByRole("button", { name: "Done" }));
    expect(screen.queryByRole("dialog", { name: "Filters" })).not.toBeInTheDocument();
    expect(screen.getByText("Tag: operations")).toBeInTheDocument();
    expect(detail).toHaveTextContent("Opened service");
    expect(within(list).queryByRole("button", { name: "Opened service" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Remove Health filter" }));
    expect(screen.queryByText("Health: Unknown")).not.toBeInTheDocument();
    expect(screen.getByText("Tag: operations")).toBeInTheDocument();
    fireEvent.change(screen.getByRole("searchbox", { name: "Search services" }), { target: { value: "missing" } });
    expect(screen.getByText("No matching services")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Clear search and filters" }));
    expect(await screen.findByRole("button", { name: "Opened service" })).toBeInTheDocument();
  }, 15_000);

  it("commits health filters explicitly, keeps keyboard focus, and clears the semantic chip", async () => {
    window.history.replaceState({}, "", "/services");
    render(<App />);
    await screen.findByRole("list", { name: "Services catalog" });
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Filters" }));
    const filters = screen.getByRole("dialog", { name: "Filters" });
    const health = within(filters).getByRole("combobox", { name: "Health" });
    await user.click(health);
    const listbox = await screen.findByRole("listbox", { name: "Health" });
    expect(within(listbox).getAllByRole("option")).toHaveLength(5);
    await user.keyboard("{End}");
    const unknown = within(listbox).getByRole("option", { name: "Unknown" });
    expect(health).toHaveAttribute("aria-activedescendant", unknown.id);
    expect(unknown).toHaveAttribute("aria-selected", "false");
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
    expect(health).toHaveFocus();
    expect(health).toHaveTextContent("All health");
    await user.keyboard("{ArrowDown}{End}{Enter}");
    expect(health).toHaveTextContent("Unknown");
    expect(health).toHaveAccessibleDescription("Unknown");
    await user.keyboard("{ArrowUp}{Home}{Tab}");
    expect(within(filters).getByRole("textbox", { name: "Filter by tag" })).toHaveFocus();
    expect(health).toHaveTextContent("Unknown");
    await user.click(within(filters).getByRole("button", { name: "Done" }));
    const remove = screen.getByRole("button", { name: "Remove Health filter" });
    expect(remove.parentElement).toHaveAttribute("data-semantic-role", "neutral");
    await user.click(remove);
    expect(screen.queryByRole("button", { name: "Remove Health filter" })).not.toBeInTheDocument();
  });

  it("renders exact discovery counters and applies discovery filters before server pagination", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    const lastDiscoveredAt = new Date(Date.now() - 120_000).toISOString();
    const registeredServices = [
      {
        id: "svc-1",
        name: "checkout",
        displayName: "Checkout",
        discoveryInsights: {
          trackingEnabled: true,
          lastDiscoveredAt,
          discoveryCount: "9007199254740993",
          activityStatus: "RECENT",
        },
      },
      ...Array.from({ length: 51 }, (_, index) => ({
        id: `never-${index}`,
        name: `worker-${index}`,
        displayName: `Worker ${String(index).padStart(2, "0")}`,
        discoveryInsights: {
          trackingEnabled: true,
          lastDiscoveredAt: null,
          discoveryCount: "0",
          activityStatus: "NEVER_DISCOVERED",
        },
      })),
    ];
    const requests: URLSearchParams[] = [];
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const url = new URL(input.toString(), "http://localhost");
      if (url.pathname !== "/api/v1/services") return original(input, init);
      const params = url.searchParams;
      requests.push(params);
      const scope = params.get("discoveryActivity") === "NEVER_DISCOVERED"
        ? registeredServices.slice(1) : registeredServices;
      const start = Number(params.get("pageToken") ?? 0);
      const end = start + Number(params.get("pageSize") ?? 50);
      return Response.json({
        services: scope.slice(start, end),
        nextPageToken: end < scope.length ? String(end) : "",
        totalSize: scope.length,
      });
    });
    window.history.replaceState({}, "", "/services");
    const user = userEvent.setup();
    render(<App />);
    const details = await screen.findByRole("region", { name: "Service summary" });
    const discoveries = within(details).getByRole("region", { name: "Total discoveries" });
    expect(within(discoveries).getByText(BigInt("9007199254740993").toLocaleString())).toBeInTheDocument();
    const catalog = screen.getByRole("list", { name: "Services catalog" });
    const checkout = within(catalog).getByRole("button", { name: "Checkout" });
    expect(within(checkout).getByText("Discovered 2m ago")).toBeInTheDocument();
    expect(checkout).toHaveAccessibleDescription(/Discovered 2m ago/);
    const initialRequestCount = requests.length;

    await user.click(screen.getByRole("button", { name: "Sort services" }));
    await user.click(screen.getByRole("menuitemradio", { name: "Most discovered" }));
    await waitFor(() => expect(requests[requests.length - 1]?.get("sort")).toBe("discovery-count-desc"));
    await user.click(screen.getByRole("button", { name: "Filters" }));
    const filters = screen.getByRole("dialog", { name: "Filters" });
    await user.click(within(filters).getByRole("combobox", { name: "Health" }));
    await user.click(screen.getByRole("option", { name: "Unknown" }));
    await user.click(within(filters).getByRole("combobox", { name: "Discovery activity" }));
    await user.click(screen.getByRole("option", { name: "Never discovered" }));
    await user.click(within(filters).getByRole("button", { name: "Done" }));
    await waitFor(() => expect(requests[requests.length - 1]?.get("discoveryActivity")).toBe("NEVER_DISCOVERED"));
    expect(requests[requests.length - 1]?.get("health")).toBe("unknown");
    expect(requests[requests.length - 1]?.get("pageSize")).toBe("50");
    expect(await screen.findByRole("button", { name: "Worker 00" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Checkout" })).not.toBeInTheDocument();
    expect(within(details).getByText("Recently discovered")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Next page" }));
    expect(await screen.findByRole("button", { name: "Worker 50" })).toBeInTheDocument();
    expect(requests[requests.length - 1]?.get("pageToken")).toBe("50");
    expect(requests.slice(initialRequestCount).every((params) => params.has("sort"))).toBe(true);
    expect(vi.mocked(fetch).mock.calls.some(([path]) => String(path).startsWith("/api/v1/discovery/"))).toBe(false);
  });

  it("retains the page, open service, and scroll position on a catalog event", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    const items = Array.from({ length: 52 }, (_, index) => ({
      id: `svc-${index + 1}`, name: `service-${index}`, displayName: `Service ${String(index).padStart(2, "0")}`,
    }));
    let updated = false;
    vi.mocked(fetch).mockImplementation(async (input, init) => input.toString().startsWith("/api/v1/services?")
      ? new Response(JSON.stringify({ services: items.map((item) => updated && item.id === "svc-51"
        ? { ...item, displayName: "Service 50 updated" } : item) }))
      : original(input, init));
    window.history.replaceState({}, "", "/services");
    render(<App />);
    await screen.findByRole("list", { name: "Services catalog" });
    fireEvent.click(screen.getByRole("button", { name: "Next page" }));
    const scroll = document.querySelector<HTMLDivElement>(".service-catalog-results")!;
    scroll.scrollTop = 83;
    const initialLoads = vi.mocked(fetch).mock.calls.filter(([path]) => String(path).endsWith("/ListInstances")).length;
    updated = true;
    await act(async () => {
      catalogEvent?.(new MessageEvent("registry-event", { data: JSON.stringify({ id: "health-only", type: "health.changed" }) }));
      await new Promise((resolve) => window.setTimeout(resolve, 300));
    });
    expect(vi.mocked(fetch).mock.calls.filter(([path]) => String(path).endsWith("/ListInstances")))
      .toHaveLength(initialLoads);
    act(() => {
      for (let index = 0; index < 3; index++) {
        catalogEvent?.(new MessageEvent("registry-event", { data: JSON.stringify({ id: `event-${index}`, type: "catalog.updated" }) }));
      }
    });
    expect(await screen.findByRole("button", { name: "Service 50 updated" })).toBeInTheDocument();
    expect(vi.mocked(fetch).mock.calls.filter(([path]) => String(path).endsWith("/ListInstances")))
      .toHaveLength(initialLoads + 1);
    expect(screen.getByText("51–52 of 52")).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Service summary" })).toHaveTextContent("Service 00");
    expect(scroll.scrollTop).toBe(83);
  });

  it("persists a global sort and resets the current page on explicit sort changes", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    const services = Array.from({ length: 60 }, (_, index) => ({
      id: `sort-${index}`, name: `sort-${index}`,
      displayName: `Service ${String(index).padStart(2, "0")}`,
    }));
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const url = input.toString();
      if (url.startsWith("/api/v1/services?")) return new Response(JSON.stringify({ services }));
      if (url.startsWith("/api/v1/health/status")) return new Response(JSON.stringify({
        services: { "sort-59": "Unhealthy", "sort-34": "Degraded" }, instances: {}, monitored: {},
      }));
      return original(input, init);
    });
    window.history.replaceState({}, "", "/services");
    const { unmount } = render(<App />);
    await screen.findByRole("list", { name: "Services catalog" });
    fireEvent.click(screen.getByRole("button", { name: "Next page" }));
    fireEvent.keyDown(screen.getByRole("button", { name: "Sort services" }), { key: "Enter" });
    fireEvent.click(await screen.findByRole("menuitemradio", { name: "Health: unhealthy first" }));
    const list = screen.getByRole("list", { name: "Services catalog" });
    expect(within(list).getAllByRole("button")[0]).toHaveAccessibleName("Service 59");
    expect(within(list).getAllByRole("button")[1]).toHaveAccessibleName("Service 34");
    expect(screen.getByRole("button", { name: "Previous page" })).toBeDisabled();
    expect(localStorage.getItem("alauda.service-sort")).toBe("health");
    unmount();
    render(<App />);
    const restored = await screen.findByRole("list", { name: "Services catalog" });
    expect(within(restored).getAllByRole("button")[0]).toHaveAccessibleName("Service 59");
  });

  it("keeps bulk copying available to readers while reserving deletion for writers", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) => input.toString().includes("/api/v1/auth/me")
      ? new Response(JSON.stringify({ user: { id: "viewer", role: "Viewer" }, scopes: ["read"] }))
      : original(input, init));
    window.history.replaceState({}, "", "/services");
    render(<App />);
    const list = await screen.findByRole("list", { name: "Services catalog" });
    fireEvent.click(screen.getByRole("button", { name: "Selection mode" }));
    fireEvent.click(within(list).getAllByRole("checkbox")[0]);
    expect(screen.getByRole("button", { name: "Copy IDs" })).toBeEnabled();
    expect(screen.queryByRole("button", { name: /^Delete$/ })).not.toBeInTheDocument();
  });

  it("reports catalog failures separately and restores results on retry", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    let unavailable = true;
    vi.mocked(fetch).mockImplementation(async (input, init) =>
      unavailable && input.toString().startsWith("/api/v1/services?")
        ? new Response(JSON.stringify({ detail: "Catalog unavailable" }), { status: 503 })
        : original(input, init));
    window.history.replaceState({}, "", "/services");
    render(<App />);
    expect(await screen.findByText("Unable to load services")).toBeInTheDocument();
    expect(screen.queryByText("No services registered")).not.toBeInTheDocument();
    unavailable = false;
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByRole("list", { name: "Services catalog" })).toBeInTheDocument();
    expect(screen.queryByText("Unable to load services")).not.toBeInTheDocument();
  });

  it("reports an incomplete topology response when the server repeats a cursor", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) => input.toString().includes("ListDeployments")
      ? new Response(JSON.stringify({ pagination: { nextPageToken: "more" } }))
      : original(input, init));
    window.history.replaceState({}, "", "/services");
    render(<App />);
    expect(await screen.findByText("The resource list could not finish loading. Try refreshing.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Retry" })).toBeInTheDocument();
    expect(screen.queryByRole("list", { name: "Services catalog" })).not.toBeInTheDocument();
  });

  it("uses endpoint-type-aware fields in registration, standalone creation and endpoint editing", async () => {
    window.history.replaceState({},"","/services/svc-1/instances");render(<App/>);
    await screen.findByRole("button",{name:"Add instance"});
    fireEvent.click(screen.getByRole("button",{name:"Add instance"}));
    const registration = screen.getByRole("dialog",{name:"Add instance"});
    fireEvent.click(within(registration).getByRole("button", { name: "Edit endpoint default" }));
    let dialog = screen.getByRole("dialog", { name: "Edit endpoint" });
    fireEvent.change(within(dialog).getByRole("combobox",{name:/endpoint type/i}),{target:{value:"TCP"}});
    expect(within(dialog).queryByRole("textbox",{name:/path/i})).not.toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    fireEvent.click(within(registration).getByRole("button", { name: "Cancel" }));
    fireEvent.click(screen.getByRole("button",{name:"View details for checkout-a"}));
    fireEvent.click(screen.getByRole("button",{name:"Add endpoint"}));
    dialog = screen.getByRole("dialog", { name: "Add endpoint" });
    fireEvent.change(within(dialog).getByLabelText("Endpoint type"),{target:{value:"GRPC"}});
    expect(within(dialog).queryByLabelText("Path")).not.toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button",{name:"Cancel"}));
    fireEvent.click(screen.getByRole("button",{name:"Edit endpoint healthz"}));
    dialog = screen.getByRole("dialog", { name: "Edit endpoint" });
    fireEvent.change(within(dialog).getByLabelText("Endpoint type"),{target:{value:"UDP"}});
    expect(within(dialog).queryByLabelText("Path")).not.toBeInTheDocument();
  });
  beforeEach(() => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = input.toString();
        return new Response(JSON.stringify(mockResponse(url, init)), {
          headers: { "Content-Type": "application/json" },
          status: 200,
        });
      }),
    );
    vi.stubGlobal("EventSource", MockEventSource);
  });

  afterEach(() => {
    catalogEvent = undefined;
    window.localStorage.clear();
    window.history.replaceState({}, "", "/dashboard");
    vi.unstubAllGlobals();
  });

  it("renders only the dedicated login boundary without a session", async () => {
    vi.mocked(fetch).mockImplementation(async (input: RequestInfo | URL) => {
      if (input.toString().includes("/api/v1/auth/me")) {
        return new Response(
          JSON.stringify({ error: "invalid authentication" }),
          { status: 401 },
        );
      }
      return new Response(JSON.stringify(mockResponse(input.toString())), {
        headers: { "Content-Type": "application/json" },
        status: 200,
      });
    });

    render(<App />);

    expect(
      await screen.findByRole("heading", { name: "Sign in to Alauda" }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("navigation", { name: "Primary" }),
    ).not.toBeInTheDocument();
    expect(screen.queryByText("System status")).not.toBeInTheDocument();
  });

  it("persists keyboard resizing without changing the selected service", async () => {
    window.history.replaceState({}, "", "/services");
    const { unmount } = render(<App />);
    const divider = await screen.findByRole("separator", { name: "Resize service list" });
    await screen.findByRole("button", { name: "Open service details" });
    fireEvent.keyDown(divider, { key: "End" });
    expect(divider).toHaveAttribute("aria-valuenow", "480");
    expect(localStorage.getItem("alauda.service-list-width")).toBe("480");
    expect(window.location.pathname).toBe("/services");
    unmount();
    render(<App />);
    expect(await screen.findByRole("separator", { name: "Resize service list" })).toHaveAttribute("aria-valuenow", "480");
    fireEvent.keyDown(screen.getByRole("separator", { name: "Resize service list" }), { key: "Home" });
    expect(localStorage.getItem("alauda.service-list-width")).toBe("280");
  });

  it("uses one contextual heading and moves creation actions with the active section", async () => {
    window.history.replaceState({}, "", "/services");
    render(<App />);
    const banner = await screen.findByRole("banner");
    const breadcrumb = within(banner).getByRole("navigation", { name: "Breadcrumb" });
    const main = screen.getByRole("main");
    expect(within(breadcrumb).getByRole("heading", { name: "Services", level: 1 })).toHaveAttribute("aria-current", "page");
    expect(within(main).queryByRole("heading", { level: 1 })).not.toBeInTheDocument();
    expect(within(main).queryByRole("button", { name: "Create service" })).not.toBeInTheDocument();

    fireEvent.click(within(banner).getByRole("button", { name: "Create service" }));
    const dialog = screen.getByRole("dialog", { name: "Create service" });
    fireEvent.keyDown(dialog, { key: "Escape" });
    await waitFor(() => expect(dialog).not.toBeInTheDocument());

    const navigation = screen.getByRole("navigation", { name: "Primary navigation" });
    await within(main).findByRole("list", { name: "Services catalog" });
    fireEvent.click(within(navigation).getByRole("button", { name: "Environments" }));
    expect(await within(banner).findByRole("button", { name: "Create environment" })).toBeInTheDocument();
    expect(within(banner).queryByRole("button", { name: "Create service" })).not.toBeInTheDocument();

    fireEvent.click(within(navigation).getByRole("button", { name: "Dashboard" }));
    expect(within(breadcrumb).getByRole("heading", { name: "Dashboard", level: 1 })).toHaveAttribute("aria-current", "page");
    expect(within(banner).queryByRole("button", { name: "Create environment" })).not.toBeInTheDocument();
    expect(within(banner).getByRole("button", { name: "Refresh" })).toBeInTheDocument();
  });

  it("renders operational dashboard data", async () => {
    render(<App />);

    await waitFor(() =>
      expect(screen.getByText("Checkout service created")).toBeInTheDocument(),
    );

    expect(screen.getByText("Open incidents")).toBeInTheDocument();
    expect(screen.getByText("Alert policies")).toBeInTheDocument();
    expect(screen.getByText("Checkout service created")).toBeInTheDocument();
  });

  it("keeps Dashboard inventory and activity visible when current health is unavailable", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) =>
      input.toString().includes("/api/v1/health/status")
        ? Response.json({ detail: "Health unavailable" }, { status: 503 })
        : original(input, init),
    );
    render(<App />);
    expect(await screen.findByText("Current health is unavailable")).toBeVisible();
    expect(screen.getByText("Checkout service created")).toBeVisible();
    expect(screen.getByRole("link", { name: "Services" })).toBeVisible();
    expect(screen.getByText("Monitoring status unavailable")).toBeVisible();
  });

  it.each(["/security", "/network/network-policies", "/security/policy-evaluator"])("guards the Viewer deep link %s without administrative requests", async route => {
    window.history.replaceState({}, "", route);
    const original = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) =>
      input.toString().includes("/api/v1/auth/me")
        ? new Response(
            JSON.stringify({
              user: { id: "viewer", role: "Viewer" },
              scopes: ["read"],
            }),
            { status: 200 },
          )
        : original(input, init),
    );
    render(<App />);
    await screen.findByText("Checkout service created");
    expect(
      screen.getByRole("button", { name: "Services" }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Security" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Alerts" }),
    ).not.toBeInTheDocument();
    expect(window.location.pathname).toBe("/dashboard");
    expect(
      vi
        .mocked(fetch)
        .mock.calls.some(([input]) =>
          /ListNotificationChannels|ListAlertPolicies|\/auth\/users/.test(
            input.toString(),
          ),
        ),
    ).toBe(false);
  });

  it("moves a historical network link into the Network administration workspace", async () => {
    window.history.replaceState({}, "", "/security?tab=evaluator");
    render(<App />);
    expect(await screen.findByRole("region", {name:"Policy evaluator"})).toBeVisible();
    expect(window.location.pathname).toBe("/network/policy-evaluator");
    const breadcrumb = screen.getByRole("navigation", {name:"Breadcrumb"});
    expect(within(breadcrumb).getByText("Network")).toBeVisible();
    fireEvent.click(screen.getByRole("button", {name:"Security"}));
    expect(await screen.findByRole("navigation", {name:"Security sections"})).toBeVisible();
    expect(screen.queryByRole("link", {name:"Network policies"})).toBeNull();
    fireEvent.click(screen.getByRole("button", {name:"Network"}));
    expect(await screen.findByRole("region", {name:"Network policies"})).toBeVisible();
  });

  it("defaults Application Keys to discovery-only granular permissions", async () => {
    render(<App />);
    await screen.findByText("Checkout service created");
    fireEvent.click(screen.getByRole("button", { name: "Security" }));
    fireEvent.click(await screen.findByRole("link", { name: "Application keys" }));
    fireEvent.click(
      screen.getAllByRole("button", { name: "Create application key" })[0],
    );
    const dialog = screen.getByRole("dialog", {
      name: "Create application key",
    });
    expect(
      within(dialog).getByRole("checkbox", { name: /^discovery\.read/ }),
    ).toBeChecked();
    expect(
      within(dialog).getByRole("checkbox", { name: /^registry\.write/ }),
    ).not.toBeChecked();
    expect(
      within(dialog).getByRole("checkbox", { name: /^admin/ }),
    ).not.toBeChecked();
    expect(
      within(dialog).queryByRole("checkbox", { name: /^read$/ }),
    ).not.toBeInTheDocument();
  });

  it("toggles dark mode", async () => {
    const { container } = render(<App />);

    await screen.findByText("Checkout service created");
    fireEvent.click(screen.getByRole("button", { name: "Dark mode" }));

    expect(container.firstElementChild).toHaveClass("dark");
    expect(
      screen.getByRole("button", { name: "Light mode" }),
    ).toBeInTheDocument();
  });

  it("navigates incident and event workflows with mocked registry data", async () => {
    render(<App />);

    await screen.findByText("Checkout service created");

    fireEvent.click(screen.getByRole("button", { name: "Incidents" }));
    expect(screen.getByText("health check failed")).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("State"), {
      target: { value: "open" },
    });
    fireEvent.click(await screen.findByRole("button", { name: "Verify recovery" }));
    expect(
      await screen.findByText(
        "Recovery verified. The Incident has been resolved.",
      ),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Details" }));
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    expect(screen.getByText("Incident Detail")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Close dialog" }));
    fireEvent.click(screen.getByRole("button", { name: "Events" }));
    expect(screen.getAllByText("service.created").length).toBeGreaterThan(0);
    expect(screen.getByText("Checkout service created")).toBeInTheDocument();
  });

  it("shows security users and API tokens", async () => {
    render(<App />);

    await screen.findByText("Checkout service created");
    fireEvent.click(screen.getByRole("button", { name: "Security" }));

    await waitFor(() =>
      expect(screen.getAllByText("admin").length).toBeGreaterThan(0),
    );
    expect(screen.queryByText("Sign in to Alauda")).not.toBeInTheDocument();
    expect(screen.getByRole("table", { name: "Users" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("link", { name: "API tokens" }));
    expect((await screen.findAllByText("automation")).length).toBeGreaterThan(0);
    expect(
      screen.getByRole("button", { name: "Create API token" }),
    ).toBeInTheDocument();
  });

  it("uses route-backed service navigation and restores the Explorer with browser history", async () => {
    window.history.replaceState({}, "", "/services");
    render(<App />);
    const catalog = await screen.findByRole("list", { name: "Services catalog" });
    fireEvent.change(screen.getByRole("searchbox", { name: "Search services" }), { target: { value: "Checkout" } });
    fireEvent.click(within(catalog).getByRole("button", { name: "Checkout" }));
    expect(window.location.pathname).toBe("/services");
    expect(screen.queryByRole("navigation", { name: "Service sections" })).not.toBeInTheDocument();
    const topologyRequests = () => vi.mocked(fetch).mock.calls.filter(([path]) => String(path).includes("/topology"));
    expect(topologyRequests()).toHaveLength(0);
    fireEvent.click(await screen.findByRole("button", { name: "Open service details" }));
    const nav = screen.getByRole("navigation", { name: "Service sections" });
    expect(within(nav).getByRole("link", { name: "Overview" })).toHaveAttribute("aria-current", "page");
    expect(screen.queryByRole("list", { name: "Services catalog" })).not.toBeInTheDocument();
    const instances = within(nav).getByRole("link", { name: "Instances" });
    instances.focus();
    await userEvent.keyboard("{Enter}");
    expect(instances).toHaveAttribute("aria-current", "page");
    expect(window.location.pathname).toBe("/services/svc-1/instances");
    expect(topologyRequests()).toHaveLength(0);
    act(() => window.history.back());
    await waitFor(() => expect(window.location.pathname).toBe("/services/svc-1/overview"));
    act(() => window.history.back());
    expect(await screen.findByRole("searchbox", { name: "Search services" })).toHaveValue("Checkout");
    expect(screen.getByRole("button", { name: "Checkout" })).toHaveAttribute("aria-current", "true");
    act(() => window.history.forward());
    await waitFor(() => expect(window.location.pathname).toBe("/services/svc-1/overview"));
    expect(await screen.findByRole("link", { name: "Overview" })).toHaveAttribute("aria-current", "page");
  });

  it("keeps inaccessible service URLs without loading service-specific data", async () => {
    window.history.replaceState({}, "", "/services/unavailable/topology");
    render(<App />);
    expect(await screen.findByText("Service unavailable")).toBeVisible();
    expect(window.location.pathname).toBe("/services/unavailable/topology");
    expect(vi.mocked(fetch).mock.calls.some(([path]) => String(path).includes("/topology"))).toBe(false);
    fireEvent.click(screen.getByRole("button", { name: "Back to services" }));
    await screen.findByRole("list", { name: "Services catalog" });
  });

  it("requests only scoped service history and hides incident mutations from viewers", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    const historyRequests: Array<[string, Record<string, unknown>]> = [];
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const url = String(input);
      if (url.includes("/api/v1/auth/me")) {
        const session = mockResponse(url) as { user: Record<string, unknown> };
        return Response.json({ ...session, user: { ...session.user, role: "Viewer" }, scopes: ["read"] });
      }
      if (url.endsWith("/ListIncidents")) {
        historyRequests.push(["incidents", JSON.parse(String(init?.body))]);
        return Response.json({ incidents: [
          { id: "visible", serviceId: "svc-1", environmentId: "env-1", state: "INCIDENT_STATE_OPEN", reason: "Scoped incident" },
          { id: "outside", serviceId: "svc-1", environmentId: "other", state: "INCIDENT_STATE_OPEN", reason: "Out of scope incident" },
        ] });
      }
      if (url.endsWith("/ListEvents")) {
        historyRequests.push(["events", JSON.parse(String(init?.body))]);
        return Response.json({ events: [
          { id: "visible", serviceId: "svc-1", environmentId: "env-1", type: "service.updated", resourceType: "service", resourceId: "svc-1", message: "Scoped event" },
          { id: "other", serviceId: "another", environmentId: "env-1", type: "service.updated", resourceType: "service", resourceId: "another", message: "Out of scope event" },
        ] });
      }
      return original(input, init);
    });
    window.history.replaceState({}, "", "/services/svc-1/incidents?environmentId=env-1");
    render(<App />);
    expect(await screen.findByText("Scoped incident")).toBeVisible();
    expect(screen.queryByText("Out of scope incident")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Resolve manually" })).not.toBeInTheDocument();
    expect(historyRequests).toEqual([["incidents", {
      serviceId: "svc-1", environmentId: "env-1", pagination: { pageSize: 100 },
    }]]);
    fireEvent.click(screen.getByRole("link", { name: "Events" }));
    expect(await screen.findByText("Scoped event")).toBeVisible();
    expect(screen.queryByText("Out of scope event")).not.toBeInTheDocument();
    expect(historyRequests[historyRequests.length - 1]).toEqual(["events", {
      serviceId: "svc-1", environmentId: "env-1", pagination: { pageSize: 100 },
    }]);
  });

  it("adds an instance through the composite API", async () => {
    render(<App />);

    await screen.findByText("Checkout service created");
    fireEvent.click(screen.getByRole("button", { name: "Services" }));
    fireEvent.click(await screen.findByRole("button", { name: "Open service details" }));

    fireEvent.click(screen.getByRole("link", { name: "Instances" }));
    fireEvent.click(screen.getByRole("button", { name: "Add instance" }));
    expect(
      screen.getByRole("button", { name: "Close dialog" }),
    ).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Instance name"), {
      target: { value: "checkout-prod-02" },
    });
    fireEvent.change(screen.getByLabelText("Address / hostname"), {
      target: { value: "10.0.0.2" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Edit endpoint default" }));
    fireEvent.change(screen.getByLabelText("Path"), {
      target: { value: "/" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await screen.findByRole("dialog", { name: "Add instance" });
    const addInstanceButtons = screen.getAllByRole("button", {
      name: "Add instance",
    });
    fireEvent.click(addInstanceButtons[addInstanceButtons.length - 1]);

    await screen.findByText("Instance added successfully: checkout-prod-02.");

    const registerCall = vi
      .mocked(fetch)
      .mock.calls.find(([input]) =>
        input.toString().includes("/api/v1/services/checkout/instances"),
      );
    expect(registerCall).toBeDefined();
    const body = JSON.parse(registerCall?.[1]?.body?.toString() ?? "{}");
    expect(body.serviceId).toBeUndefined();
    expect(body.environmentId).toBeUndefined();
    expect(body.environment).toBe("prod");
    expect(body.deploymentId).toBeUndefined();
    expect(body.instance).toMatchObject({
      name: "checkout-prod-02",
      address: "10.0.0.2",
    });
    expect(body.endpoints[0]).toMatchObject({
      name: "default",
      port: 8080,
      primary: true,
    });
  });

  it("uses the shared endpoint fields for named, disabled registration drafts", async () => {
    render(<App />);
    await screen.findByText("Checkout service created");
    fireEvent.click(screen.getByRole("button", { name: "Services" }));
    fireEvent.click(await screen.findByRole("button", { name: "Open service details" }));
    fireEvent.click(screen.getByRole("link", { name: "Instances" }));
    fireEvent.click(screen.getByRole("button", { name: "Add instance" }));
    const dialog = screen.getByRole("dialog", { name: "Add instance" });
    const modal = within(dialog);
    const table = within(modal.getByRole("table", { name: "Instance endpoints" }));
    expect(table.getByRole("row", { name: /default.*primary endpoint/i })).toBeVisible();
    expect(modal.getByRole("switch", { name: "Instance enabled" })).toBeChecked();
    fireEvent.change(modal.getByLabelText("Instance name"), { target: { value: "new-instance" } });
    fireEvent.change(modal.getByLabelText("Address / hostname"), { target: { value: "host.example" } });
    fireEvent.click(modal.getByRole("button", { name: "Add endpoint" }));
    const editor = within(screen.getByRole("dialog", { name: "Add endpoint" }));
    expect(screen.getAllByRole("dialog")).toHaveLength(1);
    expect(editor.getByLabelText("Endpoint name")).toHaveValue("default-2");
    fireEvent.change(editor.getByLabelText("Endpoint name"), { target: { value: "default" } });
    expect(editor.getByLabelText("Endpoint name")).toHaveAttribute("aria-invalid", "true");
    expect(editor.getByRole("button", { name: "Add endpoint" })).toBeDisabled();
    expect(dialog).toHaveAttribute("aria-hidden", "true");
    expect(vi.mocked(fetch).mock.calls.filter(([url, init]) =>
      url.toString().endsWith("/checkout/instances") && init?.method === "POST",
    )).toHaveLength(0);
    fireEvent.change(editor.getByLabelText("Endpoint name"), { target: { value: "metrics" } });
    fireEvent.click(editor.getByRole("switch", { name: "Primary endpoint" }));
    fireEvent.click(editor.getByRole("switch", { name: "Endpoint enabled" }));
    fireEvent.click(editor.getByRole("button", { name: "Add endpoint" }));
    await screen.findByRole("dialog", { name: "Add instance" });
    expect(table.getByRole("row", { name: /metrics.*primary endpoint/i })).toBeVisible();
    fireEvent.click(modal.getByRole("button", { name: "Add endpoint" }));
    fireEvent.click(within(screen.getByRole("dialog", { name: "Add endpoint" })).getByRole("button", { name: "Add endpoint" }));
    await screen.findByRole("dialog", { name: "Add instance" });
    fireEvent.click(table.getByRole("button", { name: "Remove endpoint default-2" }));
    expect(table.getAllByRole("row")).toHaveLength(3);
    fireEvent.click(table.getByRole("button", { name: "Edit endpoint default" }));
    const endpointEdit = within(screen.getByRole("dialog", { name: "Edit endpoint" }));
    fireEvent.change(endpointEdit.getByLabelText("Endpoint name"), { target: { value: "discard-me" } });
    fireEvent.click(endpointEdit.getByRole("button", { name: "Cancel" }));
    expect(modal.queryByText("discard-me")).not.toBeInTheDocument();
    expect(vi.mocked(fetch).mock.calls.filter(([url]) => /CreateEndpoint|UpdateEndpoint/.test(url.toString()))).toHaveLength(0);
    expect((await axe.run(dialog, { runOnly: { type: "tag", values: ["wcag2a", "wcag2aa"] } })).violations).toEqual([]);
    fireEvent.click(modal.getByRole("button", { name: "Add instance" }));
    await screen.findByText("Instance added");
    const call = vi
      .mocked(fetch)
      .mock.calls.find(([url]) =>
        url.toString().includes("/api/v1/services/checkout/instances"),
      );
    expect(JSON.parse(call?.[1]?.body?.toString() ?? "{}").endpoints).toEqual([
      {
        name: "default",
        kind: "HTTP",
        port: 8080,
        path: "",
        enabled: true,
        primary: false,
      },
      {
        name: "metrics",
        kind: "HTTP",
        port: 8080,
        path: "",
        enabled: false,
        primary: true,
      },
    ]);
  });

  it("allows endpoint-free registration and restores first-draft defaults", async () => {
    render(<App />);
    await screen.findByText("Checkout service created");
    fireEvent.click(screen.getByRole("button", { name: "Services" }));
    fireEvent.click(await screen.findByRole("button", { name: "Open service details" }));
    fireEvent.click(screen.getByRole("link", { name: "Instances" }));
    fireEvent.click(screen.getByRole("button", { name: "Add instance" }));
    const dialog = screen.getByRole("dialog", { name: "Add instance" });
    fireEvent.click(
      within(dialog).getByRole("button", { name: "Remove endpoint default" }),
    );
    expect(within(dialog).queryByLabelText("Endpoint name")).not.toBeInTheDocument();
    fireEvent.click(
      within(dialog).getByRole("button", { name: "Add endpoint" }),
    );
    const endpointEditor = within(screen.getByRole("dialog", { name: "Add endpoint" }));
    expect(endpointEditor.getByLabelText("Endpoint name")).toHaveValue("default");
    expect(endpointEditor.getByRole("switch", { name: "Primary endpoint" })).toBeChecked();
    fireEvent.click(endpointEditor.getByRole("button", { name: "Cancel" }));
    fireEvent.change(within(dialog).getByLabelText("Instance name"), {
      target: { value: "no-endpoints" },
    });
    fireEvent.change(within(dialog).getByLabelText("Address / hostname"), {
      target: { value: "host.example" },
    });
    fireEvent.click(
      within(dialog).getByRole("button", { name: "Add instance" }),
    );
    await screen.findByText("Instance added");
    const call = vi
      .mocked(fetch)
      .mock.calls.find(([url]) =>
        url.toString().includes("/api/v1/services/checkout/instances"),
      );
    expect(JSON.parse(call?.[1]?.body?.toString() ?? "{}").endpoints).toEqual(
      [],
    );
  });

  it("scopes instance creation to the selected service workspace", async () => {
    render(<App />);

    await screen.findByText("Checkout service created");
    fireEvent.click(screen.getByRole("button", { name: "Services" }));
    fireEvent.click(await screen.findByRole("button", { name: "Open service details" }));

    expect(screen.getByRole("link", { name: "Overview" })).toHaveAttribute(
      "aria-current",
      "page",
    );
    expect(screen.queryByText("Add instance")).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Target" }),
    ).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("link", { name: "Instances" }));
    expect(screen.getByText("Endpoints")).toBeInTheDocument();
    expect(screen.getAllByText("Health").length).toBeGreaterThan(0);

    expect(
      screen.getByRole("button", { name: "Add instance" }),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Add instance" }));
    expect(
      screen.getByRole("dialog", { name: "Add instance" }),
    ).toHaveAccessibleDescription(/Checkout/);
    expect(screen.queryByLabelText("Service")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Environments" })).toHaveTextContent("Production");
    fireEvent.change(screen.getByLabelText("Instance name"), {
      target: { value: "checkout-prod-03" },
    });
    fireEvent.change(screen.getByLabelText("Address / hostname"), {
      target: { value: "10.0.0.3" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    fireEvent.click(screen.getByRole("button", { name: "Continue editing" }));
    expect(screen.getByLabelText("Instance name")).toHaveValue(
      "checkout-prod-03",
    );
    expect(screen.getByLabelText("Address / hostname")).toHaveValue("10.0.0.3");
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    fireEvent.click(screen.getByRole("button", { name: "Discard changes" }));
    fireEvent.click(screen.getByRole("button", { name: "Add instance" }));
    expect(screen.getByLabelText("Instance name")).toHaveValue("");
  });

  it("registers multiple environments using editable technology defaults", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const path = input.toString();
      if (path.startsWith("/api/v1/environments?")) {
        const { environments } = mockResponse(path, init) as { environments: unknown[] };
        return Response.json({ environments: [...environments, { id: "env-stage", key: "stage", name: "Staging", enabled: true }] });
      }
      if (path.startsWith("/api/v1/services?")) {
        const { services } = mockResponse(path, init) as { services: Array<{ id: string }> };
        return Response.json({ services: services.map((service) => ({ ...service, metadata: { "alauda.technology": "postgres" } })) });
      }
      if (path === "/api/v1/health/providers") return Response.json({ providers: [], technologies: [{ id: "postgres", providers: ["postgres"], suggestedPorts: [5432] }] });
      return original(input, init);
    });
    window.history.replaceState({}, "", "/services/svc-1/instances");
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: "Add instance" }));
    const dialog = within(screen.getByRole("dialog", { name: "Add instance" }));
    await dialog.findByRole("cell", { name: "5432" });
    fireEvent.click(dialog.getByRole("button", { name: "Environments" }));
    fireEvent.click(await screen.findByRole("option", { name: "Staging" }));
    expect(dialog.getByText("Shared across 2 environments.")).toBeInTheDocument();
    fireEvent.keyDown(screen.getByRole("listbox", { name: "Environments" }), { key: "Escape" });
    fireEvent.change(dialog.getByLabelText("Instance name"), { target: { value: "shared-db" } });
    fireEvent.change(dialog.getByLabelText("Address / hostname"), { target: { value: "db.example" } });
    fireEvent.click(dialog.getByRole("switch", { name: "Primary instance" }));
    expect(dialog.getByRole("status")).toHaveTextContent(/Production.*Staging/);
    fireEvent.click(dialog.getByRole("button", { name: "Edit endpoint default" }));
    const endpointEditor = within(screen.getByRole("dialog", { name: "Edit endpoint" }));
    fireEvent.change(endpointEditor.getByLabelText("Port"), { target: { value: "5433" } });
    fireEvent.click(endpointEditor.getByRole("button", { name: "Save changes" }));
    await screen.findByRole("dialog", { name: "Add instance" });
    fireEvent.click(dialog.getByRole("button", { name: "Add instance" }));
    await waitFor(() => {
      const request = vi.mocked(fetch).mock.calls.find(([url, init]) => url.toString().endsWith("/checkout/instances") && init?.method === "POST");
      expect(request).toBeDefined();
      const body = JSON.parse(String(request?.[1]?.body));
      expect(body.environments).toEqual(["prod", "stage"]);
      expect(body.instance).toMatchObject({ primary: true, primaryAllEnvironments: true });
      expect(body.endpoints[0]).toMatchObject({ kind: "POSTGRES", port: 5433 });
    });
  });

  it("configures optional health monitoring after adding an instance", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) =>
      input.toString().includes("CreateHealthCheck")
        ? new Response("Monitoring unavailable", { status: 500 })
        : original(input, init),
    );
    render(<App />);

    await screen.findByText("Checkout service created");
    fireEvent.click(screen.getByRole("button", { name: "Services" }));
    fireEvent.click(await screen.findByRole("button", { name: "Open service details" }));
    fireEvent.click(screen.getByRole("link", { name: "Instances" }));
    fireEvent.click(screen.getByRole("button", { name: "Add instance" }));

    fireEvent.change(screen.getByLabelText("Instance name"), {
      target: { value: "checkout-prod-04" },
    });
    fireEvent.change(screen.getByLabelText("Address / hostname"), {
      target: { value: "10.0.0.4" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Edit endpoint default" }));
    fireEvent.change(screen.getByLabelText("Path"), {
      target: { value: "/public" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await screen.findByRole("dialog", { name: "Add instance" });

    expect(screen.queryByText("Health monitoring")).not.toBeInTheDocument();
    const addInstanceButtons = screen.getAllByRole("button", {
      name: "Add instance",
    });
    fireEvent.click(addInstanceButtons[addInstanceButtons.length - 1]);
    await screen.findByRole("heading", { name: "Instance added" });
    expect(
      screen.getByRole("dialog", { name: "Instance added" }),
    ).toHaveAccessibleDescription(/checkout-prod-02.*10.0.0.2/);
    fireEvent.click(screen.getByRole("button", { name: "Create health check" }));
    expect(screen.getByLabelText("Type")).toBeInTheDocument();
    expect(screen.getByText("Interval (seconds)")).toBeInTheDocument();
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    expect(window.location.pathname).toBe("/services/svc-1/instances");
    fireEvent.click(
      screen.getByRole("button", { name: "Create health check" }),
    );
    await screen.findByText(/Health monitoring could not be configured/);
    expect(screen.getByRole("button", { name: "Retry" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() =>
      expect(
        vi
          .mocked(fetch)
          .mock.calls.filter(([url]) =>
            url.toString().includes("CreateHealthCheck"),
          ),
      ).toHaveLength(2),
    );
    expect(
      vi
        .mocked(fetch)
        .mock.calls.filter(([input]) =>
          input.toString().includes("/api/v1/services/checkout/instances"),
        ),
    ).toHaveLength(1);
  });

  it("keeps instance creation out of unified Health and removes Availability navigation", async () => {
    render(<App />);

    await screen.findByText("Checkout service created");
    fireEvent.click(screen.getByRole("button", { name: "Services" }));
    fireEvent.click(await screen.findByRole("button", { name: "Open service details" }));
    expect(
      screen.queryByRole("link", { name: "Availability" }),
    ).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("link", { name: "Health" }));

    expect(
      screen.queryByRole("button", { name: "Add instance" }),
    ).not.toBeInTheDocument();
    expect(
      await screen.findByRole("table", { name: "Health checks" }),
    ).toHaveTextContent("checkout-a");
  });

  it("discloses instance endpoints and monitoring only in the detail dialog", async () => {
    render(<App />);
    await screen.findByText("Checkout service created");
    fireEvent.click(screen.getByRole("button", { name: "Services" }));
    fireEvent.click(await screen.findByRole("button", { name: "Open service details" }));
    fireEvent.click(screen.getByRole("link", { name: "Instances" }));
    expect(
      screen.getByRole("table", { name: "Instances" }),
    ).toHaveTextContent("checkout-a");
    expect(screen.queryByText("/healthz")).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Add endpoint" }),
    ).not.toBeInTheDocument();
    fireEvent.click(
      screen.getByRole("button", { name: "View details for checkout-a" }),
    );
    const dialog = screen.getByRole("dialog", { name: "checkout-a" });
    expect(
      within(dialog).getByRole("table", { name: "Instance endpoints" }),
    ).toHaveTextContent("/healthz");
    expect(
      within(dialog).getByRole("cell", { name: /healthz.*primary/i }),
    ).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("tab", { name: "Monitoring" }));
    expect(
      await within(dialog).findByRole("table", { name: "Instance monitors" }),
    ).toBeInTheDocument();
    expect(
      within(dialog).getByRole("button", { name: "View service health" }),
    ).toBeInTheDocument();
    expect(
      within(dialog).queryByRole("button", { name: "Run check" }),
    ).not.toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Done" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("creates an endpoint for the selected instance through the focused editor", async () => {
    render(<App />);
    await screen.findByText("Checkout service created");
    fireEvent.click(screen.getByRole("button", { name: "Services" }));
    fireEvent.click(await screen.findByRole("button", { name: "Open service details" }));
    fireEvent.click(screen.getByRole("link", { name: "Instances" }));
    fireEvent.click(
      screen.getByRole("button", { name: "View details for checkout-a" }),
    );
    fireEvent.click(screen.getByRole("button", { name: "Add endpoint" }));
    const editor = screen.getByRole("dialog", { name: "Add endpoint" });
    expect(within(editor).getByLabelText("Endpoint name")).toHaveValue("default");
    expect(
      within(editor).getByRole("switch", { name: "Primary endpoint" }),
    ).not.toBeChecked();
    fireEvent.change(within(editor).getByLabelText("Endpoint name"), {
      target: { value: "admin" },
    });
    fireEvent.click(within(editor).getByRole("switch", { name: "Endpoint enabled" }));
    fireEvent.change(within(editor).getByLabelText("Port"), {
      target: { value: "9090" },
    });
    fireEvent.click(within(editor).getByRole("button", { name: "Add endpoint" }));
    await screen.findByRole("dialog", { name: "checkout-a" });
    const call = vi
      .mocked(fetch)
      .mock.calls.find(([url]) => url.toString().includes("CreateEndpoint"));
    expect(JSON.parse(call?.[1]?.body?.toString() ?? "{}")).toMatchObject({
      instanceId: "inst-1",
      name: "admin",
      port: 9090,
      primary: false,
      enabled: false,
    });
    expect(
      vi
        .mocked(fetch)
        .mock.calls.filter(([url]) =>
          url.toString().includes("/api/v1/services/checkout/instances"),
        ),
    ).toHaveLength(0);
  });

  it("edits instance enabled state without exposing forms in the list", async () => {
    render(<App />);
    await screen.findByText("Checkout service created");
    fireEvent.click(screen.getByRole("button", { name: "Services" }));
    fireEvent.click(await screen.findByRole("button", { name: "Open service details" }));
    fireEvent.click(screen.getByRole("link", { name: "Instances" }));
    fireEvent.click(
      screen.getByRole("button", { name: "View details for checkout-a" }),
    );
    fireEvent.click(screen.getByRole("button", { name: "Edit instance" }));
    const editor = screen.getByRole("dialog", { name: "Edit instance" });
    fireEvent.click(within(editor).getByRole("switch", { name: "Instance enabled" }));
    fireEvent.click(
      within(editor).getByRole("button", { name: "Save changes" }),
    );
    await waitFor(() =>
      expect(
        within(editor).queryByRole("button", { name: "Save changes" }),
      ).not.toBeInTheDocument(),
    );
    const call = vi
      .mocked(fetch)
      .mock.calls.find(([url]) => url.toString().includes("UpdateInstance"));
    expect(JSON.parse(call?.[1]?.body?.toString() ?? "{}")).toMatchObject({
      id: "inst-1",
      address: "10.0.0.1",
      port: 8080,
      enabled: false,
    });
  });

  it("submits registered endpoint drafts with the instance update and keeps prior identity", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const response = await original(input, init);
      if (!input.toString().includes("ListEndpoints")) return response;
      const { endpoints } = await response.json();
      endpoints.push({ id: "end-extra", instanceId: "inst-1", name: "unused", kind: "TCP", port: 9090, enabled: true });
      return Response.json({ endpoints });
    });
    window.history.replaceState({}, "", "/services/svc-1/instances");
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: "View details for checkout-a" }));
    fireEvent.click(screen.getByRole("button", { name: "Edit instance" }));
    const parent = within(screen.getByRole("dialog", { name: "Edit instance" }));
    fireEvent.change(parent.getByLabelText("Address / hostname"), { target: { value: "checkout.example" } });
    fireEvent.click(parent.getByRole("button", { name: "Edit endpoint healthz" }));
    const rename = within(screen.getByRole("dialog", { name: "Edit endpoint" }));
    expect(rename.getByText("Checkout / checkout-a")).toBeVisible();
    fireEvent.change(rename.getByLabelText("Endpoint name"), { target: { value: "renamed" } });
    fireEvent.click(rename.getByRole("button", { name: "Save changes" }));
    await parent.findByRole("button", { name: "Edit endpoint renamed" });
    fireEvent.click(parent.getByRole("button", { name: "Add endpoint" }));
    const create = within(screen.getByRole("dialog", { name: "Add endpoint" }));
    fireEvent.change(create.getByLabelText("Endpoint name"), { target: { value: "metrics" } });
    fireEvent.click(create.getByRole("switch", { name: "Primary endpoint" }));
    fireEvent.click(create.getByRole("button", { name: "Add endpoint" }));
    await parent.findByRole("button", { name: "Edit endpoint metrics" });
    fireEvent.click(parent.getByRole("button", { name: "Remove endpoint unused" }));
    const mutations = () => vi.mocked(fetch).mock.calls.filter(([url]) =>
      /(?:UpdateInstance|CreateEndpoint|UpdateEndpoint|DeleteEndpoint)$/.test(url.toString()));
    expect(mutations()).toHaveLength(0);
    expect(parent.getByLabelText("Address / hostname")).toHaveValue("checkout.example");
    expect(parent.getByRole("row", { name: /metrics.*primary endpoint/i })).toBeVisible();
    fireEvent.click(parent.getByRole("button", { name: "Save changes" }));
    await screen.findByRole("dialog", { name: "checkout-a" });
    expect(mutations()).toHaveLength(1);
    expect(JSON.parse(String(mutations()[0][1]?.body))).toMatchObject({
      id: "inst-1",
      address: "checkout.example",
      endpointChanges: [
        { update: { id: "end-1", name: "renamed", kind: "ENDPOINT_KIND_HTTP" } },
        { remove: { id: "end-extra" } },
        { create: { name: "metrics", primary: true, kind: "ENDPOINT_KIND_HTTP" } },
      ],
    });
  });

  it("returns from the endpoint editor with Escape and restores instance-list focus", async () => {
    const user = userEvent.setup();
    render(<App />);
    await screen.findByText("Checkout service created");
    fireEvent.click(screen.getByRole("button", { name: "Services" }));
    fireEvent.click(await screen.findByRole("button", { name: "Open service details" }));
    fireEvent.click(screen.getByRole("link", { name: "Instances" }));
    const trigger = screen.getByRole("button", {
      name: "View details for checkout-a",
    });
    await user.click(trigger);
    await user.click(screen.getByRole("button", { name: "Add endpoint" }));
    expect(screen.getByRole("textbox", { name: "Endpoint name" })).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(
      screen.getByRole("dialog", { name: "checkout-a" }),
    ).toBeInTheDocument();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    await waitFor(() => expect(trigger).toHaveFocus());
  });

  it("edits primary endpoint state without changing endpoint ownership", async () => {
    render(<App />);
    await screen.findByText("Checkout service created");
    fireEvent.click(screen.getByRole("button", { name: "Services" }));
    fireEvent.click(await screen.findByRole("button", { name: "Open service details" }));
    fireEvent.click(screen.getByRole("link", { name: "Instances" }));
    fireEvent.click(
      screen.getByRole("button", { name: "View details for checkout-a" }),
    );
    fireEvent.click(
      screen.getByRole("button", { name: "Edit endpoint healthz" }),
    );
    const editor = screen.getByRole("dialog", { name: "Edit endpoint" });
    expect(within(editor).getByLabelText("Endpoint name")).toHaveValue("healthz");
    fireEvent.change(within(editor).getByLabelText("Endpoint name"), {
      target: { value: "readiness" },
    });
    expect(
      within(editor).getByRole("switch", { name: "Primary endpoint" }),
    ).toBeChecked();
    fireEvent.click(within(editor).getByRole("switch", { name: "Endpoint enabled" }));
    fireEvent.click(within(editor).getByRole("button", { name: "Save changes" }));
    await screen.findByRole("dialog", { name: "checkout-a" });
    const call = vi
      .mocked(fetch)
      .mock.calls.find(([url]) => url.toString().includes("UpdateEndpoint"));
    expect(JSON.parse(call?.[1]?.body?.toString() ?? "{}")).toMatchObject({
      id: "end-1",
      name: "readiness",
      primary: true,
      enabled: false,
      port: 8080,
      path: "/healthz",
    });
  });

  it("preserves mixed assignments on rename and explicitly applies the switch in all environments", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    const updates: Array<{ id: string; name?: string; primary?: { allEnvironments: boolean; enabled: boolean } }> = [];
    let name = "checkout-a";
    let primaryEnvironmentIds = ["env-1"];
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const url = input.toString();
      if (url.includes("UpdateInstance")) {
        const update = JSON.parse(String(init?.body));
        updates.push(update);
        name = update.name ?? name;
        if (update.primary) primaryEnvironmentIds = update.primary.enabled ? ["env-1", "env-stage"] : [];
        return Response.json({ instance: { id: "inst-1" } });
      }
      const response = await original(input, init);
      if (url.startsWith("/api/v1/environments?")) {
        const { environments } = await response.json();
        return Response.json({ environments: [...environments, { id: "env-stage", key: "stage", name: "Staging", enabled: true }] });
      }
      if (!url.includes("ListInstances")) return response;
      const body = await response.json();
      for (const instance of body.instances ?? []) {
        if (instance.id === "inst-1") Object.assign(instance, { name, primaryEnvironmentIds, environmentIds: ["env-1", "env-stage"] });
      }
      if (!primaryEnvironmentIds.includes("env-stage")) {
        body.instances.push({
          id: "inst-staging", deploymentId: "dep-1", serviceId: "svc-1",
          name: "staging-current", address: "staging.example", enabled: true,
          environmentIds: ["env-stage"], primaryEnvironmentIds: ["env-stage"],
        });
      }
      return Response.json(body);
    });
    window.history.replaceState({}, "", "/services/svc-1/instances");
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: "View details for checkout-a" }));
    fireEvent.click(screen.getByRole("button", { name: "Edit instance" }));
    const edit = within(screen.getByRole("dialog", { name: "Edit instance" }));
    expect(edit.getByText(/Partially primary in Production/)).toBeVisible();
    expect(edit.queryByRole("button", { name: "Done" })).not.toBeInTheDocument();
    fireEvent.change(edit.getByLabelText("Instance name"), { target: { value: "renamed" } });
    fireEvent.click(edit.getByRole("button", { name: "Save changes" }));
    expect(await screen.findByRole("dialog", { name: "renamed" })).toBeVisible();
    expect(updates[0]).toMatchObject({ id: "inst-1", name: "renamed" });
    expect(updates[0].primary).toBeUndefined();
    fireEvent.click(screen.getByRole("button", { name: "Edit instance" }));
    const primarySwitch = screen.getByRole("switch", { name: "Primary instance" });
    expect(primarySwitch).not.toBeChecked();
    fireEvent.click(primarySwitch);
    expect(screen.getByText(/Replaces the current primary in Staging/))
      .toHaveTextContent("Staging (staging-current)");
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(updates[1]?.primary).toEqual({ allEnvironments: true, enabled: true }));
    await screen.findByText(/Primary instance.*Staging/);
    fireEvent.click(screen.getByRole("button", { name: "Edit instance" }));
    fireEvent.click(screen.getByRole("switch", { name: "Primary instance" }));
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(updates[2]?.primary).toEqual({ allEnvironments: true, enabled: false }));
  });

  it("suggests an unused endpoint name and rejects duplicates within the instance", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) =>
      input.toString().includes("ListEndpoints")
        ? new Response(
            JSON.stringify({
              endpoints: [
                {
                  id: "end-1",
                  instanceId: "inst-1",
                  name: "default",
                  kind: "HTTP",
                  port: 8080,
                  path: "/",
                  primary: true,
                  enabled: true,
                },
              ],
            }),
            { status: 200 },
          )
        : original(input, init),
    );
    render(<App />);
    await screen.findByText("Checkout service created");
    fireEvent.click(screen.getByRole("button", { name: "Services" }));
    fireEvent.click(await screen.findByRole("button", { name: "Open service details" }));
    fireEvent.click(screen.getByRole("link", { name: "Instances" }));
    fireEvent.click(
      screen.getByRole("button", { name: "View details for checkout-a" }),
    );
    fireEvent.click(screen.getByRole("button", { name: "Add endpoint" }));
    const editor = screen.getByRole("dialog", { name: "Add endpoint" });
    const name = within(editor).getByRole("textbox", { name: "Endpoint name" });
    expect(name).toHaveValue("default-2");
    fireEvent.change(name, { target: { value: "default" } });
    fireEvent.click(within(editor).getByRole("button", { name: "Add endpoint" }));
    expect(name).toHaveAttribute("aria-invalid", "true");
    expect(
      vi
        .mocked(fetch)
        .mock.calls.filter(([url]) =>
          url.toString().includes("CreateEndpoint"),
        ),
    ).toHaveLength(0);
    fireEvent.change(name, { target: { value: "default-2" } });
    fireEvent.click(within(editor).getByRole("button", { name: "Add endpoint" }));
    await screen.findByRole("dialog", { name: "checkout-a" });
    const call = vi
      .mocked(fetch)
      .mock.calls.find(([url]) => url.toString().includes("CreateEndpoint"));
    expect(JSON.parse(call?.[1]?.body?.toString() ?? "{}")).toMatchObject({
      name: "default-2",
      instanceId: "inst-1",
    });
  });

  it("shows distinct names for the same endpoint type and persists a valid rename", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    const endpoint = {
      id: "end-1", instanceId: "inst-1", name: "default", kind: "HTTP",
      port: 8080, path: "/", primary: true,
    };
    const endpoints = [
      endpoint,
      { id: "end-2", instanceId: "inst-1", name: "metrics", kind: "HTTP", port: 8081, path: "/metrics", enabled: true },
      { id: "end-3", instanceId: "inst-other", name: "admin", kind: "HTTP", port: 8080 },
    ];
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const url = input.toString();
      if (url.includes("ListEndpoints")) return Response.json({ endpoints });
      if (url.includes("UpdateEndpoint")) {
        const update = JSON.parse(init?.body?.toString() ?? "{}");
        endpoint.name = update.name;
        return Response.json({ endpoint });
      }
      return original(input, init);
    });
    render(<App />);
    await screen.findByText("Checkout service created");
    fireEvent.click(screen.getByRole("button", { name: "Services" }));
    fireEvent.click(await screen.findByRole("button", { name: "Open service details" }));
    fireEvent.click(screen.getByRole("link", { name: "Instances" }));
    fireEvent.click(
      screen.getByRole("button", { name: "View details for checkout-a" }),
    );
    const table = within(screen.getByRole("table", { name: "Instance endpoints" }));
    expect(table.getAllByRole("columnheader").map((cell) => cell.textContent)).toEqual([
      "Name", "Type", "Port", "Path", "Status", "Actions",
    ]);
    const rows = table.getAllByRole("row").slice(1).map((row) => within(row).getAllByRole("cell"));
    expect(rows[0][0]).toHaveTextContent("default");
    expect(rows[0][0]).toHaveTextContent("Primary");
    expect(rows[1][0]).toHaveTextContent("metrics");
    expect(rows.map((cells) => cells[1].textContent)).toEqual(["HTTP", "HTTP"]);
    fireEvent.click(
      screen.getByRole("button", { name: "Edit endpoint default" }),
    );
    const editor = screen.getByRole("dialog", { name: "Edit endpoint" });
    const name = within(editor).getByLabelText("Endpoint name");
    expect(name).toHaveValue("default");
    expect(name).not.toHaveAttribute("aria-invalid", "true");
    expect(within(editor).getByRole("switch", { name: "Endpoint enabled" })).not.toBeChecked();
    fireEvent.change(name, { target: { value: "metrics" } });
    fireEvent.click(within(editor).getByRole("button", { name: "Save changes" }));
    expect(name).toHaveAttribute("aria-invalid", "true");
    expect(
      vi
        .mocked(fetch)
        .mock.calls.filter(([url]) =>
          url.toString().includes("UpdateEndpoint"),
        ),
    ).toHaveLength(0);
    fireEvent.change(name, { target: { value: "admin" } });
    fireEvent.click(within(editor).getByRole("button", { name: "Save changes" }));
    const details = await screen.findByRole("dialog", { name: "checkout-a" });
    expect(await within(details).findByRole("cell", { name: /admin.*primary/i })).toBeVisible();
    const call = vi
      .mocked(fetch)
      .mock.calls.find(([url]) => url.toString().includes("UpdateEndpoint"));
    expect(JSON.parse(call?.[1]?.body?.toString() ?? "{}")).toMatchObject({
      id: "end-1",
      name: "admin",
      enabled: false,
      primary: true,
    });
  });

  it("explains backend endpoint-name conflicts without discarding the form", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) =>
      input.toString().includes("CreateEndpoint")
        ? new Response(
            JSON.stringify({
              code: "already_exists",
              message:
                "failed to create endpoint: UNIQUE constraint failed: endpoints.instance_id, endpoints.name",
            }),
            { status: 409 },
          )
        : original(input, init),
    );
    render(<App />);
    await screen.findByText("Checkout service created");
    fireEvent.click(screen.getByRole("button", { name: "Services" }));
    fireEvent.click(await screen.findByRole("button", { name: "Open service details" }));
    fireEvent.click(screen.getByRole("link", { name: "Instances" }));
    fireEvent.click(
      screen.getByRole("button", { name: "View details for checkout-a" }),
    );
    fireEvent.click(screen.getByRole("button", { name: "Add endpoint" }));
    const editor = screen.getByRole("dialog", { name: "Add endpoint" });
    fireEvent.click(within(editor).getByRole("button", { name: "Add endpoint" }));
    expect(await within(editor).findByText(/Choose a different name/)).toBeVisible();
    expect(within(editor).getByRole("textbox", { name: "Endpoint name" })).toHaveValue(
      "default",
    );
    expect(within(editor).getByRole("textbox", { name: "Endpoint name" })).toHaveFocus();
    expect(editor).not.toHaveTextContent("UNIQUE constraint");
  });

  it("keeps a failed endpoint save in the focused editor for retry", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) =>
      input.toString().includes("CreateEndpoint")
        ? new Response("Endpoint unavailable", { status: 500 })
        : original(input, init),
    );
    render(<App />);
    await screen.findByText("Checkout service created");
    fireEvent.click(screen.getByRole("button", { name: "Services" }));
    fireEvent.click(await screen.findByRole("button", { name: "Open service details" }));
    fireEvent.click(screen.getByRole("link", { name: "Instances" }));
    fireEvent.click(
      screen.getByRole("button", { name: "View details for checkout-a" }),
    );
    fireEvent.click(screen.getByRole("button", { name: "Add endpoint" }));
    const editor = screen.getByRole("dialog", { name: "Add endpoint" });
    fireEvent.change(within(editor).getByLabelText("Port"), {
      target: { value: "9090" },
    });
    fireEvent.click(within(editor).getByRole("button", { name: "Add endpoint" }));
    await waitFor(() =>
      expect(within(editor).getByRole("alert")).toHaveTextContent(
        "Endpoint unavailable",
      ),
    );
    expect(within(editor).getByLabelText("Port")).toHaveValue(9090);
    expect(
      within(editor).getByRole("button", { name: "Add endpoint" }),
    ).not.toBeDisabled();
  });

  it("offers one empty-endpoint action and hands monitoring configuration to Health", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) =>
      input.toString().includes("ListEndpoints") ||
      input.toString().includes("ListHealthChecks")
        ? new Response("{}", { status: 200 })
        : original(input, init),
    );
    render(<App />);
    await screen.findByText("Checkout service created");
    fireEvent.click(screen.getByRole("button", { name: "Services" }));
    fireEvent.click(await screen.findByRole("button", { name: "Open service details" }));
    fireEvent.click(screen.getByRole("link", { name: "Instances" }));
    fireEvent.click(
      screen.getByRole("button", { name: "View details for checkout-a" }),
    );
    const dialog = screen.getByRole("dialog", { name: "checkout-a" });
    expect(within(dialog).getByText("No endpoints yet")).toBeInTheDocument();
    expect(
      within(dialog).getAllByRole("button", { name: "Add endpoint" }),
    ).toHaveLength(1);
    fireEvent.click(
      within(dialog).getByRole("button", { name: "Add endpoint" }),
    );
    const endpointEditor = screen.getByRole("dialog", { name: "Add endpoint" });
    expect(within(endpointEditor).getByLabelText("Endpoint name")).toHaveValue(
      "default",
    );
    expect(
      within(endpointEditor).getByRole("switch", { name: "Primary endpoint" }),
    ).toBeChecked();
    expect(
      within(endpointEditor).getByRole("switch", { name: "Endpoint enabled" }),
    ).toBeChecked();
    fireEvent.click(
      within(endpointEditor).getByRole("button", { name: "Cancel" }),
    );
    fireEvent.click(within(dialog).getByRole("tab", { name: "Monitoring" }));
    expect(
      await within(dialog).findByText("No monitoring configured"),
    ).toBeInTheDocument();
    fireEvent.click(
      within(dialog).getByRole("button", { name: "Create health check" }),
    );
    expect(
      screen.queryByRole("dialog", { name: "checkout-a" }),
    ).not.toBeInTheDocument();
    expect(
      screen.getByRole("dialog", { name: "Create health check" }),
    ).toBeInTheDocument();
    expect(window.location.pathname).toBe("/services/svc-1/health");
  });

  it("keeps the service scope on existing Health Checks deep links", async () => {
    window.history.replaceState({}, "", "/health/checks?serviceId=svc-1");
    render(<App />);
    expect(await screen.findByRole("link", { name: "Monitors" })).toHaveAttribute("aria-current", "page");
    expect(window.location.pathname).toBe("/health/monitors");
    expect(new URLSearchParams(window.location.search).get("serviceId")).toBe("svc-1");
  });

  it("maps old Availability URLs to Health and preserves historical window values", async () => {
    window.history.replaceState({}, "", "/services/svc-1/availability");
    render(<App />);
    await screen.findByRole("group", { name: "Current health" });
    await waitFor(() =>
      expect(window.location.pathname).toBe("/services/svc-1/health"),
    );
    expect(screen.getByRole("link", { name: "Health" })).toHaveAttribute(
      "aria-current",
      "page",
    );
    expect(
      screen.queryByRole("link", { name: "Availability" }),
    ).not.toBeInTheDocument();
    const metrics = await screen.findByRole("group", { name: "Availability windows" });
    await waitFor(() => expect(metrics).toHaveTextContent("99.90%"));
    expect(metrics).toHaveTextContent("99.95%");
    expect(metrics).toHaveTextContent("99.98%");
    expect(
      screen.getByRole("group", { name: "Current health" }),
    ).toHaveTextContent("Monitored1");
  });

  it("shows service counts once and keeps header context on other tabs", async () => {
    window.history.replaceState({}, "", "/services/svc-1/overview");
    render(<App />);
    const details = await screen.findByRole("region", { name: "Service details" });
    const overview = within(details);
    expect(await overview.findByText("Checkout service created")).toBeInTheDocument();

    const scope = overview.getByRole("group", { name: "Service scope" });
    expect(within(scope).getByText("1 environment")).toBeInTheDocument();
    expect(within(scope).getByRole("button", { name: "1 instance" })).toBeInTheDocument();
    expect(within(scope).getByRole("button", { name: "1 endpoint" })).toBeInTheDocument();
    expect(overview.queryByRole("group", { name: "Service summary" })).not.toBeInTheDocument();
    expect(overview.getByRole("heading", { name: "Checkout" })).toBeInTheDocument();
    expect(overview.getByText("Checkout API")).toBeInTheDocument();
    expect(within(overview.getByRole("heading", { name: "Checkout" }).closest("header")!).getByText("Unknown")).toBeInTheDocument();

    const user = userEvent.setup();
    await user.click(overview.getByRole("link", { name: "Instances" }));
    expect(overview.queryByRole("group", { name: "Service summary" })).not.toBeInTheDocument();
    expect(within(scope).getByText("1 environment")).toBeInTheDocument();
  });

  it("deep-links both cockpit tabs and restores the outgoing direction through browser navigation", async () => {
    window.history.replaceState({}, "", "/services/svc-1/relationships?direction=outgoing");
    render(<App />);
    expect(await screen.findByRole("tab", { name: /^Discovered services/ })).toHaveAttribute("aria-selected", "true");
    fireEvent.click(screen.getByRole("button", { name: "View topology" }));
    expect(window.location.pathname).toBe("/services/svc-1/topology");
    expect(await screen.findByRole("region", { name: "Service topology" })).toBeInTheDocument();
    act(() => window.history.back());
    await waitFor(() => expect(window.location.pathname).toBe("/services/svc-1/relationships"));
    expect(await screen.findByRole("tab", { name: /^Discovered services/ })).toHaveAttribute("aria-selected", "true");
  });

  it.each(["Unknown", "Disabled"])(
    "uses compact absent-data messages for a service with %s health",
    async (status) => {
      const original = vi.mocked(fetch).getMockImplementation()!;
      vi.mocked(fetch).mockImplementation(async (input, init) => {
        const url = input.toString();
        if (url.includes("/api/v1/health/status"))
          return Response.json({ services: { "svc-1": status }, instances: {}, monitored: {} });
        if (url.includes("/api/v1/health/service-overview")) return Response.json({ checks: {} });
        if (url.includes("ListDeployments") || url.includes("ListEvents"))
          return Response.json({});
        if (url.includes("GetAvailability")) {
          const window = { availabilityPercent: 100, incidentCount: 0, downtimeSeconds: 0 };
          return Response.json({
            availability24h: window,
            availability7d: window,
            availability30d: window,
          });
        }
        return original(input, init);
      });
      window.history.replaceState({}, "", "/services/svc-1/overview");
      render(<App />);
      const details = await screen.findByRole("region", { name: "Service details" });
      const overview = within(details);
      expect(await overview.findByText(status)).toBeInTheDocument();
      const monitoring = overview.getByRole("region", { name: "Monitoring" });
      const activity = overview.getByRole("region", { name: "Recent activity" });
      expect(await within(monitoring).findByText("No health checks configured.")).toBeInTheDocument();
      expect(await within(activity).findByText("No events recorded for this service in the selected scope.")).toBeInTheDocument();
      expect(within(monitoring).getAllByRole("heading")).toHaveLength(1);
      expect(within(activity).getAllByRole("heading")).toHaveLength(1);
      expect(within(overview.getByRole("region", {name:"Availability"})).getAllByText("N/A")).toHaveLength(3);
      expect(overview.queryByText("100.00%")).not.toBeInTheDocument();
    },
  );

  it("loads scoped results and opens check details without exposing technical IDs", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) =>
      input.toString().includes("ListHealthResults")
        ? new Response(
            JSON.stringify({
              results: [
                {
                  id: "result-1",
                  instanceId: "inst-1",
                  healthCheckId: "hc-1",
                  timestamp: "2026-08-22T15:04:00Z",
                  success: true,
                  latencyMs: 124,
                },
                {
                  id: "other-result",
                  instanceId: "other",
                  healthCheckId: "other-check",
                  success: false,
                  errorMessage: "Other scope",
                },
              ],
            }),
            { status: 200 },
          )
        : original(input, init),
    );
    window.history.replaceState({}, "", "/services/svc-1/health");
    render(<App />);
    const results = await screen.findByRole("list", { name: "Health results" });
    expect(results).toHaveTextContent("124 ms");
    expect(within(results).getByText("Succeeded")).toBeInTheDocument();
    expect(screen.queryByText("Other scope")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "HTTP health" }));
    const drawer = screen.getByRole("dialog", { name: "HTTP health" });
    expect(drawer).toHaveAccessibleDescription(/checkout-a/);
    expect(drawer).toHaveTextContent("Configuration");
    expect(drawer).toHaveTextContent("Recent executions");
    expect(drawer).not.toHaveTextContent("inst-1");
    const call = vi
      .mocked(fetch)
      .mock.calls.find(([url]) => url.toString().includes("ListHealthResults"));
    expect(JSON.parse(call?.[1]?.body?.toString() ?? "{}")).toMatchObject({
      healthCheckId: "hc-1",
    });
  });

  it("keeps monitoring/no-results empty states concise and creates monitoring in scope", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    let created = false;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const path = input.toString();
      if (path.includes("CreateHealthCheck")) created = true;
      if ((!created && path.includes("ListHealthChecks")) || path.includes("GetAvailability")) {
        return new Response("{}", { status: 200 });
      }
      return original(input, init);
    });
    window.history.replaceState({}, "", "/services/svc-1/health");
    render(<App />);
    await screen.findByText("No health checks configured");
    const checks = screen.getByRole("region", { name: "Health checks" });
    const create = screen.getByRole("button", { name: "Create health check" });
    expect(checks.querySelector("header")).toContainElement(create);
    expect(create).toHaveAttribute("data-variant", "primary");
    expect(within(checks).getAllByRole("button")).toEqual([create]);
    expect(within(checks).getByText(
      "Create a health check to monitor this service's health and availability.",
    )).toBeVisible();
    expect(screen.queryByText("No health results yet")).not.toBeInTheDocument();
    const availability = await screen.findByRole("group", { name: "Availability windows" });
    expect(within(availability).getAllByText("Insufficient monitoring data")).toHaveLength(3);
    fireEvent.click(create);
    const dialog = screen.getByRole("dialog", { name: "Create health check" });
    expect(
      within(dialog).getByRole("combobox", { name: "Instance" }),
    ).toHaveValue("inst-1");
    fireEvent.change(within(dialog).getByLabelText("Check name"), {
      target: { value: "readiness" },
    });
    fireEvent.click(
      within(dialog).getByRole("button", { name: "Create health check" }),
    );
    await waitFor(() =>
      expect(
        screen.queryByRole("dialog", { name: "Create health check" }),
      ).not.toBeInTheDocument(),
    );
    const call = vi
      .mocked(fetch)
      .mock.calls.find(([url]) => url.toString().includes("CreateHealthCheck"));
    expect(JSON.parse(call?.[1]?.body?.toString() ?? "{}")).toMatchObject({
      instanceId: "inst-1",
      name: "readiness",
    });
    expect(await within(checks).findByRole("table", { name: "Health checks" })).toBeVisible();
    expect(screen.getByRole("button", { name: "Create health check" })).toBe(create);
  });

  it("keeps health checks visible to viewers without offering creation", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) =>
      input.toString().includes("/api/v1/auth/me")
        ? Response.json({ user: { id: "viewer", role: "Viewer" }, scopes: ["read"] })
        : original(input, init),
    );
    window.history.replaceState({}, "", "/services/svc-1/health");
    render(<App />);
    expect(await screen.findByRole("table", { name: "Health checks" })).toBeVisible();
    expect(screen.queryByRole("button", { name: "Create health check" })).not.toBeInTheDocument();
  });

  it("runs checks, refreshes results and uses the returned current state", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    let ran = false;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      if (input.toString().includes("RunHealthCheck")) {
        ran = true;
        return new Response(
            JSON.stringify({
              state: {
                instanceId: "inst-1",
                currentState: "HEALTH_STATE_HEALTHY",
                consecutiveSuccesses: 1,
                consecutiveFailures: 0,
              },
            }),
            { status: 200 },
          );
      }
      if (ran && input.toString().includes("/api/v1/health/status")) {
        return new Response(JSON.stringify({
          services: { "svc-1": "Healthy" }, instances: { "inst-1": "Healthy" },
        }), { status: 200 });
      }
      return original(input, init);
    });
    window.history.replaceState({}, "", "/services/svc-1/health");
    render(<App />);
    await screen.findByText("No health results yet");
    fireEvent.click(screen.getByRole("button", { name: "Run check" }));
    await waitFor(() =>
      expect(
        screen.getByRole("group", { name: "Current health" }),
      ).toHaveTextContent("Healthy1"),
    );
    expect(
      vi
        .mocked(fetch)
        .mock.calls.filter(([url]) =>
          url.toString().includes("RunHealthCheck"),
        ),
    ).toHaveLength(1);
  });

  it("shows service health and keeps registered instance coverage independent", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const path = input.toString();
      if (path.includes("/api/v1/health/status")) {
        return new Response(JSON.stringify({
          services: { "svc-1": "Unhealthy" },
          instances: { "inst-1": "Unhealthy", "inst-2": "Unknown" },
          monitored: { "inst-1": true, "inst-2": false },
        }), { status: 200 });
      }
      if (path.includes("ListInstances")) {
        const base = mockResponse(path, init) as { instances: Array<Record<string, unknown>> };
        return new Response(JSON.stringify({ instances: [
          ...base.instances,
          { id: "inst-2", deploymentId: "dep-1", name: "checkout-b", address: "10.0.0.2", port: 8080, enabled: true },
        ] }), { status: 200 });
      }
      return original(input, init);
    });
    window.history.replaceState({}, "", "/services/svc-1/health");
    render(<App />);
    const detail = await screen.findByRole("region", { name: "Service details" });
    await within(detail).findByRole("heading", { name: "Checkout" });
    expect(within(detail).getByRole("heading", { name: "Checkout" }).closest("header"))
      .toHaveTextContent("Unhealthy");
    expect(screen.queryByText("All monitored services operational")).not.toBeInTheDocument();
    expect(screen.getByRole("group", { name: "Current health" })).toHaveTextContent(
      "Instances2Monitored1Healthy0Unhealthy1Unknown1",
    );
    fireEvent.click(screen.getByRole("button", { name: "Health" }));
    fireEvent.click(await screen.findByRole("link", { name: "Coverage" }));
    const coverage = await screen.findByRole("group", { name: "Instance coverage" });
    expect(coverage).toHaveTextContent("Registered instances2");
    expect(coverage).toHaveTextContent("Actively monitored1");
    expect(coverage).toHaveTextContent("Not monitored1");
  });

  it("edits monitoring with the actual update-form values", async () => {
    window.history.replaceState({}, "", "/services/svc-1/health");
    render(<App />);
    await screen.findByRole("button", { name: "HTTP health" });
    fireEvent.click(screen.getByRole("button", { name: "HTTP health" }));
    fireEvent.click(screen.getByRole("button", { name: "Edit check" }));
    const dialog = screen.getByRole("dialog", { name: "Edit health check" });
    fireEvent.change(within(dialog).getByLabelText("Interval (seconds)"), {
      target: { value: "30" },
    });
    fireEvent.click(within(dialog).getByRole("switch", { name: "Enabled" }));
    fireEvent.click(
      within(dialog).getByRole("button", { name: "Save changes" }),
    );
    await waitFor(() =>
      expect(
        screen.queryByRole("dialog", { name: "Edit health check" }),
      ).not.toBeInTheDocument(),
    );
    const call = vi
      .mocked(fetch)
      .mock.calls.find(([url]) => url.toString().includes("UpdateHealthCheck"));
    expect(JSON.parse(call?.[1]?.body?.toString() ?? "{}")).toMatchObject({
      id: "hc-1",
      intervalSeconds: 30,
      enabled: false,
    });
  });

  it("preserves environment-scoped availability requests and excludes out-of-scope checks", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) =>
      input.toString().includes("ListHealthChecks")
        ? new Response(
            JSON.stringify({
              healthChecks: [
                {
                  id: "other-check",
                  instanceId: "other-instance",
                  name: "Other check",
                  enabled: true,
                },
              ],
            }),
            { status: 200 },
          )
        : original(input, init),
    );
    window.history.replaceState({}, "", "/services/svc-1/health");
    render(<App />);
    await screen.findByText("No health checks configured");
    fireEvent.change(
      screen.getByRole("combobox", { name: "Environment selector" }),
      { target: { value: "env-1" } },
    );
    await waitFor(() =>
      expect(
        vi
          .mocked(fetch)
          .mock.calls.some(
            ([url, init]) =>
              url.toString().includes("GetAvailability") &&
              JSON.parse(init?.body?.toString() ?? "{}").environmentId ===
                "env-1" &&
              JSON.parse(init?.body?.toString() ?? "{}").serviceId === "svc-1",
          ),
      ).toBe(true),
    );
    expect(
      screen.queryByRole("button", { name: "Other check" }),
    ).not.toBeInTheDocument();
  });

  it("bounds recent health results and opens the available result history", async () => {
    const original = vi.mocked(fetch).getMockImplementation()!;
    vi.mocked(fetch).mockImplementation(async (input, init) =>
      input.toString().includes("ListHealthResults")
        ? new Response(
            JSON.stringify({
              results: Array.from({ length: 6 }, (_, index) => ({
                id: `result-${index}`,
                instanceId: "inst-1",
                healthCheckId: "hc-1",
                timestamp: `2026-08-22T15:0${index}:00Z`,
                success: true,
                latencyMs: 100 + index,
              })),
            }),
            { status: 200 },
          )
        : original(input, init),
    );
    window.history.replaceState({}, "", "/services/svc-1/health");
    render(<App />);
    await screen.findByRole("button", { name: "View all results" });
    expect(
      within(screen.getByRole("list", { name: "Health results" })).getAllByRole(
        "listitem",
      ),
    ).toHaveLength(5);
    fireEvent.click(screen.getByRole("button", { name: "View all results" }));
    expect(await screen.findByRole("link", { name: "Results" })).toHaveAttribute("aria-current", "page");
    expect(window.location.pathname).toBe("/health/results");
    expect(new URLSearchParams(window.location.search).get("serviceId")).toBe(
      "svc-1",
    );
    await screen.findByText("No health results found");
    expect(
      vi
        .mocked(fetch)
        .mock.calls.some(([url]) =>
          url.toString().includes("/api/v1/health/results?serviceId=svc-1"),
        ),
    ).toBe(true);
  });

  it("provides an accessible health-check drawer with Escape focus restoration", async () => {
    const user = userEvent.setup();
    window.history.replaceState({}, "", "/services/svc-1/health");
    render(<App />);
    const trigger = await screen.findByRole("button", { name: "HTTP health" });
    await user.click(trigger);
    const drawer = screen.getByRole("dialog", { name: "HTTP health" });
    const results = await axe.run(drawer, {
      runOnly: { type: "tag", values: ["wcag2a", "wcag2aa"] },
    });
    expect(results.violations).toEqual([]);
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    await waitFor(() => expect(trigger).toHaveFocus());
  });

  it("has no WCAG 2 A/AA axe violations on the dashboard", async () => {
    const { container } = render(<App />);

    await screen.findByText("Checkout service created");
    const results = await axe.run(container, {
      runOnly: { type: "tag", values: ["wcag2a", "wcag2aa"] },
    });

    expect(results.violations).toEqual([]);
  });
  it("clears a deleted environment from the global selector", async()=>{
    const original=vi.mocked(fetch).getMockImplementation()!;
    const payload=mockResponse("/api/v1/environments?pageSize=100") as {environments:{id:string;name:string;key:string;enabled:boolean}[]};
    const source=payload.environments[0];let deleted=false;
    const review={sourceId:source.id,destinationId:"",name:source.name,key:source.key,enabled:true,services:0,instances:0,revision:"review",dependencies:[],blocked:false};
    vi.mocked(fetch).mockImplementation(async(input,init)=>{
      const url=input.toString();
      if(url.includes(`/environments/${source.id}/deletion`)) return Response.json(review);
      if(url.includes(`/environments/${source.id}/delete`)){deleted=true;return Response.json(review)}
      if(deleted&&url.startsWith("/api/v1/environments?"))return Response.json({environments:payload.environments.filter(e=>e.id!==source.id)});
      return original(input,init);
    });
    window.history.replaceState({},"","/environments");render(<App/>);
    const selector=await screen.findByRole("combobox",{name:"Environment selector"});
    fireEvent.change(selector,{target:{value:source.id}});
    const trigger=await screen.findByRole("button",{name:`Actions for ${source.name}`});fireEvent.keyDown(trigger,{key:"Enter"});
    fireEvent.click(await screen.findByRole("menuitem",{name:"Delete environment"}));
    fireEvent.change(await screen.findByLabelText(`Type ${source.name} to confirm`),{target:{value:source.name}});
    await waitFor(()=>expect(screen.getByRole("button",{name:"Delete environment"})).toBeEnabled());fireEvent.click(screen.getByRole("button",{name:"Delete environment"}));
    await waitFor(()=>expect(screen.queryByRole("dialog")).toBeNull());
    expect(selector).toHaveValue("");expect(selector.querySelector(`option[value="${source.id}"]`)).toBeNull();
  });

  it("resets a selection removed by another administrator on registry refresh",async()=>{
    const original=vi.mocked(fetch).getMockImplementation()!;const payload=mockResponse("/api/v1/environments?pageSize=100") as {environments:{id:string;name:string}[]};const source=payload.environments[0];let deleted=false;
    vi.mocked(fetch).mockImplementation(async(input,init)=>deleted&&input.toString().startsWith("/api/v1/environments?")?Response.json({environments:payload.environments.filter(e=>e.id!==source.id)}):original(input,init));
    window.history.replaceState({},"","/environments");render(<App/>);const selector=await screen.findByRole("combobox",{name:"Environment selector"});fireEvent.change(selector,{target:{value:source.id}});await waitFor(()=>expect(selector).toHaveValue(source.id));
    deleted=true;await act(async()=>{catalogEvent?.(new MessageEvent("registry-event",{data:JSON.stringify({id:"removed",type:"environment.deleted"})}));});
    await waitFor(()=>expect(selector).toHaveValue(""));expect(selector.querySelector(`option[value="${source.id}"]`)).toBeNull();
  });

  it("hides environment deletion for an environment-restricted administrator",async()=>{
    const original=vi.mocked(fetch).getMockImplementation()!;const payload=mockResponse("/api/v1/environments?pageSize=100") as {environments:{id:string;name:string}[]};const source=payload.environments[0];
    vi.mocked(fetch).mockImplementation(async(input,init)=>input.toString().includes("/api/v1/auth/me")?Response.json({...mockResponse(input.toString()) as object,environmentIds:[source.id]}):original(input,init));
    window.history.replaceState({},"","/environments");render(<App/>);const trigger=await screen.findByRole("button",{name:`Actions for ${source.name}`});fireEvent.keyDown(trigger,{key:"Enter"});await screen.findByRole("menuitem",{name:"Edit environment"});expect(screen.queryByRole("menuitem",{name:"Delete environment"})).toBeNull();
  });

});
