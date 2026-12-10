import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { restRequest } from "../api";
import { ExecutionQueue, executionRequestsURL } from "./ExecutionQueue";

vi.mock("../api", async (load) => ({
  ...await load<typeof import("../api")>(),
  restRequest: vi.fn(),
}));

it("filters requests and cancels a pending request while keeping the outcome separate", async () => {
  const request = {
    id: "request-id", agentId: "runner", environmentId: "dev", healthCheckId: "monitor-id", operation: "HealthCheck",
    resourceName: "Sentinel HTTP", status: "Pending", requestedBy: "Operator", requiredRevision: "rev-42",
    createdAtMs: 1700000000000, expiresAtMs: 1700000300000, attemptCount: 0,
  };
  vi.mocked(restRequest).mockImplementation(async (url) => {
    if (url.endsWith("/cancel")) {
      request.status = "Cancelled";
      return undefined;
    }
    if (url.startsWith(executionRequestsURL + "?")) return { items: [request], counts: { [request.status]: 1 }, nextPageToken: "" };
    if (url === executionRequestsURL + "/" + request.id) return { ...request };
    return { agents: [{ id: "runner", name: "Lynx" }] };
  });
  render(<ExecutionQueue environments={[]} />);
  fireEvent.click(await screen.findByRole("button", { name: "Pending 1" }));
  await waitFor(() => expect(restRequest).toHaveBeenCalledWith(expect.stringContaining("status=Pending"), expect.anything()));
  fireEvent.click(await screen.findByRole("button", { name: "View request" }));
  const detail = await screen.findByRole("dialog", { name: "Execution request" });
  expect(await within(detail).findByText("rev-42")).toBeVisible();
  expect(within(detail).getAllByText("Not executed").length).toBeGreaterThan(0);
  fireEvent.click(within(detail).getByRole("button", { name: "Cancel request" }));
  expect(await within(detail).findByText("Cancelled")).toBeVisible();
  expect(within(detail).queryByRole("button", { name: "Cancel request" })).not.toBeInTheDocument();
});
