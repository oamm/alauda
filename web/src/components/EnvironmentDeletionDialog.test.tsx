import axe from "axe-core";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { EnvironmentDeletionDialog } from "./EnvironmentDeletionDialog";
import {
  reviewEnvironmentDeletion,
  deleteEnvironmentReviewed,
  type Environment,
  type EnvironmentDeletionReview,
} from "../api";
vi.mock("../api", async (original) => ({
  ...(await original<typeof import("../api")>()),
  reviewEnvironmentDeletion: vi.fn(),
  deleteEnvironmentReviewed: vi.fn(),
}));
const read = vi.mocked(reviewEnvironmentDeletion),
  remove = vi.mocked(deleteEnvironmentReviewed);
const source = {
  id: "src",
  name: "Development",
  key: "development",
  enabled: true,
  tier: "development",
  tags: {},
} as Environment;
const destination = { ...source, id: "dst", name: "Staging", key: "staging" };
const disabled = {
  ...destination,
  id: "off",
  name: "Disabled",
  enabled: false,
};
const base: EnvironmentDeletionReview = {
  sourceId: "src",
  destinationId: "",
  name: "Development",
  key: "development",
  enabled: true,
  services: 0,
  instances: 0,
  revision: "review",
  dependencies: [],
  blocked: false,
};
beforeEach(() => {
  read.mockReset();
  remove.mockReset();
  read.mockResolvedValue(base);
  remove.mockResolvedValue(base);
});
function mount(onDeleted = vi.fn(async () => {})) {
  return {
    onDeleted,
    ...render(
      <EnvironmentDeletionDialog
        environment={source}
        environments={[source, destination, disabled]}
        onCancel={vi.fn()}
        onDeleted={onDeleted}
      />,
    ),
  };
}
it("confirms an empty deletion without requiring a destination", async () => {
  const { onDeleted } = mount();
  await screen.findByText(
    "This environment has no registered services or instances.",
  );
  const button = screen.getByRole("button", { name: "Delete environment" });
  expect(button).toBeDisabled();
  expect(
    screen.queryByLabelText("Destination environment (required)"),
  ).toBeNull();
  fireEvent.change(screen.getByLabelText("Type Development to confirm"), {
    target: { value: "Development" },
  });
  fireEvent.click(button);
  await waitFor(() =>
    expect(remove).toHaveBeenCalledWith("src", {
      destinationId: "",
      confirmation: "Development",
      revision: "review",
    }),
  );
  await waitFor(() => expect(onDeleted).toHaveBeenCalledWith("src"));
});
it("requires an eligible destination and retains entered data after failure", async () => {
  read.mockImplementation(async (_, destinationId) => ({
    ...base,
    destinationId,
    services: 2,
    instances: 3,
    blocked: !destinationId,
  }));
  remove.mockRejectedValue(new Error("Destination changed. Review it again."));
  mount();
  const select = await screen.findByLabelText(
    "Destination environment (required)",
  );
  expect(screen.queryByRole("option", { name: /Disabled/ })).toBeNull();
  expect(screen.queryByRole("option", { name: /Development/ })).toBeNull();
  fireEvent.change(select, { target: { value: "dst" } });
  fireEvent.change(screen.getByLabelText("Type Development to confirm"), {
    target: { value: "Development" },
  });
  await waitFor(() =>
    expect(
      screen.getByRole("button", { name: "Reassign and delete" }),
    ).toBeEnabled(),
  );
  fireEvent.click(screen.getByRole("button", { name: "Reassign and delete" }));
  const error = await screen.findByText(
    "Destination changed. Review it again.",
  );
  expect(error.closest(".alauda-dialog-scroll")).toBeNull();
  expect(
    screen.getByLabelText("Destination environment (required)"),
  ).toHaveValue("dst");
  expect(screen.getByLabelText("Type Development to confirm")).toHaveValue(
    "Development",
  );
});
it("shows dependency failures separately from an empty environment", async () => {
  read.mockRejectedValue(new Error("Dependency database unavailable"));
  mount();
  expect(
    await screen.findByText("Dependency database unavailable"),
  ).toBeVisible();
  expect(
    screen.queryByText(
      "This environment has no registered services or instances.",
    ),
  ).toBeNull();
  expect(
    screen.getByRole("button", { name: "Delete environment" }),
  ).toBeDisabled();
});
it("retries a failed refresh without repeating a committed deletion", async () => {
  const refreshed = vi
    .fn()
    .mockRejectedValueOnce(new Error("Refresh unavailable"))
    .mockResolvedValue(undefined);
  mount(refreshed);
  await screen.findByText(
    "This environment has no registered services or instances.",
  );
  fireEvent.change(screen.getByLabelText("Type Development to confirm"), {
    target: { value: "Development" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Delete environment" }));
  const refresh = await screen.findByRole("button", { name: "Refresh view" });
  fireEvent.click(refresh);
  await waitFor(() => expect(refreshed).toHaveBeenCalledTimes(2));
  expect(remove).toHaveBeenCalledTimes(1);
});

afterEach(() => {
  delete document.documentElement.dataset.theme;
});
it.each(["light", "dark"])(
  "preserves accessible modal semantics in %s theme",
  async (theme) => {
    document.documentElement.dataset.theme = theme;
    mount();
    await screen.findByText(
      "This environment has no registered services or instances.",
    );
    const result = await axe.run(document.body, {
      runOnly: { type: "tag", values: ["wcag2a", "wcag2aa"] },
    });
    expect(result.violations).toEqual([]);
  },
);
