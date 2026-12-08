import { render, screen, waitFor } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { PolicyEvaluator } from "./NetworkSecurity";
import { restRequest, queryHealthChecks } from "../api";
vi.mock("../api", async (original) => ({
  ...(await original<typeof import("../api")>()),
  queryHealthChecks: vi.fn(),
  restRequest: vi.fn(),
}));
it("loads an unambiguous saved Redis TLS check with its port override", async () => {
  vi.mocked(queryHealthChecks).mockResolvedValue({
    items: [
      {
        id: "check",
        instanceId: "instance",
        address: "redis.example.test",
        serviceId: "redis",
        environmentId: "prod",
        port: 6379,
      } as never,
    ],
    total: 1,
    page: 1,
    pageSize: 100,
  });
  vi.mocked(restRequest).mockResolvedValue({
    destination: { host: "redis.example.test", port: 6380, protocol: "redis" },
    serviceId: "redis",
    environmentId: "prod",
    executionSource: "Core",
    decision: "Indeterminate",
    message: "Pending DNS",
    networkConnectivity: "NotTested",
  });
  render(
    <PolicyEvaluator
      catalog={{
        environments: [
          { id: "prod", key: "prod", name: "Production", enabled: true },
        ],
        services: [{ id: "redis", name: "Redis", displayName: "Redis" }],
      }}
      initial={{
        host: "",
        port: 0,
        protocol: "",
        serviceId: "redis",
        environmentId: "prod",
        executionSource: "Core",
      }}
    />,
  );
  await waitFor(() =>
    expect(screen.getByLabelText("Destination")).toHaveValue(
      "redis.example.test",
    ),
  );
  expect(restRequest).toHaveBeenCalledWith(
    expect.stringContaining("/evaluate"),
    expect.objectContaining({
      body: JSON.stringify({ healthCheckId: "check" }),
    }),
  );
  expect(screen.getByLabelText("Protocol")).toHaveValue("redis");
  expect(screen.getByLabelText("Port")).toHaveValue(6380);
  expect(screen.getByLabelText("Execution source")).toHaveValue("Core");
});
