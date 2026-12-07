package deploytest

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// CI runs the Go module's tests in shards (.github/workflows/pr-checks.yml,
// the go-test job): each a job of its own, running some packages' tests,
// plain or under the race detector, beside the others. A package left out
// of every shard would never run, silently, and one in two would run twice;
// and the Go check, the one the main ruleset requires, must pass only when
// every Go job passed, as the Web check must when every web job did. These
// read files and run go list and the gates' script; they need no kustomize.

// ciShard is one entry of a sharded job's matrix: the go-test job's, which
// names packages, or the web-e2e job's, which names the browser suite's
// tests. Either names what it runs, or, as the rest, what it leaves out.
type ciShard struct {
	Name     string `yaml:"name"`
	Race     bool   `yaml:"race"`
	Packages string `yaml:"packages"`
	Tests    string `yaml:"tests"`
	Except   string `yaml:"except"`
}

// ciJob is the part of a workflow's job these tests read.
type ciJob struct {
	Name     string   `yaml:"name"`
	Needs    []string `yaml:"needs"`
	If       string   `yaml:"if"`
	Timeout  int      `yaml:"timeout-minutes"`
	Strategy struct {
		FailFast *bool `yaml:"fail-fast"`
		Matrix   struct {
			Include []ciShard `yaml:"include"`
		} `yaml:"matrix"`
	} `yaml:"strategy"`
	Env   map[string]string `yaml:"env"`
	Steps []struct {
		Name             string            `yaml:"name"`
		ID               string            `yaml:"id"`
		If               string            `yaml:"if"`
		Uses             string            `yaml:"uses"`
		With             map[string]any    `yaml:"with"`
		Shell            string            `yaml:"shell"`
		Run              string            `yaml:"run"`
		WorkingDirectory string            `yaml:"working-directory"`
		Env              map[string]string `yaml:"env"`
	} `yaml:"steps"`
}

// runs is each of job's run steps' script, trimmed, in order.
func (job ciJob) runs() []string {
	var out []string
	for _, s := range job.Steps {
		if s.Run != "" {
			out = append(out, strings.TrimSpace(s.Run))
		}
	}
	return out
}

// ciWorkflow is the part of pr-checks.yml these tests read.
type ciWorkflow struct {
	Concurrency struct {
		Group            string `yaml:"group"`
		CancelInProgress string `yaml:"cancel-in-progress"`
	} `yaml:"concurrency"`
	Jobs map[string]ciJob `yaml:"jobs"`
}

func readWorkflow(t *testing.T) ciWorkflow {
	t.Helper()
	path := filepath.Join(repoRoot(t), ".github", "workflows", "pr-checks.yml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("deploytest: %v", err)
	}
	var wf ciWorkflow
	if err := yaml.Unmarshal(raw, &wf); err != nil {
		t.Fatalf("deploytest: %s: %v", path, err)
	}
	return wf
}

// goList runs go list in the module, for the runner CI tests on, with args,
// and returns the lines it prints. It never downloads a module.
func goList(t *testing.T, args ...string) []string {
	t.Helper()
	cmd := exec.Command("go", append([]string{"list"}, args...)...)
	cmd.Dir = filepath.Join(repoRoot(t), "api")
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=1", "GOFLAGS=-mod=readonly", "GOPROXY=off")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("deploytest: go list %s: %v\n%s\nA module missing from the cache: run `go mod download` in api/.",
			strings.Join(args, " "), err, stderr.String())
	}
	return strings.Fields(stdout.String())
}

