# Working on Gray Tasks

Standing rules and known traps for anyone changing this repository, person or
agent. Read them before you change the schema, the server, the
command-line client or the web app. `README.md` says what the project is
and how to run it.

Users filter their tasks with real SQL `WHERE` clauses, so the database is the
security boundary: roles, grants and row-level security are what keep one
user's rows from another. Treat every change to them as a security change.

## Where the rules are

This file holds what applies to the whole repository: the commands CI
runs, the image, the repository's own rules, and how changes and
documents are kept. Each area's rules and traps are in the `CLAUDE.md`
beside its files; read it before you change anything there:

- `api/CLAUDE.md`: the Go module: the database and its migrations, the
  server, their tests and the schema safety check.
- `api/internal/cli/CLAUDE.md`: the command-line client (`internal/cli`,
  `cmd/gray`, `internal/clitest`).
- `api/internal/mcp/CLAUDE.md`: the MCP server (`internal/mcp`,
  `internal/mcptest`).
- `web/CLAUDE.md`: the web app, and its end-to-end suite,
  `api/internal/webtest`.
- `k8s/CLAUDE.md`: the deployment: the manifests, their Secrets and
  ConfigMaps, the probes and ArgoCD.

## Commands

Run these from `api/`, as CI does:

```sh
gofmt -l .               # must print nothing
go vet ./...
go test -count=1 ./...
go test -race -count=1 ./...
go test -count=1 -run '^$' -fuzz '^FuzzParse$' -fuzztime 30s ./internal/filter/
go test -count=1 -run '^$' -fuzz '^FuzzRepeatRule$' -fuzztime 30s ./internal/rules/
```

and, from the repository root, `make types-check`, and after changing:

- the command-line client: `make cli-check` and `make cli-test` (the
  `CLI` job);
- the web app: `make web-check` and `make web-e2e` (the `Web checks` and
  `Web end to end` jobs; Node from `web/.nvmrc`: `nvm use` in `web/`, and
  `make web-install` once);
- the CLI's repeat words (`internal/cli/dates`): `make repeat-cases`,
  which rewrites the web app's fixture (`web/CLAUDE.md`, "Web app");
- typed entry's grammar (`internal/cli/typed`, or the forms of
  `internal/cli/dates` it reads): `make typed-cases`, which rewrites the
  web app's typed fixture and fold table;
- which packages outside the module the server imports: `make
  server-deps`, which rewrites `api/cmd/gray-server/deps.txt` ("The
  image").

Each generated file has a `-check` target, and `go test ./...` fails while
it is stale, naming what differs.

- Always pass `-count=1`, never `-count=2` or more. The test cache cannot see
  the database, and `internal/dbtest/nologin` fails by design on a second run
  in the same binary, because it then finds the roles already created. A
  second `go test` command, such as the race run, builds new binaries with
  their own database containers, so it is safe.
- The database tests need Docker. Without it they skip; with
  `GRAY_REQUIRE_DOCKER=1`, as in CI, they fail instead.
- The web app's end-to-end suite (`internal/webtest`) needs, besides
  Docker, the built app (`make web-install`, then `npm run build` in
  `web/`, or `GRAY_WEB_DIST` naming a build) and the pinned browser (`make
  e2e-browser`, which downloads it once into `bin/chrome/`). Without either
  it skips, saying which and how to get it; with `GRAY_REQUIRE_BROWSER=1`,
  as `make web-e2e` and the `Web end to end` job set, it fails instead.
  It never builds or downloads anything itself, so `go test ./...` stays
  fast and offline. After changing the web app, the server's
  handling of `/`, `/oauth` or cookies, or anything the suite drives, run
  `make web-e2e` from the root: it builds the app, fetches the browser if
  missing, and runs the whole suite in one binary (about four minutes on a
  laptop once Docker's image is pulled; CI runs it in shards,
  "Repository"). A `web/dist` older than the app's sources is refused, so
  the suite never passes against a stale build. A failing step's message has
  the page's address, text and last console lines; with
  `GRAY_WEBTEST_ARTIFACTS` naming a directory, a screenshot too (each
  `Web end to end` shard keeps its own).
- The manifest tests (`internal/deploytest`) need `kustomize` on `PATH`, at
  the version the `Go tests` jobs pin (5.8.2). Without it they skip; with
  `GRAY_REQUIRE_KUSTOMIZE=1`, as in CI, they fail instead. After changing
  anything under `k8s/` or either Cloud Build file, run them with it set.
  After changing the `Dockerfile` or the server's start-up, run
  `make smoke-image` from the root.

The Go module's own commands (`make test-cpu-limited` before a pull
request that changes a database test, the slow tests, measurements by
hand) are in `api/CLAUDE.md`, "Commands"; the CLI's completion test is in
`api/internal/cli/CLAUDE.md`, "Commands".

