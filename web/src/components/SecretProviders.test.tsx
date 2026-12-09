import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, it, vi } from "vitest";
import { APIError, restRequest } from "../api";
import { SecretProviders } from "./SecretProviders";
import { ProviderEditor, ProviderPolicyFeedback, newProvider } from "./SecretProviderEditor";
import { PolicyAccess } from "./NetworkSecurity";
import { ProviderSetupGuide } from "./SecretProviderSetup";

vi.mock("../api", async (original) => ({
  ...(await original<typeof import("../api")>()),
  restRequest: vi.fn(),
}));

const api = vi.mocked(restRequest);

it("reviews a provider authorization in context and requires explicit rule creation", async () => {
  api.mockResolvedValue({decision:"Denied", reasonCode:"NoMatchingAllowRule", policyOrigin:"Custom", message:"No matching policy", destination:{host:"provider.example.test",port:443,protocol:"secret-provider-https"}});
  render(<PolicyAccess.Provider value={{environments:[{id:"dev",key:"dev",name:"Development",enabled:true}],services:[]}}><ProviderPolicyFeedback blocked={["dev"]} environments={[{id:"dev",name:"Development"}]} endpoint="https://provider.example.test" runtime /></PolicyAccess.Provider>);
  fireEvent.click(screen.getByRole("button",{name:"Evaluate authorization for Development"}));
  const dialog=within(await screen.findByRole("dialog",{name:"Evaluate network policy"}));
  expect(dialog.getByLabelText("Destination")).toHaveValue("provider.example.test");
  fireEvent.click(dialog.getByRole("button",{name:"Evaluate policy"}));
  fireEvent.click(await dialog.findByRole("button",{name:"Create Allow rule"}));
  const editor=within(await screen.findByRole("dialog",{name:"Create network policy"}));
  expect(editor.getByLabelText("Environment")).toHaveValue("dev");
  expect(editor.getByLabelText("Execution source")).toHaveValue("Core");
  expect(api.mock.calls.every(([path])=>path.endsWith("/evaluate"))).toBe(true);
  fireEvent.click(editor.getByRole("button",{name:"Create rule"}));
  await waitFor(()=>expect(api.mock.calls.some(([path])=>path.endsWith("/network-policies"))).toBe(true));
  expect(await screen.findByText(/The rule remains saved if you cancel/)).toBeVisible();
});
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

it("opens application-managed registration when no deployment profiles exist", async () => {
  api.mockImplementation(async (path) =>
    path.endsWith("/profiles")
      ? {
          items: [],
          profiles: [],
          capabilities: ["secrets.providers.manage"],
          status: "Not configured",
          credentialManagement: {
            runtimeDirect: true,
            registrationAvailable: true,
          },
        }
      : { items: [], nextPageToken: "" },
  );
  render(<SecretProviders />);
  expect(
    await screen.findByText("No secret providers configured"),
  ).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Add provider" }));
  const modal = within(
    screen.getByRole("dialog", { name: "Add secret provider" }),
  );
  expect(
    modal.queryByText("No authentication profiles available"),
  ).not.toBeInTheDocument();
  expect(modal.getByLabelText("Credential source")).toHaveValue(
    "Configure credentials",
  );
  expect(modal.getByLabelText("Infisical server URL")).toHaveValue("");
  expect(modal.getByLabelText("Client ID")).toBeEnabled();
  expect(modal.getByLabelText("Client secret")).toBeEnabled();
  expect(modal.getByRole("button", { name: "Test connection" })).toBeDisabled();
  expect(modal.getByRole("button", { name: "Add provider" })).toBeDisabled();
  fireEvent.change(modal.getByLabelText("Authentication method"), {
    target: { value: "TokenAuth" },
  });
  expect(modal.getByLabelText("Access token")).toBeEnabled();
  expect(modal.queryByLabelText("Client secret")).not.toBeInTheDocument();
});

