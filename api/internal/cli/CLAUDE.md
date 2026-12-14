# Working on gray, the command-line client

Standing rules and known traps for gray: `internal/cli` and the packages
under it, `cmd/gray`, and its end-to-end tests, `internal/clitest` (each
under `api/`). `api/CLAUDE.md` holds the module's rules: the database,
the server and the tests. `docs/cli.md` says how gray is used.

Every byte gray shows and every request it makes is a user's data or
sign-in: treat a change to its output, its storage or its requests as a
security change.

## Commands

The bash completion test (`cmd/gray`) needs bash and the
`bash-completion` package. Without them it skips; with
`GRAY_REQUIRE_BASH_COMPLETION=1`, as in the `CLI` job, it fails instead.

The install script's tests (`cmd/gray/install_unix_test.go`) run
`install.sh` under each of `sh`, `dash` and `bash --posix`, and need
`wget`, `shasum` and `shellcheck` for some of their cases. Without one,
those skip; with `GRAY_REQUIRE_INSTALL_TOOLS=1`, as in the `CLI` job, they
fail instead. The script's rules are the root `CLAUDE.md`'s, "The
command-line client's releases".

## Standing rules

- The gray binary's import graph, the non-test code of `cmd/gray` and
  `internal/cli/...`, holds no package of this module but `wire` and
  `internal/cli/...`, none of the server's third-party libraries
  (`forbiddenPrefixes`), and none of the test-only packages (`testOnly`:
  `fakeapi`, `store/storetest`, `signin/signintest`, `picker/pickertest`,
  `internal/golden`). `TestCLIDependencyGraph` (`cmd/gray/build_test.go`)
  checks it, with cgo on and off, for each of the `Makefile`'s
  `CLI_TARGETS` and for windows/amd64; a new test-only package goes in
  `testOnly`. `_test.go` files may import server packages; only
  `internal/clitest` imports both sides, and nothing imports it.
- gray is pure Go: it builds with `CGO_ENABLED=0`
  (`TestCLIBuildsWithoutCgo`), and every library it links has no cgo.
- Code that differs by operating system lives only in the named file sets
  of `osFileSets` (`internal/cli/portability_test.go`): `prefs/timezone`,
  `prefs/lock`, `store/perm`, `store/keychain`, `signin/lock`,
  `signin/browser`, `signin/page`, `picker/terminal`, `picker/discard` and,
  for tests, `picker/pickertest/pty`. A set's files together build exactly
  once on each of darwin, linux and windows. No other file may name an
  operating system in its name or build constraint, compare
  `runtime.GOOS`, import `golang.org/x/sys`, use `syscall` beyond
  `SIGTERM`, `SIGHUP`, `SIGQUIT` and `EPIPE` (which exist everywhere),
  call `Chmod` or `Perm`, or name a Unix path
  (`TestOSSpecificCodeIsTagged`).
- Every byte of text from outside gray (the server, identity, a keychain,
  the environment, the disk) passes through `termtext.Clean`, directly or
  through `render`, before it reaches a terminal. What is cut or wrapped
  to fit is measured by `termtext.MaxWidth`, an upper bound; columns are
  padded by `termtext.Width`, what an ordinary terminal draws, since
  `MaxWidth` counts East Asian ambiguous-width characters (’, “, …, —)
  wide and would misalign them. So a padded cell can be wider than its
  column by its `termtext.Slack`: cut a padded column with
  `render.fitColumn`, never by `Width` alone, and let a column that is
  never cut keep room for its slack (`render.column`). No line is wider
  than the terminal, on any terminal (`TestEveryRowFitsAndLinesUp`,
  `FuzzFitsTheWidth`).