// TestCIRunsEveryPackageOnce: in each run, plain and under the race
// detector, each package go list ./... finds runs in exactly one shard. A
// shard names its packages, each one that exists and by its path from the
// module's root, or, as its run's one rest, the packages it leaves to the
// run's other shards, and runs every other.
func TestCIRunsEveryPackageOnce(t *testing.T) {
	wf := readWorkflow(t)
	job, ok := wf.Jobs["go-test"]
	if !ok {
		t.Fatal("pr-checks.yml has no go-test job")
	}
	shards := job.Strategy.Matrix.Include
	if len(shards) == 0 {
		t.Fatal("the go-test job's matrix has no include list of shards")
	}
	if job.Strategy.FailFast == nil || *job.Strategy.FailFast {
		t.Error("the go-test job's matrix is not fail-fast: false; a failing shard would cancel the others, hiding their failures")
	}

	module := goList(t, "-m")
	if len(module) != 1 {
		t.Fatalf("deploytest: go list -m printed %q, want the module's path", module)
	}
	names := map[string]bool{}
	for _, run := range []struct {
		name  string
		flags []string
		race  bool
	}{{"plain", nil, false}, {"race", []string{"-race"}, true}} {
		t.Run(run.name, func(t *testing.T) {
			// Every package of the run, by its path from the module's
			// root, as the workflow names them.
			var all []string
			for _, p := range goList(t, append(run.flags, "./...")...) {
				rel, ok := strings.CutPrefix(p, module[0]+"/")
				if !ok {
					t.Fatalf("deploytest: go list ./... printed %s, outside the module %s", p, module[0])
				}
				all = append(all, "./"+rel)
			}
			if len(all) < 10 {
				t.Fatalf("deploytest: go list ./... found only %q", all)
			}

			runsIn := map[string][]string{} // package -> the shards that run it
			var rests []ciShard
			var except []string
			for _, s := range shards {
				if s.Race != run.race {
					continue
				}
				if s.Name == "" || names[s.Name] {
					t.Errorf("a shard has no name, or one another shard has: %q", s.Name)
				}
				names[s.Name] = true
				listed, left := strings.Fields(s.Packages), strings.Fields(s.Except)
				switch {
				case len(listed) > 0 && len(left) == 0:
					for _, p := range listed {
						if !slices.Contains(all, p) {
							t.Errorf("shard %q names %s, which is not a package go list ./... finds; name each package by its path, ./internal/x, with no pattern", s.Name, p)
						}
						runsIn[p] = append(runsIn[p], s.Name)
					}
				case len(listed) == 0 && len(left) > 0:
					rests = append(rests, s)
					for _, p := range left {
						if !slices.Contains(all, p) {
							t.Errorf("shard %q leaves out %s, which is not a package go list ./... finds", s.Name, p)
						}
					}
					except = append(except, left...)
				default:
					t.Errorf("shard %q must have either packages or except, not both or neither", s.Name)
				}
			}
			if len(rests) != 1 {
				t.Fatalf("the %s run has %d shards that run the rest (except), want exactly one", run.name, len(rests))
			}
			for _, p := range all {
				if !slices.Contains(except, p) {
					runsIn[p] = append(runsIn[p], rests[0].Name)
				}
			}
			for _, p := range all {
				switch n := len(runsIn[p]); {
				case n == 0:
					t.Errorf("%s runs in no shard of the %s run: the rest leaves it out, and no other shard names it", p, run.name)
				case n > 1:
					t.Errorf("%s runs in %d shards of the %s run, %q; want exactly one", p, n, run.name, runsIn[p])
				}
			}
		})
	}
}

