import { useState } from "react";
import { LockKeyhole } from "lucide-react";
import { errorText, send, State, useAdminData } from "./AdministrationUI";
import { Alert, Switch } from "./ui";

export type CredentialManagementState = {
  runtimeDirect?: boolean;
  allowRegistration: boolean;
  registrationAvailable: boolean;
  policyEditable: boolean;
  revision: number;
  reason?: string;
  algorithm: string;
  keySource: string;
  keyStatus: string;
  keyVersion?: string;
  protectedProviders: number;
  unavailableProviders: number;
  previousKeyProviders: number;
};

const reasons: Record<string, string> = {
  DeploymentRestriction:
    "The Core deployment prohibits application-managed registration.",
  SecureTransportRequired:
    "Use a trusted HTTPS connection that reaches Core over TLS.",
  CoreResolutionDisabled:
    "Provider resolution is disabled in this Core deployment.",
  NoAuthorizedConnections:
    "Authorize an Infisical HTTPS origin and access scope in the Core configuration.",
  CustodyUnavailable:
    "Restore the provider encryption key or configure a protected key file.",
  RegistrationDisabled:
    "Application-managed registration is disabled in Security settings.",
};

export function registrationExplanation(reason?: string) {
  return reason ? reasons[reason] : undefined;
}

const path = "/api/v1/security/credential-management";

export function CredentialManagement() {
  const [refresh, setRefresh] = useState(0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [feedback, setFeedback] = useState("");
  const {
    data,
    loading,
    error: loadError,
  } = useAdminData<CredentialManagementState>(path, refresh, true);
  async function change(value: boolean) {
    if (!data?.policyEditable || busy || loading) return;
    setBusy(true);
    setError("");
    setFeedback("");
    try {
      await send(path, "PUT", {
        allowRegistration: value,
        revision: data.revision,
      });
      setFeedback("Credential registration policy updated.");
    } catch (e) {
      setError(errorText(e));
    } finally {
      setRefresh((current) => current + 1);
      setBusy(false);
    }
  }
  return (
    <section
      className="admin-stack credential-management"
      aria-label="Credential protection"
    >
      <p className="admin-secondary">
        Control how external provider authentication credentials are registered
        and protected.
      </p>
      {loading && !data && <p role="status">Loading credential management…</p>}
      {(loadError || error) && (
        <Alert tone="danger" title="Credential management unavailable">
          {loadError || error}
        </Alert>
      )}
      {data && (
        <dl className="credential-management-rows">
          <div>
            <dt>
              <label htmlFor="allow-provider-registration">
                Allow application-managed credentials
              </label>
              <small>
                Allow authorized administrators to register encrypted provider
                credentials. Disabling registration preserves existing
                credential usage.
              </small>
              {data.reason && (
                <small>{registrationExplanation(data.reason)}</small>
              )}
            </dt>
            <dd className="credential-policy-control">
              {!data.policyEditable && (
                <LockKeyhole size={14} aria-hidden="true" />
              )}
              <Switch
                id="allow-provider-registration"
                checked={data.allowRegistration}
                disabled={!data.policyEditable || busy || loading}
                onCheckedChange={(value) => void change(value)}
              />
            </dd>
          </div>
          <div>
            <dt>
              Require secure transport
              <small>
                Credential registration, replacement, and verification require
                HTTPS at Core.
              </small>
            </dt>
            <dd>Enforced</dd>
          </div>
          <div>
            <dt>Encryption algorithm</dt>
            <dd>{data.algorithm}</dd>
          </div>
          <div>
            <dt>
              Encryption key
              <small>
                {data.keySource}
                {data.keyVersion && (
                  <>
                    {" "}
                    · <code>{data.keyVersion}</code>
                  </>
                )}
              </small>
            </dt>
            <dd>
              <State value={data.keyStatus} />
            </dd>
          </div>
          <div>
            <dt>
              Protected providers
              {data.unavailableProviders > 0 && (
                <small>
                  {data.unavailableProviders} require key restoration or
                  explicit credential replacement.
                </small>
              )}
            </dt>
            <dd>{data.protectedProviders}</dd>
          </div>
          <div>
            <dt>
              Key rotation
              <small>
                Rotate through the deployment using a protected primary and
                previous key. Keep both keys backed up until credential
                replacement is complete.
              </small>
            </dt>
            <dd>{data.previousKeyProviders} using the previous key</dd>
          </div>
        </dl>
      )}
      {feedback && <p role="status">{feedback}</p>}
    </section>
  );
}
