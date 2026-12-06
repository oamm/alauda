import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, it, vi } from "vitest";
import { restRequest } from "../api";
import { SecretProviders } from "./SecretProviders";
import { ProviderEditor, newProvider } from "./SecretProviderEditor";
import { ProviderSetupGuide } from "./SecretProviderSetup";

vi.mock("../api", async (original) => ({
  ...(await original<typeof import("../api")>()),
  restRequest: vi.fn(),
}));

const api = vi.mocked(restRequest);
const profile = {
  id: "lab",
  name: "Lab monitoring",
  endpoint: "https://infisical.example",
  allowedEnvironments: ["dev"],
  allowedProjects: ["project"],
  allowedProviderEnvironments: ["lab"],
  allowedSecretPaths: ["/monitoring"],
  source: "Deployment configuration",
  executionScope: "Core",
  status: "Configured",
  usable: true,
};
beforeEach(() => {
  api.mockReset();
  window.history.replaceState({}, "", "/settings/secret-providers");
});

it("explains a missing profile and offers setup without a standalone inventory", async () => {
  api.mockImplementation(async (path) =>
    path.endsWith("/profiles")
      ? {
          items: [],
          profiles: [],
          capabilities: ["secrets.providers.manage"],
          status: "Not configured",
        }
      : { items: [], nextPageToken: "" },
  );
  render(<SecretProviders />);
  expect(
    await screen.findByText("No secret providers configured"),
  ).toBeInTheDocument();
  fireEvent.click(screen.getAllByRole("button", { name: "Add provider" })[0]);
  const modal = within(
    screen.getByRole("dialog", { name: "Add secret provider" }),
  );
  expect(
    modal.getByText("No authentication profiles available"),
  ).toBeInTheDocument();
  expect(modal.getByRole("button", { name: "Test connection" })).toBeDisabled();
  expect(modal.getByRole("button", { name: "Save provider" })).toBeDisabled();
  fireEvent.click(
    modal.getByRole("button", { name: "View setup instructions" }),
  );
  const setup = within(
    screen.getByRole("dialog", { name: "Infisical configuration guide" }),
  );
  expect(
    setup.getByText(
      /clientSecretEnvironmentVariable: ALAUDA_INFISICAL_DEV_CLIENT_SECRET/,
    ),
  ).toBeInTheDocument();
  fireEvent.click(setup.getByRole("button", { name: "Close" }));
  expect(
    modal.queryByRole("button", { name: "View authentication profiles" }),
  ).not.toBeInTheDocument();
});

it("offers standalone Docker first and shows instructions for only the selected deployment", async () => {
  const user = userEvent.setup();
  render(<ProviderSetupGuide close={vi.fn()} />);
  const guide = within(
    screen.getByRole("dialog", { name: "Infisical configuration guide" }),
  );
  const mechanism = guide.getByRole("combobox", {
    name: "Deployment mechanism",
  });
  expect(mechanism).toHaveDisplayValue("Docker standalone");
  expect(guide.getByText("Restart the existing container")).toBeVisible();
  expect(guide.getByText("Recreate the container")).toBeVisible();

  await user.selectOptions(mechanism, "compose");
  expect(guide.queryByText("Recreate the container")).not.toBeInTheDocument();
  expect(guide.getByText(/Recreate only the Core service/)).toBeVisible();
  await user.selectOptions(mechanism, "other");
  expect(
    guide.queryByText(/Recreate only the Core service/),
  ).not.toBeInTheDocument();
  expect(
    guide.getByText(/through the existing deployment manager/),
  ).toBeVisible();
  expect(
    guide.queryByText(/run-app|config\.local|up --build/),
  ).not.toBeInTheDocument();
});

