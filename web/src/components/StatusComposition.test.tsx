import userEvent from "@testing-library/user-event";
import {
  render,
  screen,
  fireEvent,
  within,
  waitFor,
} from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import { restRequest } from "../api";
import { PolicyAccess } from "./NetworkSecurity";
import {
  StatusCompositionFields,
  type StatusSettings,
} from "./StatusComposition";
vi.mock("../api", async (original) => ({
  ...(await original<typeof import("../api")>()),
  restRequest: vi.fn(),
}));
const read = vi.mocked(restRequest);
const initial: StatusSettings = {
  enabled: false,
  title: "Service status",
  description: "",
  days: 30,
  groupByCategory: true,
  revision: 1,
  groups: [
    { id: "g1", name: "Infrastructure", components: [] },
    { id: "g2", name: "Applications", components: [] },
  ],
  publishedEnvironments: [],
};
const check = {
  id: "c",
  name: "Redis readiness",
  serviceId: "s",
  serviceName: "Redis",
  environmentId: "e",
  environmentName: "Development",
  categoryId: "cache",
  category: "Cache",
  publicApproved: false,
};
beforeEach(() => {
  read.mockReset();
  read.mockImplementation(async (path, init) =>
    path.endsWith("/catalog")
      ? { items: [check] }
      : { ...JSON.parse(String(init?.body ?? "{}")), revision: 2 },
  );
});

