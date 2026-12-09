import { describe, expect, it } from "vitest";
import css from "./design-tokens.css?raw";

const [light, dark] = css.split(':root[data-theme="dark"] {');

function tokens(source: string) {
  return Object.fromEntries(
    Array.from(
      source.matchAll(/(--[\w-]+):\s*(#[0-9a-f]{6}|var\(--[\w-]+\));/g),
      ([, name, value]) => [name, value],
    ),
  );
}

function luminance(hex: string) {
  const [red, green, blue] = [1, 3, 5].map((offset) => {
    const channel = Number.parseInt(hex.slice(offset, offset + 2), 16) / 255;
    return channel <= 0.04045
      ? channel / 12.92
      : ((channel + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * red + 0.7152 * green + 0.0722 * blue;
}

const pairs: [string, string, number][] = [
  ["text", "page-bg", 4.5],
  ["text-muted", "surface-hover", 4.5],
  ["text-muted", "surface-muted", 4.5],
  ["accent-strong", "selected", 4.5],
  ["border-control", "surface-hover", 3],
  ["border-control", "surface-muted", 3],
  ["focus-ring", "surface-hover", 3],
  ["on-action", "primary-button", 4.5],
  ["on-action", "primary-button-hover", 4.5],
  ["on-action", "primary-button-active", 4.5],
  ["on-action", "destructive", 4.5],
];

describe.each([
  { theme: "light", palette: tokens(light) },
  { theme: "dark", palette: { ...tokens(light), ...tokens(dark) } },
])("$theme theme contrast", ({ palette }) => {
  function color(name: string): string {
    const value = palette[`--${name}`];
    return value.startsWith("var(") ? color(value.slice(6, -1)) : value;
  }

  function check(foreground: string, background: string, minimum: number) {
    const a = luminance(color(foreground));
    const b = luminance(color(background));
    expect(
      (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05),
      `${foreground} on ${background}`,
    ).toBeGreaterThanOrEqual(minimum);
  }

  it.each(pairs)("%s on %s reaches %d:1", check);

  it.each(["success", "warning", "danger", "info", "neutral", "maintenance"])(
    "keeps %s labels and symbols legible",
    (role) => {
      check(`${role}-text`, `${role}-bg`, 4.5);
      check(`${role}-text`, "surface", 4.5);
      check(`${role}-indicator`, "surface", 3);
      check(`${role}-indicator`, "surface-hover", 3);
    },
  );

  it.each(["discovery", "relationships", "identification", "infrastructure"])(
    "keeps %s chart labels legible on their tints",
    (series) => check(`chart-${series}`, `chart-${series}-subtle`, 4.5),
  );
  it.each(["success", "warning", "danger", "unknown"])(
    "distinguishes the %s timeline segment from its surrounding surface",
    (role) => check(`${role}-segment`, "surface", 3),
  );
});
