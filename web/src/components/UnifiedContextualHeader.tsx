import type { RefCallback } from "react";
import { Menu, Moon, RefreshCw, Sun } from "lucide-react";
import type { Environment } from "../api";
import {
  ActionMenu,
  Breadcrumb,
  IconButton,
  Select,
  SelectList,
  type BreadcrumbItem,
} from "./ui";

type HeaderProps = {
  breadcrumb: BreadcrumbItem[];
  actionsRef: RefCallback<HTMLDivElement>;
  environments: Environment[];
  selectedEnvironmentId: string;
  onEnvironmentChange: (id: string) => void;
  refreshing: boolean;
  onRefresh: () => void;
  darkMode: boolean;
  onToggleDarkMode: () => void;
  mobileOpen: boolean;
  onToggleMobileNavigation: () => void;
};

export function UnifiedContextualHeader({
  breadcrumb,
  actionsRef,
  environments,
  selectedEnvironmentId,
  onEnvironmentChange,
  refreshing,
  onRefresh,
  darkMode,
  onToggleDarkMode,
  mobileOpen,
  onToggleMobileNavigation,
}: HeaderProps) {
  const themeLabel = darkMode ? "Light mode" : "Dark mode";
  const environmentOptions = [
    { value: "", label: "All environments" },
    ...environments.map(({ id, name }) => ({ value: id, label: name })),
  ];

  return (
    <header className="alauda-topbar">
      <div className="alauda-topbar-context">
        <IconButton
          id="mobile-nav-toggle"
          className="alauda-mobile-toggle"
          label="Toggle navigation"
          aria-controls="alauda-sidebar"
          aria-expanded={mobileOpen}
          onClick={onToggleMobileNavigation}
          variant="ghost"
        >
          <Menu size={16} aria-hidden="true" />
        </IconButton>
        <Breadcrumb items={breadcrumb} currentId="alauda-current-location" />
      </div>

      <div className="alauda-topbar-actions">
        <div className="alauda-contextual-actions" ref={actionsRef} />
        <div className="alauda-action-divider" aria-hidden="true" />
        <div className="alauda-global-controls">
          {environments.length > 12 ? (
            <SelectList
              aria-label="Environment selector"
              className="alauda-environment-picker"
              value={selectedEnvironmentId}
              onChange={onEnvironmentChange}
              options={environmentOptions}
              searchLabel="Search environments"
            />
          ) : (
            <Select
              aria-label="Environment selector"
              value={selectedEnvironmentId}
              onChange={(event) => onEnvironmentChange(event.target.value)}
            >
              {environmentOptions.map(({ value, label }) => (
                <option key={value} value={value}>
                  {label}
                </option>
              ))}
            </Select>
          )}
          <IconButton
            className="alauda-global-inline"
            label="Refresh"
            aria-busy={refreshing || undefined}
            disabled={refreshing}
            onClick={onRefresh}
            variant="ghost"
          >
            <RefreshCw size={16} aria-hidden="true" />
          </IconButton>
          <IconButton
            className="alauda-global-inline"
            label={themeLabel}
            onClick={onToggleDarkMode}
            variant="ghost"
          >
            {darkMode ? (
              <Sun size={16} aria-hidden="true" />
            ) : (
              <Moon size={16} aria-hidden="true" />
            )}
          </IconButton>
          <ActionMenu
            triggerClassName="alauda-global-menu"
            label="Global controls"
            items={[
              { label: "Refresh", disabled: refreshing, onSelect: onRefresh },
              { label: themeLabel, onSelect: onToggleDarkMode },
            ]}
          />
        </div>
      </div>
    </header>
  );
}
