import {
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
  revision: 1,
};
beforeEach(() => api.mockReset());
function purpose(value: string) {
  fireEvent.change(screen.getByLabelText("Connection purpose"), {
    target: { value },
  });
}
function flow() {
  return document.querySelector<HTMLElement>(".network-rule-flow")!;
}
function summary() {
  return within(screen.getByRole("complementary", { name: "Policy preview" }));
}

it.each(["create", "edit"] as const)("saves a %s policy without justification and preserves advanced scope", async (mode) => {
  api.mockResolvedValue({});
  render(<NetworkRuleDialog mode={mode} catalog={catalog} initial={{...initial, id: mode === "edit" ? "saved" : undefined, justification: "", expiresAtUtc: "2027-05-03T14:35:00Z"}} onClose={() => {}} onSaved={() => {}} />);
  expect(screen.getByLabelText("Justification")).not.toBeRequired();
  fireEvent.submit(screen.getByRole("dialog").querySelector("form")!);
  await waitFor(() => expect(api.mock.calls.some(([path]) => path.endsWith(mode === "edit" ? "/saved" : "/network-policies"))).toBe(true));
  const call = api.mock.calls.find(([path]) => path.endsWith(mode === "edit" ? "/saved" : "/network-policies"))!;
  expect(JSON.parse(call[1]!.body as string)).toMatchObject({justification: "", serviceId: "service", environmentId: "dev", expiresAtUtc: "2027-05-03T14:35:00.000Z"});
});

it.each([
  ["create", "", "Executor"],
  ["create", "*", "Executor"],
  ["create", "Core", "Alauda Core"],
  ["create", "Agent", "Alauda Agent"],
  ["edit", "*", "Executor"],
  ["edit", "Core", "Alauda Core"],
  ["edit", "Agent", "Alauda Agent"],
] as const)(
  "restores %s executor %s after repeated provider transitions",
  async (mode, executor, label) => {
    api.mockResolvedValue({});
    render(
      <NetworkRuleDialog
        mode={mode}
        catalog={catalog}
        initial={{
          ...initial,
          id: mode === "edit" ? "saved" : undefined,
          executionSource: executor,
        }}
        onClose={() => {}}
        onSaved={() => {}}
      />,
    );
    for (let i = 0; i < 2; i++) {
      expect(flow()).toHaveTextContent(label);
      purpose("Secret provider");
      expect(screen.getByLabelText("Protocol")).toHaveValue("HTTPS");
      expect(screen.getByLabelText("Protocol")).toHaveAttribute("readonly");
      expect(screen.getByLabelText("Execution source")).toHaveValue("Core");
      expect(screen.getByLabelText("Execution source")).toHaveAttribute(
        "readonly",
      );
      expect(flow()).toHaveTextContent("Alauda Core");
      expect(screen.queryByLabelText("Service")).toBeNull();
      purpose("Health check");
      expect(screen.getByLabelText("Protocol")).toHaveValue("tcp");
      expect(screen.getByLabelText("Execution source")).toHaveValue(executor);
      expect(screen.getByLabelText("Execution source")).not.toHaveAttribute(
        "readonly",
      );
      expect(screen.getByLabelText("Service")).toHaveValue("service");
      expect(flow()).toHaveTextContent(label);
      expect(screen.getByLabelText("Address")).toHaveValue(initial.destination);
      expect(screen.getByLabelText("Ports")).toHaveValue(initial.ports);
    }
    if (executor) {
      fireEvent.change(screen.getByLabelText("Justification"), {
        target: { value: "Confirm the retained configuration" },
      });
      fireEvent.submit(screen.getByRole("dialog").querySelector("form")!);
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
        protocol: "tcp",
        executionSource: executor,
        serviceId: "service",
        action: "Deny",
      });
    }
  },
);

it("starts with the existing empty health defaults and restores them", () => {
  render(
    <NetworkRuleDialog
      mode="create"
      catalog={catalog}
      onClose={() => {}}
      onSaved={() => {}}
    />,
  );
  expect(screen.getByLabelText("Connection purpose")).toHaveValue(
    "Health check",
  );
  expect(screen.getByLabelText("Execution source")).toHaveValue("");
  expect(screen.getByRole("switch", { name: "Rule status" })).toBeChecked();
  purpose("Secret provider");
  purpose("Health check");
  expect(screen.getByLabelText("Protocol")).toHaveValue("");
  expect(screen.getByLabelText("Execution source")).toHaveValue("");
  expect(flow()).toHaveTextContent("Executor");
});