// TestCIGoJobs: the Go checks run once, and the shards run go test as the
// rulebook says, with the per-package timeouts api/CLAUDE.md describes
// ("Commands"). TestCIGates holds the Go job, the required check.
func TestCIGoJobs(t *testing.T) {
	wf := readWorkflow(t)
	containing := func(job ciJob, part string) int {
		n := 0
		for _, r := range job.runs() {
			if strings.Contains(r, part) {
				n++
			}
		}
		return n
	}

	// The checks that run once: formatting, vet, the generated types and
	// the fuzzers, in the Go checks job and in no shard.
	checks, test := wf.Jobs["go-checks"], wf.Jobs["go-test"]
	if checks.Name != "Go checks" {
		t.Fatalf("pr-checks.yml has no job go-checks named Go checks")
	}
	for _, c := range []string{
		"gofmt -l .",
		"go vet ./...",
		"make types-check",
		"go test -count=1 -run '^$' -fuzz '^FuzzParse$' -fuzztime 30s ./internal/filter/",
		"go test -count=1 -run '^$' -fuzz '^FuzzRepeatRule$' -fuzztime 30s ./internal/rules/",
	} {
		if containing(checks, c) != 1 {
			t.Errorf("the Go checks job runs %q %d times, want once", c, containing(checks, c))
		}
		if containing(test, c) != 0 {
			t.Errorf("the Go tests' shards run %q; it runs once, in the Go checks job", c)
		}
	}

	// The shards: each package's tests bounded by a -timeout, plain or
	// under the race detector as the shard's run says, where Docker and
	// kustomize must be found, after kustomize is installed.
	if !strings.HasPrefix(test.Name, "Go tests (") {
		t.Fatalf("pr-checks.yml's go-test job is named %q, want Go tests (<shard>)", test.Name)
	}
	kustomizeAt, packagesAt := -1, -1
	tests := map[string]string{} // the step's if -> its go test command
	for i, s := range test.Steps {
		switch {
		case strings.Contains(s.Run, `"$RUNNER_TEMP/bin/kustomize" version`):
			kustomizeAt = i
		case strings.Contains(s.Run, `> "$RUNNER_TEMP/packages"`):
			packagesAt = i
		case strings.Contains(s.Run, "go test"):
			if kustomizeAt < 0 || packagesAt < 0 || packagesAt > i {
				t.Errorf("the Go tests run %q before installing kustomize and listing the shard's packages", s.Name)
			}
			for _, v := range []string{"GRAY_REQUIRE_DOCKER", requireKustomizeEnv} {
				if s.Env[v] != "1" {
					t.Errorf("the Go tests' step %q runs with %s=%q, want 1, so that no test can skip", s.Name, v, s.Env[v])
				}
			}
			if !strings.Contains(s.Run, `mapfile -t packages < "$RUNNER_TEMP/packages"`) || !strings.HasSuffix(strings.TrimSpace(s.Run), ` "${packages[@]}"`) {
				t.Errorf("the Go tests' step %q does not test the shard's listed packages: %q", s.Name, s.Run)
			}
			tests[s.If] = regexp.MustCompile(`go test [^"]*`).FindString(s.Run)
		}
	}
	want := map[string]string{
		"${{ !matrix.race }}": "go test -count=1 -timeout 15m ",
		"${{ matrix.race }}":  "go test -race -count=1 -timeout 10m ",
	}
	if len(tests) != len(want) {
		t.Errorf("the Go tests run go test in steps %q, want one for each run, if %q", tests, slices.Sorted(maps.Keys(want)))
	}
	for cond, cmd := range want {
		if tests[cond] != cmd {
			t.Errorf("the Go tests' step if %s runs %q, want %q: api/CLAUDE.md (\"Commands\") gives each package that -timeout, sized from a measurement", cond, tests[cond], cmd)
		}
	}
	if test.Timeout <= 15 {
		t.Errorf("a shard of the Go tests has %d minutes, which leave nothing beyond the plain run's -timeout of 15", test.Timeout)
	}
}

// ciGates are the workflow's gates: each the job of a check the main
// ruleset requires, or will, by its name, which stands for the jobs it
// needs; those report as checks of their own, which no rule requires.
var ciGates = []struct {
	key, name string
	needs     []string
}{
	{"go", "Go", []string{"go-checks", "go-test"}},
	{"web", "Web", []string{"web-checks", "web-e2e"}},
}

// ciAlone are the jobs that report a stable check of their own, which no
// gate stands for.
var ciAlone = []string{"go-musl", "image", "cli", "secrets"}

