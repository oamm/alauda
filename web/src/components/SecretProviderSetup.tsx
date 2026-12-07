import { BookOpen, KeyRound } from "lucide-react";
import { useRef, useState } from "react";
import {
  Button,
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  FormField,
  Select,
} from "./ui";

export type DeploymentProfile = {
  id: string;
  name: string;
  endpoint: string;
  direct?: boolean;
  authenticationMethod?: string;
  allowedEnvironments: string[];
  allowedProjects: string[];
  allowedProviderEnvironments: string[];
  allowedSecretPaths: string[];
  source: string;
  executionScope: string;
  status: string;
  reason?: string;
  usable: boolean;
};

const reasons: Record<string, string> = {
  CustodyUnavailable:
    "Restore the original encryption key or configure a protected key file.",
  SecureTransportRequired:
    "Use a trusted HTTPS connection that reaches Core over TLS to configure credentials.",
  CoreResolutionDisabled:
    "Credential resolution is disabled in this Core deployment.",
  ProfileDisabled: "This profile is disabled in deployment configuration.",
  MissingCredentials:
    "The Core process is missing the required credential variables. Provide them and restart Core.",
  InvalidOrDuplicateProfile:
    "Check that the profile is valid and its identifier is unique.",
};

export function InfisicalMark() {
  return (
    <span className="secret-provider-mark">
      <KeyRound size={22} aria-hidden="true" />
    </span>
  );
}

export function profileReason(profile: DeploymentProfile) {
  return profile.reason ? reasons[profile.reason] : undefined;
}

export function ProfileScope({ profile }: { profile: DeploymentProfile }) {
  return (
    <dl className="secret-profile-scope">
      {[
        ["Alauda environments", profile.allowedEnvironments],
        ["Projects", profile.allowedProjects],
        ["Infisical environments", profile.allowedProviderEnvironments],
        ["Secret paths", profile.allowedSecretPaths],
      ].map(([label, list]) => (
        <div key={String(label)}>
          <dt>{label}</dt>
          <dd>
            {(list as string[])?.join(", ") ||
              "No additional profile restriction"}
          </dd>
        </div>
      ))}
    </dl>
  );
}

const profileExamples = {
  deploymentUniversal: {
    label: "Deployment credentials / Universal Auth",
    method: "UniversalAuth",
    direct: false,
  },
  deploymentToken: {
    label: "Deployment credentials / Token Auth",
    method: "TokenAuth",
    direct: false,
  },
  application: {
    label: "Configure credentials in Alauda",
    method: "",
    direct: true,
  },
} as const;

type ProfileExample = keyof typeof profileExamples;
const clientId = "ALAUDA_INFISICAL_DEV_CLIENT_ID";
const clientSecret = "ALAUDA_INFISICAL_DEV_CLIENT_SECRET";
const accessToken = "ALAUDA_INFISICAL_DEV_ACCESS_TOKEN";
const custodyKey = "ALAUDA_INFISICAL_CUSTODY_KEY";

function profileYAML({
  method,
  direct,
}: (typeof profileExamples)[ProfileExample]) {
  const listener = direct
    ? [
        '  tlsCert: "<core-certificate-path>"',
        '  tlsKey: "<core-private-key-path>"',
      ]
    : [];
  const profileCredentials =
    method === "TokenAuth"
      ? ["      accessTokenEnvironmentVariable: " + accessToken]
      : [
          "      clientIdEnvironmentVariable: " + clientId,
          "      clientSecretEnvironmentVariable: " + clientSecret,
        ];
  const declaration = direct
    ? [
        "  applicationCredentials:",
        "    connections:",
        "      - id: infisical-monitoring",
        "        allowedProviderUrl: https://app.infisical.com",
      ]
    : [
        "  authenticationProfiles:",
        "    - id: infisical-monitoring",
        "      type: Infisical",
        "      authenticationMethod: " + method,
        "      allowedProviderUrl: https://app.infisical.com",
        ...profileCredentials,
      ];
  const indentation = direct ? "        " : "      ";
  return [
    "server:",
    "  devMode: true",
    ...listener,
    "auth:",
    "  enabled: true",
    "secretProviders:",
    "  enableDevelopmentResolution: true",
    ...declaration,
    ...[
      'allowedEnvironments: ["<alauda-environment-id>"]',
      'allowedProjects: ["<infisical-project-id>"]',
      'allowedProviderEnvironments: ["<infisical-environment-slug>"]',
      'allowedSecretPaths: ["/monitoring"]',
    ].map((line) => indentation + line),
  ].join("\n");
}

