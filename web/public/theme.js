// The page's first script. A file, not an inline script: the page's policy
// (api/internal/api/webapp.go) allows scripts from this site only. Not a
// module, so it runs before the page paints. It stays tiny, and depends on
// nothing.
//
// 1. Sets the theme on <html> before the first paint, so a dark-mode reader
//    never sees a light flash. It must agree with src/theme/theme.tsx:
//    storage key "gray:theme", values "system", "light" and "dark", default
//    "system" (tokens.test.ts checks the key).
//
// 2. Reloads the page once when one of the app's own files under /assets/
//    fails to load. During a rolling deploy the new index.html can come
//    from the new server while its script is asked of the old one, which
//    answers 404: the page would stay blank, since the app's own recovery
//    (src/lib/stale-bundle.ts) is in that very script. It uses that
//    recovery's guard, the same session key and window: at most one reload
//    in 10 seconds, and none when session storage cannot be used, so never
//    a loop.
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
(function () {
  var KEY = "gray:stale-bundle-reload";
  var WINDOW_MS = 10000;
  window.addEventListener(
    "error",
    function (event) {
      var el = event.target;
      if (!el || (el.tagName !== "SCRIPT" && el.tagName !== "LINK")) return;
      var url = el.tagName === "SCRIPT" ? el.src : el.href;
      if (!url || url.indexOf(window.location.origin + "/assets/") !== 0) return;
      try {
        var last = Number(window.sessionStorage.getItem(KEY));
        if (last > 0 && Date.now() - last < WINDOW_MS) return;
        window.sessionStorage.setItem(KEY, String(Date.now()));
      } catch {
        return;
      }
      window.location.reload();
    },
    true,
  );
})();
