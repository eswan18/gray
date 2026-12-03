// Sets the theme on <html> before the first paint, so a dark-mode reader
// never sees a light flash. A file, not an inline script: the page's
// policy (api/internal/api/webapp.go) allows scripts from this site only.
// Not a module, so it runs before the page paints. It must agree with
// src/theme/theme.tsx: storage key "gray:theme", values "system", "light"
// and "dark", default "system" (tokens.test.ts checks the key).
(function () {
  var dark = false;
  try {
    dark = window.matchMedia("(prefers-color-scheme: dark)").matches;
  } catch {
    // No media queries: light.
  }
  var theme = dark ? "dark" : "light";
  try {
    var stored = window.localStorage.getItem("gray:theme");
    if (stored === "light" || stored === "dark") theme = stored;
  } catch {
    // No storage (a private window, blocked site data): the system's.
  }
  document.documentElement.setAttribute("data-theme", theme);
  document.documentElement.style.colorScheme = theme;
})();
