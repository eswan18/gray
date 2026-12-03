# Gray's web app

The design is `docs/superpowers/specs/2026-12-03-web-design.md`; the plan
it is built from is `docs/superpowers/plans/2026-12-03-web.md`. Until
`CLAUDE.md` gains a section for the web app, its standing rules that are
not in the plan are kept here.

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
