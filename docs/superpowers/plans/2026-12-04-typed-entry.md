# Gray Tasks Typed Task Entry Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `gray add Call dentist due tom 2pm p2 +health` and the web's quick add, given the same line, both make a task titled "Call dentist", due tomorrow at 14:00, priority 2, labelled health. A small grammar of markers (`due <date> [[at] <time>]`, `+Nd|w|m|y`, `every <period>`, `p1`..`p4`, `/project`, `+label`) sets fields; everything else is the title. The web shows what it read as chips with a ×; the CLI says what it read under its action line and has `--literal`.

**Architecture:** Two implementations of one grammar, held to one fixture the Go writes, exactly as the web's repeat words are held to the CLI's today:

- `api/internal/cli/typed` (new, pure Go): the parser. It splits the text into words, reads the markers, resolves names, merges with the caller's values (flags, or quick add's "More"), and returns a result both clients turn into `wire.TaskCreate`. It reuses `internal/cli/dates` for every date, time and repeat form.
- `internal/cli/dates` gains the typed forms, so `--due` and `--at` take everything typed `due` takes (one date grammar, one time grammar).
- `gray add` (`internal/cli/task_add.go`) reads its joined arguments through `typed`, unless `--literal`.
- `TestWebTypedCases` (`internal/cli/typed/webcases_test.go`) writes `web/src/lib/typed/typed-cases.gen.json` and `web/src/lib/typed/fold.gen.ts`; `make typed-cases` regenerates them, and `go test ./...` fails when they are stale.
- `web/src/lib/typed/` (new): the TypeScript port, held to every row of the fixture.
- `web/src/features/quick-add/`: the chips, ×, lookups, messages and drafts.
- The server is unchanged. It never sees the typed text, only the create request, and stays the authority.

**Tech Stack:** Go at the version in `api/go.mod`; `golang.org/x/text/unicode/norm` and `github.com/google/uuid`, both already in the CLI's graph; testify. TypeScript, React, Vitest and Testing Library as the web app has them. No new dependency on either side.

**Spec:** `docs/superpowers/specs/2026-12-04-typed-entry-design.md` ("the design"); its section numbers are used below, and its questions Q1 to Q19, whose recommended answers this plan builds. The cases are `docs/superpowers/specs/2026-12-04-typed-entry-cases.md` ("the cases"), each row a row of the fixture under its number.

