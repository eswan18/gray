/// <reference types="vitest/config" />
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

const dirname = path.dirname(fileURLToPath(import.meta.url));

// In development Vite serves the page and hands the server's own paths to
// the Go server, so the browser sees one origin: the session cookie, the
// cross-site rule and sign-in's return all work. Run the Go server with
// APP_BASE_URL=http://localhost:5173 (README.md, "Running it locally").
// GRAY_API_TARGET points the proxy somewhere else.
const API_TARGET = process.env.GRAY_API_TARGET ?? "http://localhost:3000";

// The wire's version, for the Overview's snapshot (src/lib/snapshot.ts): the
// first 12 hex characters of the SHA-256 of the server's types as the app
// knows them. Any change to them discards every snapshot at the next open,
// with no one remembering to bump anything.
const WIRE = createHash("sha256")
  .update(readFileSync(path.join(dirname, "src/api/types.gen.ts")))
  .digest("hex")
  .slice(0, 12);

export default defineConfig({
  plugins: [react(), tailwindcss()],
  define: { __GRAY_WIRE__: JSON.stringify(WIRE) },
  resolve: { alias: { "@": path.resolve(dirname, "./src") } },
  server: {
    proxy: { "/api": { target: API_TARGET }, "/oauth": { target: API_TARGET } },
  },
  build: {
    outDir: "dist",
    // The app's source is never served (the server refuses .map anyway).
    sourcemap: false,
    // No data: URLs: the page's policy allows fonts and images from this
    // origin only, so an inlined font would be blocked.
    assetsInlineLimit: 0,
    // Every browser the app supports has modulepreload.
    modulePreload: { polyfill: false },
    rolldownOptions: {
      output: {
        // The packages in chunks of their own, apart from the app's code:
        // a deploy that changes only the app (most do) changes only the
        // app's chunk, and a returning browser keeps the packages' from
        // its cache (assets are immutable). Radix's primitives (dialogs,
        // menus, popovers, toasts) are a chunk of their own beside the
        // rest, so that neither passes 500 kB (scripts/dist.test.ts); both
        // load with the page. Only the packages the page loads with
        // ($initial: reached from the entry by static imports alone) are
        // the vendor's: one reached only from code loaded on first use
        // stays in that code's chunk, as the search's virtualiser does in
        // the search's and the description's markdown parser in its own
        // (slots/markdown.tsx), so that the page's first load carries
        // neither.
        codeSplitting: {
          groups: [
            { name: "radix", test: /[\\/]node_modules[\\/]@radix-ui[\\/]/, priority: 1 },
            { name: "vendor", test: /[\\/]node_modules[\\/]/, tags: ["$initial"] },
          ],
        },
      },
    },
  },
  test: {
    name: "web",
    environment: "jsdom",
    pool: "threads",
    globals: true,
    include: ["src/**/*.test.{ts,tsx}"],
    setupFiles: ["./src/test/setup.ts"],
    testTimeout: 20_000,
    css: false,
    environmentOptions: { jsdom: { url: "http://localhost:5173/" } },
  },
});
