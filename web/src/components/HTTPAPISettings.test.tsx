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
      return { allowedHttpNetworks: ["192.168.0.0/24", "10.0.0.2/32"] };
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
