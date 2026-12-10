import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import { restRequest } from "../api";
import { HTTPAPISettings } from "./HTTPAPISettings";
vi.mock("../api", async (original) => ({
  ...(await original<typeof import("../api")>()),
  restRequest: vi.fn(),
}));
const request = vi.mocked(restRequest);
const base = {
  revision: 1,
  allowHttp: false,
  allowedHttpNetworks: ["192.168.0.0/24"],
  sourceNetworkMode: "private-only",
  sourceNetworks: [{ cidr: "192.168.0.0/24", classification: "Private IPv4" }],
  listener: { available: true, address: "0.0.0.0:9701" },
  https: true,
  primaryMode: "auto",
  primaryAddress: "0.0.0.0:9700",
  source: "Application settings",
  canEdit: true,
  status: "Denied",
};
beforeEach(() => request.mockReset());
it("keeps saved policy distinct from proposed HTTP expansion and requires confirmation", async () => {
  request.mockImplementation(async (_path, init) => {
    if (init?.method === "PUT")
      return { ...base, revision: 2, allowHttp: true, status: "Restricted" };
    return base;
  });
  render(<HTTPAPISettings />);
  const toggle = await screen.findByRole("switch", {
    name: "Allow API over HTTP",
  });
  fireEvent.click(toggle);
  const effective = screen.getByRole("complementary", {
    name: "Effective transport policy",
  });
  expect(within(effective).getByText("Denied")).toBeVisible();
  const save = screen.getByRole("button", { name: "Save & Apply" });
  expect(save).toBeDisabled();
  fireEvent.click(screen.getByRole("checkbox", { name: /I confirm enabling/ }));
  fireEvent.click(save);
  await screen.findByText("Policy applied");
  expect(within(effective).getByText("Restricted")).toBeVisible();
  const put = request.mock.calls.find(([, init]) => init?.method === "PUT");
  expect(JSON.parse(put![1]!.body as string)).toEqual({
    revision: 1,
    allowHttp: true,
    allowedHttpNetworks: base.allowedHttpNetworks,
    sourceNetworkMode: "private-only",
    confirmed: true,
  });
  expect(screen.getByRole("button", { name: "Save & Apply" })).toBeDisabled();
});
it("validates networks on the server, preserves failed submissions, and keeps configured networks when disabled", async () => {
  let fail = false;
  request.mockImplementation(async (path, init) => {
    if (String(path).endsWith("/validate")) {
      const input = JSON.parse(init!.body as string);
      if (input.allowedHttpNetworks.includes("8.8.8.8"))
        throw Error("Only private source networks are supported.");
      return {
        sourceNetworks: [
          ...base.sourceNetworks,
          { cidr: "10.0.0.2/32", classification: "Private IPv4" },
        ],
      };
    }
    if (init?.method === "PUT") {
      if (fail) throw Error("The configuration changed. Reload and try again.");
      return base;
    }
    return base;
  });
  render(<HTTPAPISettings />);
  const input = await screen.findByLabelText("Network / Address");
  fireEvent.change(input, { target: { value: "8.8.8.8" } });
  fireEvent.click(screen.getByRole("button", { name: "Add network" }));
  await screen.findAllByText(/Only private source networks/);
  expect(input).toHaveValue("8.8.8.8");
  expect(screen.getByRole("button", { name: "Save & Apply" })).toBeDisabled();
  fireEvent.change(input, { target: { value: "10.0.0.2" } });
  fireEvent.click(screen.getByRole("button", { name: "Add network" }));
  await screen.findByText("10.0.0.2/32");
  expect(input).toHaveValue("");
  expect(screen.getByText(/preserved and inactive/)).toBeVisible();
  fail = true;
  fireEvent.click(screen.getByRole("button", { name: "Save & Apply" }));
  await screen.findByText("HTTP policy could not be applied");
  expect(screen.getByText("10.0.0.2/32")).toBeVisible();
  expect(screen.getByRole("button", { name: "Save & Apply" })).toBeEnabled();
});
it("confirms a shared source opt-in and keeps shared entries available for explicit removal", async () => {
  const shared = { cidr: "100.107.180.164/32", classification: "Shared IPv4" };
  let stored = base;
  request.mockImplementation(async (path, init) => {
    if (String(path).endsWith("/validate")) {
      const input = JSON.parse(init!.body as string);
      if (input.sourceNetworkMode !== "private-and-shared")
        throw Error("Select Private and shared networks.");
      return { sourceNetworks: [...base.sourceNetworks, shared] };
    }
    if (init?.method === "PUT") {
      const input = JSON.parse(init.body as string);
      stored = {
        ...base,
        ...input,
        revision: stored.revision + 1,
        sourceNetworks: input.allowedHttpNetworks.includes(shared.cidr)
          ? [...base.sourceNetworks, shared]
          : base.sourceNetworks,
      };
    }
    return stored;
  });
  render(<HTTPAPISettings />);
  const mode = await screen.findByLabelText("Source network mode");
  const input = screen.getByLabelText("Network / Address");
  const save = screen.getByRole("button", { name: "Save & Apply" });
  fireEvent.change(input, { target: { value: "100.107.180.164" } });
  fireEvent.click(screen.getByRole("button", { name: "Add network" }));
  await screen.findAllByText("Select Private and shared networks.");
  fireEvent.change(mode, { target: { value: "private-and-shared" } });
  fireEvent.click(screen.getByRole("button", { name: "Add network" }));
  expect(await screen.findByText(shared.cidr)).toBeVisible();
  expect(screen.getByText(shared.classification)).toBeVisible();
  expect(save).toBeDisabled();
  fireEvent.click(
    screen.getByRole("checkbox", { name: /I confirm enabling shared/ }),
  );
  fireEvent.click(save);
  await screen.findByText("Policy applied");
  fireEvent.change(mode, { target: { value: "private-only" } });
  expect(
    screen.getByText(/Remove shared IPv4 networks before saving/),
  ).toBeVisible();
  expect(screen.getByText(shared.cidr)).toBeVisible();
  expect(save).toBeDisabled();
  fireEvent.click(
    screen.getByRole("button", { name: "Remove " + shared.cidr }),
  );
  expect(save).toBeEnabled();
});
it("reports unavailable infrastructure and allows disabling an already enabled policy", async () => {
  request.mockResolvedValue({
    ...base,
    allowHttp: true,
    listener: { available: false, limitation: "Configure server.httpPort." },
  });
  render(<HTTPAPISettings />);
  const toggle = await screen.findByRole("switch", {
    name: "Allow API over HTTP",
  });
  expect(toggle).toBeEnabled();
  expect(screen.getByText("Configure server.httpPort.")).toBeVisible();
  fireEvent.click(toggle);
  expect(screen.getByRole("button", { name: "Save & Apply" })).toBeEnabled();
  fireEvent.click(
    screen.getByRole("button", { name: "Remove 192.168.0.0/24" }),
  );
  await waitFor(() =>
    expect(
      screen.getByText(
        "No source networks are authorized. All HTTP API requests will be denied.",
      ),
    ).toBeVisible(),
  );
});