- Read the design whole, and the cases, before any task.
- Read `CLAUDE.md`, especially "Command-line client" and, once the web app has merged, "Web app".
- A choice marked *(plan's call)* is one the design leaves open; the list is at the end.

## Where the parser lives

The parser must be importable by `gray add` (package `internal/cli`) and by the test that writes the fixture, and must reuse `internal/cli/dates`. `CLAUDE.md`'s import rules decide the rest:

| Candidate | Verdict |
|---|---|
| `api/wire` | Refused: `wire` may import only the standard library and `uuid` (`TestWireImports`), and the parser needs `dates` |
| `internal/rules`, or any server package | Refused: the gray binary's graph may hold no package of this module but `wire` and `internal/cli/...` (`TestCLIDependencyGraph`); and the server does not parse typed text |
| `internal/cli` itself | Refused: the fixture's writer and the fuzz target want a small pure package of their own, and `cli` is the command tree, with its network and terminal |
| **`internal/cli/typed`** (chosen) | Inside `internal/cli/...`, so the binary may link it; may import `dates` and `wire`; pure like `dates`, so its tests need no fake API |

`typed` imports, from this module, `wire` and `internal/cli/dates` only, and from outside, `uuid` and `x/text/unicode/norm` (both already linked by gray). `TestCLIDependencyGraph` covers it as it stands; no test-only package is added.

## Merge order and branches

Three pull requests are open that this work depends on (Task 0 checks each):

| PR | Branch | What it gives | Needed before |
|---|---|---|---|
| #33 | `origin/label-names` | Migration 0012: no label is named like a date shortcut, so `+3d` is always a date; `dates.IsShortcutBody` | Merging Tasks 1 to 4. Work may start without it |
| #29 | `origin/web` | The web app: quick add, `lib/repeat.ts`, the fixture pattern, `make repeat-cases`, the browser suite, CLAUDE.md's "Web app" | Starting Task 5 |
| #32 | `origin/web-pickers` (on #29) | Projects and labels from the pickers; quick add as Tasks 7 and 8 change it; the framed field's focus recipe | Starting Task 7 |

Tasks 1 to 4 (the Go parser and `gray add`) start from `main` now on branch `typed-entry`. Tasks 5 to 8 start once #29 and #32 have merged into `main`, after rebasing `typed-entry` on it. Tasks 9 and 10 finish the branch. If the web app's merge is late, Tasks 1 to 4 with the CLI parts of Task 9 may go as a pull request of their own once #33 has merged *(plan's call)*; the rest follows as a second.

## Global Constraints

**The parser (`internal/cli/typed`)**

- Pure. It reads no clock, no time zone, no environment and no network; today, now and the lists of projects and labels are inputs (design 6). `TestTypedReadsNoClock` holds it, as `dates`' `TestDatesReadsNoClock` does.
- It never panics, on any text (`FuzzTyped`).
- It reuses `dates` for every date, time and repeat; it does not reimplement date arithmetic, `Every` or `Describe`.
- Offsets are code points (design 5.1), never bytes.
- The grammar is the design's section 5, exactly. A change to it changes the Go, the TypeScript, the cases and the fixture together.

**The CLI**

- A line with no marker-shaped word makes exactly the requests `gray add` makes today, and sends the same body.
- Refusals are usage errors (exit status 2) before any write. `POST /tasks` is still sent once, never retried.
- Every new line of output goes through `render` or `a.notice`, and `TestEveryPrintSiteIsKnown` and `TestEveryStreamUseIsKnown` learn of any new site.
- Every example in help and README runs (`TestEveryExampleWorks`, `TestReadmeExamplesWork`).
- No literal invisible or control character in a `.go` file (`TestNoHiddenCharactersInSource`). Write the curly quotes in Go as `\U0000201C`, `\U0000201D`, `\U00002018` and `\U00002019` *(plan's call: they are visible, but escapes make the families plain in review)*.

**The web**

- What is sent is what the chips showed when Enter was pressed: no send while a lookup is pending or a refusal holds; the parse is redone each minute while `uses_now`.
- Today is the account's (the home's `today`, else `me.today`); now is the device's clock in `me.timezone`; the browser's own zone is never read (`CLAUDE.md`, "Dates are strings").
- The generated files (`typed-cases.gen.json`, `fold.gen.ts`) are never edited by hand; Prettier and ESLint leave them out.
- No new dependency. Elements keep the roles and names `docs/web-accessible-names.md` lists; a change to one changes the suite and the list in the same commit.

**Process**

- Test first. One commit per task, with the message given, ending with the attribution lines the repository's instructions give.
- Commands are run from `api/` for Go and from the repository root for `make`, as CLAUDE.md says, always with `-count=1`.

## Review Focus

1. **The two implementations agree.** Every fixture row passes in both; `go test ./...` fails when the fixture is stale; the fold table comes from Go. Tasks 5 and 6.
2. **Text inside quotes is never read,** and an unclosed quote is a character. Tasks 1 and 6, property tests.
3. **The order of markers does not matter;** each word belongs to at most one marker. Task 1's property tests, Task 3's two-pass rows.
4. **"Today" is the account's; "now" is the account's zone's.** A time alone at 10:00 in Chicago on a machine set to Tokyo. Tasks 4 and 6.
5. **A flag that disagrees with a marker sends nothing;** a plain title makes today's requests. Task 4.
6. **The web sends what it showed.** Pending lookups, refusals, × and the minute tick. Task 7.
7. **Screen readers.** The chips' names, the × names, a status that speaks once per pause. Tasks 7 and 8.

## File Structure

| Path | Responsibility |
|---|---|
| `api/internal/cli/typed/typed.go` | Package comment; `Input`, `Given`, `Name`, `Result`, `Part`, `Note`, `Refusal`; `Scan`, `Needs`, `ProjectInEffect`, `Resolve`, `Parse` |
| `api/internal/cli/typed/words.go` | White space, quote families, `split` (design 5.1, 5.2) |
| `api/internal/cli/typed/markers.go` | Reading markers left to right (5.3), kept texts (5.14), the title (5.9) |
| `api/internal/cli/typed/when.go` | Due phrases, relative dates, repeats (5.4 to 5.6), implied dates (5.11) |
| `api/internal/cli/typed/names.go` | Name keys and folding, projects and labels (5.8) |
| `api/internal/cli/typed/merge.go` | The caller's values, duplicates, conflicts, refusals, notes (5.12, 5.13) |
| `api/internal/cli/typed/*_test.go` | `world_test.go` (the cases' world), `cases_test.go` (every row), `words_test.go`, `when_test.go`, `names_test.go`, `property_test.go`, `fuzz_test.go`, `clock_test.go`, `webcases_test.go` (Task 5) |
| `api/internal/cli/dates/dates.go`, `at.go` | The typed date and time forms; `DateWords`, `TimeWord`; `Parse` and `At` read them |
| `api/internal/cli/task_add.go`, `taskflags.go`, `fields.go` | `gray add` through `typed`; `--literal`; conflicts; notes |
| `api/internal/cli/render/task.go` | `Read`, the "read from the title" line |
| `api/internal/cli/testdata/TestAdd/` | New goldens |
| `api/internal/clitest/tasks_test.go` | End to end |
| `Makefile` | `typed-cases`, `typed-cases-check` |
| `web/src/lib/typed/typed.ts` | The port |
| `web/src/lib/typed/reference.ts` | Today and now (design 6) |
| `web/src/lib/typed/fold.gen.ts`, `typed-cases.gen.json` | Generated by Task 5 |
| `web/src/lib/typed/typed.test.ts`, `reference.test.ts` | The fixture, properties, the clock |
| `web/src/features/quick-add/use-typed.ts` | Lookups, reference, kept texts, the parse, the status |
| `web/src/features/quick-add/chips.tsx` | The chips, ×, notes, refusals |
| `web/src/features/quick-add/quick-add.tsx` | Sends the parse; "More" as given values |
| `web/src/slots/quick-add.tsx`, `web/src/slots/phone.tsx` | Pass today |
| `api/internal/webtest/typed_test.go` | The browser flow |
| `README.md`, `CLAUDE.md`, `docs/web-accessible-names.md`, the CLI and web designs | Task 9 |

---

### Task 0: Prerequisites and merge order

**Context.** "Merge order and branches" above. Nothing is written in this task; it records the state of the three pull requests in the task report so later tasks know which branch to start from.

- [ ] **Step 1: Check the branch.**

```sh
cd /Users/eswan18/Develop/gray-typed
git fetch origin
git status            # branch typed-entry, only the three design documents committed
git log --oneline origin/main -1
```

- [ ] **Step 2: Check #33.** `git log --oneline origin/main | grep -c "label cannot be named like a date shortcut"`. If 1, rebase on `origin/main` and note that `dates.IsShortcutBody` exists. If 0, note that Tasks 1 to 4 build without it (Task 2 defines the `+N` shape inside `dates` as `read` does today) and that, before the branch merges, it must be rebased on a `main` holding #33 and Task 2's `TestPlusDigitsAndAUnitIsAlwaysADate` switched to `dates.IsShortcutBody` (Task 10, step 1).

- [ ] **Step 3: Check #29 and #32.** `git ls-tree origin/main web/src/features/quick-add/quick-add.tsx` and `git log origin/main --oneline | grep -c "a new project or label from the pickers"`. Tasks 5 to 8 may start only when both are on `main`. Until then, stop after Task 4.

- [ ] **Step 4: Baseline.** From `api/`: `gofmt -l . && go vet ./... && go test -count=1 ./internal/cli/...`; from the root, `make cli-check`. Record any failure that exists before this work.

No commit.

---

### Task 1: The parser's words, markers, title and priority

**Context.** Design 5.1 to 5.3, 5.7, 5.9, 5.10, 5.12 (duplicates), 5.14, 5.15. This task builds the package and everything that does not need a date or a name: the words, the dispatch of markers (with due phrases, repeats and relative dates read as "not yet": always text), priorities, kept texts, duplicates of priorities, the title and "no title". Tasks 2 and 3 fill in the rest of the dispatch.

**Files:**
- Create: `api/internal/cli/typed/typed.go`, `words.go`, `markers.go`, `merge.go`; tests `world_test.go`, `cases_test.go`, `words_test.go`, `property_test.go`, `fuzz_test.go`, `clock_test.go`

**Interfaces** (names are the plan's; the members are the design's 5.15):

```go
// Package typed reads typed task entry (docs/superpowers/specs/
// 2026-12-04-typed-entry-design.md, section 5): a line such as
// "Call dentist due tom 2pm p2 +health", whose markers set a new task's
// fields and whose other words are its title. It is pure: today, now and
// the caller's projects and labels are inputs. The web app's port
// (web/src/lib/typed) is held to its output by TestWebTypedCases.
package typed

type Kind string // "due", "date", "repeat", "priority", "project", "label"

type Span struct{ Start, End int } // code points, End exclusive

type Name struct {
	ID   uuid.UUID
	Name string
}

// Given is the caller's own value for each field (design 5.12): the CLI's
// flags, or quick add's "More". An Optional's Null is a flag's none.
type Given struct {
	DueDate  wire.Optional[wire.Date]
	DueTime  wire.Optional[wire.TimeOfDay]
	Priority *int
	Project  *uuid.UUID
	RRule    wire.Optional[string]
}

type Input struct {
	Today    wire.Date
	Now      int       // minutes past midnight in the account's zone, 0 to 1440 (design 6)
	Default  uuid.UUID // the default project
	Projects []Name    // the caller's projects; nil when not looked up
	Labels   []Name    // the labels of the project in effect; nil when not looked up
	Given    Given
	Kept     []string  // design 5.14
}

type Part struct {
	Kind     Kind
	Span     Span
	Text     string          // the source text, as typed
	Date     *wire.Date      // due, date (nil for a time alone)
	Time     *wire.TimeOfDay // due, date
	Rule     string          // repeat
	Preset   string          // repeat: the --every preset it was read as (Go only, for dates.EveryRecurs)
	Priority int             // priority
	ID       uuid.UUID       // project, label
	Name     string          // project, label: the name matched
}

type Note struct {
	Kind    string // design 5.13: "unknown-project", "ambiguous-project", "unknown-label", "ambiguous-label", "not-a-date", "not-a-time", "not-a-period", "not-looked-up"
	Span    Span
	Text    string
	Name    string
	Project uuid.UUID
	Count   int
	Why     string
}

type Refusal struct {
	Kind  string   // "duplicate", "conflict", "needs-date", "no-title"
	Of    Kind     // duplicate: due (a relative date counts as due), repeat, priority, project
	Field string   // conflict: due_date, due_time, priority, project, repeat
	Texts []string // duplicate: the first two source texts; conflict: the marker's
}

type Result struct {
	Title        string
	DueDate      *wire.Date
	DueTime      *wire.TimeOfDay
	Priority     *int
	RRule        *string
	Project      uuid.UUID
	ProjectNamed bool
	Labels       []uuid.UUID
	Parts        []Part
	Notes        []Note
	Refusal      *Refusal
	UsesNow      bool
	UnusedKept   []string
}

// Scan splits text into words and reads its markers, needing nothing
// (design 5.10, steps 1 and 2).
func Scan(text string, kept []string) *Scanned
// Resolve finishes the parse (steps 3 to 8).
func (s *Scanned) Resolve(in Input) Result
// Parse is Scan and Resolve, with labelsOf giving a project's labels
// (nil for not looked up), for tests and the fixture.
func Parse(text string, in Input, labelsOf func(uuid.UUID) []Name) Result
```

`Needs` and `ProjectInEffect` arrive in Task 3, when names do.

- [ ] **Step 1: Write the failing tests.**

`world_test.go`: the cases' world (cases, "The world every row assumes") as fixed UUIDs, shared by every test of the package and, in Task 5, by the fixture: today `2026-12-04`, now 600, the default Personal, projects Personal, Home, Work, Side project, Garden, garden, and their labels. A helper `parseRow(t, row) Result` builds an `Input` from the world and a row's overrides (today, now, given by names, kept, not looked up) and calls `Parse` with the world's labels.

`cases_test.go`: one table, `caseRows`, every row of the cases by its number, each with a compact expectation the test compares with the result:

```go
type want struct {
	title    string   // "" when refused
	due, at  string   // "2026-12-05", "14:00"; "" for none
	priority int      // 0 for none
	rule     string
	project  string   // the project in effect, by name; "" for the default
	labels   []string // by name
	parts    []string // "kind:source text", in text order
	notes    []string // "kind:text"
	refusal  string   // "", "duplicate:priority", "conflict:project", "needs-date", "no-title"
	usesNow  bool
	unused   []string
}

type caseRow struct {
	id, text string
	today    string // "" for the world's
	now      int    // -1 for the world's
	given    givenRow
	kept     []string
	notLookedUp string // "", "projects" or "labels"
	want     want
	task     int // the task that makes it pass: 1, 2 or 3
}
```

`TestCases` runs every row whose `task` is at most the current one (a constant `builtThrough`, set to 1 here, 2 in Task 2, 3 in Task 3, after which the field and the constant are removed). Task 1's rows: 3.1 to 3.6, 7.1 to 7.9 (7.3 and 7.4 pass because `due` is not yet read), 8.3, 8.4, 8.27, 8.35 and 10.5, and these of its own, numbered `w.N` (the plan's rows, not the cases'):

| Row | Text | Want |
|---|---|---|
| w.1 | `` (empty) | refused `no-title` |
| w.2 | `   ` | refused `no-title` |
| w.3 | `  Buy   oat  milk  ` | title `Buy   oat  milk` |
| w.4 | `p1` | refused `no-title`; parts `priority:p1` |
| w.5 | `Fix "p1" sink` | title `Fix "p1" sink` |
| w.6 | `Fix sink p1` kept `p1` | title `Fix sink p1`; no parts |
| w.7 | `p1 Fix p1` kept `p1` | title `p1 Fix`; priority 1 (kept texts are used left to right: the first `p1` is kept, the second taken) |

`words_test.go`, `TestSplit`: each row a text and its words as `[start, end, text, kind]` (`plain`, `quoted`, `named:<name>`):

| Text | Words |
|---|---|
| `Read "due tomorrow" essay` | `Read`; `"due tomorrow"` quoted; `essay` |
| `Read "due tomorrow` | `Read`; `"due`; `tomorrow` |
| `Email /"Side project"` | `Email`; `/"Side project"` named `Side project` |
| `Email /\U0000201CSide project\U0000201D` | named `Side project` |
| `Email /\U0000201DSide project\U0000201D` | named `Side project` (any member opens) |
| `Email /'Side project'` | named `Side project` |
| `Fix Anna's bike` | three plain |
| `He said "a "b" c" d` | `He`, `said`, `"a "b"` quoted, `c"`, `d` |
| `"a" "b"` | two quoted |
| `"Side project",` | `"Side`, `project",` (no close: the `"` before `,` is not followed by space) |
| `a\U000000A0b` | `a`, `b` (NBSP is white space) |
| `a\U0000200Bb` | `a\U0000200Bb` (zero-width space is not) |
| `/""` | `/""` named `` (empty) |
| `+` | `+` plain |
| `é x` | starts and ends in code points: `[0,1]`, `[2,3]` |

`property_test.go` (run over `caseRows`' texts and a seeded generator, `randomTexts(seed, n)`, of 2,000 lines from a vocabulary of markers, near misses, names, quotes and white space; Task 5 reuses it for the `random` group):

```go
func TestProperties(t *testing.T) {
	for _, text := range propertyTexts() {
		r1, r2 := parseWorld(text), parseWorld(text)
		require.Equal(t, r1, r2, "deterministic: %q", text)
		rs := []rune(text)
		last := 0
		for _, p := range r1.Parts {
			require.True(t, last <= p.Span.Start && p.Span.Start < p.Span.End && p.Span.End <= len(rs), "%q: %+v", text, p)
			require.Equal(t, string(rs[p.Span.Start:p.Span.End]), p.Text, "a part's text is its span")
			last = p.Span.End
		}
		if len(r1.Parts) == 0 && r1.Refusal == nil {
			require.Equal(t, strings.TrimFunc(text, unicode.IsSpace), r1.Title, "no marker: the text, trimmed")
		}
		for _, w := range split(text) {
			if w.quoted && r1.Refusal == nil {
				require.Contains(t, r1.Title, w.text, "a quoted word is kept as typed")
			}
		}
		if r1.Refusal == nil || r1.Refusal.Kind != "no-title" {
			require.Equal(t, rebuilt(text, r1.Parts), r1.Title, "the title is the text less its parts")
		}
		kept := make([]string, len(r1.Parts))
		for i, p := range r1.Parts {
			kept[i] = p.Text
		}
		all := parseWorldKept(text, kept)
		require.Empty(t, all.Parts, "keeping every part reads nothing")
	}
}
```

`rebuilt` is the test's own reading of design 5.9, written from `split`: the words not inside any part's span, each after the first with its white space before it.

`fuzz_test.go`: `FuzzTyped(f *testing.F)`, seeded with every row's text and the generator's first 200, asserting the same properties (no panic is implied).

`clock_test.go`: `TestTypedReadsNoClock`, as `dates`' `TestDatesReadsNoClock`: no `time.Now`, `time.Local`, `time.Since`, `time.Until`, `time.LoadLocation` or `os.Getenv` in the package's non-test files.

- [ ] **Step 2: Run** `cd api && go test -count=1 ./internal/cli/typed/`; expect it not to compile.

- [ ] **Step 3: Implement.** The words, as design 5.2 says:

```go
// family is a quote character's family (design 5.1): 1 double, 2 single, 0 none.
func family(r rune) int {
	switch r {
	case '"', '\U0000201C', '\U0000201D':
		return 1
	case '\'', '\U00002018', '\U00002019':
		return 2
	}
	return 0
}

type word struct {
	start, end int    // code points, end exclusive
	text       string // as typed
	before     string // the white space before it; "" for the first word
	quoted     bool   // it begins with a quoted span: title text, never read
	named      bool   // it is / or + and a quoted span
	name       string // that span's content
}

// split splits text into words (design 5.2).
func split(text string) []word {
	rs := []rune(text)
	var ws []word
	for i := 0; i < len(rs); {
		j := i
		for j < len(rs) && unicode.IsSpace(rs[j]) {
			j++
		}
		if j == len(rs) {
			break
		}
		w := word{start: j}
		if len(ws) > 0 {
			w.before = string(rs[i:j])
		}
		q := j // where an opening quote may be: first, or after / or +
		if (rs[j] == '/' || rs[j] == '+') && j+1 < len(rs) {
			q = j + 1
		}
		end := -1
		if f := family(rs[q]); f != 0 {
			for k := q + 1; k < len(rs); k++ {
				if family(rs[k]) == f && (k+1 == len(rs) || unicode.IsSpace(rs[k+1])) {
					end = k + 1
					break
				}
			}
		}
		if end >= 0 {
			w.quoted = q == j
			if q != j {
				w.named, w.name = true, string(rs[q+1:end-1])
			}
		} else {
			for end = j; end < len(rs) && !unicode.IsSpace(rs[end]); end++ {
			}
		}
		w.end, w.text = end, string(rs[j:end])
		ws = append(ws, w)
		i = end
	}
	return ws
}
```

`unicode.IsSpace` is exactly design 5.1's set (Unicode's `White_Space`).

The title, design 5.9:

```go
// title is the words not taken, each after the first with the white
// space that came before it (design 5.9).
func title(ws []word, taken []bool) string {
	var b strings.Builder
	for i, w := range ws {
		if taken[i] {
			continue
		}
		if b.Len() > 0 {
			b.WriteString(w.before)
		}
		b.WriteString(w.text)
	}
	return b.String()
}
```

Reading markers (5.10 step 2): a loop over the words; at each word not taken, `markerAt(ws, i)` returns the marker's kind and how many words it takes (0 for text). In this task only rows 3 (priority) and the sigil rows' shapes are read; `due`, `every` and `+N` return 0 until Task 2, and name words are recognised (so that the parts' order and spans are right) but left as text until Task 3. Before taking a marker, its source text (`string(rs[ws[i].start:ws[last].end])`) is compared with the unused kept texts; a match uses that kept text and the marker's words stay text. Keyword comparison lowers ASCII letters only and refuses any code point outside U+0021 to U+007E (design 5.1).

Duplicates (5.12) in `merge.go`: count taken parts by kind, `date` counting as `due`; the first kind over one, in the order due, repeat, priority, project, refuses with the first two parts' texts. Then the title; empty refuses `no-title`. A refused result keeps its parts and notes and has an empty title and no fields.

- [ ] **Step 4: Run** `cd api && gofmt -l . && go vet ./internal/cli/... && go test -count=1 ./internal/cli/typed/ && go test -count=1 -run '^$' -fuzz '^FuzzTyped$' -fuzztime 30s ./internal/cli/typed/`; expect PASS. Then `make cli-check` from the root (the package builds with cgo off for every target).

- [ ] **Step 5: Commit** `git commit -m "feat(cli): typed entry's words, markers and title (internal/cli/typed)"`.

---

### Task 2: Dates, times and repeats; `--due` and `--at` take the typed forms

**Context.** Design 5.4 to 5.6, 5.11, 7.7; Q4 to Q9 and Q1. `dates` gains the forms, so that `--due` and typed `due` share one reader (the owner's E) and `--at` and typed times another (Q9). `typed` reads due phrases, relative dates and repeats with them, and works out implied dates.

**Files:**
- Modify: `api/internal/cli/dates/dates.go`, `at.go`, `errors.go` (the forms' lists), `dates_test.go`, `at_test.go`; `api/internal/cli/taskflags.go` (the flags' help); the goldens whose error text lists the forms (`TestAdd/due_not_understood`, `due_not_a_date`, `at_not_a_time`, and `TestEdit`'s like them: regenerate with `-update` and read every changed line)
- Create: `api/internal/cli/typed/when.go`, `when_test.go`
- Modify: `api/internal/cli/typed/markers.go`, `cases_test.go` (`builtThrough = 2`)

**Interfaces** (`dates`; the names are the plan's):

```go
// DateShape is what DateWords found at the start of some words.
type DateShape int

const (
	NotADate   DateShape = iota // they do not begin a date
	ADate                       // d is the date
	NoSuchDate                  // shaped like a date (typed design 5.4) but naming none; why says why
)

// DateWords reads a date at the start of words (typed entry design 5.4):
// one to three words, comparing ASCII letters without case. n is how many
// words the date takes, or would take when shape is NoSuchDate.
// why is "no-such-day" or "too-far" (a +N of more than 4 digits). The range
// 1900 to 2200 is the caller's to check; a relative form with a zero today
// is NoSuchDate with why "no-today".
func DateWords(words []string, today wire.Date) (d wire.Date, n int, shape DateShape, why string)

// TimeShape is what TimeWord found.
type TimeShape int

const (
	NotATime TimeShape = iota
	ATime
	NoSuchTime // shaped like a time but naming none (25:00, 13pm)
)

// TimeWord reads one word as a time of day (typed entry design 5.4).
func TimeWord(word string) (t wire.TimeOfDay, shape TimeShape)
```

`Parse` (for `--due`) splits its input on white space, accepts `none` alone, and otherwise requires `DateWords` to take every word as `ADate`; anything else is its `*Error` as now, with the new forms' list. `NeedsToday` is true for every form but `YYYY-MM-DD`, `M/D/YYYY`, a month name with a year, and `none`. `At` (for `--at`) accepts `none` or one word `TimeWord` reads as `ATime`.

The forms' list, for `--due`'s error and help: `today (tod), tomorrow (tom), yesterday, a weekday (mon … sun), apr 15 or 15 apr (with a year: apr 15 2027), 4/15 (4/15/2027), +3d, +2w, +1m, +1y, 2026-12-05, 12-05, none`. For `--at`: `14:30 or 9:30 (24-hour), 2pm, 2:30pm, 12am, noon, none`.

`typed` (unexported):

```go
// due reads a due phrase at ws[i], which is "due" (design 5.4).
func (r *reader) due(i int) (taken int, p Part, note *Note)
// relative reads a relative date at ws[i], which is "+N<unit>", and an optional at-time.
func (r *reader) relative(i int) (taken int, p Part, note *Note)
// every reads a repeat at ws[i], which is "every" (design 5.6).
func (r *reader) every(i int) (taken int, p Part, note *Note)
// landsOn is the days rule lands on (design 5.11), or false for a rule of another shape.
func landsOn(rule string) (func(wire.Date) bool, bool)
// implied is the first day from today on which lands is true, passing over
// today when at is set and earlier than now (design 5.11).
func implied(lands func(wire.Date) bool, today wire.Date, at *wire.TimeOfDay, now int) wire.Date
```

- [ ] **Step 1: Write the failing tests.**

`dates_test.go`, `TestParse` gains (today 2026-12-01, a Tuesday, as the table's):

| Input | Want |
|---|---|
| `tod`, `TOD` | 2026-12-01 |
| `tom`, `Tom` | 2026-12-02 |
| `apr 15`, `15 apr`, `april 15`, `APR 15`, `15 April` | 2027-04-15 |
| `dec 1` | 2026-12-01 (today is not in the past) |
| `nov 30` | 2027-11-30 |
| `feb 29` | 2028-02-29 |
| `apr 15 2028`, `15 apr 2028` | 2028-04-15 |
| `4/15`, `04/15` | 2027-04-15 |
| `12/5` | 2026-12-05 (`12/05` was an error; it is now a date) |
| `4/15/2028` | 2028-04-15 |
| `may 5` | 2027-05-05 |
| `  apr   15  ` | 2027-04-15 |

Errors, each an `*Error` listing the new forms: `feb 30` ("there is no 30 February"), `2/30`, `13/1`, `0/5`, `apr 0`, `apr 32`, `apr 15 15` (`15` is no year), `apr`, `15`, `apr 15 2028 x`, `4/15/28`, `4/15/2027/1`, `sept 1`, `tues`, `tmrw`, `next friday`, `+12345d`. `TestNeedsToday`: true also for `tod`, `tom`, `apr 15`, `4/15`; false for `apr 15 2028`, `4/15/2028`.

`TestDateWords` (today 2026-12-04, as the cases'): `["due"]` is `NotADate`, 0; `["apr", "15", "x"]` is `ADate`, 2; `["apr", "15", "2028", "x"]` 3; `["15", "apr"]` 2; `["feb", "30"]` `NoSuchDate`, 2, `no-such-day`; `["2026-13-01"]` `NoSuchDate`, 1; `["+12345d"]` `NoSuchDate`, 1, `too-far`; `["apr", "123"]` `NotADate`; `["15", "x"]` `NotADate`; `["4/5"]` `ADate` 2027-04-05; `["100/200"]` `NotADate`.

`at_test.go`, `TestAt` gains: `2pm` 14:00, `2PM` 14:00, `2:30pm` 14:30, `12am` 00:00, `12:30am` 00:30, `12pm` 12:00, `11pm` 23:00, `1am` 01:00, `noon` 12:00, `Noon` 12:00. Errors: `0am`, `13pm`, `2:75pm`, `2 pm`, `midnight`, `14h`, `1430`, `2p`. `TestTimeWord`: `25:00` and `13pm` are `NoSuchTime`; `2` and `midnight` `NotATime`.

`when_test.go`:

```go
func TestImplied(t *testing.T) {
	fri := mustDate("2026-12-04")
	nine, two := tod(9, 0), tod(14, 0)
	weekdays, _ := landsOn("FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR")
	monWedFri, _ := landsOn("FREQ=WEEKLY;BYDAY=MO,WE,FR")
	monthEnd, _ := landsOn("FREQ=MONTHLY;BYMONTHDAY=-1")
	every, _ := landsOn("FREQ=WEEKLY;INTERVAL=2")
	for _, tt := range []struct {
		name  string
		lands func(wire.Date) bool
		at    *wire.TimeOfDay
		now   int
		want  string
	}{
		{"weekdays, 9:00 past (5.3)", weekdays, &nine, 600, "2026-12-07"},
		{"weekdays, 14:00 ahead (8.18)", weekdays, &two, 600, "2026-12-04"},
		{"mon,wed,fri on a Friday (5.4, Q1)", monWedFri, nil, 600, "2026-12-04"},
		{"month-end (5.7)", monthEnd, nil, 600, "2026-12-31"},
		{"every 2 weeks, no time", every, nil, 600, "2026-12-04"},
		{"every 2 weeks, 9:00 past", every, &nine, 600, "2026-12-05"},
		{"a time alone, past (2.7)", anyDay, &nine, 600, "2026-12-05"},
		{"a time alone, this minute (8.19)", anyDay, ptr(tod(10, 0)), 600, "2026-12-04"},
		{"the day is over", anyDay, ptr(tod(23, 59)), 1440, "2026-12-05"},
		{"nothing has passed", anyDay, ptr(tod(0, 0)), 0, "2026-12-04"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, implied(tt.lands, fri, tt.at, tt.now).String())
		})
	}
}
```

`TestLandsOn`: every rule `dates.Every` writes for `TestEvery`'s presets is accepted; so are `FREQ=WEEKLY;INTERVAL=2;BYDAY=MO` and `FREQ=MONTHLY;INTERVAL=3;BYMONTHDAY=-1`; refused: `FREQ=MONTHLY;BYDAY=-1FR`, `FREQ=WEEKLY;BYDAY=FR;INTERVAL=2` (parts out of order), `FREQ=DAILY;BYDAY=MO`, `FREQ=WEEKLY;BYMONTHDAY=-1`, `RRULE:FREQ=DAILY`, `freq=daily`.

`TestPlusDigitsAndAUnitIsAlwaysADate`: for `+3d`, `+10W`, `+1234567890d`, the typed reading is a relative date (`ADate` or `NoSuchDate`), never a label; and, once #33 is on the branch, `dates.IsShortcutBody` agrees with the typed shape on every one of `3d`, `10W`, `1234567890d`, `3`, `d`, `3x`, `3dd`, `٣d`, `+3d`.

`cases_test.go`: `builtThrough = 2`, enabling 1.1 to 1.18, 2.1 to 2.11, 5.1 to 5.12 (5.4 as Q1 has it: 2026-12-04), 7.10, 7.11, 8.1, 8.2, 8.5 to 8.19, 8.22, 8.23, 8.28 to 8.32, 10.1 to 10.3, and these:

| Row | Text | Want |
|---|---|---|
| w.8 | `Dentist due tom at` | title `Dentist at`; due 2026-12-05 |
| w.9 | `Meet due fri 2pm 3pm` | title `Meet 3pm`; 2026-12-11 14:00 |
| w.10 | `Gym every mon,` | title unchanged; nothing |
| w.11 | `Gym every mon, then rest` | unchanged |
| w.12 | `Gym every monday,FRIDAY` | weekly MO,FR; due 2026-12-04 (today is a Friday, Q1) |
| w.13 | `Run every mon,tue,wed,thu,fri,sat,sun` | `FREQ=DAILY`; due 2026-12-04 |
| w.14 | `Pay every 1001 days` | unchanged; note `not-a-period` `too-large` |
| w.15 | `Pay every 3` | unchanged; no note |
| w.16 | `Read due "fri"` | unchanged |
| w.17 | `Plan due apr 15 1430` | unchanged; note `not-a-date` `out-of-range` |
| w.18 | `Call +0d` | due 2026-12-04 |
| w.19 | `Due due due fri` | title `Due due`; due 2026-12-11 |
| w.20 | `Renew +3w 2pm +1d` | refused `duplicate:due` |

- [ ] **Step 2: Run** `cd api && go test -count=1 ./internal/cli/dates/ ./internal/cli/typed/`; expect failures.

- [ ] **Step 3: Implement.**

In `dates`, refactor `read` into `DateWords`, which tries in order: MONTH DAY [YEAR]; DAY MONTH [YEAR]; then one word: `today`/`tod`, `tomorrow`/`tom`, `yesterday`, a weekday, `M/D[/YYYY]`, `YYYY-MM-DD`, `MM-DD`, `+N<unit>`. "Shaped" uses the digit counts of design 5.4; `nextMonthDay` serves every form without a year. The months' names are a map like `weekdays`. `Parse`'s range stays 0001 to 9999 (design 7.7).

In `typed`, the due phrase:

```go
func (r *reader) due(i int) (int, Part, *Note) {
	j := i + 1
	d, dn, shape, why := dates.DateWords(r.texts(j), r.today)
	switch shape {
	case dates.NoSuchDate:
		return 0, Part{}, r.notADate(i, j+dn, why)
	case dates.ADate:
		if !inRange(d) {
			return 0, Part{}, r.notADate(i, j+dn, "out-of-range")
		}
		t, tn, bad := r.atTime(j + dn)
		if bad {
			return 0, Part{}, r.notATime(i, j+dn+tn)
		}
		return 1 + dn + tn, r.duePart(i, 1+dn+tn, &d, t), nil
	}
	t, tn, bad := r.atTime(j)
	switch {
	case bad:
		return 0, Part{}, r.notATime(i, j+tn)
	case tn == 0:
		return 0, Part{}, nil // due is text (7.3)
	}
	d, dn, shape, why = dates.DateWords(r.texts(j+tn), r.today)
	switch shape {
	case dates.NoSuchDate:
		return 0, Part{}, r.notADate(i, j+tn+dn, why)
	case dates.ADate:
		if !inRange(d) {
			return 0, Part{}, r.notADate(i, j+tn+dn, "out-of-range")
		}
		return 1 + tn + dn, r.duePart(i, 1+tn+dn, &d, t), nil
	}
	return 1 + tn, r.duePart(i, 1+tn, nil, t), nil // a time alone
}
```

`r.texts(j)` is the plain words from `j` on, up to three, stopping at the first quoted word or name word (a quoted word is never part of a date); `atTime(j)` reads `at` and a time, or a time, returning how many words and whether a shaped time was invalid (`at` followed by a non-time takes nothing). A note's span runs from `due` to the last word the phrase would have taken. `inRange` is `dates.FirstDate` to `dates.LastDate`.

The repeat reads design 5.6's four forms, builds the preset, and calls `dates.Every`; an N of 0 or over 1000 is checked first and noted (`too-small`, `too-large`), since `Every` refuses more than 4 digits without saying the interval is the problem. The part keeps the preset (for `dates.EveryRecurs` in Task 4).

Implied dates (5.11), at the end of `Resolve`: when no due date is explicit and a repeat or a time alone was taken, `landsOn` the repeat in effect (or every day), then `implied`. `UsesNow` is true when a time is in effect there.

```go
// plainRule is a rule as dates.Every writes one, INTERVAL allowed beside
// BYDAY and BYMONTHDAY=-1 (design 5.11). Groups: 1 FREQ, 2 INTERVAL,
// 3 BYDAY, 4 BYMONTHDAY.
var plainRule = regexp.MustCompile(`^FREQ=(DAILY|WEEKLY|MONTHLY|YEARLY)(;INTERVAL=[1-9][0-9]*)?` +
	`(;BYDAY=(?:MO|TU|WE|TH|FR|SA|SU)(?:,(?:MO|TU|WE|TH|FR|SA|SU))*)?(;BYMONTHDAY=-1)?$`)

func landsOn(rule string) (func(wire.Date) bool, bool) {
	m := plainRule.FindStringSubmatch(rule)
	if m == nil || (m[3] != "" && m[1] != "WEEKLY") || (m[4] != "" && m[1] != "MONTHLY") {
		return nil, false
	}
	switch {
	case m[3] != "":
		days := strings.Split(strings.TrimPrefix(m[3], ";BYDAY="), ",")
		return func(d wire.Date) bool { return slices.Contains(days, byDay(d.Time().Weekday())) }, true
	case m[4] != "":
		return func(d wire.Date) bool { return d.Day() == daysIn(d.Year(), d.Month()) }, true
	}
	return func(wire.Date) bool { return true }, true
}

func implied(lands func(wire.Date) bool, today wire.Date, at *wire.TimeOfDay, now int) wire.Date {
	d := today
	if at != nil && at.Hour()*60+at.Minute() < now {
		d = addDay(d)
	}
	for !lands(d) { // at most 31 days: a month's last day, or a weekday
		d = addDay(d)
	}
	return d
}
```

The TypeScript uses the same expression, character for character (JavaScript has `(?:…)` too).

- [ ] **Step 4: Run** `cd api && gofmt -l . && go vet ./internal/cli/... && go test -count=1 ./internal/cli/... && go test -count=1 -run '^$' -fuzz '^FuzzTyped$' -fuzztime 30s ./internal/cli/typed/`; expect PASS, the regenerated goldens read line by line.

- [ ] **Step 5: Commit** `git commit -m "feat(cli): typed dates, times and repeats; --due and --at take the same forms"`.

---

### Task 3: Projects and labels, the caller's values, notes and refusals

**Context.** Design 5.8, 5.12, 5.13; Q11, Q13. Names resolve in two passes; the caller's values merge in; every refusal and note is complete. This task finishes the parser's interface for the CLI's requests (design 7.2).

**Files:**
- Create: `api/internal/cli/typed/names.go`, `names_test.go`
- Modify: `typed.go` (`Needs`, `ProjectInEffect`), `merge.go`, `markers.go`, `cases_test.go` (remove `builtThrough` and the rows' `task`)

**Interfaces:**

```go
// Needs is what a scanned line needs before Resolve (design 7.2).
type Needs struct {
	Today    bool // a date that is not a full one, a time alone, a repeat
	Now      bool // a time alone, or a repeat with a time
	Projects bool // a project word
	Labels   bool // a label word
	Default  bool // label words with no project word and no Given.Project
}

func (s *Scanned) Needs(g Given) Needs

// ProjectInEffect resolves the project words among projects (nil: not
// looked up) and returns the project the task goes to (design 5.8).
func (s *Scanned) ProjectInEffect(projects []Name, g Given, def uuid.UUID) uuid.UUID
```

- [ ] **Step 1: Write the failing tests.**

`names_test.go`:

```go
func TestKey(t *testing.T) {
	for _, tt := range []struct{ a, b string; same bool }{
		{"Home", "home", true},
		{"Side project", "side  project", true},
		{" Side project ", "Side project", true},
		{"Side\U000000A0project", "Side project", true},
		{"Caf\U000000E9", "CAFE\U00000301", true},  // NFC, then folding
		{"\U0000017Fun", "Sun", true},              // long s folds with s
		{"\U000003C3\U000003C2", "\U000003A3\U000003A3", true}, // sigma and final sigma
		{"\U00000130", "i", false},                 // dotted capital I has no simple folding
		{"\U00000131", "I", false},                 // nor dotless i
		{"\U0000212A", "k", true},                  // Kelvin sign
		{"Home", "Home,", false},
		{"to read", "to\U0000200Bread", false},     // a zero-width space is a character
	} {
		require.Equal(t, tt.same, key(tt.a) == key(tt.b), "%q %q", tt.a, tt.b)
	}
}

// TestKeyFoldsAsTheFlagsDo holds key's folding to the CLI's foldKey for
// names without the characters termtext.Clean replaces (design Q13).
func TestKeyFoldsAsTheFlagsDo(t *testing.T)
```

`TestKeyFoldsAsTheFlagsDo` cannot import package `cli` (it imports `typed`): it compares `key` with a copy of `foldKey`'s folding step kept in the test, and a test in `internal/cli` (`resolve_test.go`, `TestTypedKeyIsFoldKey`) compares `typed.Key`, exported for it, with `foldKey` on every printable name in the CLI's own resolve tests and on every member of every fold orbit.

`cases_test.go`: every row is now enabled, adding 4.1 to 4.11, 6.1 to 6.3, 8.20, 8.21, 8.24 to 8.26, 8.33, 8.34, 9.1 to 9.12, 10.4, and these:

| Row | Text | Given or lists | Want |
|---|---|---|---|
| w.21 | `Fix sink /Home` | projects not looked up | unchanged; note `not-looked-up` `projects` |
| w.22 | `Buy milk +errand` | labels not looked up | unchanged; note `not-looked-up` `labels` |
| w.23 | `+plumbing Fix sink /Home` | | title `Fix sink`; Home; plumbing (a label before its project) |
| w.24 | `Fix /Home sink /home` | | refused `duplicate:project` (equal projects twice) |
| w.25 | `Standup due 9am` | due date none (`--due none`) | refused `conflict:due_date` |
| w.26 | `Gym every mon` | due date none | refused `conflict:due_date` |
| w.27 | `Standup due 9am` | rule `FREQ=MONTHLY;BYDAY=-1FR` | refused `needs-date` |
| w.28 | `Standup due fri 9am` | rule `FREQ=MONTHLY;BYDAY=-1FR` | due 2026-12-11 09:00 (an explicit date needs no landing day) |
| w.29 | `Fix sink p1 p2 /Home /Work` | | refused `duplicate:priority` (the first in the design's order) |
| w.30 | `p1 due fri` | priority 2 | refused `conflict:priority`, not `no-title`, though nothing is left for a title (design 5.12's order) |

`TestNeeds`: `Buy milk` needs nothing; `x due 2027-04-15` nothing; `x due fri` Today; `x due 9am` Today and Now; `x every day` Today; `x /Home` Projects; `x +errand` Labels and Default; `x +errand /Home` Labels and Projects, not Default; `x +errand` with `Given.Project` set Labels only; `x "due fri"` nothing.

- [ ] **Step 2: Run** `cd api && go test -count=1 ./internal/cli/typed/`; expect failures.

- [ ] **Step 3: Implement.**

```go
// key is a name as typed names compare (design 5.8): NFC, each run of
// white space one space, trimmed, each code point the least of its simple
// case-folding orbit.
func key(name string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.TrimFunc(norm.NFC.String(name), unicode.IsSpace) {
		if unicode.IsSpace(r) {
			space = true
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteRune(least(r))
	}
	return b.String()
}

// least is the least code point of r's simple case-folding orbit.
func least(r rune) rune {
	l := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		l = min(l, f)
	}
	return l
}
```

Resolution: project words first (none, one or several matches; notes as 5.13), the project in effect, then label words among `in.Labels`; a label taken twice is one id in `Labels` and two parts. A name word left as text is not a part.

Merging (5.12), after duplicates: for each of due date, due time, priority, project and repeat, a typed value and a `Given` value that is `Set` (or non-nil) and differs (a `Null` always differs) refuse `conflict`; an implied date counts as a typed due date against a `Null` one. Then the implied date with the repeat in effect (typed, else `Given.RRule`'s value); a repeat with no landing days refuses `needs-date`. Refusal precedence is design 5.12's. `ProjectNamed` is true when a project was typed or given.

- [ ] **Step 4: Run** `cd api && gofmt -l . && go vet ./internal/cli/... && go test -count=1 ./internal/cli/... && go test -count=1 -run '^$' -fuzz '^FuzzTyped$' -fuzztime 30s ./internal/cli/typed/`; expect PASS.

- [ ] **Step 5: Commit** `git commit -m "feat(cli): typed projects and labels, the caller's values, notes and refusals"`.

---

### Task 4: `gray add` reads typed text

**Context.** Design 7, 5.16, 6; Q2, Q14, Q17. `gray add` scans its joined arguments, asks for what the line needs, resolves, refuses before any write, sends one `POST`, and says what it read. `--literal` keeps today's behaviour exactly.

**Files:**
- Modify: `api/internal/cli/task_add.go`, `taskflags.go` (`--literal`), `api/internal/cli/render/task.go` (`Read`), `api/internal/cli/printsites_test.go` (the new print site), `api/internal/cli/task_add_test.go`, `api/internal/cli/resolve_test.go` (`TestTypedKeyIsFoldKey` from Task 3, if not yet there)
- Create: goldens under `api/internal/cli/testdata/TestAdd/`
- Modify: `api/internal/clitest/tasks_test.go`

**The flow of `add`** (design 7.2), replacing the start of today's:

1. Read every flag into a `typed.Given` and the values only the CLI has (`--ready`, `--repeat-mode`, `--overdue`, `--note`, `--label`), as now, except that `--due` and `--ready` dates that need today wait, and `-P` by name waits for the projects.
2. Unless `--literal`: `s := typed.Scan(strings.Join(args, " "), nil)`; `needs := s.Needs(given)`. A typed repeat makes the task repeating for `--ready`'s reading (lead, not date).
3. `GET /me` when `needs.Today`, `needs.Now`, `needs.Default`, or a flag needs it today (`dueLater`, `readyLater`, labels with no project), once.
4. `GET /projects` when `needs.Projects` or `-P` by name; resolve `-P` as now (`a.project`); `project := s.ProjectInEffect(projects, given, me.PersonalProjectID)`.
5. `GET /projects/{project}/labels` when `needs.Labels` or `--label`.
6. `r := s.Resolve(typed.Input{Today: me.Today, Now: now, Default: …, Projects: …, Labels: …, Given: given})`. A refusal is a `UsageError` worded as design 7.3, except a `no-title` refusal with no parts (an empty or blank title), which keeps today's message ("the title is empty: …", the `an_empty_title` golden). Then `checkTitle(r.Title)`, the flags' labels resolved in the project in effect and appended (`resolveLabels`, as now), `checkLabels` on the total, `dates.EveryRecurs` on the repeat in effect (the typed part's `Preset`, or `--every`'s), and the body from design 5.16.
7. `POST`, once. Then, unless `--json`: the action line, `render.Read` when `r.Parts` is not empty, the skip warning on the rule in effect, and each note through `a.notice`.

`now` (design 6):

```go
// nowIn is the minutes past midnight of the clock in zone, held to today:
// 0 when the clock's date there is before today, 1440 after it. ok is
// false when this machine cannot load zone, and now is then 0.
func nowIn(clock time.Time, zone string, today wire.Date) (now int, ok bool) {
	loc, err := time.LoadLocation(zone)
	if err != nil || zone == "" {
		return 0, false
	}
	t := clock.In(loc)
	d, _ := wire.NewDate(t.Year(), t.Month(), t.Day())
	switch {
	case d.Time().Before(today.Time()):
		return 0, true
	case d.Time().After(today.Time()):
		return 1440, true
	}
	return t.Hour()*60 + t.Minute(), true
}
```

`clock` is `a.env.Now()`. When `!ok` and `r.UsesNow`, the zone note of design 7.5.

- [ ] **Step 1: Write the failing tests.**

`task_add_test.go`, `TestAdd` gains rows (its `apiEnv`, `fakeapi` and `callMe`/`callCreate`/`callProjects` constants; `me`'s today is 2026-12-01, a Tuesday, and `Env.Now` is set per row in the account's zone, so dates differ from the cases' world; the table's `body` is the exact `POST` body):

| Name | Args | Calls | Body or outcome |
|---|---|---|---|
| typed due | `add Buy milk due tom` | me, create | `{"title":"Buy milk","due_date":"2026-12-02"}` |
| typed full date needs no me | `add x due 2027-04-15` | create | `{"title":"x","due_date":"2027-04-15"}` |
| typed time alone, past | `add Standup due 9am` (now 10:00) | me, create | `"due_date":"2026-12-02","due_time":"09:00"` |
| typed time alone, this machine elsewhere | as above, `Env.Now` 2026-12-02 01:00 in Asia/Tokyo, which is 2026-12-01 10:00 in the account's America/Chicago | me, create | the same body: the account's zone decides |
| typed priority, project, label | `add Fix sink p2 /Inbox +errand` | projects, Inbox's labels, create | priority 2, Inbox's id, errand's id (no `GET /me`: the project is typed) |
| typed repeat | `add Gym every mon,wed,fri` | me, create | `"due_date":"2026-12-02","rrule":"FREQ=WEEKLY;BYDAY=MO,WE,FR"` |
| plain title, same requests as before | `add Buy milk` | create | `{"title":"Buy milk"}` |
| literal | `add --literal Call due tom p1 /Work` | create | `{"title":"Call due tom p1 /Work"}` |
| quoted for gray | `add 'Read "due tomorrow" essay'` | create | `{"title":"Read \"due tomorrow\" essay"}` |
| unknown project | `add Fix sink /Hoem` | projects, create | title `Fix sink /Hoem`; stderr note |
| two priorities | `add Fix p1 p2` | none | `ExitUsage` |
| priority conflict | `add Fix p1 -p 2` | none | `ExitUsage` |
| priority agrees | `add Fix p1 -p 1` | create | priority 1 |
| project conflict | `add Fix /Work -P Inbox` | projects | `ExitUsage`, nothing created |
| due conflict | `add x due fri --due mon` | me | `ExitUsage` |
| time joins the flag's date | `add x due 9am --due 2026-12-07` | me, create | `"due_date":"2026-12-07","due_time":"09:00"` |
| every and --every none | `add x every week --every none` | me | `ExitUsage` |
| a time alone and --rrule | `add x due 9am --rrule FREQ=MONTHLY;BYDAY=-1FR` | me | `ExitUsage`, needs a date |
| nothing left | `add due tomorrow` | me | `ExitUsage` |
| a typed repeat and --ready 2d | `add x every week --ready 2d` | me, create | `"ready_lead_days":2` |
| a typed repeat and --ready a date | `add x every week --ready tomorrow` | none | `ExitUsage` (a repeating task's ready is a lead) |
| flag labels join typed ones | `add x +errand -l home` | me, Inbox's labels, create | both ids, typed first |
| a flag label in the typed project | `add x /Work -l errand` | projects, Work's labels | errand is not Work's: the existing error |
| json | `add --json Buy milk due tom` | me, create | stdout the server's JSON only |
| the title too long once read | `add <501 chars> p1` | none | `ExitUsage`, the existing message |
| 500 chars and a marker | `add <500 chars> p1` | create | priority 1 |

Each row's stdout and stderr are goldens (`testdata/TestAdd/<name>.std{out,err}.golden`), so the "read from the title" line, the notes and the refusals' words (design 7.3 to 7.5) are pinned; update with `-update` and read each file.

`render`'s tests: `Read` cleans what it prints (a hostile name), cuts to the width, writes nothing for no items.

`clitest/tasks_test.go`, against the real server: `TestAddReadsTypedText`: `gray add Call dentist due tom 2pm p2 +health`, with a label `health` made first in the personal project, makes one task (`OwnTask`) titled "Call dentist", due the account's today plus one (`Me().Today`) at 14:00, priority 2, labelled health, and prints the "read" line; `gray add Fix sink /Nowhere` makes "Fix sink /Nowhere" in the personal project and prints the note; `gray add --literal Pay p1` makes "Pay p1" at priority 4; `gray add Fix p1 -p 2` exits 2 and `OwnCount` is unchanged.

The help's new examples (design 7.6) run in `TestEveryExampleWorks`: add them to `newAddCmd`'s `Example`:

```
  gray add Call dentist due tom 2pm p2
  gray add 'Email /"Side project"'
  gray add --literal Read p1 of the report
```

(The middle one needs a project named "Side project": if `TestEveryExampleWorks`'s world has none, use a project it seeds, or `/Inbox`.)

- [ ] **Step 2: Run** `cd api && go test -count=1 ./internal/cli/... ./internal/clitest/`; expect failures.

- [ ] **Step 3: Implement** the flow above. The conflict messages need the flag's value as the user sees it: the date as `Fri 2026-12-11` (`dueDetail`'s format), the project by name. `render.Read(w, items []string, o Options)` writes `    read from the title: ` and the items joined by `, `, each through `termtext.Clean`, the line cut to the width like `Action`'s detail. Register it in `printSites`. The help text of design 7.6, and `--literal`'s. `fields.go`: a server refusal of a field the text set is shown against `TITLE`.

- [ ] **Step 4: Run** from `api/`: `gofmt -l . && go vet ./... && go test -count=1 ./internal/cli/... ./internal/clitest/ ./cmd/gray/...`; from the root: `make cli-check && make cli-test`; expect PASS.

- [ ] **Step 5: Commit** `git commit -m "feat(cli): gray add reads typed entry, with --literal"`.

---

### Task 5: The fixture and the fold table, written by the Go

**Context.** Design 9; the web's repeat fixture as the model (`api/internal/cli/dates/webcases_test.go`, `make repeat-cases`). Starts only once #29 and #32 are on `main` (Task 0): rebase first.

**Files:**
- Create: `api/internal/cli/typed/webcases_test.go`; generated `web/src/lib/typed/typed-cases.gen.json`, `web/src/lib/typed/fold.gen.ts`
- Modify: `Makefile`, `web/.prettierignore`, `web/eslint.config.js` (ignores)

- [ ] **Step 1: Rebase.** `git fetch origin && git rebase origin/main`; resolve; `cd api && go test -count=1 ./internal/cli/...` passes.

- [ ] **Step 2: Write the test that writes.** `TestWebTypedCases`, as `TestWebRepeatCases`: with `-update` it writes both files; without, it compares byte for byte and fails naming the first line that differs and `make typed-cases`. The JSON is design 9's, deterministic, one row to a line, written with `SetEscapeHTML(false)`:

```go
const (
	webTypedCases = "../../../../web/src/lib/typed/typed-cases.gen.json"
	webFoldTable  = "../../../../web/src/lib/typed/fold.gen.ts"
)

// row is one line of the fixture: the input and the Go's whole result.
type fixtureRow struct {
	ID          string         `json:"id,omitempty"`
	Text        string         `json:"text"`
	Today       string         `json:"today,omitempty"`
	Now         *int           `json:"now,omitempty"`
	Given       map[string]any `json:"given,omitempty"` // due_date, due_time, priority, project, rrule; null for a flag's none
	Kept        []string       `json:"kept,omitempty"`
	NotLookedUp string         `json:"not_looked_up,omitempty"`
	Want        fixtureWant    `json:"want"`
}

type fixtureWant struct {
	Title        string   `json:"title"`
	DueDate      *string  `json:"due_date"`
	DueTime      *string  `json:"due_time"`
	Priority     *int     `json:"priority"`
	RRule        *string  `json:"rrule"`
	Project      string   `json:"project"`
	ProjectNamed bool     `json:"project_named"`
	Labels       []string `json:"labels"`
	Parts        [][]any  `json:"parts"` // [kind, start, end, text, value…]: due/date [date|null, time|null]; repeat [rule]; priority [n]; project/label [id]
	Notes        [][]any  `json:"notes"` // [kind, start, end, text, name, project|"", count, why]
	Refusal      []any    `json:"refusal"` // null, or [kind, of|field|"", texts]
	UsesNow      bool     `json:"uses_now"`
	UnusedKept   []string `json:"unused_kept"`
}
```

Groups, design 9: `cases` (every `caseRows` row, checked against its compact `want` as it is added, as `tableGroups` does); `dates` (every row of `dates`' `TestParse` and `TestDateWords` that is a typed form, as `x due <input>`, and every form of 5.4 against today on each weekday, 31 January, 28 and 29 February, 31 December, 1900-01-01 and 2200-12-31); `times` (every time of `TestAt`, valid and not, alone and after `due tom`, at now 0, 1, 599, 600, 601, 1439, 1440); `repeats` (every `TestEvery` preset and word form, with no date, with a time, with a date, across a week and month ends); `words` (every row of `TestSplit`; each quote character opening and closing; each white-space code point as a separator); `names` (the world's names respelled; one row per fold orbit outside ASCII, a project named by one member typed as another, in a world of its own declared in the row's `projects`); `given` and `kept` (every row of the cases' sections 9 and 10 and Task 3's); `random` (`randomTexts(1, 2000)` from Task 1).

The fold table:

```go
// foldTS is fold.gen.ts: every code point outside ASCII whose simple
// case-folding orbit's least member is another, with that member.
func foldTS() []byte {
	var b bytes.Buffer
	b.WriteString("// Generated by TestWebTypedCases (api/internal/cli/typed/webcases_test.go). Do not edit: run make typed-cases.\n")
	b.WriteString("// Unicode " + unicode.Version + " simple case folding, as Go's unicode.SimpleFold walks it: [code point, least of its orbit].\n")
	b.WriteString("export const FOLD: ReadonlyMap<number, number> = new Map([\n")
	n := 0
	for r := rune(0x80); r <= unicode.MaxRune; r++ {
		if l := least(r); l != r {
			fmt.Fprintf(&b, "  [0x%x, 0x%x],\n", r, l)
			n++
		}
	}
	b.WriteString("]);\n")
	return b.Bytes()
}
```

(1,428 entries under Unicode 15.0; ASCII is folded in the TypeScript, `a` to `z` to `A` to `Z`, as `least` does.)

- [ ] **Step 3: Make targets**, beside `repeat-cases`:

```make
# typed-cases writes web/src/lib/typed/typed-cases.gen.json and fold.gen.ts:
# every case of typed entry's Go tests (api/internal/cli/typed) and thousands
# more, with the Go's result for each, and the case folding names compare
# by, which web/src/lib/typed holds the web app's port to.
# typed-cases-check fails, naming the first line that differs, when either
# is out of date; go test ./... runs the same check (TestWebTypedCases).
typed-cases:
	cd api && CGO_ENABLED=0 go test -count=1 -run '^TestWebTypedCases$$' ./internal/cli/typed -update

typed-cases-check:
	cd api && CGO_ENABLED=0 go test -count=1 -run '^TestWebTypedCases$$' ./internal/cli/typed
```

Add both to `.PHONY`. Add the two files to `web/.prettierignore` (with a comment as `repeat-cases.gen.json` has) and `fold.gen.ts` to `eslint.config.js`'s `ignores`.

- [ ] **Step 4: Run** `make typed-cases`, then `make typed-cases-check` and `cd api && go test -count=1 ./internal/cli/typed/`; expect PASS. Read the JSON's first rows by eye against the cases.

- [ ] **Step 5: Commit** `git commit -m "test(cli): typed entry's cases and case folding, written for the web app (make typed-cases)"`.

---

### Task 6: The TypeScript port, held to the fixture

**Context.** Design 5, 6, 9. A port of `typed` (and of the parts of `dates` it uses), in `web/src/lib/typed/`, passing every fixture row. Dates are strings and integers as in `lib/repeat.ts`, never `Date`.

**Files:**
- Create: `web/src/lib/typed/typed.ts`, `web/src/lib/typed/reference.ts`, `web/src/lib/typed/typed.test.ts`, `web/src/lib/typed/reference.test.ts`

**Interfaces** (`typed.ts`, mirroring the Go; members as the fixture's `want`):

```ts
export type Name = { id: string; name: string };
export type Given = {
  due_date?: DateString | null;  // null: a flag's none (never from the web)
  due_time?: string | null;
  priority?: number;
  project?: string;
  rrule?: string | null;
};
export type Input = {
  today: DateString;
  now: number;                 // 0 to 1440 (design 6)
  defaultProject: string;
  projects: readonly Name[] | null;   // null: not looked up
  labels: readonly Name[] | null;     // the project in effect's
  given: Given;
  kept: readonly string[];
};
export type Part =
  | { kind: "due" | "date"; start: number; end: number; text: string; date: DateString | null; time: string | null }
  | { kind: "repeat"; start: number; end: number; text: string; rule: string }
  | { kind: "priority"; start: number; end: number; text: string; priority: number }
  | { kind: "project" | "label"; start: number; end: number; text: string; id: string; name: string };
export type Note = { kind: NoteKind; start: number; end: number; text: string; name: string; project: string; count: number; why: string };
export type Refusal =
  | { kind: "duplicate"; of: "due" | "repeat" | "priority" | "project"; texts: [string, string] }
  | { kind: "conflict"; field: "due_date" | "due_time" | "priority" | "project" | "repeat"; text: string }
  | { kind: "needs-date" }
  | { kind: "no-title" };
export type Result = {
  title: string; due_date: DateString | null; due_time: string | null; priority: number | null;
  rrule: string | null; project: string; project_named: boolean; labels: string[];
  parts: Part[]; notes: Note[]; refusal: Refusal | null; uses_now: boolean; unused_kept: string[];
};

export function scan(text: string, kept: readonly string[]): Scanned;
export function needs(s: Scanned, given: Given): { today: boolean; now: boolean; projects: boolean; labels: boolean; default: boolean };
export function projectInEffect(s: Scanned, projects: readonly Name[] | null, given: Given, defaultProject: string): string;
export function resolve(s: Scanned, input: Input): Result;
export function parse(text: string, input: Omit<Input, "labels">, labelsOf: (project: string) => readonly Name[] | null): Result;
/** A name's key (design 5.8). */
export function nameKey(name: string): string;
```

`reference.ts` (design 6):

```ts
/**
 * Now, for a parse: the minutes past midnight of the clock in timeZone,
 * held to today (0 when the clock's date there is before today, 1440 after).
 * known is false when Intl refuses the zone; now is then 0.
 */
export function nowFor(clock: number, timeZone: string, today: DateString): { now: number; known: boolean };
```

- [ ] **Step 1: Write the failing tests.**

`typed.test.ts`, as `repeat.test.ts` reads its fixture:

```ts
import casesText from "./typed-cases.gen.json?raw";

type Row = { id?: string; text: string; today?: string; now?: number; given?: Record<string, unknown>;
  kept?: string[]; not_looked_up?: "projects" | "labels"; projects?: WorldProject[]; want: Want };
const cases = JSON.parse(casesText) as Fixture;

describe.each(cases.groups)("$name", ({ rows }) => {
  it.each(rows.map((r, i) => [r.id ?? String(i), r] as const))("%s", (_, row) => {
    expect(toWant(runRow(cases.world, row))).toEqual(row.want);
  });
});
```

`runRow` builds the input from the world and the row exactly as the Go's `parseRow` does; `toWant` writes a `Result` in the fixture's shape (`parts` as arrays). Plus: `nameKey` of every fold pair is equal; a seeded property loop (a small linear congruential generator in the test, no new dependency) of 1,000 texts from the same vocabulary as the Go's generator, checking determinism, the parts' spans, no marker giving the trimmed text, and quoted words unchanged, as Task 1's `TestProperties`; and the bounds the fixture states (`first_date`, `last_date`, `max_interval`) equal the port's constants and `lib/repeat.ts`'s.

`reference.test.ts` (no fake timers needed: the clock is a parameter): `nowFor` of 2026-12-04T16:00Z in America/Chicago with today 2026-12-04 is 600; of 2026-12-05T05:30Z (23:30 on the 4th there) is 1410; of 2026-12-05T07:30Z (01:30 on the 5th there) with today still 2026-12-04 is 1440 (the clock's date has moved on); of 2026-12-04T05:30Z (23:30 on the 3rd there) is 0; in Asia/Kolkata (UTC+5:30) of 2026-12-04T04:30Z with today 2026-12-04 is 600; a zone `Intl` refuses (`Mars/Olympus`) gives `{ now: 0, known: false }`.

- [ ] **Step 2: Run** `cd web && npx vitest run src/lib/typed`; expect failures.

- [ ] **Step 3: Implement.** Iterate code points (`Array.from(text)`), so that offsets are code points (design 5.1); white space is title.ts's `SPACE` set (export it from there rather than copy it). Fold: `FOLD.get(cp)`, with ASCII `a` to `z` to `A` to `Z` in code, and every other code point itself. NFC: `String.prototype.normalize("NFC")`. Dates: reuse `lib/repeat.ts`'s `parseDate`, `daysIn`, `dayNumber`, the day from a number, `FIRST_DATE` and `LAST_DATE`; port `dates.Every` (preset to rule) and `DateWords`, `TimeWord`, `nextMonthDay` and the `+N` arithmetic here, each named for its Go original in its comment, as `repeat.ts` does. The port's comment says it is a port of `api/internal/cli/typed` and how it is held to it.

`nowFor`: `new Intl.DateTimeFormat("en-CA", { timeZone, year: "numeric", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hourCycle: "h23" }).formatToParts(clock)`, in a `try` (a `RangeError` for an unknown zone), compared with today as strings.

- [ ] **Step 4: Run** `make web-check`; expect PASS.

- [ ] **Step 5: Commit** `git commit -m "feat(web): typed entry's parser, a port of the CLI's held to its cases"`.

---

### Task 7: Quick add's chips

**Context.** Design 8 and 6; Q11, Q15, Q16. Quick add parses what is typed, shows the chips with ×, notes and refusals, sends the parse, and keeps put-back chips with the draft. It builds on quick add as #32 left it (`features/quick-add/quick-add.tsx`); read it and its tests first, and `CLAUDE.md`'s "Web app" (the refetch gate, drafts, fake timers).

**Files:**
- Create: `web/src/features/quick-add/use-typed.ts`, `web/src/features/quick-add/chips.tsx`, `web/src/features/quick-add/use-typed.test.tsx`, `web/src/features/quick-add/chips.test.tsx`, `web/src/features/quick-add/quick-add-typed.test.tsx`
- Modify: `web/src/features/quick-add/quick-add.tsx` (a `today` prop; the parse; the body; messages), `web/src/slots/quick-add.tsx` and `web/src/slots/phone.tsx` (pass `today`, chosen as the slot already chooses it)

**Interfaces:**

```ts
/** Kept with the text's draft (design 8.6): the texts whose chips were put back. */
export const KEPT_DRAFT = "quick-add-kept";

export interface Typed {
  result: Result;
  /** A /name or +name whose list is on its way: Enter adds nothing. */
  pending: boolean;
  /** Notes in the web's words (design 8.5), and the zone's when uses_now and Intl refused it. */
  notes: string[];
  /** The refusal in the web's words, or null; "no-title" only after Enter (shown). */
  refusal: string | null;
  /** What the status says, once the chips have been still for STATUS_PAUSE ms. */
  status: string;
  keep(texts: readonly string[]): void;
}
export function useTyped(text: string, opts: { me: User; today: DateString; given: Given; enterPressed: boolean }): Typed;
export const STATUS_PAUSE = 1000;
```

`useTyped` reads the projects when `needs(...).projects`, the labels of `projectInEffect(...)` when `needs(...).labels` (`useProjects`, `useLabels`, with `enabled`), passes `null` while either is loading or failed, and tells pending from failed by the query's state; reads now with `nowFor(Date.now(), me.timezone, today)` and reparses each minute while `result.uses_now` (a `setTimeout` to the next minute, cleared on unmount); keeps the kept texts in state and in the draft, dropping `unused_kept` after each parse.

`Chips` renders design 8.1: a `<ul aria-label="Read from the title">` in the fixed order, each `<li>` holding the chip's visible text and, as its accessible text, design 8.1's words (a visually hidden span, the visible one `aria-hidden`), and a `<button>` named `Keep “<source text>” in the title`; a pending chip without ×; then the skip warning, the notes (`text-meta text-muted`), the refusal (`Message`, `role="alert"`), and a visually hidden `role="status"` with `status`.

`quick-add.tsx`: `given` from `choice` (due date, due time, project when chosen); `titleError` from `result.title`; `submit()` sends nothing while `pending` or a refusal holds (setting `enterPressed` so "no title" shows), and otherwise the body of design 5.16: `title: result.title`, `project_id: result.project`, `due_date`, `due_time`, `priority`, `rrule` from the result, `label_ids` the typed then `choice.labelIds` not already there; refused when `choice.labelIds` is not empty and `result.project` is not "More"'s project (design 8.4). The field's `aria-describedby` gains the chip list's id. `added()` also clears the kept texts and their draft.

- [ ] **Step 1: Write the failing tests** (MSW and the fake clock as the other quick-add tests use them; `screenUser()`, `fakeClockForScreens`; answer every held request before a test ends):

`chips.test.tsx`: for `Call dentist due tom 2pm p2 +health` (today 2026-12-04): the list "Read from the title" holds, in order, "Due tomorrow at 14:00", "Priority 2", "Label: health"; the buttons `Keep “due tom 2pm” in the title`, `Keep “p2” in the title`, `Keep “+health” in the title`; for `Fix sink /Home` "Project: Home"; for a repeat "Repeats every weekday"; nothing at all for `Buy milk`; a pending project shows `Looking up “/Home”` and no ×.

`use-typed.test.tsx`: the projects are not requested for `Buy milk`, and are for `x /Home`; the labels requested are the typed project's for `x /Home +plumbing`, and the default's for `x +errand`; × adds the text and the draft `quick-add-kept`; a kept text no longer used is dropped from both; with the clock (`vi.setSystemTime`) at 10:00:30 in the account's America/Chicago and today 2026-12-04, `Standup due 10am` shows today, and once the clock is advanced past 10:01 the parse runs again, with no keystroke, and shows tomorrow (`uses_now`); with the clock already on 2026-12-05 there and today still 2026-12-04 (the home not yet read again), `Standup due 11pm` shows 2026-12-05 (now is 1440); the browser's own zone (set the test's `TZ` to Asia/Tokyo) changes none of these; a zone `Intl` refuses gives the zone's note; the status is "" while typing `due t`, `due to`, and says "Read from the title: due tomorrow." 1,000 ms after `due tom` and not again until the chips change.

`quick-add-typed.test.tsx`: Enter on `Call dentist due tom 2pm p2 +health` (labels loaded) sends exactly `{"title":"Call dentist","project_id":<default>,"due_date":"2026-12-05","due_time":"14:00","priority":2,"label_ids":[<health>]}`; × on p2 then Enter sends `title: "Call dentist p2"` and no priority, and focus is on the next ×; Enter while the labels are loading sends nothing and the status asks to press Enter again; Enter on `Fix p1 p2` sends nothing and the alert reads `The title has two priorities, “p1” and “p2”. Keep one.`; Enter on `due tomorrow` sends nothing and shows `Add a title too: every word was read as a detail of the task.`; a due date chosen under "More" and `due fri` typed: the conflict's alert, nothing sent; a date under "More" and `due 9am` typed: sent with that date and 09:00; labels chosen under "More" and `/Home` typed: the labels' alert; an unknown `/Hoem`: sent with "/Hoem" in the title and the note shown before; a reload with the draft and the kept draft restores the put-back chip as put back; a server refusal of `priority` is shown under the chips; the phone sheet shows the same chips.

- [ ] **Step 2: Run** `cd web && npx vitest run src/features/quick-add`; expect failures.
- [ ] **Step 3: Implement** as above. Chips use the tokens (`bg-chip`, `text-fg`, `text-meta`), `LabelChip` for labels, the × at least 24 px (`min-h-11 min-w-11` on a phone) with `Button`'s focus ring. The chips sit under the field's row inline, and under the field in the sheet.
- [ ] **Step 4: Run** `make web-check`; expect PASS.
- [ ] **Step 5: Commit** `git commit -m "feat(web): quick add reads typed entry, with chips to put words back"`.

---

### Task 8: The browser flow

**Context.** Design 10 ("Browser flow"); `CLAUDE.md`'s rules for `internal/webtest` (roles and names, no sleeps, the database's today, no `t.Parallel`). The names it finds elements by go in `docs/web-accessible-names.md` in this commit.

**Files:**
- Create: `api/internal/webtest/typed_test.go`
- Modify: `docs/web-accessible-names.md` ("The home", quick add's chips)

- [ ] **Step 1: Write the flow.**

```go
// TestTypedEntry: quick add reads a typed line into chips; × keeps a
// marker's words in the title; Enter makes the task the chips showed; a
// line refused sends nothing (typed entry design 8 and 10).
func TestTypedEntry(t *testing.T) {
	h := New(t)
	h.Go("/")
	u := h.SignInThroughTheApp("typist")
	home := h.CreateProject(u, "Home")
	h.CreateLabel(u, home.ID, "plumbing")
	h.Go("/") // read the projects afresh
	h.WaitVisible(Field("Add a task"))

	h.Type(Field("Add a task"), "Fix sink due tom 2pm p2 /Home +plumbing")
	chips := Role("list", "Read from the title")
	h.WaitVisible(chips)
	h.WaitVisible(Button("Keep “p2” in the title"))
	h.WaitVisible(Button("Keep “/Home” in the title"))
	h.WaitVisible(Button("Keep “+plumbing” in the title"))
	h.Axe("quick add with chips")

	h.Click(Button("Keep “p2” in the title"))
	assert.Zero(t, h.Count(Button("Keep “p2” in the title")), "the chip is put back")
	h.Press("Enter")
	h.WaitText("Added “Fix sink p2”")

	task := h.Task(u, h.taskID(u, "Fix sink p2"))
	assert.Equal(t, home.ID, task.ProjectID)
	require.NotNil(t, task.DueDate)
	assert.Equal(t, addDays(t, h.Me(u).Today, 1), *task.DueDate, "tomorrow is the account's")
	require.NotNil(t, task.DueTime)
	assert.Equal(t, "14:00", task.DueTime.String())
	assert.Equal(t, 4, task.Priority, "p2 was put back")
	assert.Equal(t, []string{"plumbing"}, task.Labels)
	assert.Empty(t, h.Value(Field("Add a task")))

	h.Type(Field("Add a task"), "Fix sink p1 p2")
	h.Press("Enter")
	h.WaitText("The title has two priorities, “p1” and “p2”. Keep one.")
	assert.Equal(t, "Fix sink p1 p2", h.Value(Field("Add a task")), "nothing was sent")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}
```

`wire.Task.Labels` holds the labels' names. If `h.Click`'s name differs in the harness, use its own (`actions_test.go`).

`docs/web-accessible-names.md`, under "The home", after quick add's "More": the list "Read from the title", each chip's text (design 8.1's screen-reader words), each × `Keep “<text>” in the title`, the pending chip `Looking up “<text>”`, and that a refusal is an alert under the chips.

- [ ] **Step 2: Run** `make web-e2e`; expect PASS (about a minute once Docker's image is pulled).
- [ ] **Step 3: Commit** `git commit -m "test(web): the browser flow of typed entry"`.

---

### Task 9: Documentation

**Context.** Design 11.

- [ ] **Step 1: `README.md`.** In the CLI's section on adding tasks: the markers, with `gray add Call dentist due tom 2pm p2 +health`; the "read from the title" line; quoting for the shell (design 7.6) and `--literal`; `--due`'s and `--at`'s new forms. Every example runs (`TestReadmeExamplesWork`) and names only real commands and flags (`TestReadmeNamesOnlyRealCommandsAndFlags`). In the web app's section on quick add: the chips and ×.
- [ ] **Step 2: `CLAUDE.md`.** Commands: "after changing typed entry's grammar (`internal/cli/typed`, or the forms of `internal/cli/dates` it reads), `make typed-cases`, which rewrites the web app's fixture and fold table". "Command-line client": "Typed task entry is `internal/cli/typed`, pure (`TestTypedReadsNoClock`), the grammar of `docs/superpowers/specs/2026-12-04-typed-entry-design.md` section 5; `gray add` reads its joined arguments through it unless `--literal`." "Web app": "Typed entry is a port of the CLI's (`web/src/lib/typed`), held to `typed-cases.gen.json` row by row, its names folded by `fold.gen.ts`; both are written by `TestWebTypedCases` (`make typed-cases`) and never edited. Change the two together, then regenerate." Traps: "**A new marker or form is three changes:** the Go, the TypeScript and the cases, then `make typed-cases`; a row in the cases that the rules do not give is a defect in one of them."
- [ ] **Step 3: The designs.** The CLI design's section 14: an entry, 2026-12-04, typed entry (this design), `--due` and `--at` taking its forms, `--literal`. The web design's section 16: an entry for quick add's chips; its non-goal "Natural-language entry" gains "(typed markers are not natural language: see the typed entry design)". This design's section 14: every change made while building, with its reason.
- [ ] **Step 4: Help text.** Read `gray add --help` and `gray add --due` errors in full once; they say what design 7.6 and 7.7 say.
- [ ] **Step 5: Run** `cd api && go test -count=1 ./internal/cli/... ./internal/clitest/`; expect PASS.
- [ ] **Step 6: Commit** `git commit -m "docs: typed task entry in README, CLAUDE.md and the designs"`.

---

### Task 10: Full verification

- [ ] **Step 1: #33.** If Task 0 found #33 not merged, rebase on a `main` that holds it now, switch `TestPlusDigitsAndAUnitIsAlwaysADate` to `dates.IsShortcutBody`, and run Task 2's tests.
- [ ] **Step 2: Go.** From `api/`:

```sh
gofmt -l .
go vet ./...
go test -count=1 ./...
go test -race -count=1 ./...
go test -count=1 -run '^$' -fuzz '^FuzzParse$' -fuzztime 30s ./internal/filter/
go test -count=1 -run '^$' -fuzz '^FuzzTyped$' -fuzztime 60s ./internal/cli/typed/
```

- [ ] **Step 3: Make.** From the root: `make types-check`, `make cli-check`, `make cli-test`, `make repeat-cases-check`, `make typed-cases-check`, `make web-check`, `make web-e2e`.
- [ ] **Step 4: By hand.** `make cli`, then against a local server (README's "Running it locally"): `bin/gray add Call dentist due tom 2pm p2 +health` (after `bin/gray label add health`), `bin/gray add 'Read "due tomorrow" essay'`, `bin/gray add Fix p1 -p 2`, `bin/gray add Fix sink /Hoem`; and in the web app at desktop and phone widths: type the same lines, check the chips, ×, a refusal, VoiceOver's reading of the chips and the status once per pause.
- [ ] **Step 5: The cases.** Read the cases file once more against the fixture's `cases` group: every row is there, with the result the cases say.
- [ ] **Step 6: Report.** No commit unless a step changed something; then `git commit -m "chore: typed entry's final checks"`.

---

## Plan's calls

1. **Two pull requests if the web app is late** (merge order), so the CLI's half need not wait.
2. **`builtThrough`** stages one cases table across Tasks 1 to 3, so every task is test-first against the cases themselves.
3. **The plan's own rows (`w.N`)** pin what the cases do not: kept texts used left to right (w.7), refusal precedence between kinds (w.29, w.30), equal projects twice (w.24), and the edges of each form.
4. **`Part.Preset`** is Go only, for `dates.EveryRecurs`; the fixture has no member for it.
5. **`TestTypedKeyIsFoldKey`** in `internal/cli`, not in `typed`, since `typed` cannot import `cli`.
6. **Curly quotes written as escapes in Go** (Global Constraints).
7. **`nowFor` takes the clock as a parameter,** so its tests need no fake timers; `use-typed` passes `Date.now()`.
8. **The fold table as a `Map` literal in a `.gen.ts`**, not JSON: the app imports it at run time, and a generated TypeScript file is how `types.gen.ts` is shipped.
9. **`STATUS_PAUSE` is 1,000 ms,** within the design's 750 to 1,500.

## Requirements coverage

| Design | Where |
|---|---|
| Q1 (5.4 and landing days), 5.11 | Task 2 (`TestImplied`, 5.4's row); Task 6 (fixture) |
| Q2 (the shell), 7.6 | Task 4 (quoted-for-gray row, help, examples); Task 9 (README) |
| Q3 (title spacing), 5.9 | Task 1 (`title`, w.3, 8.31, properties) |
| Q4 (years), Q5 (time first, `due at`), Q6 (time after `+3w`), Q7 (`yesterday`) | Task 2 (`TestParse`, `TestDateWords`, rows 8.6 to 8.11) |
| Q8 (shaped but invalid), 5.13's date, time and period notes | Task 2 (rows 8.12 to 8.16, w.14, w.17); Task 4 (notes' goldens) |
| Q9 (`--at`), 7.7 | Task 2 (`TestAt`, help, goldens) |
| Q10 (quote characters), 5.1, 5.2 | Task 1 (`TestSplit`, 8.35); Task 3 (8.20, 8.21); Task 5 (`words` group) |
| Q11 (typed and "More"), 8.4 | Task 3 (rows 9.x); Task 7 |
| Q12 (punctuation) | Task 2 (8.32) |
| Q13 (folding), 5.8 | Task 3 (`TestKey`, `TestTypedKeyIsFoldKey`); Task 5 (`fold.gen.ts`, `names` group); Task 6 |
| Q14 (`--every` alone) | Unchanged by design; Task 4 keeps the existing rows passing |
| Q15 (pending lookups), 8.3 | Task 3 (w.21, w.22); Task 7 |
| Q16 (kept texts in drafts), 8.6 | Task 7 |
| Q17 (the "read" line), 7.4 | Task 4 |
| Q18 (notes for paths), 4.10 | Task 3 (4.10's row) |
| Q19 (merge order) | Task 0; Task 10 step 1 |
| 3 (every settled decision) | A: Tasks 1 and 3; B: Task 2; C: Task 1; D: Task 2 (8.1 to 8.5); E: Task 2; `due fri`: Task 2 (1.4); today: Tasks 4 and 6; `every` takes a period: Task 2; unknown names: Task 3; quotes for names: Tasks 1 and 3; ignoring case and ambiguity: Task 3; quoted text never read: Task 1; on by default, creation only: Tasks 4 and 7; chips and ×: Task 7; `--literal` and flag conflicts: Task 4; Go and TypeScript, one fixture: Tasks 5 and 6; `+3d` always a date: Tasks 2 and 10 |
| 4 (approaches) | Architecture above |
| 5.3 (markers), 5.7 (priority), 5.10 (order) | Task 1 (dispatch, properties) |
| 5.4, 5.5, 5.6 | Task 2 |
| 5.12 (duplicates, conflicts, refusals) | Tasks 1 (duplicates, no title), 3 (conflicts, needs a date, precedence) |
| 5.14 (kept texts) | Task 1 (w.6, w.7, 10.5); Task 2 (10.1 to 10.3); Task 3 (10.4); Task 7 |
| 5.15 (the result) | Tasks 1 to 3 (Go); Task 5 (fixture); Task 6 (TypeScript) |
| 5.16 (the create request) | Task 4 (CLI bodies); Task 7 (web body) |
| 6 (today and now) | Task 4 (`nowIn`, the Tokyo row); Task 6 (`nowFor`); Task 7 (the minute) |
| 7.1 to 7.5 | Task 4 |
| 8.1 to 8.6 | Task 7; Task 8 |
| 9 (fixture) | Task 5 |
| 10 (tests) | Tasks 1 to 8; Task 10 |
| 11 (documentation) | Task 8 (accessible names); Task 9 |
| 12 (known limits) | Task 9 (README says the ones a user meets: bare dates, the shell, false matches) |

## Open questions

None that block building. The owner's review of the design's Q1 to Q19 may change rows; each recommendation's rows are named in the cases' section 8, so a rejected one is a change to those rows, the Go, the TypeScript and the fixture, in that order.
