import {
  useEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from "react";
import {
  Settings,
  Globe,
  Database,
  HardDrive,
  KeyRound,
  FolderLock,
  Users,
  KeySquare,
  Fingerprint,
  Monitor,
  Shield,
  ShieldOff,
  ClipboardList,
  type LucideIcon,
} from "lucide-react";
import { ContextualActionsContext, FormField, Select } from "./ui";
import "./administration-layout.css";

export type AdminArea = "settings" | "security" | "network";
type SectionGroup = {
  name: string;
  items: { id: string; title: string; icon: LucideIcon }[];
};
const groups: Record<AdminArea, SectionGroup[]> = {
  settings: [
    {
      name: "Application",
      items: [
        { id: "general", title: "General", icon: Settings },
        { id: "public-status", title: "Public status page", icon: Globe },
        { id: "tls", title: "TLS & Certificates", icon: Shield },
      ],
    },
    {
      name: "Data management",
      items: [
        { id: "retention", title: "Data retention", icon: Database },
        { id: "maintenance", title: "Storage & maintenance", icon: HardDrive },
      ],
    },
    {
      name: "Integrations",
      items: [
        { id: "secret-providers", title: "Secret providers", icon: KeyRound },
        { id: "secret-groups", title: "Secret groups", icon: FolderLock },
      ],
    },
    {
      name: "Agents",
      items: [
        { id: "agent-identity", title: "Agent identity", icon: Fingerprint },
      ],
    },
  ],
  network: [
    {
      name: "Network management",
      items: [
        { id: "network-policies", title: "Network policies", icon: Shield },
        {
          id: "blocked-destinations",
          title: "Blocked destinations",
          icon: ShieldOff,
        },
      ],
    },
    { name: "Diagnostics", items: [{ id: "policy-evaluator", title: "Policy evaluator", icon: Globe }] },
  ],
  security: [
    {
      name: "Access management",
      items: [
        { id: "users", title: "Users", icon: Users },
        { id: "api-tokens", title: "API tokens", icon: KeySquare },
        {
          id: "application-keys",
          title: "Application keys",
          icon: Fingerprint,
        },
        { id: "sessions", title: "Sessions", icon: Monitor },
        { id: "credential-management", title: "Credential management", icon: KeyRound },
      ],
    },
    {
      name: "Auditing",
      items: [{ id: "audit-log", title: "Audit log", icon: ClipboardList }],
    },
  ],
};

const legacy: Record<AdminArea, Record<string, string>> = {
  settings: {
    secrets: "secret-providers",
    providers: "secret-providers",
    references: "secret-groups",
    profiles: "secret-providers",
    "authentication-profiles": "secret-providers",
    "secret-providers/authentication-profiles": "secret-providers",
    "secret-providers/profiles": "secret-providers",
    "secret-providers/providers": "secret-providers",
    "secret-providers/references": "secret-groups",
    "secret-references": "secret-groups",
  },
  network: { network: "network-policies", evaluator: "policy-evaluator", blocked: "blocked-destinations" },
  security: {
    overview: "users",
    tokens: "api-tokens",
    keys: "application-keys",
    audit: "audit-log",
  },
};

export function administrationRoute(area: AdminArea, location: string) {
  const [path, search] = location.split("?", 2);
  const query = new URLSearchParams(search);
  const prefix = area === "network" && /^\/security(?:[/?]|$)/.test(location) ? "/security" : `/${area}`;
  const suffix = path.startsWith(prefix + "/")
    ? path.slice(prefix.length + 1).replace(/\/$/, "")
    : "";
  const requested =
    !suffix || suffix === "overview" ? (query.get("tab") ?? suffix) : suffix;
  if (area === "security" && ["network", "network-policies", "blocked", "blocked-destinations", "evaluator", "policy-evaluator"].includes(requested)) area = "network";
  if (
    area === "settings" &&
    /(?:^|\/)(?:authentication-)?profiles$/.test(requested)
  )
    query.set("guide", "deployment");
  const destination = Object.prototype.hasOwnProperty.call(
    legacy[area],
    requested,
  )
    ? legacy[area][requested]
    : requested;
  const leaf =
    groups[area]
      .flatMap((group) => [...group.items])
      .find((item) => item.id === destination) ?? groups[area][0].items[0];
  query.delete("tab");
  return {
    ...leaf,
    area,
    path: `/${area}/${leaf.id}${query.size ? "?" + query.toString() : ""}`,
  };
}

const locationEvent = "alauda-administration-location";
const locationSnapshot = () =>
  window.location.pathname + window.location.search;
function subscribe(listener: () => void) {
  window.addEventListener("popstate", listener);
  window.addEventListener(locationEvent, listener);
  return () => {
    window.removeEventListener("popstate", listener);
    window.removeEventListener(locationEvent, listener);
  };
}

export function useAdministrationLocation() {
  return useSyncExternalStore(subscribe, locationSnapshot);
}

export function navigateAdministration(
  area: AdminArea,
  leaf: string,
  query = "",
  state: object = {},
) {
  const next = `/${area}/${leaf}${query ? "?" + query : ""}`;
  if (next === locationSnapshot()) return;
  window.history.pushState(state, "", next);
  window.dispatchEvent(new Event(locationEvent));
}

export function replaceAdministrationSearch(query: URLSearchParams) {
  window.history.replaceState(
    window.history.state,
    "",
    window.location.pathname + (query.size ? "?" + query : ""),
  );
  window.dispatchEvent(new Event(locationEvent));
}

export function AdministrationLayout({
  area,
  children,
  status,
  description,
}: {
  area: AdminArea;
  children: ReactNode;
  status?: ReactNode;
  description?: string;
}) {
  const location = useAdministrationLocation();
  const leaf = administrationRoute(area, location);
  const [actions, setActions] = useState<HTMLDivElement | null>(null);
  const title = useRef<HTMLHeadingElement>(null);
  const previous = useRef(leaf.id);
  const label = area === "settings" ? "Settings" : area === "network" ? "Network" : "Security";
  useEffect(() => {
    if (
      ((area === "network" && /^\/security(?:[/?]|$)/.test(location)) || location === `/${area}` ||
        location.startsWith(`/${area}?`) ||
        location.startsWith(`/${area}/`)) &&
      location !== leaf.path
    ) {
      window.history.replaceState(window.history.state, "", leaf.path);
      window.dispatchEvent(new Event(locationEvent));
    }
  }, [area, location, leaf.path]);
  useEffect(() => {
    if (previous.current !== leaf.id) {
      title.current?.focus();
      previous.current = leaf.id;
    }
  }, [leaf.id]);
  return (
    <div className="admin-layout">
      <nav className="admin-section-nav" aria-label={`${label} sections`}>
        {groups[area].map((group) => (
          <div
            key={group.name}
            className="admin-section-group"
            role="group"
            aria-label={group.name}
          >
            <span className="admin-section-label">{group.name}</span>
            {group.items.map(({ id, title, icon: Icon }) => (
              <a
                key={id}
                href={`/${area}/${id}`}
                aria-current={leaf.id === id ? "page" : undefined}
                onClick={(event) => {
                  if (
                    event.button ||
                    event.metaKey ||
                    event.ctrlKey ||
                    event.shiftKey ||
                    event.altKey
                  )
                    return;
                  event.preventDefault();
                  if (leaf.id !== id) navigateAdministration(area, id);
                }}
              >
                <Icon size={16} aria-hidden="true" /> {title}
              </a>
            ))}
          </div>
        ))}
      </nav>
      <div className="admin-section-selector">
        <FormField label={`${label} section`}>
          <Select
            value={leaf.id}
            onChange={(event) =>
              navigateAdministration(area, event.target.value)
            }
          >
            {groups[area].map((group) => (
              <optgroup key={group.name} label={group.name}>
                {group.items.map((item) => (
                  <option key={item.id} value={item.id}>
                    {item.title}
                  </option>
                ))}
              </optgroup>
            ))}
          </Select>
        </FormField>
      </div>
      <section
        className="admin-section-body admin-workspace"
        aria-labelledby="administration-view-title"
      >
        <div className="admin-section-heading">
          <div>
            <h1 id="administration-view-title" tabIndex={-1} ref={title}>
              {leaf.title}
            </h1>
            {description && <p className="admin-section-description">{description}</p>}
          </div>
          <div className="admin-section-actions">
            {status}
            <div className="admin-section-action-buttons" ref={setActions} />
          </div>
        </div>
        <ContextualActionsContext.Provider value={actions}>
          {children}
        </ContextualActionsContext.Provider>
      </section>
    </div>
  );
}
