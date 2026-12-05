package deploytest

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/moby/patternmatcher"
	"github.com/moby/patternmatcher/ignorefile"
)

// The web app reaches the image and CI (web design 10): the Dockerfile
// builds it in a Node stage of its own and copies only its output into the
// runtime image, which serves it from WEB_DIST; .dockerignore sends that
// build what it reads and nothing else of web/; and the Web job runs what
// make web-check runs. These read files only and need no kustomize.

// dockerInstruction is one instruction of the Dockerfile: its keyword in
// upper case, its arguments with continuation lines joined and runs of
// spaces made one, and the comment lines just above it, joined by spaces.
type dockerInstruction struct {
	keyword, args, comment string
}

// dockerStage is one stage of the Dockerfile: its FROM's image and name
// (empty when it has none), the comment above the FROM, and the
// instructions after it.
type dockerStage struct {
	image, name, comment string
	body                 []dockerInstruction
}

// readDockerfile reads the Dockerfile's stages, in order.
func readDockerfile(t *testing.T) []dockerStage {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot(t), "Dockerfile"))
	if err != nil {
		t.Fatalf("deploytest: %v", err)
	}
	var instructions []dockerInstruction
	var comment []string
	lines := strings.Split(string(data), "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		switch {
		case line == "":
			comment = nil
		case strings.HasPrefix(line, "#"):
			comment = append(comment, strings.TrimSpace(strings.TrimPrefix(line, "#")))
		default:
			for strings.HasSuffix(line, `\`) && i+1 < len(lines) {
				i++
				line = strings.TrimSuffix(line, `\`) + " " + strings.TrimSpace(lines[i])
			}
			keyword, args, _ := strings.Cut(line, " ")
			instructions = append(instructions, dockerInstruction{
				keyword: strings.ToUpper(keyword),
				args:    strings.Join(strings.Fields(args), " "),
				comment: strings.Join(comment, " "),
			})
			comment = nil
		}
	}
	var stages []dockerStage
	for _, in := range instructions {
		if in.keyword != "FROM" {
			if len(stages) == 0 {
				t.Fatalf("deploytest: Dockerfile: %s %s comes before any FROM", in.keyword, in.args)
			}
			stages[len(stages)-1].body = append(stages[len(stages)-1].body, in)
			continue
		}
		f := strings.Fields(in.args)
		s := dockerStage{image: f[0], comment: in.comment}
		switch {
		case len(f) == 3 && strings.EqualFold(f[1], "AS"):
			s.name = f[2]
		case len(f) != 1:
			t.Fatalf("deploytest: Dockerfile: FROM %s is neither an image nor an image AS a name", in.args)
		}
		stages = append(stages, s)
	}
	return stages
}

// args returns the arguments of each of s's instructions with keyword.
func (s dockerStage) args(keyword string) []string {
	var out []string
	for _, in := range s.body {
		if in.keyword == keyword {
			out = append(out, in.args)
		}
	}
	return out
}

// nodeVersion parses a Node release, "24.23.0" or "v24.23.0".
func nodeVersion(t *testing.T, s string) [3]int {
	t.Helper()
	m := regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)$`).FindStringSubmatch(s)
	if m == nil {
		t.Fatalf("deploytest: %q is not a Node release, major.minor.patch", s)
	}
	var v [3]int
	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1])
	}
	return v
}