- Only `render` and `picker` write control sequences; the picker's are the
  five fixed strings of `picker/draw.go`, never built from data
  (`TestOnlyRenderWritesEscapes`, `TestThePickerWritesOnlyItsOwnSequences`).
  A new write to an output stream, cobra's printing and completion
  messages included, is refused by `TestEveryPrintSiteIsKnown` and
  `TestEveryStreamUseIsKnown` until it is in `printSites` or `streamSites`
  with why it is safe.
- A token is never printed, logged, put in an error, written to
  `config.toml`, passed in another program's arguments or set in the
  environment. Token-bearing state is a `store.Secret` (its value behind a
  function, out of every printer's reach) or behind a function value,
  never in a plain or pointer field; `cmd/gray/secrets_test.go` fails on a
  token-bearing value handed to a printer, and on any `%p`. Tests compare
  tokens through `Reveal()`, never with testify's `Equal`, whose diff
  prints them.
- Never call `slog.SetDefault` or `log.SetOutput` after `SystemEnv`, which
  sends the standard logger nowhere: net/http writes to it, quoting what a
  server sent, which can be the request's own `Authorization` header. For
  the same reason gray refuses to run with a `GODEBUG` holding
  `http2debug` or `http1debug`.
- Only `signin.Session`, under the cross-process lock, spends a refresh
  token, and only at the token endpoint derived from this run's
  `GET /api/v1/config`, never one read from the stored record. A refresh
  whose outcome is unknown is not sent again in that command.
- The file store refuses where it cannot check a file's owner and mode
  (every operating system but macOS and Linux), and refuses a token file or
  a directory others can read or write rather than tightening it.
- A request that is not safe to repeat is never retried. Repeatable: every
  `GET`, `POST /filters/validate`, every `PATCH`, `PUT /tasks/{ref}/labels`,
  and complete and skip when they carry an occurrence date. Not
  repeatable: every create (`POST` to `/tasks`, `/projects`,
  `/projects/{id}/labels`, `/tasks/{ref}/comments`, `/filters`,
  `/feedback`), reopen, move, every `DELETE`, and complete and skip without
  an occurrence date. A request that may have been applied (a `TIMEOUT`, a
  failure after it was sent, an answer gray cannot read) is reported as
  "may or may not have been made" with how to check (`render.Unknown`). One
  invocation has at most 4 requests in flight (`client.MaxInFlight`, the
  server's per-user cap); a command that fans out goes through its one
  `Client`.
- Request bodies are `wire` types, and the server refuses a member it does
  not know: a new request member reaches users as soon as a CLI built with
  it ships, so deploy the server first.
- `--json` prints the server's bytes. Its one join is `gray show`'s: a
  repeating task's track record, asked for after the task and only for a
  repeating task, as the member `track_record`, `null` for a one-off
  (`withTrackRecord`). A record that cannot be read leaves the task shown
  in text and exits 1; with `--json` nothing is printed, so that a script
  never reads a repeating task without its record as a one-off.
- Every command that deletes goes through `confirm`, and refuses before
  any request when it would have to ask and cannot (`mayAsk`). Nothing
  asks or reads stdin unless stdin and stderr are both terminals
  (`canAsk`), and a command given no task reference refuses before any
  request when there is none (`needTask`). Every command is in
  `askingRows` or `neverAsks` of `internal/cli/noterminal_test.go`; add a
  new one there.
- Nothing typed before the picker or a question was shown answers it: raw
  mode discards pending input as it begins, the picker discards again
  before its first frame and ignores keys for `picker.Settle` after it,
  and `confirm` waits `picker.Settle` and discards before it asks. Both
  wait on `Env.After`, which tests make immediate; a test types its keys
  once the frame or the question is drawn.
- Every command's help has examples (`TestEveryCommandHasExamples`); each
  parses (`TestEveryExampleParses`) and runs against the real server
  (clitest's `TestEveryExampleWorks`), and `docs/cli.md`'s must too
  (`TestManualExamplesWork`, `TestManualNamesOnlyRealCommandsAndFlags`).
  A new command needs examples that run.
- A completion's value is one shell-safe word (`completionWord`) or an id:
  bash inserts values unquoted. Dynamic completion is registered only when
  cobra's `__complete` runs, because cobra's table of flag completions is
  process-wide.
- gray's `msgOccurrenceGuard` must equal the server's `msgChanged` in
  `internal/ops/task_actions.go`, which `TestTheOccurrenceGuardIsTheServers`
  reads from the server's source; change them together.
- Typed entry's grammar (`internal/cli/typed`) has a second
  implementation, the web app's port (`web/CLAUDE.md`, "Web app"). **A
  new marker or form is three changes:** the Go, the TypeScript and the
  cases (`caseRows`, `internal/cli/typed/cases_test.go`), then `make
  typed-cases`; a case the rules do not give is a defect in one of them.
- Tests never use the production default server: every test `Env` names
  its own server and `fakeapi.LoopbackOnly()`, which refuses any host that
  is not loopback (`TestTestEnvRefusesRealHosts`). They never wait on the
  real clock: waits go through an injected clock (`Env.Now`, `Env.After`,
  a client's `Sleep`, `testing/synctest`) or poll with a deadline that is
  never reached. A timed wait on a condition variable ends on a flag its
  timer sets under the lock (`pickertest`'s `waitUntil`), never on a
  comparison with the clock, which can miss the timer's one wake-up and
  wait for ever. Every wait on a child process or a pseudo-terminal has a
  bound that fails the test, and the child is killed when the test ends.
  A test of the built gray on a pseudo-terminal never types a key that
  must land within one of the binary's own real waits, such as
  `picker.Settle`; test that in `internal/cli` with an injected `After`.
- `internal/clitest` shares one database per test binary, so it has no
  `t.Parallel` (`New` refuses one) and scopes every assertion to the
  test's own user (`OwnCount`, `OwnTask`). `fakeapi`'s routes follow
  `api.Routes()` (`TestFakeAPIRoutesExistOnTheServer`).

## Traps

- **`fmt` reaches into fields.** It prints an unexported field's contents
  raw, never calling its `String` or `Format`, and under a verb a type does
  not handle it dereferences a pointer field: a type that holds tokens in
  a field leaks them. Keep them in a `store.Secret`, or behind a function.
- **A transport error's cause is raw.** `client.TransportError` redacts and
  cleans its cause's text, but `errors.As` through it reaches the original
  error, whose text can quote a server's bytes and a token. Never print an
  unwrapped transport cause.
- **`xdg-open` is a shell script that consults `PATH` and `$BROWSER`.**
  gray chooses which `xdg-open` runs, from root-owned directories only,
  but not what it then runs.
- **A read of the terminal must not outlive the picker.** A goroutine left
  blocked reading stdin would take the keys typed for what comes next, a
  delete's answer among them. The picker reads in its caller's goroutine,
  each read bounded by `select(2)` (`poll(2)` does not work on a terminal on
  macOS), and its restore discards what was typed and not read.
- **A second stop signal can come as raw mode is entered.** gray exits as
  soon as `picker.Abandon` returns, so `Pick` prepares its items and
  registers itself for `Abandon` before it enters raw mode, and enters it
  under its session's terminal lock, which `Abandon`'s restore takes too:
  `Abandon` either finds the terminal not yet raw, and `Pick` then never
  makes it so, or waits for raw mode to be on and restores it. Enter raw
  mode nowhere else, and never outside that lock
  (`TestAbandonAsRawModeIsEntered`).
- **A parallel test never runs a program it wrote itself.** Such tests
  run at once, and a program one starts holds, between its fork and its
  exec, every file another test has open; Linux refuses to run a file held
  open for writing ("Text file busy"), so such a test fails now and then,
  and only on Linux. A stand-in program is a file of the repository, as
  `cmd/gray/testdata/uname` is, or one another process writes, as the fake
  gray that `curl` downloads is.
