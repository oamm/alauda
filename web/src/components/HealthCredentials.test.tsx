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

it("maps stable references within one group and clears incompatible mappings after group changes", async () => {
  const groupChoice = {
    ...choice,
    groupId: "g1",
    groupName: "Redis credentials",
  };
  read.mockResolvedValue({
    items: [
      groupChoice,
      { ...groupChoice, id: "username", role: "username" },
      {
        ...groupChoice,
        id: "other",
        groupId: "g2",
        groupName: "Other credentials",
      },
    ],
  });
  const { result } = renderHook(() =>
    useCheckCredentials("", { instanceId: "a" }, true, false),
  );
  await waitFor(() => expect(result.current.loading).toBe(false));
  act(() => result.current.selectGroup("g1"));
  act(() => result.current.set("credential", "key"));
  expect(result.current.valid).toBe(true); // Redis password-only is supported.
  act(() => result.current.set("username", "username"));
  expect(result.current.selection.usernameId).toBe("username");
  act(() => result.current.selectGroup("g2"));
  expect(result.current.selection.credentialId).toBe("");
  expect(result.current.selection.usernameId).toBe("");
  expect(result.current.valid).toBe(false);
  act(() => result.current.set("credential", "other"));
  expect(result.current.users).toHaveLength(0);
});

it("keeps an eligible group and credential across protocols and drops a hidden username", async () => {
  read.mockImplementation(async (_, init) => {
    const type = JSON.parse(String(init?.body)).type;
    const credential = {
      ...choice,
      groupId: "g",
      groupName: "Shared",
      operation: type === "https" ? "HttpsBearer" : "RedisPing",
    };
    return {
      items:
        type === "https"
          ? [credential]
          : [credential, { ...credential, id: "user", role: "username" }],
    };
  });
  const { result, rerender } = renderHook(
    ({ type }) => useCheckCredentials("", { type }, true, false),
    { initialProps: { type: "redis" } },
  );
  await waitFor(() => expect(result.current.loading).toBe(false));
  act(() => result.current.selectGroup("g"));
  act(() => result.current.set("credential", "key"));
  act(() => result.current.set("username", "user"));
  rerender({ type: "https" });
  await waitFor(() => expect(result.current.loading).toBe(false));
  await waitFor(() => expect(result.current.selection.usernameId).toBe(""));
  expect(result.current.groupId).toBe("g");
  expect(result.current.selection.credentialId).toBe("key");
  expect(result.current.valid).toBe(true);
});

it("exposes a choice API failure independently of an empty result", async () => {
  read.mockRejectedValue(new Error("Environment mapping request failed"));
  const { result } = renderHook(() => useCheckCredentials("", {}, true, false));
  await waitFor(() => expect(result.current.loading).toBe(false));
  expect(result.current.error).toContain("Environment mapping request failed");
  expect(result.current.valid).toBe(false);
});

it.each([
  [0, 0, "No secret groups configured"],
  [1, 0, "No enabled group references"],
  [1, 2, "No eligible enabled references"],
])(
  "explains empty eligibility for %s groups and %s references",
  async (groupCount, enabledReferenceCount, message) => {
    read.mockResolvedValue({ items: [], groupCount, enabledReferenceCount });
    const { result } = renderHook(() =>
      useCheckCredentials("", {}, true, false),
    );
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(result.current.emptyMessage).toContain(message);
    expect(result.current.error).toBeUndefined();
  },
);
