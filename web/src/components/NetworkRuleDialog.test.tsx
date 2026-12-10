import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, it, vi } from "vitest";
import { restRequest } from "../api";
import { NetworkRuleDialog } from "./NetworkSecurity";

vi.mock("../api", async (original) => ({
  ...(await original<typeof import("../api")>()),
  restRequest: vi.fn(),
}));
const api = vi.mocked(restRequest);
const catalog = {
  environments: [{ id: "dev", key: "dev", name: "Development", enabled: true }],
  services: [{ id: "service", name: "service", displayName: "Service" }],
};
const initial = {
  name: "Outbound rule",
  action: "Deny",
  destinationType: "IP",
  destination: "192.168.0.109",
  ports: "443",
  protocol: "tcp",
  environmentId: "dev",
  serviceId: "service",
  executionSource: "Agent",
  enabled: true,
  version: 1,
};
const renderEditor = (mode: "create" | "edit", fields = {}) =>
  render(
    <NetworkRuleDialog
      mode={mode}
      catalog={catalog}
      initial={{
        ...initial,
        id: mode === "edit" ? "saved" : undefined,
        ...fields,
      }}
      onClose={() => {}}
      onSaved={() => {}}
    />,
  );
const change = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
const preview = () =>
  within(screen.getByRole("region", { name: "Policy preview" }));
const result = (name: string, outcome = "MatchingAllow") => ({
  destination: { host: "192.168.0.109" },
  decision: outcome === "MatchingAllow" ? "Allowed" : "Denied",
  staticOutcome: outcome,
  hypothetical: true,
  draftMatched: true,
  message: name,
  policyVersion: "42",
  evaluatedAtUtc: "2026-12-08T19:32:00Z",
  executionSource: "Agent",
  networkConnectivity: "NotTested",
});
beforeEach(() => {
  api.mockReset();
  api.mockResolvedValue({ warnings: [] });
});

it.each(["create", "edit"] as const)(
  "saves a %s policy with optional settings and intact scope",
  async (mode) => {
    renderEditor(mode, {
      justification: "",
      expiresAtUtc: "2027-05-03T14:35:00Z",
    });
    expect(
      screen.getByRole("heading", { name: "Additional settings" }),
    ).toBeVisible();
    expect(screen.getByLabelText("Justification")).not.toBeRequired();
    expect(screen.queryByLabelText("Connection purpose")).toBeNull();
    expect(screen.queryByLabelText("Policy scope")).toBeNull();
    expect(screen.getByLabelText("Service scope")).toHaveValue("service");
    expect(screen.getByRole("button", { name: "Evaluate" })).toBeVisible();
    fireEvent.click(
      screen.getByRole("button", {
        name: mode === "edit" ? "Save changes" : "Create rule",
      }),
    );
    await waitFor(() =>
      expect(
        api.mock.calls.some(([path]) =>
          path.endsWith(mode === "edit" ? "/saved" : "/network-policies"),
        ),
      ).toBe(true),
    );
    const call = api.mock.calls.find(([path]) =>
      path.endsWith(mode === "edit" ? "/saved" : "/network-policies"),
    )!;
    expect(JSON.parse(call[1]!.body as string)).toMatchObject({
      justification: "",
      serviceId: "service",
      environmentId: "dev",
      expiresAtUtc: "2027-05-03T14:35:00.000Z",
    });
  },
);

it.each(["Core", "Agent", "*"])(
  "retains the %s health execution scope after briefly selecting the provider protocol",
  (source) => {
    renderEditor("edit", { executionSource: source });
    change("Protocol", "secret-provider-https");
    expect(screen.getByLabelText("Protocol")).toHaveValue(
      "secret-provider-https",
    );
    expect(screen.getByLabelText("Execution source")).toHaveValue("Core");
    expect(screen.queryByLabelText("Service scope")).toBeNull();
    change("Protocol", "tcp");
    const config = within(
      document.querySelector<HTMLElement>(".network-rule-configuration")!,
    );
    expect(config.getByLabelText("Execution source")).toHaveValue(source);
    expect(screen.getByLabelText("Service scope")).toHaveValue("service");
    expect(screen.getByLabelText("Address")).toHaveValue(initial.destination);
    expect(screen.getByLabelText("Ports")).toHaveValue(initial.ports);
  },
);

it("keeps Agent unavailable for unsupported protocols without selecting a substitute", () => {
  renderEditor("create");
  change("Protocol", "redis");
  expect(screen.getByLabelText("Execution source")).toHaveValue("");
  expect(
    within(screen.getByLabelText("Execution source")).queryByRole("option", {
      name: "Agent health checks",
    }),
  ).toBeNull();
  expect(screen.getByLabelText("Address")).toHaveValue(initial.destination);
  expect(screen.getByLabelText("Ports")).toHaveValue(initial.ports);
});

it("reflects the keyboard-accessible header switch in the preview", async () => {
  renderEditor("edit");
  const toggle = screen.getByRole("switch", { name: "Rule status" });
  expect(toggle.closest(".alauda-dialog-header")).not.toBeNull();
  toggle.focus();
  await userEvent.keyboard(" ");
  expect(toggle).not.toBeChecked();
  expect(preview().getByText("This rule is disabled.")).toBeVisible();
  expect(screen.getByRole("radio", { name: "Deny" })).toBeChecked();
});

