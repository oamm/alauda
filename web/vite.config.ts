/// <reference types="vitest/config" />

import { dirname, resolve } from "node:path";
import { readFileSync } from "node:fs";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

const root = dirname(fileURLToPath(import.meta.url));
const apiTarget = process.env.VITE_API_PROXY_TARGET || "http://localhost:9700";

function git(...args: string[]): string | undefined {
  try {
    return execFileSync("git", args, {
      cwd: root,
      encoding: "utf8",
      stdio: ["ignore", "pipe", "ignore"],
    }).trim();
  } catch {
    return undefined;
  }
}

function webBuild() {
  let base: string | undefined;
  try {
    base = readFileSync(
      resolve(root, "../internal/buildinfo/VERSION"),
      "utf8",
    ).trim();
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== "ENOENT") throw error;
  }
  const release = process.env.BUILD_VERSION ?? "";
  const version =
    /^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$/.test(
      release,
    )
      ? release
      : base
        ? `${base}-dev`
        : "dev";
  const prerelease = version.split("+", 1)[0].split("-").slice(1).join("-");
  const channel =
    version === "dev" || /^dev(?:\.|$)/.test(prerelease)
      ? "development"
      : prerelease
        ? "prerelease"
        : "stable";
  const hash = process.env.BUILD_COMMIT || git("rev-parse", "HEAD");
  const suppliedState = process.env.BUILD_MODIFIED;
  const status =
    suppliedState === "true" || suppliedState === "false"
      ? suppliedState === "true"
        ? "modified"
        : ""
      : git("status", "--porcelain");
  const date = new Date(process.env.BUILD_DATE ?? "");
  return {
    application: "Alauda",
    version,
    channel,
    commit:
      hash && /^[0-9a-f]{7,64}$/.test(hash) ? hash.slice(0, 7) : undefined,
    buildDate: Number.isNaN(date.getTime()) ? undefined : date.toISOString(),
    modified: status === undefined ? undefined : status !== "",
  };
}

export default defineConfig({
  plugins: [react()],
  define: { __ALAUDA_WEB_BUILD__: JSON.stringify(webBuild()) },
  server: {
    port: 3000,
    proxy: {
      "/registry": {
        target: apiTarget,
        changeOrigin: true,
      },
      "/api": { target: apiTarget, changeOrigin: true },
      "/version": { target: apiTarget, changeOrigin: true },
      "/openapi.json": { target: apiTarget, changeOrigin: true },
    },
  },
  build: {
    outDir: "dist",
    sourcemap: false,
    minify: true,
  },
  test: {
    environment: "jsdom",
    globals: true,
    css: { include: [/design-tokens\.css\?raw$/] },
    include: ["src/**/*.test.{ts,tsx}"],
    setupFiles: resolve(root, "src/test/setup.ts"),
  },
});