// TestCIGates: every job of the workflow is a gate, a job exactly one gate
// needs, or a check alone, so that no job's failure can pass unseen; and
// each gate runs the Go job's script, which passes only when every job it
// needs passed, and runs whatever they did, since a job skipped for a
// failed dependency would report no failure.
func TestCIGates(t *testing.T) {
	wf := readWorkflow(t)
	want := slices.Clone(ciAlone)
	for _, g := range ciGates {
		want = append(want, g.key)
		want = append(want, g.needs...)
	}
	slices.Sort(want)
	if got := slices.Sorted(maps.Keys(wf.Jobs)); !slices.Equal(got, want) {
		t.Errorf("pr-checks.yml's jobs are %q, want %q: each a gate, a job exactly one gate needs, or a check alone", got, want)
	}

	goGate := wf.Jobs[ciGates[0].key]
	if len(goGate.Steps) != 1 {
		t.Fatalf("the Go job has %d steps, want one", len(goGate.Steps))
	}
	script := goGate.Steps[0].Run
	if !strings.Contains(script, `all(.[]; .result == "success")`) {
		t.Errorf("the Go job's script does not require every dependency's result to be success: %q", script)
	}
	for _, g := range ciGates {
		t.Run(g.name, func(t *testing.T) {
			gate, ok := wf.Jobs[g.key]
			if !ok || gate.Name != g.name {
				t.Fatalf("pr-checks.yml has no job %s named %s", g.key, g.name)
			}
			if !slices.Equal(gate.Needs, g.needs) {
				t.Errorf("the %s job needs %q, want %q", g.name, gate.Needs, g.needs)
			}
			if gate.If != "${{ always() }}" {
				t.Errorf("the %s job runs if %q, want ${{ always() }}, so that a failed or skipped dependency fails it", g.name, gate.If)
			}
			if gate.Timeout <= 0 {
				t.Errorf("the %s job has no timeout-minutes", g.name)
			}
			if len(gate.Steps) != 1 || gate.Steps[0].Env["NEEDS"] != "${{ toJSON(needs) }}" || gate.Steps[0].Shell != "bash" {
				t.Fatalf("the %s job is not one bash step reading NEEDS from ${{ toJSON(needs) }}", g.name)
			}
			if gate.Steps[0].Run != script {
				t.Errorf("the %s job's script is %q, want the Go job's, %q", g.name, gate.Steps[0].Run, script)
			}

			jq, err := exec.LookPath("jq")
			if err != nil {
				t.Skipf("jq is not on PATH, so the %s job's script cannot run here (GitHub's runners have it): %v", g.name, err)
			}
			bash, err := exec.LookPath("bash")
			if err != nil {
				t.Fatalf("deploytest: the %s job's script runs with bash: %v", g.name, err)
			}
			// needs as toJSON(needs) gives it, every job's result success
			// but the one named, whose result is result.
			needs := func(job, result string) string {
				var parts []string
				for _, n := range g.needs {
					r := "success"
					if n == job {
						r = result
					}
					parts = append(parts, fmt.Sprintf(`%q:{"result":%q,"outputs":{}}`, n, r))
				}
				return "{" + strings.Join(parts, ",") + "}"
			}
			cases := map[string]bool{needs("", ""): true, `{}`: false}
			for _, n := range g.needs {
				for _, r := range []string{"failure", "cancelled", "skipped"} {
					cases[needs(n, r)] = false
				}
			}
			for in, pass := range cases {
				cmd := exec.Command(bash, "-e", "-o", "pipefail", "-c", gate.Steps[0].Run)
				cmd.Env = []string{"PATH=" + filepath.Dir(jq) + string(os.PathListSeparator) + filepath.Dir(bash), "NEEDS=" + in}
				out, err := cmd.CombinedOutput()
				if (err == nil) != pass {
					t.Errorf("the %s job's script with needs %s: %v, want pass %v\n%s", g.name, in, err, pass, out)
				}
			}
		})
	}
}

// TestCICancelsOnlySupersededPullRequestRuns: a push to a pull request
// cancels its earlier run; a push to main has a group of its own, so that
// no run there is cancelled or queued.
func TestCICancelsOnlySupersededPullRequestRuns(t *testing.T) {
	wf := readWorkflow(t)
	if got, want := wf.Concurrency.CancelInProgress, "${{ github.event_name == 'pull_request' }}"; got != want {
		t.Errorf("pr-checks.yml's concurrency has cancel-in-progress %q, want %q", got, want)
	}
	if got, want := wf.Concurrency.Group, "${{ github.event_name == 'pull_request' && "+
		"format('{0}-pr-{1}', github.workflow, github.event.pull_request.number) || "+
		"format('{0}-run-{1}', github.workflow, github.run_id) }}"; got != want {
		t.Errorf("pr-checks.yml's concurrency group is %q, want %q: one group per pull request, and one per run for anything else", got, want)
	}
}

// TestCIActionsArePinned: every action the workflow's local actions use is
// pinned to a full commit SHA with its version beside it, as the
// workflow's own are (TestCIBuildsTheCLI).
func TestCIActionsArePinned(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(repoRoot(t), ".github", "actions", "*", "action.yml"))
	if err != nil {
		t.Fatalf("deploytest: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("deploytest: no local action under .github/actions")
	}
	pinned := regexp.MustCompile(`^\s*(- )?uses: [\w.-]+/[\w./-]+@[0-9a-f]{40} # v\d+(\.\d+)*$`)
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("deploytest: %v", err)
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.Contains(line, "uses:") && !pinned.MatchString(line) {
				t.Errorf("%s: %q is not pinned to a full commit SHA with its version in a comment", f, strings.TrimSpace(line))
			}
		}
	}
}