func TestTheImageBuildsTheWebApp(t *testing.T) {
	stages := readDockerfile(t)
	var names []string
	for _, s := range stages {
		names = append(names, s.name)
	}
	if !slices.Equal(names, []string{"web", "build", ""}) {
		t.Fatalf("Dockerfile: the stages are %q, want web (Node), build (Go) and the runtime, unnamed", names)
	}
	web, build, runtime := stages[0], stages[1], stages[2]

	// Every image pinned by the digest of its tag, and the comment above
	// it names the tag and the command that resolved it.
	for _, s := range stages {
		if !pinnedImage.MatchString(s.image) {
			t.Errorf("Dockerfile: FROM %s is not pinned by a sha256 digest", s.image)
			continue
		}
		tag, _, _ := strings.Cut(s.image, "@")
		if want := "docker buildx imagetools inspect " + tag; !strings.Contains(s.comment, want) {
			t.Errorf("Dockerfile: the comment above FROM %s does not name `%s`", tag, want)
		}
	}

	// The web stage: Debian's Node, the release web/.nvmrc names or a
	// later one of its major, so the image builds with what CI tests.
	tag, _, _ := strings.Cut(web.image, "@")
	m := regexp.MustCompile(`^node:(\d+\.\d+\.\d+)-trixie-slim$`).FindStringSubmatch(tag)
	if m == nil {
		t.Fatalf("Dockerfile: the web stage is FROM %s, want node:<major>.<minor>.<patch>-trixie-slim", tag)
	}
	nvmrc, err := os.ReadFile(filepath.Join(repoRoot(t), "web", ".nvmrc"))
	if err != nil {
		t.Fatalf("deploytest: %v", err)
	}
	have, want := nodeVersion(t, m[1]), nodeVersion(t, strings.TrimSpace(string(nvmrc)))
	if have[0] != want[0] || slices.Compare(have[:], want[:]) < 0 {
		t.Errorf("Dockerfile: the web stage's Node is %s, want %s (web/.nvmrc) or a later %d.x", m[1], strings.TrimSpace(string(nvmrc)), want[0])
	}

	// It installs exactly the lockfile's packages and runs none of their
	// scripts, then builds.
	lockfile, install, vite := -1, -1, -1
	for i, in := range web.body {
		switch {
		case in.keyword == "COPY" && strings.Contains(in.args, "web/package-lock.json") && lockfile < 0:
			lockfile = i
		case in.keyword == "RUN" && strings.HasPrefix(in.args, "npm ci ") && strings.Contains(in.args, " --ignore-scripts"):
			install = i
		case in.keyword == "RUN" && strings.Contains(in.args, "vite build"):
			vite = i
		}
		if in.keyword == "RUN" && regexp.MustCompile(`\bnpm (install|i|add|update)\b`).MatchString(in.args) {
			t.Errorf("Dockerfile: the web stage runs %q; only npm ci installs, from the lockfile", in.args)
		}
	}
	if lockfile < 0 || install < lockfile || vite < install {
		t.Errorf("Dockerfile: the web stage must copy web/package-lock.json, then RUN npm ci --ignore-scripts, then vite build "+
			"(at %d, %d and %d of its instructions)", lockfile, install, vite)
	}

	// Nothing of the web stage reaches the image but its output, which the
	// server's own user can read and serve from WEB_DIST.
	for _, c := range build.args("COPY") {
		if strings.Contains(c, "--from=") {
			t.Errorf("Dockerfile: the Go stage copies %q from another stage", c)
		}
	}
	// Each copied with --link, so that the web app's layer is cached by its
	// files alone, not remade under every new binary.
	if got := runtime.args("COPY"); !slices.Equal(got, []string{
		"--link --from=build /out/gray-server /app/gray-server",
		"--link --from=web /src/web/dist /app/web",
	}) {
		t.Errorf("Dockerfile: the runtime stage copies %q, want the server's binary and web/dist alone, each --link", got)
	}
	if got := runtime.args("ENV"); !slices.Equal(got, []string{"WEB_DIST=/app/web"}) {
		t.Errorf("Dockerfile: the runtime stage's ENV is %q, want WEB_DIST=/app/web", got)
	}
	if got := runtime.args("RUN"); len(got) > 0 {
		t.Errorf("Dockerfile: the runtime stage runs %q; it has no shell", got)
	}
}

