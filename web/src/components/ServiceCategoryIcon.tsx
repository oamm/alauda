import {
  Activity,
  Box,
  Boxes,
  Cloud,
  Cpu,
  Database,
  Folder,
  Globe,
  HardDrive,
  Layers,
  MessagesSquare,
  Network,
  Server,
  ShieldCheck,
  Terminal,
  Workflow,
  Zap,
  type LucideIcon,
} from "lucide-react";
import type { ReactNode } from "react";
import type { Service, ServiceCategoryIdentity } from "../api";
import "./service-categories.css";

const icons: Record<string, LucideIcon> = {
  globe: Globe,
  database: Database,
  zap: Zap,
  network: Network,
  "messages-square": MessagesSquare,
  activity: Activity,
  "hard-drive": HardDrive,
  "shield-check": ShieldCheck,
  server: Server,
  workflow: Workflow,
  cloud: Cloud,
  box: Box,
  layers: Layers,
  terminal: Terminal,
  folder: Folder,
  cpu: Cpu,
};

export function ServiceCategoryIcon({
  category,
  size = 16,
}: {
  category?: Pick<ServiceCategoryIdentity, "iconKey" | "colorKey">;
  size?: 14 | 16 | 20 | 22 | 32;
}) {
  const key = category?.iconKey ?? "";
  const Icon = Object.prototype.hasOwnProperty.call(icons, key)
    ? icons[key]
    : Boxes;
  return (
    <Icon
      className="service-category-icon"
      data-category-color={category?.colorKey}
      size={size}
      strokeWidth={1.75}
      aria-hidden="true"
    />
  );
}

export function ServiceIdentity({
  service,
  fallback,
}: {
  service?: Service;
  fallback?: ReactNode;
}) {
  if (!service) return <>{fallback}</>;
  const name = service.displayName || service.name;
  return (
    <span className="service-category-label">
      {service.category && (
        <ServiceCategoryIcon category={service.category} size={14} />
      )}
      <span title={service.name}>{name}</span>
    </span>
  );
}
