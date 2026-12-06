import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { PolicyEvaluator, SecurityAdministration } from "./NetworkSecurity";
import { SettingsWorkspace } from "./SettingsWorkspace";
import { restRequest } from "../api";
import { StatusAdministration } from "./StatusPublication";

vi.mock("../api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../api")>()),
  restRequest: vi.fn(),
}));

const api = vi.mocked(restRequest);
const catalog = {
  environments: [
    {
      id: "development",
      key: "development",
      name: "Development",
      enabled: true,
    },
  ],
  services: [{ id: "postgres", name: "postgres", displayName: "Postgres" }],
};
const policy = {
  datasetKey: "health-executions",
  name: "Health executions",
  retentionHours: 720,
  cleanupStrategy: "AggregateAndPurge",
  protection: "Current health is protected.",
  version: 1,
  cleanupEnabled: false,
};

beforeEach(() => {
  api.mockReset();
});
afterEach(() => window.history.replaceState({}, "", "/"));

it("paginates and filters network policies on the server", async () => {
  window.history.replaceState({}, "", "/security?tab=network");
  api.mockImplementation(
    async (path) =>
      (path.includes("blocked-destinations")
        ? { items: [], nextPageToken: "" }
        : {
            items: [
              {
                id: "system",
                name: "Protected",
                destination: "Metadata",
                ports: "*",
                action: "Deny",
                origin: "System",
                enabled: true,
                isSystemManaged: true,
                environmentId: "*",
                executionSource: "*",
              },
            ],
            allowRules: 0,
            denyRules: 1,
            blockedAttempts: 3,
            nextPageToken: "25",
          }) as never,
  );
  render(<SecurityAdministration catalog={catalog} />);
  await screen.findByRole("table", { name: "Outbound network policies" });
  expect(
    screen.getByRole("link", { name: "Network policies" }),
  ).toHaveAttribute("aria-current", "page");
  fireEvent.click(screen.getByRole("button", { name: "Next" }));
  await waitFor(() =>
    expect(
      api.mock.calls.some((args) => args[0].includes("pageToken=25")),
    ).toBe(true),
  );
  fireEvent.change(screen.getByLabelText("Search"), {
    target: { value: "metadata" },
  });
  await waitFor(() =>
    expect(
      api.mock.calls.some(
        (args) =>
          args[0].includes("search=metadata") && !args[0].includes("pageToken"),
      ),
    ).toBe(true),
  );
});

it("invalidates an evaluated decision when the destination changes", async () => {
  api.mockResolvedValue({
    decision: "Denied",
    reasonCode: "NoMatchingAllowRule",
    message: "No active policy allows this destination.",
    executionSource: "Core",
    networkConnectivity: "NotTested",
  });
  render(
    <PolicyEvaluator
      catalog={catalog}
      initial={{
        host: "192.0.2.10",
        port: 5432,
        protocol: "postgres",
        environmentId: "development",
        serviceId: "postgres",
        executionSource: "Core",
      }}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: "Evaluate policy" }));
  expect(await screen.findByText("NoMatchingAllowRule")).toBeVisible();
  expect(screen.getByText("Not tested")).toBeVisible();
  fireEvent.change(screen.getByRole("textbox", { name: "Destination" }), {
    target: { value: "192.0.2.11" },
  });
  expect(screen.queryByText("NoMatchingAllowRule")).not.toBeInTheDocument();
  expect(api).toHaveBeenCalledTimes(1);
});

it("uses a non-destructive preview and independently confirms a retention reduction", async () => {
  api.mockImplementation(async (path, init) => {
    if (path.endsWith("/preview"))
      return {
        current: policy,
        eligibleRecords: 500,
        protectedRecords: 2,
        pendingAggregation: 500,
        cutoffUtc: "2026-11-20T00:00:00Z",
      } as never;
    if (init?.method === "PUT") return policy as never;
    if (path.endsWith("/retention")) return { items: [policy] } as never;
    if (path.endsWith("/schedule")) return { enabled: false } as never;
    return { items: [], status: "Idle" } as never;
  });
  render(<SettingsWorkspace />);
  fireEvent.click(screen.getByRole("link", { name: "Data retention" }));
  expect(
    await screen.findByRole("table", { name: "Retention policies" }),
  ).toBeInTheDocument();
  fireEvent.keyDown(
    screen.getByRole("button", { name: "Actions for Health executions" }),
    { key: "Enter" },
  );
  fireEvent.click(await screen.findByRole("menuitem", { name: "Edit policy" }));
  const dialog = await screen.findByRole("dialog", {
    name: "Edit retention policy",
  });
  fireEvent.change(
    within(dialog).getByRole("spinbutton", { name: "Retention period" }),
    { target: { value: "15" } },
  );
  fireEvent.change(
    within(dialog).getByRole("textbox", { name: "Reason for change" }),
    { target: { value: "Review storage use" } },
  );
  fireEvent.click(within(dialog).getByRole("button", { name: "Save changes" }));
  const confirmation = await screen.findByRole("dialog", {
    name: "Reduce retention?",
  });
  expect(within(confirmation).getAllByText("500").length).toBeGreaterThan(0);
  expect(api.mock.calls.some(([, request]) => request?.method === "PUT")).toBe(
    false,
  );
  fireEvent.click(
    within(confirmation).getByRole("button", {
      name: "Confirm retention change",
    }),
  );
  await waitFor(() =>
    expect(
      api.mock.calls.some(
        ([, request]) =>
          request?.method === "PUT" &&
          JSON.parse(String(request.body)).confirmed,
      ),
    ).toBe(true),
  );
});

it("keeps General and public status settings on separate history-backed routes", async () => {
  window.history.replaceState({}, "", "/settings/general");
  const statusSettings = "/api/v1/settings/service-status";
  api.mockImplementation(async (path) =>
    path === statusSettings
      ? {
          enabled: false,
          title: "Saved public page",
          description: "",
          days: 30,
          groupByCategory: false,
          revision: 2,
        }
      : {
          items: [
            {
              name: "Health scheduling interval",
              value: "10s",
              origin: "Deployment configuration",
              requiresRestart: true,
            },
          ],
        },
  );
  render(
    <StatusAdministration.Provider value={true}>
      <SettingsWorkspace />
    </StatusAdministration.Provider>,
  );

  expect(await screen.findByText("10 seconds")).toBeVisible();
  expect(
    screen.queryByRole("heading", { name: "Public access" }),
  ).not.toBeInTheDocument();
  expect(api.mock.calls.some(([path]) => path === statusSettings)).toBe(false);

  const publication = screen.getByRole("link", { name: "Public status page" });
  fireEvent.click(publication);
  expect(window.location.pathname).toBe("/settings/public-status");
  expect(publication).toHaveAttribute("aria-current", "page");
  expect(
    await screen.findByRole("region", { name: "Public access" }),
  ).toBeVisible();
  expect(
    screen.getByRole("textbox", { name: "Public page title" }),
  ).toHaveValue("Saved public page");
  expect(
    screen.queryByRole("heading", { name: "Application information" }),
  ).not.toBeInTheDocument();

  window.history.back();
  expect(
    await screen.findByRole("heading", { name: "Application information" }),
  ).toBeVisible();
  expect(screen.getByRole("link", { name: "General" })).toHaveAttribute(
    "aria-current",
    "page",
  );
  window.history.forward();
  expect(
    await screen.findByRole("region", { name: "Public access" }),
  ).toBeVisible();
});
