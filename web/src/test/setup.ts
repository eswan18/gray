import "@testing-library/jest-dom/vitest";

import { cleanup, configure } from "@testing-library/react";
import { afterAll, afterEach, beforeAll, beforeEach, expect, vi } from "vitest";

import { claimDrafts, forgetDraftsOwner } from "@/lib/drafts";
import { setPageTagForTests, stopSnapshotForTests } from "@/lib/snapshot";
import { USER_ID } from "@/test/fixtures";
import { installMediaStub, resetMedia } from "@/test/media";
import { server } from "@/test/server";
import { resetToasts } from "@/ui/toast-store";

// Tests are quiet (web/CLAUDE.md, "Unit tests are quiet"): whatever reaches
// the console, React's warnings above all ("not wrapped in act", "Cannot
// update a component while rendering a different component"), jsdom's "Not
// implemented" and a library's own complaints, fails the test that wrote
// it. Each method still writes as before, so Vitest shows the words beside
// the failure. A test that provokes a message on purpose (an error boundary
// catching what it throws) silences it with vi.spyOn(console, "error")
// .mockImplementation, which this wrapper then never hears. This hook is
// registered first, so it runs last of the afterEach hooks (Vitest runs
// them in the reverse of their order), once the tree is unmounted: what an
// unmount says is the test's too. What a file says after its last test
// fails the file.
const CONSOLE_METHODS = ["error", "warn", "log", "info", "debug", "trace"] as const;
const said: string[] = [];
for (const method of CONSOLE_METHODS) {
  // The guard itself: it wraps the console, and writes nothing of its own.
  // eslint-disable-next-line no-console
  const write = console[method].bind(console);
  // eslint-disable-next-line no-console
  console[method] = (...args: unknown[]) => {
    said.push(`console.${method}: ${args.map((a) => String(a)).join(" ")}`);
    write(...args);
  };
}
// jsdom says its own ("Not implemented: navigation to another Document")
// through a console of its own, which Vitest's environment made before this
// file ran: heard from its virtual console instead (Vitest's global jsdom).
type Heard = { on(event: "jsdomError", listener: (e: Error) => void): unknown };
const dom = (globalThis as { jsdom?: { virtualConsole?: Heard } }).jsdom;
dom?.virtualConsole?.on("jsdomError", (e) => said.push(`jsdom: ${e.message}`));
afterEach(() => {
  expect(said.splice(0), "what reached the console (tests are quiet)").toEqual([]);
});
afterAll(() => {
  expect(said.splice(0), "what reached the console after the file's last test").toEqual([]);
});

// How long findBy… and waitFor wait: 5 s, not Testing Library's 1 s, so a
// busy machine does not fail a correct test. A findBy returns as soon as its
// element appears, so passing tests are no slower. vite.config.ts's
// testTimeout stays well above it, so a query that genuinely fails is
// reported as that query, not as a test timeout.
configure({ asyncUtilTimeout: 5_000 });

// jsdom leaves these out; the theme, Radix and the router call them.
installMediaStub();
window.scrollTo = (() => {}) as typeof window.scrollTo;
if (!("ResizeObserver" in globalThis)) {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
}
if (!Element.prototype.scrollIntoView) {
  Element.prototype.scrollIntoView = () => {};
}
if (!Element.prototype.hasPointerCapture) {
  Element.prototype.hasPointerCapture = () => false;
  Element.prototype.releasePointerCapture = () => {};
}
// jsdom has no canvas: its getContext says "Not implemented" on the console
// and answers null. axe-core asks for one (to measure an icon font's glyphs)
// and does without it on null; this is the same answer, unsaid.
HTMLCanvasElement.prototype.getContext = (() =>
  null) as typeof HTMLCanvasElement.prototype.getContext;
// jsdom loads no CSS, so Tailwind's sr-only (VisuallyHidden's) is given as
// index.css gives it: out of the flow, which makes it a block to the
// accessible-name computation as to a browser, so that its text and a
// word beside it are said apart ("Show the SQL for Today: due_date …").
const srOnly = document.createElement("style");
srOnly.textContent =
  ".sr-only{position:absolute;width:1px;height:1px;padding:0;margin:-1px;overflow:hidden;" +
  "clip-path:inset(50%);white-space:nowrap;border-width:0}";
document.head.append(srOnly);

// A request no handler answers is a test failure, not a console line: the
// client would otherwise turn it into an ordinary network error, and a
// screen calling an endpoint nobody mocked would pass unnoticed.
const unhandled: string[] = [];
beforeAll(() =>
  server.listen({
    async onUnhandledFrame({ frame, defaults }) {
      unhandled.push((await frame.getUnhandledMessage()).trim());
      defaults.error();
    },
  }),
);

afterEach(() => {
  const missed = unhandled.splice(0);
  expect(missed, "requests with no mock handler").toEqual([]);
});

// Drafts are the signed-in user's (lib/drafts.ts): a screen rendered
// without the session gate reads and writes the fixture user's, as if /me
// had answered; a test of the gate itself sees the gate claim them.
beforeEach(() => claimDrafts(USER_ID));

afterEach(() => {
  cleanup();
  // The toasts are a module store (ui/toast-store.ts) that every test in a
  // file shares: none outlives its test. Reset once the test's tree is
  // unmounted, here rather than in a hook of its own: Vitest runs afterEach
  // hooks in the reverse of the order they were registered, so a hook of
  // its own registered later ran first and updated a Toaster still mounted,
  // outside act (hundreds of act warnings in CI's log).
  resetToasts();
  forgetDraftsOwner();
  server.resetHandlers();
  resetMedia();
  // The theme the last test's ThemeProvider put on <html>.
  document.documentElement.removeAttribute("data-theme");
  document.documentElement.style.colorScheme = "";
  // The Overview's snapshot: no page's session with the store, and no
  // account tag, outlives its test.
  stopSnapshotForTests();
  setPageTagForTests(null);
  window.localStorage.clear();
  window.sessionStorage.clear();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

afterAll(() => server.close());
