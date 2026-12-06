import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import { restRequest } from "../api";
import { useCheckCredentials } from "./HealthCredentials";

vi.mock("../api", async (original) => ({
  ...(await original<typeof import("../api")>()),
  restRequest: vi.fn(),
}));

const read = vi.mocked(restRequest);
const binding = {
  credentialId: "key",
  credentialRevision: "approved",
  revision: "saved",
};
const choice = {
  id: "key",
  revision: "approved",
  name: "Monitor",
  role: "credential",
  operation: "RedisPing",
  destination: {},
};
beforeEach(() => {
  read.mockReset();
});

it("invalidates choices after a target change and retains the explicit selection", async () => {
  read.mockImplementation(async (_, init) => ({
    items: JSON.parse(String(init?.body)).instanceId === "a" ? [choice] : [],
  }));
  const { result, rerender } = renderHook(
    ({ instanceId }) => useCheckCredentials("", { instanceId }, true, false),
    { initialProps: { instanceId: "a" } },
  );
  await waitFor(() => expect(result.current.choices).toHaveLength(1));
  act(() => result.current.set("credential", "key"));
  expect(result.current.dirty).toBe(true);
  expect(result.current.valid).toBe(true);
  rerender({ instanceId: "b" });
  expect(result.current.valid).toBe(false);
  await waitFor(() => expect(result.current.loading).toBe(false));
  expect(result.current.selection.credentialId).toBe("key");
});

it("rejects a concurrent binding replacement when removing authentication", async () => {
  read.mockResolvedValueOnce({
    binding: {
      ...binding,
      checkId: "internal",
      configurationRevision: "saved-configuration",
    },
  });
  const { result } = renderHook(() =>
    useCheckCredentials("check", {}, false, true),
  );
  await waitFor(() =>
    expect(result.current.selection.credentialId).toBe("key"),
  );
  expect(result.current.selection).not.toHaveProperty("checkId");
  read.mockResolvedValueOnce({
    binding: { ...binding, revision: "another-admin" },
  });
  await expect(result.current.persist("check", "None", true)).rejects.toThrow(
    "binding changed",
  );
  expect(read.mock.calls.some(([, init]) => init?.method === "DELETE")).toBe(
    false,
  );
});

it("leaves the provider untouched for a new credentialless check", async () => {
  const { result } = renderHook(() =>
    useCheckCredentials("", {}, false, false),
  );
  await result.current.persist("check", "None", false);
  expect(read).not.toHaveBeenCalled();
});
