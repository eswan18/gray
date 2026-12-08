# Gray's web app

What it is and how to run it is in the repository's `README.md`, "The web
app"; the standing rules for changing it are in `web/CLAUDE.md`. The roles
and accessible names the end-to-end suite finds elements by are listed in
`docs/web-accessible-names.md`.

## Dependencies

- Every version in `package.json` is exact (`save-exact=true` in `.npmrc`),
  and `package-lock.json` is committed with it.
- A new or updated dependency must have been published at least seven days
  before it is adopted, unless the update fixes a security problem. A
  poisoned release is usually found and pulled within days. Check with
  `npm view <name> time` and install the newest release that old, by its
  exact version, never `@latest`.
- Install scripts stay off (`ignore-scripts=true` in `.npmrc`, and
  `npm ci --ignore-scripts` in CI and the image): installing only unpacks
  packages, and none of their code runs.
- A new dependency is named, with its reason, in its pull request's
  description.