it("submits the selected provider protocol with its required source and no service association", async () => {
  renderEditor("create");
  change("Protocol", "secret-provider-https");
  fireEvent.click(screen.getByRole("switch", { name: "Rule status" }));
  fireEvent.submit(screen.getByRole("dialog").querySelector("form")!);
  await waitFor(() => expect(api).toHaveBeenCalled());
  const call = api.mock.calls.find(([path]) =>
    path.endsWith("/network-policies"),
  )!;
  expect(JSON.parse(call[1]!.body as string)).toMatchObject({
    protocol: "secret-provider-https",
    executionSource: "Core",
    serviceId: "*",
    enabled: false,
  });
});

it("retains the saved justification and migrated public scope when editing", () => {
  renderEditor("edit", {
    destinationType: "Hostname",
    destination: "redis.example.test",
    legacyPublicOnly: true,
    justification: "Retained operational context",
  });
  expect(screen.getByLabelText("Justification")).toHaveValue(
    "Retained operational context",
  );
  expect(
    preview().getByText("This migrated rule retains its public address scope."),
  ).toBeVisible();
});

it.each(["create", "edit"] as const)(
  "evaluates the current %s draft without submitting the rule",
  async (mode) => {
    api.mockImplementation(async (path) =>
      path.endsWith("/evaluate") ? result("Draft") : { warnings: [] },
    );
    renderEditor(mode);
    expect(screen.queryByRole("table")).toBeNull();
    expect(screen.queryByRole("button", { name: "Download TXT" })).toBeNull();
    change("Rule name", "Unsaved replacement");
    fireEvent.click(screen.getByRole("radio", { name: "Allow" }));
    fireEvent.click(screen.getByRole("button", { name: "Evaluate" }));
    expect(await screen.findByText("Draft Allow policy matches")).toBeVisible();
    expect(
      screen.getByText("Draft evaluation — unsaved changes"),
    ).toBeVisible();
    const [, request] = api.mock.calls.find(([path]) =>
      path.endsWith("/evaluate"),
    )!;
    expect(JSON.parse(String(request?.body))).toMatchObject({
      host: initial.destination,
      port: 443,
      protocol: "tcp",
      environmentId: "dev",
      serviceId: "service",
      candidateRule: {
        name: "Unsaved replacement",
        action: "Allow",
        version: 1,
      },
    });
    expect(JSON.parse(String(request?.body)).replaceRuleId).toBe(
      mode === "edit" ? "saved" : undefined,
    );
    expect(
      api.mock.calls.some(
        ([path]) =>
          path.endsWith("/network-policies") || path.endsWith("/saved"),
      ),
    ).toBe(false);
  },
);

it("requires a representative address, port, environment and service for broad rules", async () => {
  api.mockImplementation(async (path) =>
    path.endsWith("/evaluate") ? result("Draft") : { warnings: [] },
  );
  renderEditor("create", {
    destinationType: "CIDR",
    destination: "192.168.0.0/24",
    ports: "443-445",
    environmentId: "*",
    serviceId: "*",
  });
  const panel = within(
    screen.getByRole("group", { name: "Representative connection" }),
  );
  const button = screen.getByRole("button", { name: "Evaluate" });
  expect(button).toBeDisabled();
  expect(panel.getByLabelText("Port").closest("form")).toBeNull();
  fireEvent.change(panel.getByLabelText("Destination"), {
    target: { value: "192.168.0.42" },
  });
  fireEvent.change(panel.getByLabelText("Port"), { target: { value: "444" } });
  fireEvent.change(panel.getByLabelText("Environment"), {
    target: { value: "dev" },
  });
  fireEvent.change(panel.getByLabelText("Service"), {
    target: { value: "service" },
  });
  fireEvent.click(button);
  expect(await screen.findByText("Draft Allow policy matches")).toBeVisible();
  const [, request] = api.mock.calls.find(([path]) =>
    path.endsWith("/evaluate"),
  )!;
  expect(JSON.parse(String(request?.body))).toMatchObject({
    host: "192.168.0.42",
    port: 444,
    environmentId: "dev",
    serviceId: "service",
  });
});

it("clears outdated evidence and ignores delayed responses after editing", async () => {
  let finish!: (value: unknown) => void;
  let executions = 0;
  api.mockImplementation(async (path) => {
    if (!path.endsWith("/evaluate")) return { warnings: [] };
    if (++executions === 1)
      return new Promise((resolve) => {
        finish = resolve;
      });
    return result("New denial", "ExplicitDeny");
  });
  renderEditor("edit");
  fireEvent.click(screen.getByRole("button", { name: "Evaluate" }));
  expect(screen.getByRole("button", { name: "Evaluating…" })).toBeDisabled();
  change("Rule name", "Newer draft");
  fireEvent.click(screen.getByRole("button", { name: "Evaluate" }));
  expect(await screen.findByText("Explicitly denied")).toBeVisible();
  await act(async () => finish(result("Old match")));
  expect(screen.queryByText("Draft Allow policy matches")).toBeNull();
  change("Address", "192.168.0.110");
  expect(screen.queryByText("Explicitly denied")).toBeNull();
  expect(screen.queryByRole("button", { name: "Download TXT" })).toBeNull();
});
