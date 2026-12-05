import { isIanaZone } from "@/lib/timezones";

/**
 * Sign-in is the server's: a top-level navigation to GET /oauth/login, which
 * sends the browser to identity and, once signed in, back to the return
 * path (api/internal/auth/oauth.go). Never a form and never a request from
 * script: the app holds no token, and the page's form-action never meets
 * identity's origin.
 */

/** The longest return path the server keeps (api/internal/auth/oauth.go, maxReturnPath). */
export const MAX_RETURN_PATH = 2048;

/** The browser's IANA time zone, or "" when it has none. */
export function browserTimeZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone ?? "";
  } catch {
    return "";
  }
}

/**
 * raw when it is a path on this app's own origin, "/" otherwise: the
 * server's safeReturnPath (api/internal/auth/oauth.go), kept here too so
 * the app never even asks to return anywhere else. It must start with
 * exactly one "/" (not "//" or "/\", which browsers read as another host),
 * hold only printable ASCII and no backslash, be at most MAX_RETURN_PATH
 * characters, and its decoded path must not start with "//".
 */
export function safeReturnPath(raw: string): string {
  const home = "/";
  if (raw === "" || raw.length > MAX_RETURN_PATH || raw[0] !== "/") return home;
  if (raw.length > 1 && (raw[1] === "/" || raw[1] === "\\")) return home;
  for (let i = 0; i < raw.length; i++) {
    const c = raw.charCodeAt(i);
    if (c <= 0x20 || c >= 0x7f || c === 0x5c) return home;
  }
  let path: string;
  try {
    path = decodeURIComponent(raw.split(/[?#]/, 1)[0]);
  } catch {
    return home; // an escape that is not one: the server's parser refuses it too
  }
  return path.startsWith("//") ? home : raw;
}

/**
 * Where the Sign in button goes: the server's sign-in, told to come back to
 * where the person was (its path and query; never the fragment), without a
 * sign-in error the address may hold, and the browser's time zone for a
 * new account when it has the shape of one (web design 7). The return path
 * is checked as the server checks it; one it would refuse, or one too long
 * with its query, comes back to the path alone or to "/".
 */
export function signInUrl(
  where: { pathname: string; search: string },
  timeZone: string = browserTimeZone(),
): string {
  const search = new URLSearchParams(where.search);
  search.delete("error");
  const rest = search.toString();
  let returnUrl = "/";
  if (safeReturnPath(where.pathname) === where.pathname) {
    const full = rest ? where.pathname + "?" + rest : where.pathname;
    returnUrl = safeReturnPath(full) === full ? full : where.pathname;
  }
  const params = new URLSearchParams({ returnUrl });
  if (isIanaZone(timeZone)) params.set("tz", timeZone);
  return "/oauth/login?" + params.toString();
}
