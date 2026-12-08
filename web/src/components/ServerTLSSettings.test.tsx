import { fireEvent, render, screen, within } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import { requestTLSActivation, restRequest } from "../api";
import {
  ServerTLSActivationProvider,
  useServerTLSActivation,
} from "./ServerTLSActivation";
import { ServerTLSSettings } from "./ServerTLSSettings";

vi.mock("../api", async (original) => ({
  ...(await original<typeof import("../api")>()),
  restRequest: vi.fn(),
  requestTLSActivation: vi.fn(),
}));

const request = vi.mocked(restRequest);
beforeEach(() => {
  request.mockReset();
  vi.mocked(requestTLSActivation).mockReset();
});

it("prepares edited native HTTPS settings and offers a candidate HTTP endpoint", async () => {
  const host = window.location.hostname;
  request.mockResolvedValue({
    mode: "auto",
    https: true,
    status: "Valid",
    autoRenew: true,
    ownership: "application",
    canManageTransport: true,
    canUploadCustom: true,
    configuredHosts: [host, "spare.example.test"],
    allowedHosts: [host, "spare.example.test"],
    requiredHosts: [host],
    authority: {
      issuer: "Local CA",
      fingerprint: "a".repeat(64),
      expiresAt: 1900000000,
    },
  });
  const activation = vi.mocked(requestTLSActivation);
  const view = {
    serverTime: Date.now(),
    timeoutSeconds: 180,
    canPrepare: true,
    canUpload: true,
    canConfirm: false,
    canRollback: false,
    canActivate: false,
    transaction: null,
  };
  activation.mockImplementation(async (path) =>
    path === "/prepare?validateOnly=true"
      ? {
          validation: {
            currentMode: "auto",
            requestedMode: "auto",
            requirements: [],
          },
        }
      : path === "/prepare"
        ? {
            ...view,
            canPrepare: false,
            canActivate: true,
            transaction: {
              id: "runtime-fixture",
              state: "prepared",
              endpoint: "https://localhost",
              previousFingerprint: "previous",
              candidateFingerprint: "candidate",
              preparedUntil: view.serverTime + 180000,
              candidateTransport: {
                mode: "auto",
                hosts: [host],
                autoRenew: false,
              },
            },
          }
        : view,
  );
  render(
    <ServerTLSActivationProvider>
      <ServerTLSSettings />
    </ServerTLSActivationProvider>,
  );
  const choices = await screen.findByRole("group", {
    name: "Transport setup options",
  });
  fireEvent.click(within(choices).getByRole("button", { name: /HTTP only/ }));
  expect(screen.getByLabelText("Public endpoint")).toHaveValue(
    "http://" + window.location.host,
  );
  expect(
    screen.getByRole("button", { name: "Prepare transport change" }),
  ).toBeVisible();
  fireEvent.click(within(choices).getByRole("button", { name: /Managed TLS/ }));
  expect(
    screen.getByRole("checkbox", { name: new RegExp(host) }),
  ).toBeDisabled();
  fireEvent.click(screen.getByRole("checkbox", { name: "spare.example.test" }));
  fireEvent.click(
    screen.getByRole("switch", {
      name: "Automatically renew managed certificates",
    }),
  );
  const prepare = screen.getByRole("button", {
    name: "Prepare transport change",
  });
  await vi.waitFor(() => expect(prepare).toBeEnabled());
  fireEvent.click(prepare);
  const dialog = within(screen.getByRole("dialog"));
  expect(activation.mock.calls.some(([path]) => path === "/prepare")).toBe(
    false,
  );
  fireEvent.click(
    await dialog.findByRole("button", { name: "Prepare activation" }),
  );
  await dialog.findByRole("button", { name: "Activate transport" });
  const payload = activation.mock.calls.find(
    ([path]) => path === "/prepare",
  )?.[1]?.body;
  expect(JSON.parse(String(payload))).toEqual({
    transport: {
      mode: "auto",
      publicBaseURL: "https://" + window.location.host,
      hosts: [host],
      autoRenew: false,
    },
  });
  expect(
    activation.mock.calls.some(([path]) => path.endsWith("/activate")),
  ).toBe(false);
});