it("disables the proposed diagram from the persistent header without changing its action", async () => {
  render(
    <NetworkRuleDialog
      mode="edit"
      catalog={catalog}
      initial={initial}
      onClose={() => {}}
      onSaved={() => {}}
    />,
  );
  const toggle = screen.getByRole("switch", { name: "Rule status" });
  expect(toggle.closest(".alauda-dialog-header")).not.toBeNull();
  expect(toggle.closest(".alauda-dialog-scroll")).toBeNull();
  expect(screen.queryByRole("checkbox", { name: "Enabled" })).toBeNull();
  expect(flow()).toHaveAttribute("data-action", "Deny");
  toggle.focus();
  await userEvent.keyboard(" ");
  expect(toggle).not.toBeChecked();
  expect(summary().getByText("Disabled")).toBeInTheDocument();
  expect(flow()).toHaveAttribute("data-action", "Incomplete");
  expect(
    summary().getByText(/Disabled rules do not participate/),
  ).toBeVisible();
  expect(screen.getByRole("radio", { name: "Deny" })).toBeChecked();
  await userEvent.keyboard(" ");
  expect(toggle).toBeChecked();
  expect(summary().getByText("Enabled")).toBeInTheDocument();
  expect(flow()).toHaveAttribute("data-action", "Deny");
});

it("submits mandatory provider values and the disabled state from the header", async () => {
  api.mockResolvedValue({});
  render(
    <NetworkRuleDialog
      mode="create"
      catalog={catalog}
      initial={initial}
      onClose={() => {}}
      onSaved={() => {}}
    />,
  );
  purpose("Secret provider");
  fireEvent.click(screen.getByRole("switch", { name: "Rule status" }));
  fireEvent.change(screen.getByLabelText("Justification"), {
    target: { value: "Prepare the disabled provider rule" },
  });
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

it("clears Agent when a health protocol makes it unavailable, preserving destination and port", () => {
  render(
    <NetworkRuleDialog
      mode="create"
      catalog={catalog}
      initial={initial}
      onClose={() => {}}
      onSaved={() => {}}
    />,
  );
  fireEvent.change(screen.getByLabelText("Protocol"), {
    target: { value: "https" },
  });
  expect(screen.getByLabelText("Execution source")).toHaveValue("");
  expect(
    within(screen.getByLabelText("Execution source")).queryByRole("option", {
      name: "Agent",
    }),
  ).toBeNull();
  expect(flow()).toHaveTextContent("Executor");
  expect(screen.getByLabelText("Address")).toHaveValue(initial.destination);
  expect(screen.getByLabelText("Ports")).toHaveValue(initial.ports);
});

it("initializes a saved provider as disabled and resets transient choices on reopening", () => {
  const props = {
    mode: "edit" as const,
    catalog,
    onClose: () => {},
    onSaved: () => {},
  };
  const mounted = render(
    <NetworkRuleDialog
      {...props}
      initial={{
        ...initial,
        protocol: "secret-provider-https",
        executionSource: "Core",
        serviceId: "*",
        enabled: false,
      }}
    />,
  );
  expect(screen.getByRole("switch", { name: "Rule status" })).not.toBeChecked();
  expect(summary().getByText("Disabled")).toBeInTheDocument();
  purpose("Health check");
  expect(screen.getByLabelText("Execution source")).toHaveValue("");
  fireEvent.change(screen.getByLabelText("Protocol"), {
    target: { value: "tcp" },
  });
  fireEvent.change(screen.getByLabelText("Execution source"), {
    target: { value: "Agent" },
  });
  mounted.unmount();
  render(
    <NetworkRuleDialog
      {...props}
      initial={{
        ...initial,
        protocol: "https",
        executionSource: "Core",
        serviceId: "*",
        enabled: true,
      }}
    />,
  );
  expect(screen.getByLabelText("Execution source")).toHaveValue("Core");
  expect(screen.getByRole("switch", { name: "Rule status" })).toBeChecked();
  purpose("Secret provider");
  purpose("Health check");
  expect(screen.getByLabelText("Execution source")).toHaveValue("Core");
  expect(screen.getByLabelText("Protocol")).toHaveValue("https");
});

it("retains a saved justification while editing", () => {
  render(<NetworkRuleDialog mode="edit" catalog={catalog} initial={{...initial, justification:"Retained operational context"}} onClose={()=>{}} onSaved={()=>{}} />);
  expect(screen.getByLabelText("Justification")).toHaveValue("Retained operational context");
});
