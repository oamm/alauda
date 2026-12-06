import type { AvailabilitySummary } from "../api";

// A ratio can be mathematically valid over a few observations while saying
// little about the selected window. Keep coverage visible and withhold the
// headline below half the window. The API's evidence and totals are unchanged.
const minimumWindowCoverage = 50;

export function displayObservedAvailability(data?: AvailabilitySummary) {
  const coverage = data?.monitoringCoveragePercent;
  const observed = data?.observedAvailabilityPercent;
  const hasCoverage =
    typeof coverage === "number" &&
    Number.isFinite(coverage) &&
    coverage >= 0 &&
    coverage <= 100;
  const hasObservations =
    hasCoverage &&
    coverage > 0 &&
    typeof observed === "number" &&
    Number.isFinite(observed) &&
    observed >= 0 &&
    observed <= 100;

  return {
    value:
      hasObservations && coverage >= minimumWindowCoverage
        ? observed.toFixed(2) + "%"
        : "N/A",
    coverageLabel: hasCoverage
      ? (coverage > 0 && coverage < 0.1 ? "<0.1" : coverage.toFixed(1)) +
        "% monitoring coverage"
      : undefined,
    sample: hasObservations ? { coverage, observed } : undefined,
  };
}