it("copies only placeholder YAML for the selected method and shows its required environment variables", async () => {
  const user = userEvent.setup();
  render(<ProviderSetupGuide close={vi.fn()} />);
  const guide = within(
    screen.getByRole("dialog", { name: "Infisical configuration guide" }),
  );
  const profileChoice = guide.getByRole("combobox", {
    name: "Credential profile",
  });
  const copy = guide.getByRole("button", { name: "Copy profile YAML" });

  await user.selectOptions(profileChoice, "deploymentToken");
  expect(
    guide.getByText("ALAUDA_INFISICAL_DEV_ACCESS_TOKEN", { exact: true }),
  ).toBeVisible();
  expect(
    guide.queryByText("ALAUDA_INFISICAL_DEV_CLIENT_SECRET", { exact: true }),
  ).not.toBeInTheDocument();
  await user.click(copy);
  expect(await navigator.clipboard.readText()).toContain(
    "accessTokenEnvironmentVariable: ALAUDA_INFISICAL_DEV_ACCESS_TOKEN",
  );

  for (const [profile, method] of [
    ["directUniversal", "UniversalAuth"],
    ["directToken", "TokenAuth"],
  ]) {
    await user.selectOptions(profileChoice, profile);
    expect(
      guide.getByText("ALAUDA_INFISICAL_CUSTODY_KEY", { exact: true }),
    ).toBeVisible();
    expect(
      guide.getByText(/random 32-byte key encoded in standard Base64/),
    ).toBeVisible();
    await user.click(copy);
    const text = await navigator.clipboard.readText();
    expect(text).toContain("authenticationMethod: " + method);
    expect(text).toContain("direct: true");
    expect(text).toContain('tlsKey: "<core-private-key-path>"');
    expect(text).not.toContain("ALAUDA_INFISICAL_");
    expect(text).not.toContain("EnvironmentVariable");
  }
  expect(guide.getByRole("status")).toHaveTextContent("Profile YAML copied.");
});

it("shows why unavailable deployment credentials are disabled inside the provider form", async () => {
  api.mockImplementation(async (path) =>
    path.endsWith("/profiles")
      ? {
          items: [],
          profiles: [
            {
              ...profile,
              usable: false,
              status: "Disabled",
              reason: "CoreResolutionDisabled",
            },
          ],
          capabilities: ["secrets.read", "secrets.providers.manage"],
          status: "Disabled",
        }
      : { items: [], nextPageToken: "" },
  );
  render(<SecretProviders />);
  await screen.findByText("No secret providers configured");
  fireEvent.click(screen.getAllByRole("button", { name: "Add provider" })[0]);
  const modal = within(
    screen.getByRole("dialog", { name: "Add secret provider" }),
  );
  expect(
    modal.getByText(
      /Credential resolution is disabled in this Core deployment/,
    ),
  ).toBeVisible();
  expect(
    modal.getByLabelText("Deployment authentication profile"),
  ).toBeDisabled();
});

it("uses the profile origin, narrows the scope, and discards outdated connection results", async () => {
  api.mockResolvedValue({
    result: "Passed",
    provider: "Infisical",
    destination: profile.endpoint,
    executionScope: "Core",
    durationMs: 10,
    verifiedAt: "2026-12-01T12:00:00Z",
    recommendedAction: "Review permissions.",
    stages: [{ name: "Scope authorization", status: "Not executed" }],
  });
  render(
    <ProviderEditor
      initial={newProvider}
      profiles={[profile]}
      inventory={[profile]}
      loading={false}
      environments={[
        { id: "dev", name: "Development" },
        { id: "prod", name: "Production" },
      ]}
      onGuide={() => {}}
      onClose={() => {}}
      onSaved={() => {}}
    />,
  );
  const modal = within(screen.getByRole("dialog"));
  fireEvent.change(modal.getByLabelText("Deployment authentication profile"), {
    target: { value: "lab" },
  });
  const endpoint = modal.getByLabelText("Provider URL");
  expect(endpoint).toHaveValue(profile.endpoint);
  expect(endpoint).toHaveAttribute("readonly");
  expect(
    modal.queryByRole("option", { name: "Production" }),
  ).not.toBeInTheDocument();
  expect(modal.getByText("Deployment access restrictions")).toBeInTheDocument();
  fireEvent.change(modal.getByLabelText("Display name"), {
    target: { value: "Redis monitoring" },
  });
  fireEvent.change(modal.getByLabelText("Alauda environment"), {
    target: { value: "dev" },
  });
  fireEvent.change(modal.getByLabelText("Infisical project ID"), {
    target: { value: "project" },
  });
  fireEvent.change(modal.getByLabelText("Infisical environment"), {
    target: { value: "lab" },
  });
  fireEvent.change(modal.getByLabelText("Allowed secret path"), {
    target: { value: "/" },
  });
  expect(modal.getByRole("button", { name: "Save provider" })).toBeDisabled();
  fireEvent.change(modal.getByLabelText("Allowed secret path"), {
    target: { value: "/monitoring/redis" },
  });
  fireEvent.click(modal.getByRole("button", { name: "Test connection" }));
  await waitFor(() =>
    expect(modal.getByText("Scope authorization")).toBeVisible(),
  );
  expect(modal.getByText("Not executed")).toBeVisible();
  const body = api.mock.calls.find(([url]) => url.endsWith("/test"))?.[1]?.body;
  expect(JSON.parse(String(body))).toMatchObject({
    endpoint: profile.endpoint,
    providerEnvironment: "lab",
  });
  fireEvent.change(modal.getByLabelText("Allowed secret path"), {
    target: { value: "/monitoring/other" },
  });
  expect(modal.queryByText("Scope authorization")).not.toBeInTheDocument();
});

