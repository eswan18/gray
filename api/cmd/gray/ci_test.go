package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

// The build and CI keep building, vetting and testing the CLI the way its
// tests expect: the Makefile's CLI_TARGETS are the platforms gray is built
// for, the guard's targets are those and Windows, and the workflow's CLI
// job runs the make targets with cgo off after downloading every target's
// modules.

// workflow is the part of a GitHub Actions workflow this test reads.
type workflow struct {
	Jobs map[string]struct {
		Name  string            `yaml:"name"`
		Env   map[string]string `yaml:"env"`
		Steps []struct {
			Name string `yaml:"name"`
			Uses string `yaml:"uses"`
			Run  string `yaml:"run"`
		} `yaml:"steps"`
		Services map[string]any `yaml:"services"`
	} `yaml:"jobs"`
}

// repoFile is a file of the repository, by its path from the root.
func repoFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", filepath.FromSlash(path)))
	require.NoError(t, err)
	return data
}

// pinned is a uses: line pinned to a full commit SHA with its version in a
// trailing comment.
var pinned = regexp.MustCompile(`^\s*(- )?uses: [\w.-]+/[\w./-]+@[0-9a-f]{40} # v\d+(\.\d+)*$`)

// local is a uses: line naming one of the repository's own actions.
var local = regexp.MustCompile(`^\s*(- )?uses: \./\.github/actions/[\w-]+$`)

func TestCIBuildsTheCLI(t *testing.T) {
	// The Makefile's targets, and the guard's.
	makefile := string(repoFile(t, "Makefile"))
	m := regexp.MustCompile(`(?m)^CLI_TARGETS := (.*)$`).FindStringSubmatch(makefile)
	require.NotNil(t, m, "the Makefile has no CLI_TARGETS")
	built := strings.Fields(m[1])
	assert.Equal(t, []string{"darwin/arm64", "darwin/amd64", "linux/amd64", "linux/arm64"}, built)
	assert.Equal(t, append(slices.Clone(built), "windows/amd64"), targets,
		"TestCLIDependencyGraph checks the platforms gray is built for, and Windows, which cli-check compiles")
	for _, target := range []string{"cli:", "cli-all:", "cli-check:", "cli-test:"} {
		assert.Contains(t, makefile, "\n"+target, "the Makefile has no %s target", strings.TrimSuffix(target, ":"))
	}

	raw := repoFile(t, ".github/workflows/pr-checks.yml")
	var wf workflow
	require.NoError(t, yaml.Unmarshal(raw, &wf))

	// The required checks' names, and the others', never change: the
	// ruleset matches checks by name. Go stands for the Go checks and every
	// shard of the Go tests, and Web for the web checks and every shard of
	// the end-to-end suite, which report as checks of their own that no rule
	// requires (internal/deploytest's TestCIGates).
	var names []string
	for _, job := range wf.Jobs {
		names = append(names, job.Name)
	}
	assert.ElementsMatch(t, []string{"Go", "Go (musl)", "Image", "Secrets", "CLI", "Web",
		"Go checks", "Go tests (${{ matrix.name }})", "Web checks", "Web end to end (${{ matrix.name }})"}, names)

	// The CLI job: cgo off, no services, the bash-completion package and
	// every target's modules first, then the make targets.
	cli := wf.Jobs["cli"]
	require.Equal(t, "CLI", cli.Name)
	assert.Equal(t, "0", cli.Env["CGO_ENABLED"])
	assert.Empty(t, cli.Services)
	var runs []string
	for _, s := range cli.Steps {
		if s.Run != "" {
			runs = append(runs, strings.TrimSpace(s.Run))
		}
	}
	assert.Equal(t, []string{installBashCompletion, "go mod download", "make cli-all", "make cli-check", "make cli-test"}, runs)
	// There, the bash completion test and the install script's run, or
	// fail: they never skip.
	assert.Equal(t, "1", cli.Env[requireBashCompletion])
	assert.Equal(t, "1", cli.Env[requireInstallTools])

	// The Go jobs download every module before anything lists or tests them.
	for _, key := range []string{"go-checks", "go-test"} {
		var goRuns []string
		for _, s := range wf.Jobs[key].Steps {
			if s.Run != "" {
				goRuns = append(goRuns, strings.TrimSpace(s.Run))
			}
		}
		download := slices.Index(goRuns, "go mod download")
		require.GreaterOrEqual(t, download, 0, "the %s job has no go mod download step", key)
		for i, r := range goRuns {
			if strings.Contains(r, "go vet") || strings.Contains(r, "go test") || strings.Contains(r, "go list") {
				assert.Greater(t, i, download, "the %s job runs %q before go mod download", key, r)
			}
		}
	}

	// Every action pinned to a commit, with its version beside it, but the
	// repository's own, under .github/actions, whose actions are pinned in
	// turn (internal/deploytest's TestCIActionsArePinned).
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.Contains(line, "uses:") && !local.MatchString(line) {
			assert.Regexp(t, pinned, line)
		}
	}
}

// requireBashCompletion, set to 1, makes the bash completion test
// (completion_unix_test.go) fail where it would skip: CI's CLI job sets it.
const requireBashCompletion = "GRAY_REQUIRE_BASH_COMPLETION"

// installBashCompletion is the CLI job's step that installs bash-completion
// for TestBashCompletionInsertsOnlySafeWords.
const installBashCompletion = "sudo apt-get update\nsudo apt-get install -y --no-install-recommends bash-completion"