## Standing rules

### The image

The `Dockerfile`, `.dockerignore` and the Cloud Build files sit at the
root, so their rules are here; the rest of the deployment's are in
`k8s/CLAUDE.md`.

- The image runs as user 1001 with a read-only root file system, so the
  server must never write to disk.
- Every image the build, CI or the cluster pulls is pinned by digest, with
  its tag and the command that resolved it in a comment: the
  `Dockerfile`'s three stages (the web app's Node, Go, and the runtime),
  the Cloud Build builder and BuildKit, the smoke test's Postgres, and the
  backup CronJob's two, the smoke test's Postgres again and
  `curlimages/curl` (`TestTheImageBuildsTheWebApp` checks the
  `Dockerfile`'s, and `TestEveryImageIsPinned` every manifest's, all but
  the server's own, whose tag ArgoCD sets). The Go tests'
  containers are named by tag: `internal/testdb` runs `postgres:18-alpine`,
  the tag the smoke test pins, and Testcontainers its reaper by the tag its
  release names. Every shard of the `Go tests` and of `Web end to end`
  pulls that Postgres tag once before its tests
  (`TestCIPullsTheImageFirst`).
- The image holds the web app's build output alone, `/app/web`
  (`ENV WEB_DIST`), never Node or a package; its Node stage runs
  `npm ci --ignore-scripts`. `.dockerignore` sends all of `web/` but its
  installed packages, builds and secret-shaped files (`.npmrc`, `.env*`,
  `*.pem`), tests included, because Tailwind reads every file there for
  class names: leave one out and the image's CSS differs from the one the
  web jobs tested (`TestTheBuildContextIsWhatTheImageReads`).
- The Go stage compiles every package outside the module that the server
  links in a layer of its own, before the source arrives, so that the
  registry cache keeps it and a commit compiles only the module's packages.
  `api/cmd/gray-server/deps.txt` names them by their roots (the packages the
  module imports that no other of them reaches), generated from `go list`
  and held to it by `TestServerDeps`; the layer changes only with it,
  `go.mod` and `go.sum`. The layer and the server's build share one
  environment (`CGO_ENABLED=1 GOFLAGS=-trimpath`, no other `ENV`), or Go's
  cache keys differ and nothing is reused
  (`TestTheImageCompilesTheServersDependenciesFirst`). The server's build
  deletes the build cache once the binary is linked: Go touches the cache
  entries it uses, which copies each into that step's layer, so without the
  deletion the layer, and the registry cache that exports it every build,
  would carry the whole dependency cache beside the binary.
- The runtime stage copies the web app and then the server's binary, each
  `--link`, so each layer is cached by what it copies alone, whatever is
  below it (`TestTheImageBuildsTheWebApp`).
- The server's binary is the image's last layer, because it is the one
  layer new for every commit: it embeds `GIT_SHA`. BuildKit gives an image
  its last layer's time as its `created` time, and staging's Image Updater
  (`k8s/argocd/image-updater.yaml`) takes the newest build by exactly that.
  A last layer the cache keeps, such as the web app's for a commit that
  leaves `web/` alone, gives the new image the time of the build before, and
  staging never takes it. `TestTheBinarysLayerIsTheImagesLast` holds the
  order; `scripts/image-created.sh` (the `Image` check, and `make
  smoke-image`) holds what BuildKit makes of it: two builds with
  `cloudbuild.yaml`'s pinned BuildKit, the second as the next commit's, must
  differ only in the last layer and give the second a later time. It needs
  that BuildKit: Docker's own builder, with its classic image store, remakes
  a `--link` layer whose base changed, so it passes whatever the order.
  Passing BuildKit `SOURCE_DATE_EPOCH` instead sets the time, but it enters
  every `WORKDIR`'s cache key, so each build would miss the cache of both
  build stages.
- The Cloud Build builder, `gcr.io/cloud-builders/docker`, is pinned to the
  digest Cloud Build's workers were seen to hold already (in the global
  region; a step that names the bare tag records it in
  `results.buildStepImages`), since any other digest is pulled first, about
  310 MB and 13 to 19 seconds. That the us-central1 workers hold it too is
  unverified; `cloudbuild.yaml`'s comment says how to tell from a build's
  pull time and which pin to restore if they do not.

