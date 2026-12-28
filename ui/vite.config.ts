import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";
import { xtermPlugin } from "./scripts/xterm.ts";

// The production build lands where serendipd embeds it
// (cmd/serendipd/console). `vite dev` proxies the API and login routes to a
// local serendipd; the strict CSP applies only to the embedded build.
export default defineConfig({
  plugins: [react(), xtermPlugin()],
  // The dev server would bundle it first, past the plugin.
  optimizeDeps: { exclude: ["@xterm/xterm"] },
  build: {
    outDir: "../cmd/serendipd/console/dist/app",
    emptyOutDir: true,
    sourcemap: false,
    // No inline <script> or data: module preload polyfill: the CSP is
    // script-src 'self'.
    modulePreload: { polyfill: false },
    assetsInlineLimit: 0,
  },
  server: {
    // The address test reads the list spec 035 recorded.
    fs: { allow: [".", "../specs"] },
    proxy: {
      "/v1": "http://localhost:8080",
      "/auth": "http://localhost:8080",
    },
  },
  test: {
    environment: "jsdom",
    setupFiles: ["./src/test-setup.ts"],
    testTimeout: 20_000,
  },
});
