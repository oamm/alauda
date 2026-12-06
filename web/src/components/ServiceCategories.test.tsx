import { createRef, useState } from "react";
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Service, ServiceCategory, ServiceCategoryCatalog } from "../api";
import { CategoriesWorkspace } from "./CategoriesWorkspace";
import { ServiceExplorer, type ServiceExplorerProps } from "./ServiceExplorer";
import { ContextualActionsContext } from "./ui";

const apis: ServiceCategory = {
  id: "category-api",
  key: "api",
  name: "APIs",
  description: "",
  iconKey: "globe",
  colorKey: "blue",
  isSystem: true,
  createdAt: "",
  updatedAt: "",
  serviceCount: 51,
};
const cache: ServiceCategory = {
  ...apis,
  id: "custom-cache",
  key: "custom-cache",
  name: "Custom Cache",
  iconKey: "zap",
  colorKey: "amber",
  isSystem: false,
  serviceCount: 3,
};
const list: Service[] = [
  {
    id: "one",
    name: "Accounts.Api",
    displayName: "Accounts",
    category: apis,
    categoryId: apis.id,
    healthStatus: "Healthy",
  },
  {
    id: "two",
    name: "Redis",
    displayName: "Redis",
    category: cache,
    categoryId: cache.id,
    healthStatus: "Unknown",
  },
];
const catalogue: ServiceCategoryCatalog = {
  categories: [apis, cache],
  iconKeys: ["globe", "zap"],
  colorKeys: ["blue", "amber"],
};
const props: ServiceExplorerProps = {
  id: "explorer",
  headingRef: createRef(),
  services: list,
  total: 54,
  instanceCounts: new Map(),
  duplicateNames: new Set(),
  loading: false,
  error: "",
  onRetry: vi.fn(),
  canWrite: true,
  canCopy: true,
  selectedId: "one",
  onNavigate: vi.fn(),
  query: "",
  onQuery: vi.fn(),
  health: "all",
  onHealth: vi.fn(),
  discoveryActivity: "all",
  onDiscoveryActivity: vi.fn(),
  discoveryNow: 0,
  tag: "",
  onTag: vi.fn(),
  sort: "name-asc",
  canSortByInstances: true,
  onSort: vi.fn(),
  scrollKey: "test",
  scrollState: { key: "", top: 0, revealedSelection: "" },
  page: 1,
  pageCount: 2,
  onPage: vi.fn(),
  bulkIds: [],
  onToggleBulk: vi.fn(),
  onSelectPage: vi.fn(),
  onClearBulk: vi.fn(),
  onCopyBulk: vi.fn(),
  onDeleteBulk: vi.fn(),
  deleting: false,
  categories: [apis, cache],
  categoryIds: [],
  onCategories: vi.fn(),
  categoryCounts: { [apis.id]: 51, [cache.id]: 3 },
  grouped: true,
  categoryOrder: "asc",
  onGrouping: vi.fn(),
  onCategoryOrder: vi.fn(),
  canCategorize: true,
  onCategorize: vi.fn(async () => 54),
};
beforeEach(() => localStorage.clear());
afterEach(() => vi.unstubAllGlobals());

