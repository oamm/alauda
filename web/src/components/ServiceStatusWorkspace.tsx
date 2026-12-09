import { useEffect, useState } from "react";
import { useAdministrationLocation } from "./AdministrationLayout";
import { InternalServiceStatus, PublicServiceStatus } from "./ServiceStatus";
import { PublicStatusSettings } from "./StatusPublication";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./ui";

const overview = "overview";
const configuration = "configuration";
const preview = "public-preview";
const base = "/service-status";

export function ServiceStatusWorkspace({
  admin,
  environment,
  categories,
  onHistory,
  onService,
  theme,
}: {
  admin: boolean;
  environment: string;
  categories: { id: string; name: string }[];
  onHistory: (service: string, check: string, environment: string) => void;
  onService: (service: string, environment: string) => void;
  theme: { dark: boolean; toggle: () => void };
}) {
  const location = useAdministrationLocation();
  const path = location.split("?")[0];
  const legacy = path === "/settings/public-status" || path === "/settings";
  const requested = legacy ? configuration : path.slice(base.length + 1);
  const tab =
    admin && (requested === configuration || requested === preview)
      ? requested
      : overview;
  const [loadedConfiguration, setLoadedConfiguration] = useState(
    tab === configuration,
  );
  useEffect(() => {
    if (legacy)
      window.history.replaceState(window.history.state, "", base + "/" + tab);
    if (tab === configuration) setLoadedConfiguration(true);
  }, [legacy, tab]);
  function navigate(value: string) {
    window.history.pushState(
      {},
      "",
      value === overview ? base : base + "/" + value,
    );
    window.dispatchEvent(new PopStateEvent("popstate"));
  }
  return (
    <section className="service-status-workspace" aria-label="Service Status">
      <header>
        <h1>Service Status</h1>
        <p>Monitor service availability and historical health.</p>
      </header>
      <Tabs value={tab} onValueChange={navigate}>
        <TabsList aria-label="Service Status views">
          <TabsTrigger value={overview}>Overview</TabsTrigger>
          {admin && (
            <TabsTrigger value={configuration}>Configuration</TabsTrigger>
          )}
          {admin && <TabsTrigger value={preview}>Public preview</TabsTrigger>}
        </TabsList>
        <TabsContent value={overview}>
          <InternalServiceStatus
            environment={environment}
            categories={categories}
            onHistory={onHistory}
            onService={onService}
          />
        </TabsContent>
        {admin && (
          <TabsContent
            value={configuration}
            forceMount
            hidden={tab !== configuration}
          >
            {loadedConfiguration && (
              <PublicStatusSettings onPreview={() => navigate(preview)} />
            )}
          </TabsContent>
        )}
        {admin && (
          <TabsContent value={preview}>
            <PublicServiceStatus preview theme={theme} />
          </TabsContent>
        )}
      </Tabs>
    </section>
  );
}