it("defaults to direct credentials only when authorized and clears masked values when the method changes", () => {
  const universal = {
    ...profile,
    direct: true,
    authenticationMethod: "UniversalAuth",
  };
  const token = {
    ...universal,
    id: "token",
    authenticationMethod: "TokenAuth",
  };
  render(
    <ProviderEditor
      initial={newProvider}
      profiles={[]}
      directProfiles={[universal, token]}
      inventory={[universal, token]}
      loading={false}
      environments={[{ id: "dev", name: "Development" }]}
      onGuide={() => {}}
      onClose={() => {}}
      onSaved={() => {}}
    />,
  );
  const modal = within(screen.getByRole("dialog"));
  expect(modal.getByLabelText("Credential source")).toHaveValue("Direct");
  expect(modal.getByRole("switch", { name: "Enabled" })).toBeChecked();
  const secret = modal.getByLabelText("Client secret");
  expect(secret).toHaveAttribute("type", "password");
  fireEvent.change(secret, { target: { value: "synthetic-provider-secret" } });
  fireEvent.change(modal.getByLabelText("Authentication method"), {
    target: { value: "TokenAuth" },
  });
  expect(modal.queryByLabelText("Client secret")).not.toBeInTheDocument();
  expect(modal.getByLabelText("Access token")).toHaveAttribute(
    "type",
    "password",
  );
  fireEvent.change(modal.getByLabelText("Authentication method"), {
    target: { value: "UniversalAuth" },
  });
  expect(modal.getByLabelText("Client secret")).toHaveValue("");
});

it("requires replacement when editing a direct provider's approved scope", () => {
  const direct = {
    ...profile,
    direct: true,
    authenticationMethod: "UniversalAuth",
  };
  const saved = {
    ...newProvider,
    id: "stored",
    name: "Monitoring",
    credentialSource: "Direct" as const,
    authenticationMethod: "UniversalAuth",
    endpoint: direct.endpoint,
    profileId: direct.id,
    environmentId: "dev",
    projectId: "project",
    pathScope: "/monitoring",
    providerEnvironment: "lab",
  };
  render(
    <ProviderEditor
      initial={saved}
      profiles={[]}
      directProfiles={[direct]}
      inventory={[direct]}
      loading={false}
      environments={[{ id: "dev", name: "Development" }]}
      onGuide={() => {}}
      onClose={() => {}}
      onSaved={() => {}}
    />,
  );
  const modal = within(screen.getByRole("dialog"));
  expect(modal.getByText("Credentials configured")).toBeVisible();
  expect(modal.queryByLabelText("Client secret")).not.toBeInTheDocument();
  fireEvent.change(modal.getByLabelText("Allowed secret path"), {
    target: { value: "/monitoring/redis" },
  });
  expect(modal.getByLabelText("Client secret")).toHaveValue("");
  expect(modal.getByRole("button", { name: "Save provider" })).toBeDisabled();
});
