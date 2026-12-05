/**
 * The server's order of names: by code point, as Postgres orders text under
 * the database's builtin C.UTF-8 collation (api/CLAUDE.md, the collation rule),
 * not by any locale's.
 */

/** a before b as the server orders names: by code point. */
export function byCodePoint(a: string, b: string): number {
  const x = [...a];
  const y = [...b];
  for (let i = 0; i < Math.min(x.length, y.length); i++) {
    const d = x[i].codePointAt(0)! - y[i].codePointAt(0)!;
    if (d !== 0) return d;
  }
  return x.length - y.length;
}

/** Labels as the server lists them (ops.ListLabels): by name, then by id. */
export function byNameThenId(a: { id: string; name: string }, b: { id: string; name: string }) {
  return byCodePoint(a.name, b.name) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
}
