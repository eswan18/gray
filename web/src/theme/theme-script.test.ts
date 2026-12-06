import path from "node:path";
import { fileURLToPath } from "node:url";

import { RELOAD_KEY, RELOAD_WINDOW_MS } from "@/lib/stale-bundle";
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

describe("a file of the app's that fails to load (a rolling deploy)", () => {
  /** A script or stylesheet of the page that fails to load, as the browser tells it: an error event on the element, which does not bubble. */
  function fails(tag: "script" | "link", url: string) {
    const el = document.createElement(tag);
    if (el instanceof HTMLScriptElement) el.src = url;
    else if (el instanceof HTMLLinkElement) {
      el.rel = "stylesheet";
      el.href = url;
    }
    document.head.append(el);
    el.dispatchEvent(new Event("error"));
    el.remove();
  }
  // jsdom cannot reload: it says "Not implemented" instead. The script
  // reads window.location as it reloads, and under Vitest's jsdom window
  // is the global, whose location a spy can take over: here a location of
  // the same origin, whose reloads are counted. The guard's note, written
  // just before a reload, says when it was made.
  let reload: ReturnType<typeof vi.fn>;
  beforeEach(() => {
    reload = vi.fn();
    const origin = window.location.origin;
    vi.spyOn(window, "location", "get").mockReturnValue({ origin, reload } as unknown as Location);
  });
  const reloadedAt = () => sessionStorage.getItem(RELOAD_KEY);

  it("reloads the page once, under the stale-bundle recovery's guard", async () => {
    vi.useFakeTimers({ now: 1_000_000, toFake: ["Date"] });
    await runThemeScript();
    fails("script", "/assets/index-abc123.js");
    expect(reloadedAt()).toBe("1000000");
    expect(reload).toHaveBeenCalledTimes(1);
    // Again at once, as after that reload: not again within the window.
    vi.setSystemTime(1_000_000 + RELOAD_WINDOW_MS - 1);
    fails("link", "/assets/index-abc123.css");
    expect(reloadedAt()).toBe("1000000");
    expect(reload).toHaveBeenCalledTimes(1);
    vi.setSystemTime(1_000_000 + RELOAD_WINDOW_MS + 1);
    fails("script", "/assets/search-def456.js");
    expect(reloadedAt()).toBe(String(1_000_000 + RELOAD_WINDOW_MS + 1));
    expect(reload).toHaveBeenCalledTimes(2);
  });

  it("leaves a file that is not the app's own alone", async () => {
    await runThemeScript();
    fails("script", "/theme.js");
    fails("link", "/manifest.webmanifest");
    fails("script", "https://elsewhere.example/assets/x.js");
    expect(reloadedAt()).toBeNull();
    expect(reload).not.toHaveBeenCalled();
  });

  it("never reloads when session storage cannot be used, so never in a loop", async () => {
    await runThemeScript();
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new DOMException("The operation is insecure.", "SecurityError");
    });
    const set = vi.spyOn(Storage.prototype, "setItem");
    fails("script", "/assets/index-abc123.js");
    expect(set).not.toHaveBeenCalled();
    expect(reload).not.toHaveBeenCalled();
  });
});
