import { describe, expect, it } from "vitest";
import type { AvailabilitySummary } from "../api";
import { displayObservedAvailability } from "./observed-availability";

const observed = (
  available?: number,
  coverage?: number,
): AvailabilitySummary => ({
  windowHours: 24,
  availabilityPercent: 100,
  downtimeSeconds: 0,
  incidentCount: 0,
  observedAvailabilityPercent: available,
  monitoringCoveragePercent: coverage,
});

describe("observed availability", () => {
  it("never reads the legacy availability value as monitoring evidence", () => {
    expect(displayObservedAvailability(observed())).toMatchObject({
      value: "N/A",
      sample: undefined,
    });
    expect(displayObservedAvailability(observed(0, 0))).toMatchObject({
      value: "N/A",
      sample: undefined,
      coverageLabel: "0.0% monitoring coverage",
    });
  });

  it("preserves sparse confirmed observations without presenting a window-wide headline", () => {
    expect(displayObservedAvailability(observed(0, 0.01))).toEqual({
      value: "N/A",
      coverageLabel: "<0.1% monitoring coverage",
      sample: { coverage: 0.01, observed: 0 },
    });
    expect(displayObservedAvailability(observed(100, 1)).value).toBe("N/A");
  });

  it("reports observed success or confirmed downtime once coverage is sufficient", () => {
    expect(displayObservedAvailability(observed(0, 60)).value).toBe("0.00%");
    expect(displayObservedAvailability(observed(99.98, 50)).value).toBe(
      "99.98%",
    );
    expect(displayObservedAvailability(observed(100, 101)).value).toBe("N/A");
  });
});
