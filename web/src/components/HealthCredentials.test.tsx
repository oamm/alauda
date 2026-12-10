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

it("isolates group choices and suggests exact aliases with stable mapping IDs", async () => {
  const groupChoice = { ...choice, name: "password", groupId: "g1", groupName: "Redis credentials", mappingId: "mapping-1" };
  read.mockResolvedValue({ items: [
    groupChoice,
    { ...groupChoice, id: "username", name: "username", role: "username", mappingId: "mapping-2" },
    { ...choice, id: "independent" },
    { ...groupChoice, id: "other", groupId: "g2", groupName: "Other credentials" },
  ] });
  const { result } = renderHook(() => useCheckCredentials("", { instanceId: "a" }, true, false));
  await waitFor(() => expect(result.current.loading).toBe(false));
  expect(result.current.passwordChoices.map(({ id }) => id)).toEqual(["independent"]);
  act(() => result.current.chooseSource("group"));
  act(() => result.current.chooseGroup("g1"));
  expect(result.current.selection.credentialMappingId).toBe("mapping-1");
  expect(result.current.selection.usernameMappingId).toBe("mapping-2");
  expect(result.current.valid).toBe(true);
  expect(result.current.passwordChoices.map(({ id }) => id)).toEqual(["key"]);
  act(() => result.current.chooseSource("registered"));
  expect(result.current.selection.credentialId).toBe("");
  expect(result.current.selection.usernameId).toBe("");
  expect(result.current.passwordChoices.map(({ id }) => id)).toEqual(["independent"]);
});

it("retains the selection for review when the username becomes incompatible", async () => {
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
  act(() => result.current.chooseSource("group"));
  act(() => result.current.chooseGroup("g"));
  act(() => result.current.set("credential", "key", "g"));
  act(() => result.current.set("username", "user", "g"));
  rerender({ type: "https" });
  await waitFor(() => expect(result.current.loading).toBe(false));
  expect(result.current.selection.usernameId).toBe("user");
  expect(result.current.valid).toBe(false);
  act(() => result.current.set("username", ""));
  expect(result.current.selection.groupId).toBe("g");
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

it("represents an empty eligible-secret list without an API failure", async () => {
  read.mockResolvedValue({ items: [] });
  const { result } = renderHook(() => useCheckCredentials("", {}, true, false));
  await waitFor(() => expect(result.current.loading).toBe(false));
  expect(result.current.choices).toEqual([]);
  expect(result.current.error).toBeUndefined();
  expect(result.current.valid).toBe(false);
});