const deploymentOptions = {
  standalone: "Docker standalone",
  compose: "Docker Compose",
  kubernetes: "Kubernetes",
  other: "Other deployments",
} as const;

export function ProviderSetupGuide({ close }: { close: () => void }) {
  const [profile, setProfile] = useState<ProfileExample>("deploymentUniversal");
  const [deployment, setDeployment] =
    useState<keyof typeof deploymentOptions>("standalone");
  const [notice, setNotice] = useState("");
  const firstHeading = useRef<HTMLHeadingElement>(null);
  const example = profileExamples[profile];
  const yaml = profileYAML(example);

  async function copyYAML() {
    try {
      await navigator.clipboard.writeText(yaml);
      setNotice("Profile YAML copied.");
    } catch {
      setNotice("Clipboard unavailable. Select the YAML to copy it.");
    }
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) close();
      }}
    >
      <DialogContent
        size="lg"
        placement="right"
        className="secret-provider-guide"
        dismissDirty={false}
        onOpenAutoFocus={(event) => {
          event.preventDefault();
          firstHeading.current?.focus({ preventScroll: true });
        }}
      >
        <DialogHeader>
          <DialogTitle>
            <BookOpen size={18} aria-hidden="true" /> Infisical configuration
            guide
          </DialogTitle>
          <DialogDescription>
            Register an Infisical connection from Settings.
          </DialogDescription>
        </DialogHeader>
        <DialogBody className="secret-guide-body">
          <section className="secret-section">
            <h3 ref={firstHeading} tabIndex={-1}>
              1. Configure credentials in Alauda
            </h3>
            <p>
              In Settings / Secret providers, select Add secret provider and
              leave Configure credentials selected. Choose Universal Auth for a
              Machine Identity client ID and secret, or Token Auth for an access
              token.
            </p>
            <ul className="secret-guide-list">
              <li>
                Use the exact Infisical HTTPS origin, including the port if
                needed. Core verifies the certificate and hostname and rejects
                redirects. For a private Infisical CA, provision trust in the
                Core process trust store.
              </li>
              <li>
                Keep the provider within the deployment network and port limits.
                In <strong>Security / Network policies</strong>, authorize{" "}
                <strong>Secret provider HTTPS</strong> for the exact host, port,
                Alauda environment, and Core. The monitored service needs its
                own authorization.
              </li>
              <li>
                <strong>Configure credentials</strong> requires a trusted HTTPS
                connection all the way to Core and an encryption key.
                Browser-to-proxy HTTPS alone is insufficient if the proxy
                connects to Core over HTTP.
              </li>
            </ul>
          </section>
          <section className="secret-section">
            <h3>2. Set the access scope and verify</h3>
            <p>
              Enter the approved HTTPS origin and Infisical project. Map each authorized
              Alauda environment to its Infisical identifier. Set the folder and key on each secret reference. Alauda encrypts provider credentials
              before saving and keeps its key separately on persistent storage.
              Saved credentials cannot be retrieved.
            </p>
            <p>
              Test connection verifies the Machine Identity login for Universal
              Auth. Token Auth checks HTTPS without sending the token. A
              successful connection test does not verify access to a secret.
            </p>
          </section>
          <section className="secret-section">
            <h3>3. Register an approved secret reference</h3>
            <p>
              Add an individual reference under Secret references and have its
              destination binding approved. Test access and authenticated health
              checks use the existing isolated development resolution mode.
              Registration and replacement take effect immediately.
            </p>
          </section>
          <details className="secret-section">
            <summary>Advanced deployment configuration</summary>
            <section className="secret-section">
              <div className="admin-heading secret-guide-heading">
                <h3>Core configuration</h3>
                <Button
                  variant="secondary"
                  size="sm"
                  onClick={() => void copyYAML()}
                >
                  Copy profile YAML
                </Button>
              </div>
              <p>
                Merge the settings into the YAML Core already loads via{" "}
                <code>--config</code> or <code>REGISTRY_CONFIG</code>. Append
                the connection or profile to the existing list and give it a
                unique ID. Replace the placeholders and confirm the origin and
                secret path.
              </p>
              <FormField
                label="Credential setup"
                className="secret-guide-choice"
              >
                <Select
                  value={profile}
                  onChange={(event) => {
                    setProfile(event.target.value as ProfileExample);
                    setNotice("");
                  }}
                >
                  {Object.entries(profileExamples).map(([value, { label }]) => (
                    <option key={value} value={value}>
                      {label}
                    </option>
                  ))}
                </Select>
              </FormField>
              <pre className="secret-code">
                <code>{yaml}</code>
              </pre>
              <p>
                The four scope lists limit the permitted projects, environments,
                and paths. All four are required when authorizing direct
                credentials through a deployment connection. The Alauda
                environment ID and the Infisical environment slug identify
                different environments.
              </p>
            </section>
            <section className="secret-section">
              <h3>Environment variables</h3>
              <p>
                {example.direct
                  ? "Application-managed registration uses a protected, persistent key and needs no provider-specific environment variables."
                  : "Supply credential variables through your deployment's protected environment. Keep their values out of YAML, commands, and logs."}
              </p>
              <dl className="secret-guide-variables">
                <div>
                  <dt>
                    <code>REGISTRY_CONFIG</code>
                  </dt>
                  <dd>
                    Optional, non-sensitive path to the YAML as seen by Core.
                    Omit it when <code>--config</code> already selects the file.
                  </dd>
                </div>
                {example.direct ? (
                  <div>
                    <dt>
                      <code>{custodyKey}</code>
                    </dt>
                    <dd>
                      Optional legacy override. Prefer a protected persistent
                      automatic key or set{" "}
                      <code>applicationCredentials.keyFile</code> to a mounted
                      standard Base64 file containing a random 32-byte key. Back
                      up the key separately from the database.
                    </dd>
                  </div>
                ) : example.method === "TokenAuth" ? (
                  <div>
                    <dt>
                      <code>{accessToken}</code>
                    </dt>
                    <dd>
                      Required for this deployment profile. Supply the sensitive
                      Machine Identity access token issued by Infisical as a
                      single token without spaces.
                    </dd>
                  </div>
                ) : (
                  <>
                    <div>
                      <dt>
                        <code>{clientId}</code>
                      </dt>
                      <dd>
                        Required for this deployment profile. Supply the Machine
                        Identity client ID issued by Infisical as a single
                        value. Treat it as sensitive.
                      </dd>
                    </div>
                    <div>
                      <dt>
                        <code>{clientSecret}</code>
                      </dt>
                      <dd>
                        Required for this deployment profile. Supply the
                        sensitive Universal Auth client secret as issued by
                        Infisical.
                      </dd>
                    </div>
                  </>
                )}
              </dl>
            </section>
            <section className="secret-section">
              <h3>Apply deployment changes</h3>
              <FormField
                label="Deployment mechanism"
                className="secret-guide-choice"
              >
                <Select
                  value={deployment}
                  onChange={(event) =>
                    setDeployment(
                      event.target.value as keyof typeof deploymentOptions,
                    )
                  }
                >
                  {Object.entries(deploymentOptions).map(([value, label]) => (
                    <option key={value} value={value}>
                      {label}
                    </option>
                  ))}
                </Select>
              </FormField>
              {deployment === "standalone" ? (
                <ul className="secret-guide-list">
                  <li>
                    <strong>Restart the existing container</strong> when only
                    the contents of its mounted Core YAML changed and the
                    container settings stay the same.
                  </li>
                  <li>
                    <strong>Recreate the container</strong> when you change
                    environment variables, mounts, or other container settings.
                    Provision the variables through the protected deployment
                    environment. Reuse the same image and preserve the database
                    or data volume, networks, published ports, and existing
                    runtime options.
                  </li>
                  <li>
                    Back up data before recreating the container and preserve
                    data kept in its writable layer. If you enable native Core
                    HTTPS, review the published port, proxy, and health probe
                    settings.
                  </li>
                </ul>
              ) : deployment === "compose" ? (
                <p>
                  Update the existing service's mounted YAML and provision the
                  variables through its protected environment. Restart the
                  service for YAML-content changes. Recreate only the Core
                  service when its environment or container settings change.
                  Keep the published image, volumes, networks, and ports.
                </p>
              ) : deployment === "kubernetes" ? (
                <p>
                  Update the existing Core configuration and roll out the
                  workload. Use a persistent volume for an automatic key, or
                  mount a Kubernetes Secret as a read-only key file. All Core
                  replicas sharing a database must receive the same primary key.
                  Keep the HTTPS trust boundary to Core intact.
                </p>
              ) : (
                <p>
                  Update the YAML and provision the variables through the
                  existing deployment manager. Restart or replace the Core
                  process so it receives both. Preserve the same data and
                  runtime settings.
                </p>
              )}
              <p>
                Core loads profiles at startup. Apply deployment changes to each
                Core instance before using the profile.
              </p>
            </section>
          </details>
        </DialogBody>
        <DialogFooter className="secret-guide-footer">
          <span role="status">{notice}</span>
          <Button variant="secondary" onClick={close}>
            Close
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
