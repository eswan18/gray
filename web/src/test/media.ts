/**
 * A controllable window.matchMedia, which jsdom lacks. It answers the
 * system's dark mode, a request for reduced motion, and any query made of
 * min-width and max-width conditions joined by "and" (the phone layout,
 * and the widths where the task panel lies over the page, phase 2 design
 * 5.2), against a window width it keeps: 1,440 px unless a test says
 * otherwise. Every other query matches nothing. setup.ts installs it and
 * resets it after each test.
 *
 *   setMedia({ dark: true });          // the system turns dark: listeners hear it
 *   setMedia({ phone: true });         // 390 px wide
 *   setMedia({ narrow: true });        // 1,000 px wide: 768 to 1,099 px
 *   setMedia({ width: 1200 });         // any width
 *   setMedia({ reducedMotion: true }); // the reader asks for less motion
 */

export const DARK_QUERY = "(prefers-color-scheme: dark)";
export const PHONE_QUERY = "(max-width: 767px)";
export const PANEL_OVER_QUERY = "(min-width: 768px) and (max-width: 1099px)";
export const REDUCED_MOTION_QUERY = "(prefers-reduced-motion: reduce)";

/** The widths the shorthands stand for. */
const WIDE = 1440;
const PHONE = 390;
const NARROW = 1000;

type Media = {
  dark: boolean;
  /** The phone layout: 390 px wide; false puts a phone's width back to 1,440 px. */
  phone: boolean;
  /** A desktop from 768 to 1,099 px: 1,000 px wide; false puts such a width back to 1,440 px. */
  narrow: boolean;
  /** The window's width in px. */
  width: number;
  /** prefers-reduced-motion: reduce. */
  reducedMotion: boolean;
};

const state = { dark: false, width: WIDE, reducedMotion: false };
const lists = new Set<StubMediaQueryList>();

/** Whether the window's width meets one condition, "(min-width: 768px)"; undefined when it is not one. */
function widthCondition(condition: string): boolean | undefined {
  const m = /^\((min|max)-width: ?(\d+)px\)$/.exec(condition.trim());
  if (!m) return undefined;
  const px = Number(m[2]);
  return m[1] === "min" ? state.width >= px : state.width <= px;
}

function evaluate(query: string): boolean {
  const q = query.replace(/\s+/g, " ").trim();
  if (q === DARK_QUERY) return state.dark;
  if (q === "(prefers-color-scheme: light)") return !state.dark;
  if (q === REDUCED_MOTION_QUERY) return state.reducedMotion;
  if (q === "(prefers-reduced-motion: no-preference)") return !state.reducedMotion;
  const answers = q.split(" and ").map(widthCondition);
  if (answers.every((a) => a !== undefined)) return answers.every(Boolean);
  return false;
}

class StubMediaQueryList extends EventTarget implements MediaQueryList {
  readonly media: string;
  onchange: ((this: MediaQueryList, ev: MediaQueryListEvent) => unknown) | null = null;
  private last: boolean;

  constructor(media: string) {
    super();
    this.media = media;
    this.last = evaluate(media);
  }

  get matches(): boolean {
    return evaluate(this.media);
  }

  // The deprecated pair, which some libraries still call.
  addListener(listener: ((this: MediaQueryList, ev: MediaQueryListEvent) => unknown) | null) {
    if (listener) this.addEventListener("change", listener as EventListener);
  }
  removeListener(listener: ((this: MediaQueryList, ev: MediaQueryListEvent) => unknown) | null) {
    if (listener) this.removeEventListener("change", listener as EventListener);
  }

  /** Tells this list's listeners when what it matches has changed. */
  notify() {
    const matches = this.matches;
    if (matches === this.last) return;
    this.last = matches;
    const event = Object.assign(new Event("change"), {
      matches,
      media: this.media,
    }) as MediaQueryListEvent;
    this.onchange?.call(this, event);
    this.dispatchEvent(event);
  }
}

function matchMedia(query: string): MediaQueryList {
  const list = new StubMediaQueryList(query);
  lists.add(list);
  return list;
}

/** Puts the stub on window. */
export function installMediaStub() {
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    writable: true,
    value: matchMedia,
  });
}

/**
 * Sets the system's dark mode, reduced motion and the window's width
 * (phone, narrow and width, applied in that order), and dispatches change
 * to every list whose answer changed.
 */
export function setMedia(media: Partial<Media>) {
  if (media.dark !== undefined) state.dark = media.dark;
  if (media.reducedMotion !== undefined) state.reducedMotion = media.reducedMotion;
  if (media.phone === true) state.width = PHONE;
  if (media.phone === false && state.width < 768) state.width = WIDE;
  if (media.narrow === true) state.width = NARROW;
  if (media.narrow === false && state.width >= 768 && state.width <= 1099) state.width = WIDE;
  if (media.width !== undefined) state.width = media.width;
  for (const list of lists) list.notify();
}

/** Back to a light desktop 1,440 px wide with motion, forgetting every list handed out. */
export function resetMedia() {
  state.dark = false;
  state.reducedMotion = false;
  state.width = WIDE;
  lists.clear();
}
