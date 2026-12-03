import path from "node:path";
import { fileURLToPath } from "node:url";

import { setMedia } from "@/test/media";
import { THEME_KEY } from "@/theme/theme";

// public/theme.js, the first-paint script, chooses the theme as
// ThemeProvider does: a stored "light" or "dark" wins; anything else follows
// the system. Each run imports the file afresh (a new query string), which
// runs it, as the browser does, against this test's storage and media.

const script = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../../public/theme.js");

let runs = 0;
async function runThemeScript() {
  runs += 1;
  await import(/* @vite-ignore */ `${script}?run=${runs}`);
  return document.documentElement.getAttribute("data-theme");
}

it("follows the system when nothing is stored", async () => {
  expect(await runThemeScript()).toBe("light");
  setMedia({ dark: true });
  expect(await runThemeScript()).toBe("dark");
  expect(document.documentElement.style.colorScheme).toBe("dark");
});

it.each([
  ["light", true, "light"],
  ["dark", false, "dark"],
  ["system", true, "dark"],
  ["system", false, "light"],
  ["nonsense", true, "dark"],
] as const)("with %s stored and a dark system %s, is %s", async (stored, dark, theme) => {
  localStorage.setItem(THEME_KEY, stored);
  setMedia({ dark });
  expect(await runThemeScript()).toBe(theme);
});

it("follows the system when storage throws", async () => {
  vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
    throw new DOMException("The operation is insecure.", "SecurityError");
  });
  setMedia({ dark: true });
  expect(await runThemeScript()).toBe("dark");
});

it("is light when media queries throw", async () => {
  vi.spyOn(window, "matchMedia").mockImplementation(() => {
    throw new Error("no media queries");
  });
  expect(await runThemeScript()).toBe("light");
});
