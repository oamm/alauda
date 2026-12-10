import { useEffect, useRef, useState, type ReactNode } from "react";
import {
  Activity,
  Monitor,
  AlertTriangle,
  Bell,
  Boxes,
  Building2,
  Clock3,
  LayoutDashboard,
  Network,
  LogOut,
  PanelLeftClose,
  PanelLeftOpen,
  Shield,
  Settings,
  Shapes,
} from "lucide-react";

import { Environment } from "../api";
import { ActiveView } from "../types";
import { ContextualActionsContext, ScrollArea } from "./ui";
import { UnifiedContextualHeader } from "./UnifiedContextualHeader";
import { administrationRoute, useAdministrationLocation } from "./AdministrationLayout";
import { SidebarApplicationBuild } from "./ApplicationBuild";

type AppShellProps = {
  canAdmin: boolean;
  canReadCategories?: boolean;
  activeView: ActiveView;
  context?: string;
  contextSection?: string;
  contextHref?: string;
  onContextNavigate?: () => void;
  contextualActionsEnabled?: boolean;
  children: ReactNode;
  darkMode: boolean;
  environments: Environment[];
  refreshing: boolean;
  selectedEnvironmentId: string;
  onEnvironmentChange: (environmentId: string) => void;
  onRefresh: () => void;
  onLogout: () => void;
  onToggleDarkMode: () => void;
  onViewChange: (view: ActiveView) => void;
};

const groups: Array<{
  label: string;
  items: Array<{
    icon: typeof LayoutDashboard;
    label: string;
    view: ActiveView;
    admin?: boolean;
  }>;
}> = [
  {
    label: "Workspace",
    items: [
      { icon: LayoutDashboard, label: "Dashboard", view: "dashboard" },
      { icon: Boxes, label: "Services", view: "services" },
      { icon: Building2, label: "Environments", view: "environments" },
    ],
  },
  {
    label: "Operations",
    items: [
      { icon: Activity, label: "Health", view: "health" },
      { icon: Activity, label: "Service Status", view: "service-status" },
      { icon: Monitor, label: "Agents", view: "agents", admin: true },
      { icon: Clock3, label: "Execution Queue", view: "execution-queue", admin: true },
      { icon: AlertTriangle, label: "Incidents", view: "incidents" },
      { icon: Bell, label: "Alerts", view: "alerts", admin: true },
      { icon: Clock3, label: "Events", view: "events" },
    ],
  },
  {
    label: "Administration",
    items: [
      { icon: Shapes, label: "Categories", view: "categories" },
      { icon: Shield, label: "Security", view: "security", admin: true },
      { icon: Network, label: "Network", view: "network", admin: true },
      { icon: Settings, label: "Settings", view: "settings", admin: true },
    ],
  },
];

const sidebarPreference = "alauda.sidebar";

