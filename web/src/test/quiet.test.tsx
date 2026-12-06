import { renderHook } from "@testing-library/react";
import { useState } from "react";

// setup.ts's guard (web/CLAUDE.md, "Unit tests are quiet"): a test that
// writes to the console fails, whatever wrote it. Each test below writes
// once and passes nothing else wrong, so each fails only by the guard's
// afterEach: it.fails passes only if the test did fail.

for (const method of ["error", "warn", "log", "info", "debug"] as const) {
  it.fails(`fails a test that writes with console.${method}`, () => {
    // eslint-disable-next-line no-console
    console[method]("a line no test should write");
  });
}

it.fails("fails a test that React warns of: an update outside act", () => {
  const { result } = renderHook(() => useState(0));
  result.current[1](1);
});

it.fails("fails a test that jsdom says it cannot serve", () => {
  window.alert("jsdom has no alert");
});

it("passes a quiet test, and one that silences what it provokes on purpose", () => {
  vi.spyOn(console, "error").mockImplementation(() => {});
  // eslint-disable-next-line no-console
  console.error("an error boundary's report, expected here");
});
