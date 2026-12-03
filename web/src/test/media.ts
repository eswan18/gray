/**
 * A controllable window.matchMedia, which jsdom lacks. Two queries mean
 * something: the system's dark mode and the phone layout. Every other query
 * matches nothing. setup.ts installs it and resets it after each test.
 *
 *   setMedia({ dark: true });   // the system turns dark: listeners hear it
 */

export const DARK_QUERY = "(prefers-color-scheme: dark)";
export const PHONE_QUERY = "(max-width: 767px)";

type Media = { dark: boolean; phone: boolean };

const state: Media = { dark: false, phone: false };
const lists = new Set<StubMediaQueryList>();

function evaluate(query: string): boolean {
  switch (query.replace(/\s+/g, " ").trim()) {
    case DARK_QUERY:
      return state.dark;
    case "(prefers-color-scheme: light)":
      return !state.dark;
    case PHONE_QUERY:
      return state.phone;
    case "(min-width: 768px)":
      return !state.phone;
    default:
      return false;
  }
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
 * Sets what the system's dark mode and the phone layout match, and
 * dispatches change to every list whose answer changed.
 */
export function setMedia(media: Partial<Media>) {
  if (media.dark !== undefined) state.dark = media.dark;
  if (media.phone !== undefined) state.phone = media.phone;
  for (const list of lists) list.notify();
}

/** Back to a light desktop, forgetting every list handed out. */
export function resetMedia() {
  state.dark = false;
  state.phone = false;
  lists.clear();
}
