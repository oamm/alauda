import { CalendarDate, Time } from "@internationalized/date";
import { describe, expect, it } from "vitest";
import {
  readTimeRange,
  resolveTimeRange,
  resolveWallTime,
  toWallTime,
} from "./time-range";
import { formatDateTime } from "./date-format";

describe("operational time ranges", () => {
  it("uses fixed elapsed time for relative durations across daylight saving changes", () => {
    const range = readTimeRange(new URLSearchParams("timeRange=24h"));
    expect(
      resolveTimeRange(
        range,
        "America/Los_Angeles",
        new Date("2026-03-09T12:00:00Z"),
      ),
    ).toEqual({
      from: "2026-03-08T12:00:00.000Z",
      to: "2026-03-09T12:00:00.000Z",
    });
  });

  it.each([
    [
      "2026-03-09T12:00:00Z",
      "2026-03-08T08:00:00.000Z",
      "2026-03-09T06:59:59.999Z",
    ],
    [
      "2026-11-02T12:00:00Z",
      "2026-11-01T07:00:00.000Z",
      "2026-11-02T07:59:59.999Z",
    ],
  ])(
    "calculates short and long calendar days in the chosen zone",
    (now, from, to) => {
      expect(
        resolveTimeRange(
          { type: "relative", preset: "yesterday" },
          "America/Los_Angeles",
          new Date(now),
        ),
      ).toEqual({ from, to });
      expect(
        resolveTimeRange(
          { type: "relative", preset: "yesterday" },
          "America/Los_Angeles",
          new Date(now),
          "exclusive",
        ),
      ).toEqual({ from, to: new Date(Date.parse(to) + 1).toISOString() });
    },
  );

  it("uses Monday for the week boundary and starts the month at local midnight", () => {
    const now = new Date("2026-12-04T12:00:00Z");
    expect(
      resolveTimeRange(
        { type: "relative", preset: "week" },
        "America/Phoenix",
        now,
      ).from,
    ).toBe("2026-11-30T07:00:00.000Z");
    expect(
      resolveTimeRange(
        { type: "relative", preset: "month" },
        "America/Phoenix",
        now,
      ).from,
    ).toBe("2026-12-01T07:00:00.000Z");
  });

  it("rejects skipped and repeated local times and resolves leap days", () => {
    const zone = "America/Los_Angeles";
    expect(() =>
      resolveWallTime(
        { date: new CalendarDate(2026, 3, 8), time: new Time(2, 30) },
        zone,
      ),
    ).toThrow(/skipped or repeated/);
    expect(() =>
      resolveWallTime(
        { date: new CalendarDate(2026, 11, 1), time: new Time(1, 30) },
        zone,
      ),
    ).toThrow(/skipped or repeated/);
    expect(
      resolveWallTime(
        { date: new CalendarDate(2028, 2, 29), time: new Time(22, 30) },
        "UTC",
      ),
    ).toBe("2028-02-29T22:30:00.000Z");
  });

  it("preserves the original instant and seconds when changing display zone", () => {
    const at = "2026-11-01T09:30:45.123Z";
    for (const zone of ["UTC", "America/Los_Angeles", "America/Phoenix"]) {
      expect(resolveWallTime(toWallTime(at, zone), zone)).toBe(at);
    }
    expect(formatDateTime("2026-12-04T22:30:45Z", "UTC", true)).toBe(
      "04 Dec 2026, 22:30:45",
    );
  });
});
