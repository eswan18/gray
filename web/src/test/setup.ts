import "@testing-library/jest-dom/vitest";

import { cleanup, configure } from "@testing-library/react";
import { afterAll, afterEach, beforeAll, expect, vi } from "vitest";

import { installMediaStub, resetMedia } from "@/test/media";
import { server } from "@/test/server";
import { resetToasts } from "@/ui/toast-store";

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

afterEach(() => {
  cleanup();
  server.resetHandlers();
  resetMedia();
  // The theme the last test's ThemeProvider put on <html>.
  document.documentElement.removeAttribute("data-theme");
  document.documentElement.style.colorScheme = "";
  window.localStorage.clear();
  window.sessionStorage.clear();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

// The toasts are a module store (ui/toast-store.ts) that every test in a
// file shares: none outlives its test.
afterEach(() => resetToasts());

afterAll(() => server.close());
