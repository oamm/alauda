import { createContext, useContext } from "react";
import { useAdminData } from "./AdministrationUI";
import { serviceStatusSettingsURL } from "./ServiceStatus";
import {
  StatusCompositionFields,
  type StatusSettings,
} from "./StatusComposition";
import { Alert, LoadingState } from "./ui";

export const StatusAdministration = createContext(false);

export function PublicStatusSettings({
  onPreview,
}: { onPreview?: () => void } = {}) {
  const admin = useContext(StatusAdministration);
  const state = useAdminData<StatusSettings>(
    admin ? serviceStatusSettingsURL : "",
  );
  if (!admin) return null;
  return state.loading ? (
    <LoadingState label="Loading status configuration" />
  ) : state.error ? (
    <Alert tone="danger" title="Status configuration unavailable">
      {state.error}
    </Alert>
  ) : (
    state.data && (
      <StatusCompositionFields initial={state.data} onPreview={onPreview} />
    )
  );
}