// The build context is an allow-list: what the Go and web stages read. For
// the web stage that is all of web/, tests included, since Tailwind reads
// every file there for class names, and the image's build must make what
// the Web job's made and tested. Never its installed packages or an earlier
// build, nor a secret-shaped file (an .npmrc, which can hold a registry
// token, an .env, a key), nor the rest of the repository. Each path is
// matched as BuildKit matches it.
func TestTheBuildContextIsWhatTheImageReads(t *testing.T) {
	f, err := os.Open(filepath.Join(repoRoot(t), ".dockerignore"))
	if err != nil {
		t.Fatalf("deploytest: %v", err)
	}
	defer func() { _ = f.Close() }()
	patterns, err := ignorefile.ReadAll(f)
	if err != nil {
		t.Fatalf("deploytest: .dockerignore: %v", err)
	}
	if len(patterns) == 0 || patterns[0] != "*" {
		t.Fatalf(".dockerignore must start by ignoring everything (*), then name what is sent; it starts %q", patterns)
	}
	pm, err := patternmatcher.New(patterns)
	if err != nil {
		t.Fatalf("deploytest: .dockerignore: %v", err)
	}
	sent := func(p string) bool {
		t.Helper()
		ignored, err := pm.MatchesOrParentMatches(p)
		if err != nil {
			t.Fatalf("deploytest: .dockerignore against %s: %v", p, err)
		}
		return !ignored
	}

	for _, p := range []string{
		"api/go.mod", "api/go.sum", "api/cmd/gray-server/deps.txt", "api/cmd/gray-server/main.go",
		"api/migrations/0001_init.up.sql",
		"web/package.json", "web/package-lock.json", "web/index.html", "web/vite.config.ts", "web/tsconfig.json",
		"web/src/main.tsx", "web/src/index.css", "web/src/features/home/home.tsx", "web/src/api/types.gen.ts",
		"web/public/theme.js", "web/public/manifest.webmanifest", "web/public/icons/icon-192.png",
		// What Tailwind reads beside the app's own source.
		"web/src/lib/repeat.test.ts", "web/src/app.test.tsx", "web/src/test/setup.ts",
		"web/src/lib/repeat-cases.gen.json", "web/scripts/dist.test.ts", "web/README.md", "web/CLAUDE.md",
	} {
		if !sent(p) {
			t.Errorf(".dockerignore leaves out %s, which the image's build reads", p)
		}
	}
	for _, p := range []string{
		// Installed packages, builds and test output.
		"web/node_modules/vite/package.json", "web/node_modules/.bin/vite", "web/src/node_modules/x/index.js",
		"web/dist/index.html", "web/dist/assets/index-abc123.js", "web/coverage/index.html",
		"web/tsconfig.tsbuildinfo", "node_modules/x/package.json", "bin/gray",
		"api/internal/api/webapp_test.go", "api/internal/api/testdata/x.json",
		// Secret-shaped files, wherever they are.
		"web/.npmrc", "web/src/.npmrc", "web/.env", "web/.env.local", "web/src/.env", "web/key.pem",
		"api/.env", "web/src/.DS_Store",
		// The rest of the repository.
		".git/config", ".env", ".npmrc", "README.md", "CLAUDE.md", "k8s/base/deployment.yaml", "docs/x.md",
		"scripts/smoke-image.sh", ".github/workflows/pr-checks.yml", "k8s/CLAUDE.md",
		// The Go module's rules, which nothing in the build reads.
		"api/CLAUDE.md",
	} {
		if sent(p) {
			t.Errorf(".dockerignore sends %s, which the image's build does not read", p)
		}
	}
}

// webCheck is the Makefile's web-check recipe, its commands in order,
// without the cd web they run after.
func webCheck(t *testing.T) []string {
	t.Helper()
	makefile, err := os.ReadFile(filepath.Join(repoRoot(t), "Makefile"))
	if err != nil {
		t.Fatalf("deploytest: %v", err)
	}
	m := regexp.MustCompile(`(?m)^web-check:\n\t(.+)$`).FindSubmatch(makefile)
	if m == nil {
		t.Fatal("deploytest: the Makefile has no one-line web-check recipe")
	}
	cmds := strings.Split(string(m[1]), " && ")
	if cmds[0] != "cd web" {
		t.Fatalf("deploytest: web-check does not start with cd web: %q", m[1])
	}
	return cmds[1:]
}

// goSetup is the repository's action that installs Go and restores the Go
// jobs' cache, saving nothing.
const goSetup = "./.github/actions/go-setup"

