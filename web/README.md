# Gray's web app

What it is and how to run it is in the repository's `README.md`, "The web
app"; the standing rules for changing it are in `CLAUDE.md`, "Web app".
The design is `docs/superpowers/specs/2026-12-03-web-design.md` (its
section 16 records what the build changed); the plan it was built from is
`docs/superpowers/plans/2026-12-03-web.md`. The roles and accessible names
the end-to-end suite finds elements by are listed in
`docs/web-accessible-names.md`.

## Dependencies

- Every version in `package.json` is exact (`save-exact=true` in `.npmrc`),
  and `package-lock.json` is committed with it.
- A new or updated dependency must have been published at least seven days
  before it is adopted, unless the update fixes a security problem. A
  poisoned release is usually found and pulled within days. Check with
  `npm view <name> time` and install the newest release that old, by its
  exact version, never `@latest`.
- Install scripts stay off (`ignore-scripts=true` in `.npmrc`): installing
  only unpacks packages, and none of their code runs.
