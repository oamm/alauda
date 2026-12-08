/// <reference types="vitest/config" />

import { dirname, resolve } from "node:path";
import { readFileSync } from "node:fs";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import { buildMetadata } from "./build-metadata";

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
  const inputs = { ...process.env };
  inputs.BUILD_COMMIT ??= git("rev-parse", "HEAD");
  inputs.BUILD_BRANCH ??= git("symbolic-ref", "--short", "HEAD");
  if (inputs.BUILD_MODIFIED !== "true" && inputs.BUILD_MODIFIED !== "false") {
    const status = git("status", "--porcelain");
    inputs.BUILD_MODIFIED =
      status === undefined ? undefined : String(status !== "");
  }
  return buildMetadata(base, inputs);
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
