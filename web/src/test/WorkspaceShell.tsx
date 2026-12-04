import type { ReactNode } from "react";
import { AppShell } from "../components/AppShell";
import type { ActiveView } from "../types";

export function WorkspaceShell({
  view,
  context,
  children,
}: {
  view: ActiveView;
  context?: string;
  children: ReactNode;
}) {
  return (
    <AppShell
      activeView={view}
      context={context}
      canAdmin
      darkMode={false}
      environments={[]}
      selectedEnvironmentId=""
      refreshing={false}
      onEnvironmentChange={() => {}}
      onRefresh={() => {}}
      onLogout={() => {}}
      onToggleDarkMode={() => {}}
      onViewChange={() => {}}
    >
      {children}
    </AppShell>
  );
}
