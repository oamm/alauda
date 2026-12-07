import { useState } from "react";
import { settingsURL, useAdminData } from "./AdministrationUI";
import {
  Alert,
  Button,
  Card,
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogBody,
} from "./ui";

type Row = { name: string; value: string | number | boolean; origin: string };
type Property = {
  label: string;
  effective: string;
  source: string;
  pending?: string;
};

export function OperationalSettings({
  deployment = [],
  error,
}: {
  deployment?: Row[];
  error?: string | null;
}) {
  const [open, setOpen] = useState(false);
  const result = useAdminData<{ items: Property[] }>(
    settingsURL + "/operational",
  );
  const properties = result.data?.items ?? [];
  const diagnostics = properties.map((item) => ({
    name: item.label,
    value: item.effective,
    origin:
      item.pending === undefined
        ? item.source
        : item.source + " (pending restart: " + item.pending + ")",
  }));
  const summary = [...deployment, ...diagnostics].filter((row) =>
    ["Storage provider", "Core listener", "Log level"].includes(row.name),
  );
  return (
    <Card className="settings-card shadow-none">
      <h2>Deployment information</h2>
      {(error || result.error) && (
        <Alert tone="danger" title="Deployment information unavailable">
          {error || result.error}
        </Alert>
      )}
      <dl className="deployment-summary">
        {summary.map((row) => (
          <div key={row.name}>
            <dt>{row.name}</dt>
            <dd>{String(row.value)}</dd>
          </div>
        ))}
      </dl>
      <Button className="justify-self-start" onClick={() => setOpen(true)}>
        View diagnostics
      </Button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="settings-diagnostics">
          <DialogHeader>
            <DialogTitle>Deployment diagnostics</DialogTitle>
          </DialogHeader>
          <DialogBody>
            <dl>
              {[
                ...deployment.filter(
                  (row) =>
                    !properties.length ||
                    ["Storage provider", "Core listener"].includes(row.name),
                ),
                ...diagnostics,
              ].map((row) => (
                <div key={row.name}>
                  <dt>{row.name}</dt>
                  <dd>
                    {String(row.value)} &middot; {row.origin}
                  </dd>
                </div>
              ))}
            </dl>
          </DialogBody>
        </DialogContent>
      </Dialog>
    </Card>
  );
}