// TestCIChecksTheWebApp: two jobs, at once. The web checks install the
// lockfile's packages and run what make web-check runs, in its order, and
// nothing else; the end-to-end job installs and builds the app as they do,
// runs none of their other commands, and then runs the suite as make
// web-e2e does. The Web job, the check that stands for both, is
// TestCIGates'.
func TestCIChecksTheWebApp(t *testing.T) {
	wf := readWorkflow(t)
	checks, ok := wf.Jobs["web-checks"]
	if !ok || checks.Name != "Web checks" {
		t.Fatal("pr-checks.yml has no job web-checks named Web checks")
	}
	e2e, ok := wf.Jobs["web-e2e"]
	if !ok || e2e.Name != "Web end to end" {
		t.Fatal("pr-checks.yml has no job web-e2e named Web end to end")
	}

	// Each checked out without keeping the token, then Node as web/.nvmrc
	// says, each action pinned to a commit, or the repository's own; and
	// each bounded by a timeout.
	pinnedAction := regexp.MustCompile(`^[\w.-]+/[\w./-]+@[0-9a-f]{40}$`)
	actionsOf := map[string][]string{}
	for _, job := range []ciJob{checks, e2e} {
		if job.Timeout <= 0 {
			t.Errorf("the %s job has no timeout-minutes", job.Name)
		}
		for _, s := range job.Steps {
			if s.Uses == "" {
				continue
			}
			if s.Uses != goSetup && !pinnedAction.MatchString(s.Uses) {
				t.Errorf("the %s job uses %s, not pinned to a full commit SHA", job.Name, s.Uses)
			}
			action, _, _ := strings.Cut(s.Uses, "@")
			actionsOf[job.Name] = append(actionsOf[job.Name], action)
			switch action {
			case "actions/checkout":
				if s.With["persist-credentials"] != false {
					t.Errorf("the %s job's checkout keeps the token (persist-credentials is %v)", job.Name, s.With["persist-credentials"])
				}
			case "actions/setup-node":
				if s.With["node-version-file"] != "web/.nvmrc" {
					t.Errorf("the %s job's Node is %v, want node-version-file: web/.nvmrc", job.Name, s.With["node-version-file"])
				}
			}
		}
		if a := actionsOf[job.Name]; len(a) < 2 || a[0] != "actions/checkout" || a[1] != "actions/setup-node" {
			t.Errorf("the %s job's actions are %q, want actions/checkout then actions/setup-node first", job.Name, a)
		}
	}

	// The web checks, in web/: the lockfile's packages with no install
	// script, then what make web-check runs, in its order, and nothing else.
	const install, build = "npm ci --ignore-scripts", "npm run build"
	check := webCheck(t)
	if !slices.Contains(check, build) {
		t.Fatalf("deploytest: make web-check runs no %s: %q", build, check)
	}
	if got, want := checks.runs(), append([]string{install}, check...); !slices.Equal(got, want) {
		t.Errorf("the Web checks job runs %q, want exactly %q", got, want)
	}
	for _, s := range checks.Steps {
		if s.Run != "" && s.WorkingDirectory != "web" {
			t.Errorf("the Web checks job runs %q in %q, not web", s.Run, s.WorkingDirectory)
		}
	}
	if got := actionsOf[checks.Name]; len(got) != 2 {
		t.Errorf("the Web checks job uses %q, want actions/checkout and actions/setup-node alone", got)
	}

	// The end-to-end job: the same install, and the build, first, in web/,
	// and none of make web-check's other commands, which are the web
	// checks'.
	runs := e2e.runs()
	if len(runs) < 2 || runs[0] != install || runs[1] != build {
		t.Errorf("the Web end to end job runs %q, want it to start with %q and %q", runs, install, build)
	}
	for _, c := range check {
		if c != build && slices.Contains(runs, c) {
			t.Errorf("the Web end to end job runs %q, which is the Web checks job's", c)
		}
	}

	// Then the suite: Go with the Go jobs' cache, restored and never saved
	// (go-setup saves nothing), and every module, before the suite's
	// dependency guard lists them with GOPROXY=off; the pinned browser,
	// fetched and checked by make e2e-browser, its archive cached (the
	// script checks a cached one against the pin again); the suite, which
	// may not skip; and, when something failed, its screenshots kept.
	at := map[string]int{}
	found := func(what string, i int) {
		if _, twice := at[what]; twice {
			t.Errorf("the Web end to end job has two steps for %s", what)
		}
		at[what] = i
	}
	for i, s := range e2e.Steps {
		action, _, _ := strings.Cut(s.Uses, "@")
		run := strings.TrimSpace(s.Run)
		switch {
		case run == install || run == build:
			found(run, i)
			if s.WorkingDirectory != "web" {
				t.Errorf("the Web end to end job runs %q in %q, not web", run, s.WorkingDirectory)
			}
		case s.Uses == goSetup:
			found("Go", i)
		case action == "actions/setup-go" || action == "actions/cache/save":
			t.Errorf("the Web end to end job uses %s: its Go and the Go jobs' cache come from %s, which saves nothing", action, goSetup)
		case action == "actions/cache":
			found("the browser's cache", i)
			if s.With["path"] != "bin/chrome-archives" {
				t.Errorf("the Web end to end job caches %v, want bin/chrome-archives", s.With["path"])
			}
		case run == "make e2e-browser":
			found("make e2e-browser", i)
		case run == "go mod download":
			found("go mod download", i)
			if s.WorkingDirectory != "api" {
				t.Errorf("the Web end to end job downloads modules in %q, not api", s.WorkingDirectory)
			}
		case strings.Contains(s.Run, "./internal/webtest/"):
			found("the suite", i)
			if s.WorkingDirectory != "api" {
				t.Errorf("the Web end to end job runs the suite in %q, not api", s.WorkingDirectory)
			}
			if !strings.Contains(s.Run, "go test -count=1 ") {
				t.Errorf("the Web end to end job's suite is not go test -count=1: %q", s.Run)
			}
			for _, v := range []string{"GRAY_REQUIRE_DOCKER", "GRAY_REQUIRE_BROWSER"} {
				if s.Env[v] != "1" {
					t.Errorf("the Web end to end job's suite runs with %s=%q, want 1, so that it cannot skip", v, s.Env[v])
				}
			}
			if s.Env["GRAY_WEB_DIST"] == "" || s.Env["GRAY_WEBTEST_ARTIFACTS"] == "" {
				t.Errorf("the Web end to end job's suite names no GRAY_WEB_DIST or GRAY_WEBTEST_ARTIFACTS: %v", s.Env)
			}
			m := regexp.MustCompile(`-timeout (\d+)m`).FindStringSubmatch(s.Run)
			if m == nil {
				t.Errorf("the Web end to end job's suite has no -timeout in minutes: %q", s.Run)
			} else if n, _ := strconv.Atoi(m[1]); e2e.Timeout <= n {
				t.Errorf("the Web end to end job's %d minutes leave nothing beyond the suite's own %d", e2e.Timeout, n)
			}
		case action == "actions/upload-artifact":
			found("the screenshots' upload", i)
			if s.If != "failure()" {
				t.Errorf("the Web end to end job uploads its screenshots if %q, want failure()", s.If)
			}
		}
	}
	for _, pair := range [][2]string{
		{install, build}, {build, "the suite"},
		{"Go", "go mod download"}, {"go mod download", "the suite"},
		{"the browser's cache", "make e2e-browser"}, {"make e2e-browser", "the suite"},
		{"the suite", "the screenshots' upload"},
	} {
		first, ok1 := at[pair[0]]
		then, ok2 := at[pair[1]]
		switch {
		case !ok1:
			t.Errorf("the Web end to end job has no step for %s", pair[0])
		case !ok2:
			t.Errorf("the Web end to end job has no step for %s", pair[1])
		case then <= first:
			t.Errorf("the Web end to end job runs %s before %s", pair[1], pair[0])
		}
	}

	// Every action's pin says which release it is, as the repository's
	// rule asks.
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), ".github", "workflows", "pr-checks.yml"))
	if err != nil {
		t.Fatalf("deploytest: %v", err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.Contains(line, "uses:") && strings.Contains(line, "@") && !regexp.MustCompile(`@[0-9a-f]{40} # v\d`).MatchString(line) {
			t.Errorf("pr-checks.yml: %q has no \"# v<version>\" after its SHA", strings.TrimSpace(line))
		}
	}
}