### Repository

- Work on a branch; `main` changes only by pull request. The `PR Checks`
  workflow reports six checks by stable names, `Go`, `Go (musl)`,
  `Image`, `Secrets`, `CLI` and `Web`, besides checks that no rule
  requires, or ever should: `Go checks` and one `Go tests (…)` for each
  shard of the Go tests, for which `Go` stands, and `Web checks` and one
  `Web end to end (…)` for each shard of the browser suite, for which
  `Web` stands. A gate runs after the jobs it stands for and passes only
  when every one of them passed; both gates run one script, and every job
  is a gate, a job one gate stands for, or a check alone (`TestCIGates`,
  `api/internal/deploytest/go_ci_test.go`).
  The `main` ruleset requires all six by name, and never a job a gate
  stands for; it does not require a branch to be up to date with `main`,
  so two pull requests that pass apart can still break together ("Changes
  and documents"). Keep all six names stable: a renamed
  check would no longer satisfy the rule, and the rule would wait for a
  check that never reports. `TestCIBuildsTheCLI`
  (`api/cmd/gray/ci_test.go`) pins every job's name.
- CI runs the Go module's tests in shards, a job each (the `go-test`
  matrix of `.github/workflows/pr-checks.yml`), the plain run's and the
  race detector's apart, so that the run takes about as long as its
  slowest package. A shard names its packages, or is its run's rest,
  which runs every package `go list ./...` finds but those the run's
  other shards name: a new package runs there, with no change to the
  workflow. When one package slows its shard, give it a shard of its own,
  or one beside packages it fits with, from the times the runs report.
  `TestCIRunsEveryPackageOnce` (`api/internal/deploytest/go_ci_test.go`)
  fails unless each package runs in exactly one shard of each run, and
  `TestCIGoJobs` holds the shards' commands and their timeouts. What runs
  once (`gofmt`, `go vet`, `make types-check`, the fuzzers) runs in `Go
  checks`, which alone saves the Go jobs' cache, and only when its key
  missed: it then builds every package's tests, plain and under the race
  detector, so that the cache holds what every shard builds, and what the
  web app's end-to-end suite builds, which then compiles nothing and only
  links its test binary. The shards and `Web end to end` only restore it
  (`.github/actions/go-setup`).
- CI checks the web app in two jobs at once: `Web checks` runs `npm ci
  --ignore-scripts` and then what `make web-check` runs, in its order,
  and nothing else; `Web end to end` runs the same install and the build
  itself, which take seconds, rather than wait for the other's, and then
  the suite as `make web-e2e` runs it, in shards, a job each (the
  `web-e2e` matrix), each with a database and a browser of its own: in
  one binary the suite's tests run one at a time (`web/CLAUDE.md`, "The
  end-to-end suite"), so the shards are how it runs at once. A shard
  names its tests (`go test -run`), or is the rest, which runs every test
  but those the other shards name (`-skip`): a new test runs there, with
  no change to the workflow. When a shard outgrows the others, move its
  slowest tests to the one with the most room, from the times `go test
  -json` reports. `TestCIRunsEveryBrowserTestOnce` fails unless each test
  runs in exactly one shard, as the job's own step selects them, and
  every test named exists. No other command runs in both jobs
  (`TestCIChecksTheWebApp`, `api/internal/deploytest/web_ci_test.go`).
  Each job's limit is sized in the workflow from a measurement.
- A push to a pull request cancels the run of the one before it; a run on
  `main` is never cancelled or queued
  (`TestCICancelsOnlySupersededPullRequestRuns`).
- Pin every GitHub Action to a full commit SHA, with its version in a
  trailing comment, and pin any downloaded tool to a version and checksum.
- Dependabot sends security updates only, grouped by family, for `api/`,
  `web/` and the workflows, never the digest-pinned images
  (`.github/dependabot.yml`, whose comments say what turning version
  updates on would take); `TestDependabotSendsSecurityUpdatesOnly`
  (`api/internal/deploytest/dependabot_test.go`) holds it, so change both
  together. Never push to a Dependabot branch, not even a merge of `main`:
  Dependabot stops rebasing a pull request once someone else's commit is
  on it. Ask it with its `rebase` command, a comment on the pull request;
  one that needs a change of ours to pass is closed and redone as a pull
  request of our own.
- `api/go.mod`'s `toolchain` line names the Go patch release everything
  builds with: CI, a locally built `gray`, and the image, whose `golang`
  tag must name the same release (`TestOneGoToolchain`). Raise them
  together; without the line, builds outside the image take the minor
  version's first release and its unfixed standard-library bugs.