it("offers standalone Docker first and shows instructions for only the selected deployment", async () => {
  const user = userEvent.setup();
  render(<ProviderSetupGuide close={vi.fn()} />);
  const guide = within(
    screen.getByRole("dialog", { name: "Infisical configuration guide" }),
  );
  expect(guide.getByText("1. Configure credentials in Alauda")).toBeVisible();
  expect(
    guide.getByText("Advanced deployment configuration").closest("details"),
  ).not.toHaveAttribute("open");
  await user.click(guide.getByText("Advanced deployment configuration"));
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
  await user.click(guide.getByText("Advanced deployment configuration"));
  const profileChoice = guide.getByRole("combobox", {
    name: "Credential setup",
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

  await user.selectOptions(profileChoice, "application");
  expect(
    guide.getByText("ALAUDA_INFISICAL_CUSTODY_KEY", { exact: true }),
  ).toBeVisible();
  await user.click(copy);
  const text = await navigator.clipboard.readText();
  expect(text).toContain("applicationCredentials:");
  expect(text).toContain("connections:");
  expect(text).toContain('tlsKey: "<core-private-key-path>"');
  expect(text).not.toContain("ALAUDA_INFISICAL_");
  expect(text).not.toContain("authenticationProfiles:");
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
  expect(modal.getByLabelText("Credential source")).toHaveValue(
    "Deployment credentials",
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
  expect(modal.getByLabelText("Credential source")).toHaveValue(
    "Deployment credentials",
  );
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
  fireEvent.click(modal.getByRole("button", { name: "Add mapping" }));
  fireEvent.change(modal.getByLabelText("Alauda environment"), {
    target: { value: "dev" },
  });
  fireEvent.change(modal.getByLabelText("Infisical project ID"), {
    target: { value: "project" },
  });
  fireEvent.change(modal.getByLabelText("Infisical environment"), {
    target: { value: "lab" },
  });
  expect(modal.queryByLabelText("Allowed secret path")).not.toBeInTheDocument();
  fireEvent.click(modal.getByRole("button", { name: "Test connection" }));
  fireEvent.click(await modal.findByText("Verification details"));
  await waitFor(() =>
    expect(modal.getByText("Scope authorization")).toBeVisible(),
  );
  expect(modal.getByText("Not executed")).toBeVisible();
  const body = api.mock.calls.find(([url]) => url.endsWith("/test"))?.[1]?.body;
  expect(JSON.parse(String(body))).toMatchObject({
    endpoint: profile.endpoint,
    environmentMappings: [{ environmentId: "dev", providerEnvironment: "lab" }],
  });
  fireEvent.change(modal.getByLabelText("Infisical environment"), {
    target: { value: "outside" },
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
  expect(modal.getByLabelText("Credential source")).toHaveValue(
    "Configure credentials",
  );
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
  expect(modal.getByText("Stored credentials")).toBeVisible();
  fireEvent.click(modal.getByRole("button", { name: "Replace credentials" }));
  const replacement = within(
    screen.getByRole("dialog", { name: "Replace credentials" }),
  );
  expect(screen.getAllByRole("dialog")).toHaveLength(1);
  expect(replacement.getByLabelText("Client secret")).toHaveValue("");
  fireEvent.click(replacement.getByRole("button", { name: "Cancel" }));
  expect(modal.queryByLabelText("Client secret")).not.toBeInTheDocument();
  expect(modal.queryByLabelText("Allowed secret path")).not.toBeInTheDocument();
  fireEvent.change(modal.getByLabelText("Infisical project ID"), {
    target: { value: "" },
  });
  expect(modal.getByLabelText("Client secret")).toHaveValue("");
  expect(modal.getByRole("button", { name: "Save changes" })).toBeDisabled();
});

it("keeps rejected mappings above the actions and retains the draft while reviewing policy", async () => {
  api.mockRejectedValue(
    new APIError("Outbound policy denied.", 403, "SecretBindingDenied", {
      blockedEnvironmentIds: ["prod"],
    }),
  );
  const onSaved = vi.fn();
  const origin = "https://vault.example.test:9443";
  render(
    <ProviderEditor
      initial={{
        ...newProvider,
        id: "main",
        name: "Main",
        endpoint: origin,
        profileId: "@application",
        credentialSource: "Direct",
        authenticationMethod: "UniversalAuth",
        projectId: "platform",
        environmentMappings: [
          { environmentId: "dev", providerEnvironment: "dev" },
          { environmentId: "prod", providerEnvironment: "prod" },
        ],
      }}
      profiles={[]}
      inventory={[]}
      registrationAvailable
      runtimeDirect
      loading={false}
      environments={[
        { id: "dev", name: "Development" },
        { id: "prod", name: "Production" },
      ]}
      onClose={() => {}}
      onSaved={onSaved}
      onGuide={() => {}}
    />,
  );
  const dialog = screen.getByRole("dialog");
  const modal = within(dialog);
  const slot = dialog.querySelector<HTMLElement>(".alauda-dialog-feedback")!;
  expect(slot).toBeEmptyDOMElement();
  fireEvent.click(modal.getByRole("button", { name: "Save changes" }));
  expect(await within(slot).findByRole("alert")).toHaveTextContent(
    "Connection blocked by network policy",
  );
  expect(slot).toHaveTextContent("vault.example.test");
  expect(slot).toHaveTextContent("9443");
  expect(slot).toHaveTextContent("Production");
  expect(slot).not.toHaveTextContent("Development");
  expect(slot.closest(".alauda-dialog-scroll")).toBeNull();
  expect(slot.nextElementSibling).toHaveClass("alauda-dialog-footer");
  expect(within(slot).getByRole("link")).toHaveAttribute("target", "_blank");
  fireEvent.change(modal.getByLabelText("Description"), {
    target: { value: "My draft" },
  });
  expect(slot).toHaveTextContent("Connection blocked by network policy");
  fireEvent.click(within(slot).getByRole("button", { name: "View details" }));
  const detail = screen.getByRole("dialog", {
    name: "Connection blocked by network policy",
  });
  expect(within(detail).getByRole("list")).toHaveTextContent("Production");
  fireEvent.click(within(detail).getByRole("button", { name: "Close" }));
  fireEvent.change(modal.getByLabelText("Infisical server URL"), {
    target: { value: "https://new.example.test" },
  });
  expect(slot).toBeEmptyDOMElement();
  expect(modal.getByLabelText("Description")).toHaveValue("My draft");
  expect(onSaved).not.toHaveBeenCalled();
});