it("keeps separate publication and internal selections for the same service name in different environments", async () => {
  const staging = {
    ...check,
    id: "staging-check",
    environmentId: "staging",
    environmentName: "Staging",
    publicApproved: true,
  };
  const development = { ...check, publicApproved: true };
  const configured: StatusSettings = {
    ...initial,
    enabled: true,
    publishedEnvironments: [
      { id: "e", label: "dev" },
      { id: "staging", label: "stage" },
    ],
    groups: [
      {
        id: "core",
        name: "Core",
        components: [development, staging].map((c) => ({
          id: c.id + "-component",
          serviceId: c.serviceId,
          environmentId: c.environmentId,
          displayName: "Redis",
          checkIds: [c.id],
          visibility: "public",
        })),
      },
    ],
  };
  read.mockImplementation(async (path, init) =>
    path.endsWith("/catalog")
      ? { items: [development, staging] }
      : { ...JSON.parse(String(init?.body)), revision: 2 },
  );
  render(
    <PolicyAccess.Provider
      value={{
        services: [],
        environments: [
          { id: "e", key: "development", name: "Development", enabled: true },
          { id: "staging", key: "staging", name: "Staging", enabled: true },
        ],
      }}
    >
      <StatusCompositionFields initial={configured} />
    </PolicyAccess.Provider>,
  );
  fireEvent.click(
    await screen.findByRole("checkbox", {
      name: "Include Redis in Development internally",
    }),
  );
  expect(
    screen.getByRole("checkbox", { name: "Publish Redis in Development" }),
  ).toBeChecked();
  expect(
    screen.getByRole("checkbox", {
      name: "Include Redis in Staging internally",
    }),
  ).toBeChecked();
  fireEvent.click(screen.getByRole("checkbox", { name: "Approve Staging" }));
  expect(
    screen.getByRole("checkbox", { name: "Publish Redis in Staging" }),
  ).not.toBeChecked();
  expect(
    screen.getByRole("checkbox", { name: "Publish Redis in Staging" }),
  ).toBeDisabled();
  fireEvent.click(screen.getByRole("button", { name: "Save configuration" }));
  await screen.findByText("Status page configuration saved.");
  const request = read.mock.calls.find(
    ([, init]) => init?.method === "PUT",
  )?.[1];
  const components = JSON.parse(String(request?.body)).groups[0].components;
  expect(components).toMatchObject([
    { environmentId: "e", visibility: "public", internal: false },
    { environmentId: "staging", visibility: "internal" },
  ]);
});
it("adds selected checks internally, moves components with accessible controls and saves one atomic layout", async () => {
  render(<StatusCompositionFields initial={initial} />);
  fireEvent.click(
    await screen.findByRole("button", { name: "Add Redis Development" }),
  );
  const d = within(
    screen.getByRole("dialog", { name: "Configure status component" }),
  );
  expect(d.getByLabelText("Visibility")).toHaveValue("internal");
  expect(d.getByRole("button", { name: "Apply" })).toBeDisabled();
  fireEvent.click(d.getByRole("checkbox"));
  fireEvent.click(d.getByRole("button", { name: "Apply" }));
  fireEvent.change(screen.getByLabelText("Move Redis to group"), {
    target: { value: "g2" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Save configuration" }));
  await screen.findByText("Status page configuration saved.");
  const put = read.mock.calls.find(([, init]) => init?.method === "PUT");
  const body = JSON.parse(String(put?.[1]?.body));
  expect(body.groups[0].components).toHaveLength(0);
  expect(body.groups[1].components[0]).toMatchObject({
    serviceId: "s",
    environmentId: "e",
    checkIds: ["c"],
    visibility: "internal",
  });
  expect(body.publishedEnvironments).toEqual([]);
});
it("supports catalog drag/drop without silently publishing a component", async () => {
  render(<StatusCompositionFields initial={initial} />);
  const add = await screen.findByRole("button", {
    name: "Add Redis Development",
  });
  const catalog = add.closest(".catalog-component")!;
  const group = screen
    .getByLabelText("Group name 2")
    .closest(".presentation-group")!;
  const dataTransfer = { setData: vi.fn(), effectAllowed: "" };
  fireEvent.dragStart(catalog, { dataTransfer });
  fireEvent.dragOver(group, { dataTransfer });
  fireEvent.drop(group, { dataTransfer });
  const d = within(
    await screen.findByRole("dialog", { name: "Configure status component" }),
  );
  expect(d.getByLabelText("Presentation group")).toHaveValue("g2");
  expect(d.getByLabelText("Visibility")).toHaveValue("internal");
  fireEvent.click(d.getByRole("checkbox"));
  fireEvent.change(d.getByLabelText("Visibility"), {
    target: { value: "public" },
  });
  expect(
    await d.findByText(
      "Approve the environment and every selected check before publication.",
    ),
  ).toBeVisible();
  expect(d.getByRole("button", { name: "Apply" })).toBeDisabled();
  expect(read.mock.calls.some(([, init]) => init?.method === "PUT")).toBe(
    false,
  );
});
it("removing a presentation group never calls registry deletion APIs", async () => {
  render(<StatusCompositionFields initial={initial} />);
  await userEvent.click(
    screen.getByRole("button", { name: "Actions for group Infrastructure" }),
  );
  await userEvent.click(
    await screen.findByRole("menuitem", { name: "Remove group" }),
  );
  const d = within(
    await screen.findByRole("dialog", { name: "Remove presentation group" }),
  );
  fireEvent.click(d.getByRole("button", { name: "Remove group" }));
  expect(screen.queryByLabelText("Group name 2")).not.toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Save configuration" }));
  await waitFor(() =>
    expect(read.mock.calls.some(([, init]) => init?.method === "PUT")).toBe(
      true,
    ),
  );
  expect(read.mock.calls.some(([, init]) => init?.method === "DELETE")).toBe(
    false,
  );
});

it("stages per-check publication approvals until the single atomic Save", async () => {
  const configured = {
    ...initial,
    publishedEnvironments: [{ id: "e", label: "" }],
  };
  read.mockImplementation(async (path, init) => {
    if (path.endsWith("/catalog")) return { items: [check] };
    if (path.includes("/checks/"))
      return {
        revision: 7,
        checkRevision: "configuration",
        visibility: "hidden",
      };
    return {
      ...JSON.parse(String(init?.body ?? "{}")),
      revision: 2,
      checkApprovals: undefined,
    };
  });
  render(<StatusCompositionFields initial={configured} />);
  fireEvent.click(
    await screen.findByRole("button", { name: "Add Redis Development" }),
  );
  const d = within(
    screen.getByRole("dialog", { name: "Configure status component" }),
  );
  fireEvent.click(d.getByRole("checkbox"));
  fireEvent.change(d.getByLabelText("Visibility"), {
    target: { value: "public" },
  });
  fireEvent.click(
    d.getByRole("button", {
      name: "Approve selected checks for public exposure",
    }),
  );
  await waitFor(() =>
    expect(d.getByRole("button", { name: "Apply" })).not.toBeDisabled(),
  );
  expect(read.mock.calls.some(([, init]) => init?.method === "PUT")).toBe(
    false,
  );
  fireEvent.click(d.getByRole("button", { name: "Apply" }));
  fireEvent.click(screen.getByRole("button", { name: "Save configuration" }));
  await screen.findByText("Status page configuration saved.");
  const writes = read.mock.calls.filter(([, init]) => init?.method === "PUT");
  expect(writes).toHaveLength(1);
  const body = JSON.parse(String(writes[0][1]?.body));
  expect(body.checkApprovals).toEqual([
    {
      id: "c",
      revision: 7,
      checkRevision: "configuration",
      displayName: "Redis",
    },
  ]);
});