- No secret, password or connection string is ever committed. Tests generate
  their passwords at run time, even ones for a database that does not
  exist: a literal one trips the `Secrets` check. A finding in history that
  is not a secret is silenced by its exact fingerprint in `.gitleaksignore`,
  with a comment saying what it was; never by a path or a pattern.
- **gitleaks over this worktree** must be given the real git directory
  (`GIT_DIR`): mounted at the same path, it can scan 0 commits and report
  no leaks.

### The command-line client's releases

`install.sh` and `.github/workflows/release.yml` sit at the root, so their
rules are here; gray's own are in `api/internal/cli/CLAUDE.md`, and how a
release is cut in `docs/deploy-runbook.md`, "Releasing the command-line
client".

- `install.sh` is the only file that knows where gray's binaries are
  downloaded from: its `GRAY_RELEASES_DEFAULT`, with the two layouts beside
  it. Nothing else but documents names that address
  (`TestOnlyTheInstallScriptKnowsWhereBinariesAre`, in `api/cmd/gray`), so
  that moving the binaries, should the repository become private, is a
  change to that one line and the documents.
- `install.sh` on `main` is what everyone runs the moment it merges:
  `https://graytasks.com/install.sh` redirects to the raw file there. So it
  must always work against the latest published release. A change to the
  binaries' names, the address's layout or `checksums.txt`'s form
  keeps the old working until a release with the new one is published,
  and only then drops it.
- The binaries' names have one source, the `Makefile`'s `CLI_TARGETS` as
  `cli-all` names them, `gray-<os>-<arch>`: `release.yml`'s `ASSETS` and
  what `install.sh` asks for must be exactly those
  (`TestReleaseWorkflow`, `TestInstallScriptInstallsEachPlatform`), so a
  renamed binary fails a test, never an install. A release's tag is
  `vMAJOR.MINOR.PATCH`, with an optional `-prerelease`, which
  `release.yml`'s `TAG_PATTERN` and `install.sh`'s `GRAY_VERSION` check
  accept alike (`TestInstallScriptAcceptsTheWorkflowsTags`).
- `install.sh` is POSIX `sh`, and runs under dash and `bash --posix`
  alike; its tests run it under each that the machine has, against a
  local server, and `shellcheck` reads it (`install_unix_test.go`). Its
  body is functions, called on its last line only, so a download cut
  short runs nothing (`TestInstallScriptCutShortRunsNothing`). It never
  uses `sudo`, never installs a file whose SHA-256 it has not checked
  against the release's `checksums.txt`, downloads only over `https`
  (an override of its address may be `http` only on a loopback address),
  and prints only fixed text and values it has checked are printable,
  never a server's or a program's bytes as they came.
- `release.yml` runs on a pushed tag alone and no pull request runs it,
  so `TestReleaseWorkflow` holds it to its shape: `permissions: {}` at the
  top, `contents: write` on the publishing job alone, no checkout there and
  none keeping the token, no expression inside a script, no cache, every
  action pinned as here (`TestEveryWorkflowsActionsArePinned`), and the
  release created as a draft, its files uploaded, and only then
  published, so that "latest" never names a release whose files are
  still arriving.

### Changes and documents

- No change logs in any document: no dated "what changed" lists, no
  "changes during the build" sections, no record of a review's rounds.
  Git history and the pull request description are the record. A
  document says what is and why; a reason or a measurement a rule rests
  on stays, in the present tense, where the behaviour is described.
- No design documents in the repository. A feature's decisions are put to
  the owner before building (in conversation or a private page) and
  recorded in the pull request's description. A change updates the
  `CLAUDE.md` for its area only when it adds or changes a standing rule,
  and the user-facing documents (`README.md`, `docs/cli.md`, `docs/mcp.md`,
  `docs/deploy-runbook.md`) when it changes what they describe. Comments
  state their own reasons, and point at nothing outside the repository.
- A rule lives in one `CLAUDE.md` only, the one beside the files it
  governs; a reference to a rule in another file names that file.
- Bundle related work into one pull request per stream. Stack a pull
  request on another only when it truly builds on it: the owner
  squash-merges, so a stacked branch must have `main` merged into it once
  its base lands.
- After any merge, bring `main` into every other open pull request at
  once, by merging: never rebase or force-push. Dependabot's are the
  exception ("Repository"). The ruleset does not do this: a pull request
  whose checks passed before another landed can merge unchecked against
  it, so one that shares a function, a test helper or a document with
  another is refreshed and checked again before it merges.
