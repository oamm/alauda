import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { APIError, requestTLSActivation } from "../api";
import { ServerTLSActivationControl, ServerTLSActivationProvider } from "./ServerTLSActivation";

vi.mock("../api", async (original) => ({
  ...(await original<typeof import("../api")>()),
  requestTLSActivation: vi.fn(),
}));

const request = vi.mocked(requestTLSActivation);
const fingerprint = "1".repeat(64);
const id = "86bf6951-1bef-4cab-8abd-731acd777fb1";

function response(state?: string, canConfirm = false) {
  const serverTime = Date.now();
  return {
    serverTime, timeoutSeconds: 180, canPrepare: !state, canUpload: false,
    canActivate: state === "prepared", canConfirm, canRollback: Boolean(state),
    transaction: state ? {
      id, state, previousFingerprint: fingerprint, candidateFingerprint: "2".repeat(64),
      preparedUntil: serverTime + 180000,
      ...(state !== "prepared" && { deadline: serverTime + 150000, verifiedAt: serverTime }),
    } : null,
  };
}

afterEach(() => {
  cleanup();
  sessionStorage.clear();
  request.mockReset();
});

it("renders preparation before activation and reconciles a lost response without replaying the mutation", async () => {
  let networkAvailable = true;
  let current = response();
  request.mockImplementation(async (path) => {
    if (path === "/prepare") return current = response("prepared");
    if (path === `/${id}/activate`) {
      current = response("awaiting_confirmation", true);
      networkAvailable = false;
      throw new TypeError("connection dropped");
    }
    if (!networkAvailable) throw new TypeError("offline");
    return current;
  });
  render(<ServerTLSActivationProvider><ServerTLSActivationControl onCompleted={vi.fn()} /></ServerTLSActivationProvider>);
  fireEvent.click(await screen.findByRole("button", { name: "Prepare certificate change" }));
  const modal = within(screen.getByRole("dialog"));
  fireEvent.click(modal.getByRole("button", { name: "Prepare certificate" }));
  const activate = await modal.findByRole("button", { name: "Activate certificate" });
  expect(request.mock.calls.some(([path]) => path.endsWith("/activate"))).toBe(false);
  fireEvent.click(activate);
  await modal.findByText("Connection interrupted");
  expect(modal.getByText(/Estimated \d+s remaining/)).toBeVisible();
  expect(modal.getByRole("button", { name: "Revert changes" })).toBeDisabled();
  expect(modal.queryByRole("button", { name: "Confirm changes" })).toBeNull();
  expect(sessionStorage.getItem("alauda.tls.activation")).toContain(id);
  networkAvailable = true;
  await modal.findByText("Awaiting confirmation", {}, { timeout: 6000 });
  expect(modal.getByRole("button", { name: "Confirm changes" })).toBeEnabled();
  expect(request.mock.calls.filter(([path]) => path.endsWith("/activate"))).toHaveLength(1);
});

it("keeps a restored modal visible when the session is unauthorized", async () => {
  const cached = response("awaiting_confirmation", true);
  sessionStorage.setItem("alauda.tls.activation", JSON.stringify({ transaction: cached.transaction, offset: 0 }));
  request.mockRejectedValue(new APIError("Authentication required", 401));
  render(<ServerTLSActivationProvider><main>Sign in</main></ServerTLSActivationProvider>);
  const modal = within(screen.getByRole("dialog"));
  await modal.findByText("Sign-in required");
  expect(modal.getByRole("button", { name: "Confirm changes" })).toBeDisabled();
  expect(modal.getByRole("button", { name: "Revert changes" })).toBeDisabled();
  await waitFor(() => expect(request).toHaveBeenCalled());
});
