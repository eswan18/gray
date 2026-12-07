/**
 * The browser's own navigation, behind one object so that a test can
 * replace it: jsdom's window.location cannot be spied on or redefined.
 *
 *   vi.spyOn(browser, "assign").mockImplementation(() => {});
 */
export const browser = {
  /** Leaves the app for url, a top-level navigation: sign-in, or "/" after signing out. */
  assign(url: string): void {
    window.location.assign(url);
  },
  /** Loads the page afresh: an answer of another account came to a page of one (api/client.ts). */
  reload(): void {
    window.location.reload();
  },
};
