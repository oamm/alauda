import {
  render,
  screen,
  fireEvent,
  within,
  waitFor,
} from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import { restRequest } from "../api";
import { SecretGroups } from "./SecretGroups";
vi.mock("../api", async (original) => ({
  ...(await original<typeof import("../api")>()),
  restRequest: vi.fn(),
}));
const read = vi.mocked(restRequest);
const provider = {
  id: "p",
  name: "Infisical",
  enabled: true,
  environmentMappings: [
    { environmentId: "development", providerEnvironment: "dev" },
  ],
};
beforeEach(() => {
  read.mockReset();
  read.mockImplementation(async (path) =>
    path.endsWith("/secret-providers") ? { items: [provider] } : { items: [] },
  );
});
it("creates consumer-independent definitions and tests an unsaved group without losing input", async () => {
  render(<SecretGroups />);
  fireEvent.click(screen.getByRole("button", { name: "Create group" }));
  const dialog = within(
    screen.getByRole("dialog", { name: "Create secret group" }),
  );
  expect(dialog.getByRole("switch", { name: "Group enabled" })).toBeChecked();
  expect(dialog.queryByLabelText("Service")).not.toBeInTheDocument();
  fireEvent.change(dialog.getByLabelText("Group name"), {
    target: { value: "Redis credentials" },
  });
  await waitFor(() =>
    expect(
      dialog.getByLabelText("Secret provider").querySelectorAll("option"),
    ).toHaveLength(2),
  );
  fireEvent.change(dialog.getByLabelText("Secret provider"), {
    target: { value: "p" },
  });
  fireEvent.change(dialog.getByLabelText("Alias 1"), {
    target: { value: "password" },
  });
  fireEvent.change(dialog.getByLabelText("Secret path 1"), {
    target: { value: "/redis" },
  });
  fireEvent.change(dialog.getByLabelText("Secret key 1"), {
    target: { value: "PASSWORD" },
  });
  read.mockImplementation(async (path, request) => {
    if (path.endsWith("/secret-groups/test"))
      return {
        items: [
          {
            id: "draft:0",
            alias: "password",
            status: "Retrieved",
            preview: "••••••••",
          },
        ],
      };
    return request?.method
      ? { ...JSON.parse(String(request.body)), id: "g", revision: 1 }
      : { items: [] };
  });
  fireEvent.click(dialog.getByRole("button", { name: "Test secrets" }));
  const test = within(
    await screen.findByRole("dialog", { name: "Test secret group" }),
  );
  fireEvent.click(test.getByRole("button", { name: "Test secrets" }));
  expect(await test.findByText("1 of 1 secrets retrieved")).toBeVisible();
  expect(test.getByText("••••••••")).toBeVisible();
  const call = read.mock.calls.find(([path]) =>
    path.endsWith("/secret-groups/test"),
  );
  const input = JSON.parse(String(call?.[1]?.body));
  expect(input.group.references[0]).not.toHaveProperty("destination");
  expect(
    read.mock.calls.some(
      ([path]) =>
        path.endsWith("/secret-groups") && call?.[1]?.method === "PUT",
    ),
  ).toBe(false);
  fireEvent.click(test.getByRole("button", { name: "Close" }));
  expect(dialog.getByLabelText("Secret key 1")).toHaveValue("PASSWORD");
  fireEvent.click(dialog.getByRole("button", { name: "Create group" }));
  await waitFor(() =>
    expect(
      read.mock.calls.some(
        ([path, init]) =>
          path.endsWith("/secret-groups") && init?.method === "POST",
      ),
    ).toBe(true),
  );
});
it("keeps duplicate alias validation outside the scrolling form", async () => {
  render(<SecretGroups />);
  fireEvent.click(screen.getByRole("button", { name: "Create group" }));
  const d = within(screen.getByRole("dialog", { name: "Create secret group" }));
  fireEvent.change(d.getByLabelText("Group name"), {
    target: { value: "API" },
  });
  await waitFor(() =>
    expect(
      d.getByLabelText("Secret provider").querySelectorAll("option"),
    ).toHaveLength(2),
  );
  fireEvent.change(d.getByLabelText("Secret provider"), {
    target: { value: "p" },
  });
  fireEvent.click(d.getByRole("button", { name: "Add secret" }));
  for (const i of [1, 2]) {
    fireEvent.change(d.getByLabelText("Alias " + i), {
      target: { value: "token" },
    });
    fireEvent.change(d.getByLabelText("Secret key " + i), {
      target: { value: "TOKEN" },
    });
  }
  const warning = await d.findByText(
    "Aliases must be unique within this group.",
  );
  expect(warning.closest(".alauda-dialog-feedback")).not.toBeNull();
  expect(d.getByRole("button", { name: "Create group" })).toBeDisabled();
});
