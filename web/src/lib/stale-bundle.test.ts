import {
  RELOAD_KEY,
  RELOAD_WINDOW_MS,
  recoverFromStaleBundles,
  type ReloadTarget,
} from "@/lib/stale-bundle";

/** A window with a working sessionStorage and a reload that only counts. */
function fakeWindow(storage: Pick<Storage, "getItem" | "setItem"> = memory()) {
  const listeners = new Map<string, ((event: Event) => void)[]>();
  const reload = vi.fn();
  const target: ReloadTarget = {
    addEventListener(type, listener) {
      listeners.set(type, [...(listeners.get(type) ?? []), listener]);
    },
    sessionStorage: storage,
    location: { reload },
  };
  const fire = (type = "vite:preloadError") => {
    const event = new Event(type, { cancelable: true });
    for (const listener of listeners.get(type) ?? []) listener(event);
    return event;
  };
  return { target, reload, fire, storage };
}

function memory(): Pick<Storage, "getItem" | "setItem"> {
  const values = new Map<string, string>();
  return {
    getItem: (key) => values.get(key) ?? null,
    setItem: (key, value) => void values.set(key, value),
  };
}

it("uses Gray's own key", () => {
  expect(RELOAD_KEY).toBe("gray:stale-bundle-reload");
  expect(RELOAD_WINDOW_MS).toBe(10_000);
});

it("reloads the page when a chunk fails to load, and records when", () => {
  const { target, reload, fire, storage } = fakeWindow();
  recoverFromStaleBundles(target, () => 1_000_000);

  const event = fire();

  expect(reload).toHaveBeenCalledTimes(1);
  expect(storage.getItem(RELOAD_KEY)).toBe("1000000");
  // Not cancelled: the failed import still rejects, as it would without this.
  expect(event.defaultPrevented).toBe(false);
});

it("does not reload again when the chunk still fails just after a reload", () => {
  const { target, reload, fire, storage } = fakeWindow();
  // The page reloaded 3 s ago (the value survives a reload in sessionStorage).
  storage.setItem(RELOAD_KEY, String(1_000_000 - 3_000));
  recoverFromStaleBundles(target, () => 1_000_000);

  fire();

  expect(reload).not.toHaveBeenCalled();
  expect(storage.getItem(RELOAD_KEY)).toBe(String(1_000_000 - 3_000));
});

it("does not reload at the last moment of the window", () => {
  const { target, reload, fire, storage } = fakeWindow();
  storage.setItem(RELOAD_KEY, String(1_000_000 - RELOAD_WINDOW_MS + 1));
  recoverFromStaleBundles(target, () => 1_000_000);

  fire();

  expect(reload).not.toHaveBeenCalled();
});

it("never loops: after a reload, every failure in the window is left alone", () => {
  // The page reloads (a fresh listener, the same session storage) and the
  // chunk fails again at once, and again: one reload in all.
  const storage = memory();
  let now = 1_000_000;
  const first = fakeWindow(storage);
  recoverFromStaleBundles(first.target, () => now);
  first.fire();
  expect(first.reload).toHaveBeenCalledTimes(1);

  now += 800;
  const second = fakeWindow(storage);
  recoverFromStaleBundles(second.target, () => now);
  second.fire();
  now += 2_000;
  second.fire();
  expect(second.reload).not.toHaveBeenCalled();
});

it("reloads once per failure burst: a second failure in the same window is left alone", () => {
  let now = 1_000_000;
  const { target, reload, fire } = fakeWindow();
  recoverFromStaleBundles(target, () => now);

  fire();
  now += 500;
  fire();

  expect(reload).toHaveBeenCalledTimes(1);
});

it("reloads again for a failure after the window has passed (a later deploy)", () => {
  let now = 1_000_000;
  const { target, reload, fire, storage } = fakeWindow();
  recoverFromStaleBundles(target, () => now);

  fire();
  now += RELOAD_WINDOW_MS;
  fire();

  expect(reload).toHaveBeenCalledTimes(2);
  expect(storage.getItem(RELOAD_KEY)).toBe(String(now));
});

it("does not reload when sessionStorage cannot be written, since nothing would stop a loop", () => {
  const broken = {
    getItem: () => null,
    setItem: () => {
      throw new DOMException("quota", "QuotaExceededError");
    },
  };
  const { target, reload, fire } = fakeWindow(broken);
  recoverFromStaleBundles(target);

  fire();

  expect(reload).not.toHaveBeenCalled();
});

it("does not reload when sessionStorage cannot be read", () => {
  const broken = {
    getItem: () => {
      throw new DOMException("denied", "SecurityError");
    },
    setItem: vi.fn(),
  };
  const { target, reload, fire } = fakeWindow(broken);
  recoverFromStaleBundles(target);

  fire();

  expect(reload).not.toHaveBeenCalled();
});

it("treats an unreadable stored value as no earlier reload", () => {
  const { target, reload, fire, storage } = fakeWindow();
  storage.setItem(RELOAD_KEY, "not a number");
  recoverFromStaleBundles(target, () => 1_000_000);

  fire();

  expect(reload).toHaveBeenCalledTimes(1);
});

it("does not reload when the recorded reload is in the future (the clock moved back)", () => {
  const { target, reload, fire, storage } = fakeWindow();
  storage.setItem(RELOAD_KEY, String(1_000_000 + 60_000));
  recoverFromStaleBundles(target, () => 1_000_000);

  fire();

  expect(reload).not.toHaveBeenCalled();
});

it("listens for nothing but vite:preloadError", () => {
  const { target, reload, fire } = fakeWindow();
  recoverFromStaleBundles(target);

  fire("error");
  fire("unhandledrejection");

  expect(reload).not.toHaveBeenCalled();
});

it("works on a real window's event and session storage", () => {
  const reload = vi.fn();
  const target: ReloadTarget = {
    addEventListener: window.addEventListener.bind(window),
    sessionStorage: window.sessionStorage,
    location: { reload },
  };
  const controller = new AbortController();
  recoverFromStaleBundles(target, Date.now, controller.signal);

  window.dispatchEvent(new Event("vite:preloadError", { cancelable: true }));
  window.dispatchEvent(new Event("vite:preloadError", { cancelable: true }));

  expect(reload).toHaveBeenCalledTimes(1);
  expect(window.sessionStorage.getItem(RELOAD_KEY)).not.toBeNull();
  controller.abort();
});