describe("Service categories", () => {
  it("shows server totals and distinct category and health identity, and supports keyboard focus", () => {
    render(<ServiceExplorer {...props} />);
    const group = screen.getByRole("button", { name: "APIs, 51 services" });
    expect(group).toHaveAttribute("aria-expanded", "true");
    const account = screen.getByRole("button", { name: "Accounts" });
    act(() => account.focus());
    fireEvent.keyDown(account, { key: "ArrowDown" });
    expect(screen.getByRole("button", { name: "Redis" })).toHaveFocus();
    expect(account.querySelector("[data-category-color]")).toHaveAttribute(
      "data-category-color",
      "blue",
    );
    expect(account.querySelector("[data-semantic-role]")).toHaveAttribute(
      "data-semantic-role",
      "success",
    );
    expect(
      screen
        .getByRole("button", { name: "Redis" })
        .querySelector("[data-semantic-role]"),
    ).toHaveAttribute("data-semantic-role", "neutral");
  });

  it("persists collapsed groups and temporarily expands matches without replacing the preference", () => {
    const first = render(<ServiceExplorer {...props} />);
    fireEvent.click(
      screen.getByRole("button", { name: "Custom Cache, 3 services" }),
    );
    expect(
      screen.queryByRole("button", { name: "Redis" }),
    ).not.toBeInTheDocument();
    first.unmount();
    const next = render(<ServiceExplorer {...props} />);
    expect(
      screen.getByRole("button", { name: "Custom Cache, 3 services" }),
    ).toHaveAttribute("aria-expanded", "false");
    next.rerender(<ServiceExplorer {...props} query="redis" />);
    expect(screen.getByRole("button", { name: "Redis" })).toBeVisible();
    next.rerender(<ServiceExplorer {...props} />);
    expect(
      screen.queryByRole("button", { name: "Redis" }),
    ).not.toBeInTheDocument();
  });

  it("opens a matching category on its first page without pretending its rows are loaded", () => {
    const onPage = vi.fn();
    render(
      <ServiceExplorer
        {...props}
        services={[list[0]]}
        onPage={onPage}
        categoryGroups={[
          { ...apis, count: 51 },
          { ...cache, count: 3 },
        ]}
      />,
    );
    const group = screen.getByRole("button", {
      name: "Custom Cache, 3 services",
    });
    expect(group).toHaveAttribute("aria-expanded", "false");
    expect(
      screen.queryByRole("button", { name: "Redis" }),
    ).not.toBeInTheDocument();
    fireEvent.click(group);
    expect(onPage).toHaveBeenCalledWith(2);
  });

  it("selects multiple category filters and keeps an explicit all-matching bulk scope", async () => {
    const user = userEvent.setup();
    const assign = vi.fn(async () => 54);
    function Harness() {
      const [ids, setIds] = useState<string[]>([]);
      return (
        <ServiceExplorer
          {...props}
          categoryIds={ids}
          onCategories={setIds}
          onCategorize={assign}
        />
      );
    }
    render(<Harness />);
    await user.click(screen.getByRole("button", { name: "Filters" }));
    await user.click(screen.getByRole("checkbox", { name: "APIs" }));
    await user.click(screen.getByRole("checkbox", { name: "Custom Cache" }));
    await user.click(screen.getByRole("button", { name: "Done" }));
    expect(
      screen.getByRole("button", { name: "Remove category filter: APIs" }),
    ).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Selection mode" }));
    await user.click(
      screen.getByRole("button", { name: "Select all matching" }),
    );
    expect(
      screen.getByText("54 matching services selected"),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Delete" }),
    ).toBeDisabled();
    await user.click(screen.getByRole("button", { name: "Change category" }));
    const dialog = screen.getByRole("dialog", { name: "Change category" });
    await user.click(
      within(dialog).getByRole("combobox", { name: "Category" }),
    );
    await user.click(screen.getByRole("option", { name: "Custom Cache" }));
    await user.click(
      within(dialog).getByRole("button", { name: "Change category" }),
    );
    await waitFor(() => expect(assign).toHaveBeenCalledWith(cache.id, true));
  });

  it("protects system categories and requires a destination before deleting a used category", async () => {
    const user = userEvent.setup();
    const onChanged = vi.fn(async () => undefined);
    const request = vi.fn(
      async () =>
        new Response(JSON.stringify({ reassigned: 3 }), { status: 200 }),
    );
    vi.stubGlobal("fetch", request);
    const host = document.createElement("div");
    document.body.append(host);
    try {
      render(
        <ContextualActionsContext.Provider value={host}>
          <CategoriesWorkspace
            catalogue={catalogue}
            error=""
            canOpenServices
            onChanged={onChanged}
            onRetry={vi.fn()}
            onServices={vi.fn()}
            permissions={{
              read: true,
              create: true,
              update: true,
              delete: true,
              assign: true,
              bulk: true,
            }}
          />
        </ContextualActionsContext.Provider>,
      );
      expect(
        screen.getByRole("button", { name: "Create category" }),
      ).toBeInTheDocument();
      expect(
        screen.queryByRole("button", { name: "Actions for APIs" }),
      ).not.toBeInTheDocument();
      await user.click(
        screen.getByRole("button", { name: "Actions for Custom Cache" }),
      );
      await user.click(screen.getByRole("menuitem", { name: "Delete" }));
      const dialog = screen.getByRole("dialog", {
        name: "Delete Custom Cache?",
      });
      expect(
        within(dialog).getByRole("button", { name: "Delete category" }),
      ).toBeDisabled();
      await user.click(
        within(dialog).getByRole("combobox", { name: "Destination category" }),
      );
      expect(
        screen.queryByRole("option", { name: "Custom Cache" }),
      ).not.toBeInTheDocument();
      await user.click(screen.getByRole("option", { name: "APIs" }));
      await user.click(
        within(dialog).getByRole("button", { name: "Delete category" }),
      );
      await waitFor(() => expect(onChanged).toHaveBeenCalled());
      const requests = request.mock.calls as unknown as [string, RequestInit][];
      expect(requests[0][0]).toContain("destinationCategoryId=category-api");
      expect(requests[0][1].method).toBe("DELETE");
    } finally {
      host.remove();
    }
  });

  it("distinguishes an unavailable catalogue from empty search results", () => {
    const admin = {
      read: true,
      create: false,
      update: false,
      delete: false,
      assign: false,
      bulk: false,
    };
    const actions = {
      onRetry: vi.fn(),
      onChanged: vi.fn(async () => undefined),
      onServices: vi.fn(),
    };
    const result = render(
      <CategoriesWorkspace
        permissions={admin}
        canOpenServices={false}
        error="Request failed"
        {...actions}
      />,
    );
    expect(screen.getByText("Categories unavailable")).toBeInTheDocument();
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
    result.rerender(
      <CategoriesWorkspace
        permissions={admin}
        canOpenServices={false}
        error=""
        catalogue={catalogue}
        {...actions}
      />,
    );
    fireEvent.change(
      screen.getByRole("searchbox", { name: "Search categories" }),
      { target: { value: "unknown case" } },
    );
    expect(screen.getByText("No matching categories")).toBeInTheDocument();
  });
});
