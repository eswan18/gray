import { defineConfig } from "vitest/config";

// The test of the production build, scripts/dist.test.ts. npm test cannot
// run it, since it reads web/dist: run npm run build first, then npm run
// test:dist (make web-check runs both, in that order). jsdom gives it
// DOMParser, which reads index.html without running a script.
export default defineConfig({
  test: {
    name: "dist",
    environment: "jsdom",
    include: ["scripts/dist.test.ts"],
    testTimeout: 20_000,
  },
});