it("shows effective external TLS and previews deployment choices without a mutation", async () => {
  request.mockResolvedValue({
    mode: "external",
    https: false,
    connectionProtocol: "http",
    status: "Externally managed",
    autoRenew: false,
    publicBaseURL: "https://alauda.example.test",
    trustedProxies: ["192.0.2.5/32"],
    externalIngressVerified: true,
    origins: { mode: "environment variable" },
  });
  render(<ServerTLSSettings />);
  const choices = await screen.findByRole("group", {
    name: "Transport setup options",
  });
  const external = within(choices).getByRole("button", {
    name: /External TLS termination/,
  });
  expect(external).toHaveAttribute("aria-pressed", "true");
  expect(within(external).getByText("Active")).toBeVisible();
  expect(screen.getByText("https://alauda.example.test")).toBeVisible();
  expect(screen.getByText("192.0.2.5/32")).toBeVisible();
  fireEvent.click(
    screen.getByRole("button", { name: "View technical details" }),
  );
  expect(screen.getByText("environment variable")).toBeVisible();
  fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
  expect(
    screen.getByText("Received through a trusted proxy over public HTTPS"),
  ).toBeVisible();
  expect(
    screen.queryByRole("heading", { name: "Certificate management" }),
  ).not.toBeInTheDocument();
  fireEvent.click(within(choices).getByRole("button", { name: /Managed TLS/ }));
  expect(screen.getByText("Setup guidance")).toBeVisible();
  expect(within(external).getByText("Active")).toBeVisible();
  expect(request.mock.calls.map(([path]) => path)).toEqual([
    "/api/v1/settings/tls",
    "/api/v1/settings/tls/http-api",
  ]);
});

it("shows the HTTP warning and omits local certificate actions", async () => {
  request.mockResolvedValue({
    mode: "disabled",
    https: false,
    connectionProtocol: "http",
    status: "Disabled",
    autoRenew: false,
  });
  render(<ServerTLSSettings />);
  expect(await screen.findByText("Core serves unencrypted HTTP")).toBeVisible();
  expect(screen.getByText("Unencrypted")).toBeVisible();
  expect(
    screen.queryByRole("button", {
      name: /^(download|renew|prepare certificate)/i,
    }),
  ).not.toBeInTheDocument();
});

it("keeps blocking details visible and enables preparation only after Core clears the blockers", async () => {
  const candidate = {
    mode: "disabled" as const,
    publicBaseURL: "http://console.example",
    hosts: [],
    autoRenew: false,
  };
  function Open() {
    const api = useServerTLSActivation();
    return <button onClick={() => api?.begin(candidate)}>Review HTTP</button>;
  }
  const requirement = {
    code: "agents_native_https",
    title: "Native HTTPS for Agents",
    status: "Blocking",
    explanation: "Agent connections require native HTTPS.",
    expected: "Native HTTPS",
    actual: "agents.enabled = true",
    property: "agents.enabled",
    source: "Environment variable REGISTRY_AGENTS_ENABLED",
    action: "Choose a native TLS mode.",
  };
  const report = {
    currentMode: "auto",
    requestedMode: "disabled",
    currentEndpoint: "https://console.example",
    candidateEndpoint: candidate.publicBaseURL,
    requirements: [
      requirement,
      { ...requirement, code: "endpoint_scheme", title: "Endpoint protocol" },
    ],
  };
  let latest = report;
  const activate = vi.mocked(requestTLSActivation);
  activate.mockImplementation(async (path) =>
    path === "/prepare?validateOnly=true"
      ? { validation: latest }
      : {
          transaction: null,
          canPrepare: true,
          serverTime: Date.now(),
          timeoutSeconds: 180,
        },
  );
  render(
    <ServerTLSActivationProvider>
      <Open />
    </ServerTLSActivationProvider>,
  );
  fireEvent.click(screen.getByRole("button", { name: "Review HTTP" }));
  const dialog = within(
    await screen.findByRole("dialog", { name: "Transport activation" }),
  );
  expect(
    await dialog.findByText("2 blocking requirements must be resolved"),
  ).toBeVisible();
  expect(dialog.getAllByText(requirement.source)[0]).toBeVisible();
  expect(
    dialog.queryByRole("button", { name: "Prepare activation" }),
  ).toBeNull();
  const writeText = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal(
    "navigator",
    Object.defineProperty(Object.create(navigator), "clipboard", {
      value: { writeText },
    }),
  );
  try {
    fireEvent.click(dialog.getByRole("button", { name: "Copy diagnostics" }));
    expect(JSON.parse(writeText.mock.calls[0][0])).toEqual(report);
    writeText.mockRejectedValueOnce(new Error("Clipboard unavailable"));
    fireEvent.click(
      await dialog.findByRole("button", { name: "Diagnostics copied" }),
    );
    const manual = await dialog.findByRole("textbox", {
      name: "Select and copy diagnostics",
    });
    expect(manual).toHaveValue(JSON.stringify(report));
  } finally {
    vi.unstubAllGlobals();
  }
  latest = {
    ...report,
    requirements: [
      {
        ...requirement,
        code: "explicit_http",
        status: "Warning",
        title: "Unencrypted HTTP",
      },
    ],
  };
  fireEvent.click(dialog.getByRole("button", { name: "Validate again" }));
  expect(
    await dialog.findByRole("button", { name: "Prepare activation" }),
  ).toBeEnabled();
  expect(
    activate.mock.calls.some(
      ([path]) => path === "/prepare" || path.endsWith("/activate"),
    ),
  ).toBe(false);
});