export function AppShell({
  activeView,
  canAdmin,
  canReadCategories,
  children,
  context,
  contextSection,
  contextHref,
  onContextNavigate,
  contextualActionsEnabled = true,
  darkMode,
  environments,
  refreshing,
  selectedEnvironmentId,
  onEnvironmentChange,
  onRefresh,
  onLogout,
  onToggleDarkMode,
  onViewChange,
}: AppShellProps) {
  const [expanded, setExpanded] = useState<boolean | undefined>(() => {
    const saved = localStorage.getItem(sidebarPreference);
    return saved === null ? undefined : saved === "expanded";
  });
  const [mobileOpen, setMobileOpen] = useState(false);
  const pageViewport = useRef<HTMLDivElement>(null);
  const [actionsTarget, setActionsTarget] = useState<HTMLDivElement | null>(
    null,
  );
  const adminLocation = useAdministrationLocation();
  const viewLabel =
    groups
      .flatMap((group) => group.items)
      .find((item) => item.view === activeView)?.label ?? activeView;

  useEffect(() => {
    document.documentElement.dataset.theme = darkMode ? "dark" : "light";
  }, [darkMode]);

  useEffect(() => {
    if (pageViewport.current) pageViewport.current.scrollTop = 0;
  }, [activeView]);

  function toggleSidebar() {
    const next = !(expanded ?? true);
    localStorage.setItem(sidebarPreference, next ? "expanded" : "collapsed");
    setExpanded(next);
  }

  function navigate(view: ActiveView) {
    setMobileOpen(false);
    onViewChange(view);
    if (mobileOpen)
      requestAnimationFrame(() =>
        document.getElementById("workspace")?.focus(),
      );
  }

  function toggleMobileNavigation() {
    setMobileOpen(!mobileOpen);
    if (!mobileOpen) {
      requestAnimationFrame(() =>
        document
          .querySelector<HTMLButtonElement>(
            ".alauda-nav-item[aria-current='page']",
          )
          ?.focus(),
      );
    }
  }

  return (
    <div
      className={darkMode ? "alauda-shell dark" : "alauda-shell"}
      data-sidebar={
        expanded === undefined ? undefined : expanded ? "expanded" : "collapsed"
      }
      data-mobile-open={mobileOpen}
      onKeyDown={(event) => {
        if (event.key === "Escape" && mobileOpen) {
          setMobileOpen(false);
          document.getElementById("mobile-nav-toggle")?.focus();
        }
      }}
    >
      <a href="#workspace" className="alauda-skip">
        Skip to content
      </a>
      <aside id="alauda-sidebar" className="alauda-sidebar">
        <div className="alauda-brand">
          <div className="alauda-brand-mark" aria-hidden="true">
            A
          </div>
          <strong>Alauda</strong>
        </div>
        <ScrollArea className="alauda-sidebar-scroll">
        <nav aria-label="Primary navigation" className="alauda-nav">
          {groups.map(({ label, items }) => {
            const visible = items.filter((item) =>
              item.view === "categories" ? canReadCategories : !item.admin || canAdmin);
            if (!visible.length) return null;
            return (
              <div
                className="alauda-nav-group"
                key={label}
                role="group"
                aria-label={label}
              >
                <span className="alauda-nav-label" aria-hidden="true">
                  {label}
                </span>
                {visible.map(({ icon: Icon, label: name, view }) => (
                  <button
                    aria-current={activeView === view ? "page" : undefined}
                    title={name}
                    className="alauda-nav-item"
                    key={view}
                    type="button"
                    onClick={() => navigate(view)}
                  >
                    <Icon size={18} aria-hidden="true" />
                    <span>{name}</span>
                  </button>
                ))}
              </div>
            );
          })}
        </nav>
        </ScrollArea>
        <div className="alauda-sidebar-footer">
          <SidebarApplicationBuild />
          <button
            className="alauda-nav-item"
            onClick={onLogout}
            type="button"
            aria-label="Log out"
            title="Log out"
          >
            <LogOut size={18} aria-hidden="true" />
            <span>Log out</span>
          </button>
          <button
            className="alauda-nav-item alauda-sidebar-toggle"
            type="button"
            aria-label={
              expanded === false ? "Expand sidebar" : "Collapse sidebar"
            }
            aria-expanded={expanded !== false}
            onClick={toggleSidebar}
            title={expanded === false ? "Expand sidebar" : "Collapse sidebar"}
          >
            {expanded === false ? (
              <PanelLeftOpen size={18} />
            ) : (
              <PanelLeftClose size={18} />
            )}
            <span>
              {expanded === false ? "Expand sidebar" : "Collapse sidebar"}
            </span>
          </button>
        </div>
      </aside>
      <div className="alauda-workspace">
        <UnifiedContextualHeader
          breadcrumb={
            activeView === "security" || activeView === "network" || activeView === "settings"
              ? [{ label: "Administration" }, { label: viewLabel }, { label: administrationRoute(activeView, adminLocation).title }]
              : activeView === "categories" ? [{ label: "Administration" },{ label: viewLabel }] : context
              ? [
                  {
                    label: viewLabel,
                    href: `/${activeView}`,
                    onNavigate: () => navigate(activeView),
                  },
                  { label: context, href: contextHref, onNavigate: onContextNavigate },
                  ...(contextSection ? [{ label: contextSection }] : []),
                ]
              : [{ label: viewLabel }]
          }
          actionsRef={setActionsTarget}
          environments={environments}
          selectedEnvironmentId={selectedEnvironmentId}
          onEnvironmentChange={onEnvironmentChange}
          refreshing={refreshing}
          onRefresh={onRefresh}
          darkMode={darkMode}
          onToggleDarkMode={onToggleDarkMode}
          mobileOpen={mobileOpen}
          onToggleMobileNavigation={toggleMobileNavigation}
        />
        <main
          className="alauda-content"
          data-layout={activeView === "services" ? "split" : "page"}
          id="workspace"
          tabIndex={-1}
          aria-labelledby="alauda-current-location"
        >
          <ScrollArea className="alauda-page" viewportClassName="alauda-page-viewport" ref={pageViewport}
            axis={activeView === "services" ? "none" : "vertical"}
            tabIndex={activeView === "services" ? undefined : 0}
          >
            <div className="alauda-page-content">
              <ContextualActionsContext.Provider value={contextualActionsEnabled ? actionsTarget : null}>
                {children}
              </ContextualActionsContext.Provider>
            </div>
          </ScrollArea>
        </main>
      </div>
    </div>
  );
}
