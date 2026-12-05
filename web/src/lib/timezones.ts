/**
 * The time zones Gray accepts, as the browser knows them.
 *
 * The database takes UTC and the tz database's Area/Location names only
 * (gray.check_iana_timezone, api/CLAUDE.md "The time zone rule"): not the
 * legacy names (EST, GB, Zulu), which read as abbreviations. The server
 * keeps a zone sent at sign-in only when it is at most 64 characters of
 * letters, digits, "_", "+", "-" and "/" (api/internal/auth/users.go,
 * timezoneShapeOK). A name that passes here may still be refused by the
 * database, which has the last word; the app shows its message.
 */

/** The longest zone name the server keeps (api/internal/auth/users.go, maxTimezoneLen). */
export const MAX_ZONE_LENGTH = 64;

const AREA_LOCATION = /^[A-Za-z]+(?:\/[A-Za-z0-9_+-]+)+$/;

/** Whether zone has the shape of a zone Gray accepts: UTC or Area/Location. */
export function isIanaZone(zone: string): boolean {
  if (zone === "UTC") return true;
  return zone.length <= MAX_ZONE_LENGTH && AREA_LOCATION.test(zone);
}

/** The runtime's zone names, or none when it cannot list them. */
function supported(): string[] {
  try {
    return Intl.supportedValuesOf("timeZone");
  } catch {
    return [];
  }
}

/**
 * The zones a person may choose: UTC and the runtime's Area/Location names,
 * sorted, with each of extra (the account's zone, the device's) that the
 * runtime does not list put first, so the current choice is always there.
 * extra that is not a zone's shape is left out.
 */
export function timezones(...extra: string[]): string[] {
  const listed = [...new Set([...supported().filter(isIanaZone), "UTC"])].sort();
  const known = new Set(listed);
  const missing = extra.filter((z, i) => isIanaZone(z) && !known.has(z) && extra.indexOf(z) === i);
  return [...missing, ...listed];
}
