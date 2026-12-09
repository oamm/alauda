import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import { restRequest } from "../api";
import { WorkspaceShell } from "../test/WorkspaceShell";
import { SecretGroups } from "./SecretGroups";

vi.mock("../api", async (original) => ({
  ...(await original<typeof import("../api")>()),
  restRequest: vi.fn(),
}));
const read = vi.mocked(restRequest);
beforeEach(() => {
  read.mockReset();
  read.mockImplementation(async (path, request) => {
    if (request?.method === "POST") {
      return { ...JSON.parse(String(request.body)), id: path.endsWith("/secret-references") ? "saved-secret" : "saved-group", reusable: true, revision: 1 };
    }
    return { items: [], nextPageToken: "" };
  });
});

it("creates a local secret independently and restores the unsaved group mapping", async () => {
  render(<WorkspaceShell view="settings"><SecretGroups /></WorkspaceShell>);
  fireEvent.click(await screen.findByRole("button", { name: "Create group" }));
  const group = () => within(screen.getByRole("dialog", { name: "Create group" }));
  fireEvent.change(group().getByLabelText("Name"), { target: { value: "Redis credentials" } });
  fireEvent.click(group().getByRole("button", { name: "Add mapping" }));
  fireEvent.change(group().getByLabelText("Alias 1"), { target: { value: "password" } });
  fireEvent.click(group().getByRole("button", { name: "Create secret" }));
  const editor = within(await screen.findByRole("dialog", { name: "Create secret" }));
  expect(screen.getAllByRole("dialog")).toHaveLength(1);
  expect(editor.queryByLabelText("Secret provider")).not.toBeInTheDocument();
  fireEvent.change(editor.getByLabelText("Name"), { target: { value: "Redis password" } });
  fireEvent.change(editor.getByLabelText("Secret value"), { target: { value: "synthetic-fixture-value" } });
  fireEvent.click(editor.getByRole("button", { name: "Create secret" }));
  await screen.findByRole("dialog", { name: "Create group" });
  expect(group().getByLabelText("Name")).toHaveValue("Redis credentials");
  expect(group().getByLabelText("Alias 1")).toHaveValue("password");
  fireEvent.click(group().getByRole("button", { name: "Create group" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  const writes = read.mock.calls.filter(([, request]) => request?.method === "POST");
  expect(writes.map(([path]) => path.split("/").pop())).toEqual(["secret-references", "secret-groups"]);
  expect(JSON.parse(String(writes[1][1]?.body)).references).toEqual([{ id: "saved-secret", alias: "password" }]);
});
