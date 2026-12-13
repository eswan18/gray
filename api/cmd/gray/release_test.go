package main

import (
	"io/fs"
	"maps"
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

// The release workflow (.github/workflows/release.yml) publishes gray when a
// version's tag is pushed, and install.sh installs what it published. No
// pull request runs the workflow, so these hold it to its rules: what
// triggers it, who may write, the draft published only once its files are
// up, and the binaries' names, which the Makefile, the workflow and
// install.sh must agree on (install_unix_test.go drives install.sh itself).

// requireInstallTools, set to 1, makes the install script's tests fail where
// they would skip for want of a shell or a tool: CI's CLI job sets it.
const requireInstallTools = "GRAY_REQUIRE_INSTALL_TOOLS"

// releaseWorkflow is the part of release.yml these tests read.
type releaseWorkflow struct {
	On struct {
		Push struct {
			Tags     []string `yaml:"tags"`
			Branches []string `yaml:"branches"`
		} `yaml:"push"`
	} `yaml:"on"`
	Permissions yaml.Node         `yaml:"permissions"`
	Env         map[string]string `yaml:"env"`
	Jobs        map[string]struct {
		Name        string            `yaml:"name"`
		Needs       yaml.Node         `yaml:"needs"`
		RunsOn      string            `yaml:"runs-on"`
		Timeout     int               `yaml:"timeout-minutes"`
		Permissions map[string]string `yaml:"permissions"`
		Env         map[string]string `yaml:"env"`
		Strategy    struct {
			Matrix struct {
				OS []string `yaml:"os"`
			} `yaml:"matrix"`
		} `yaml:"strategy"`
		Steps []struct {
			Name             string            `yaml:"name"`
			Uses             string            `yaml:"uses"`
			With             map[string]any    `yaml:"with"`
			Run              string            `yaml:"run"`
			Env              map[string]string `yaml:"env"`
			WorkingDirectory string            `yaml:"working-directory"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

func readReleaseWorkflow(t *testing.T) (releaseWorkflow, map[string]any) {
	t.Helper()
	raw := repoFile(t, ".github/workflows/release.yml")
	var wf releaseWorkflow
	require.NoError(t, yaml.Unmarshal(raw, &wf))
	var top map[string]any
	require.NoError(t, yaml.Unmarshal(raw, &top))
	return wf, top
}

// cliAssets are the release's binaries, as the Makefile's cli-all names
// them: gray-<os>-<arch> for each of CLI_TARGETS.
func cliAssets(t *testing.T) []string {
	t.Helper()
	makefile := string(repoFile(t, "Makefile"))
	m := regexp.MustCompile(`(?m)^CLI_TARGETS := (.*)$`).FindStringSubmatch(makefile)
	require.NotNil(t, m, "the Makefile has no CLI_TARGETS")
	// cli-all writes each target's binary to bin/gray-<os>-<arch>.
	require.Regexp(t, `(?m)^cli-all:\n(\t.*\n)*\t.*-o \.\./bin/gray-\$\$os-\$\$arch \./cmd/gray`, makefile,
		"the Makefile's cli-all no longer writes bin/gray-<os>-<arch>: the release's names, and install.sh's, follow it")
	var assets []string
	for _, target := range strings.Fields(m[1]) {
		goos, goarch, ok := strings.Cut(target, "/")
		require.True(t, ok, "CLI_TARGETS holds %q", target)
		assets = append(assets, "gray-"+goos+"-"+goarch)
	}
	return assets
}

// releaseAssets are the binaries release.yml publishes, its ASSETS.
func releaseAssets(t *testing.T) []string {
	t.Helper()
	wf, _ := readReleaseWorkflow(t)
	return strings.Fields(wf.Env["ASSETS"])
}

// releaseTagPattern is release.yml's TAG_PATTERN, the tags it publishes.
func releaseTagPattern(t *testing.T) *regexp.Regexp {
	t.Helper()
	wf, _ := readReleaseWorkflow(t)
	require.NotEmpty(t, wf.Env["TAG_PATTERN"], "release.yml has no TAG_PATTERN")
	return regexp.MustCompile(wf.Env["TAG_PATTERN"])
}

func TestReleaseWorkflow(t *testing.T) {
	wf, top := readReleaseWorkflow(t)

	// A pushed tag starting with v, and nothing else, starts it.
	on, ok := top["on"].(map[string]any)
	require.True(t, ok, "release.yml has no on: mapping")
	assert.Equal(t, []string{"push"}, slices.Sorted(maps.Keys(on)), "release.yml runs on a pushed tag alone")
	assert.Equal(t, []string{"v*"}, wf.On.Push.Tags)
	assert.Empty(t, wf.On.Push.Branches)

	// The tags it publishes, which the build checks first.
	pattern := releaseTagPattern(t)
	for _, tag := range []string{"v0.1.0", "v1.2.3", "v10.0.0-rc.1", "v1.0.0-alpha-2"} {
		assert.Regexp(t, pattern, tag)
	}
	for _, tag := range []string{"1.2.3", "v1.2", "v1.2.3.4", "v01.2.3", "v1.2.3-", "v1.2.3+build", "v1.2.3-rc 1", "vx.y.z"} {
		assert.NotRegexp(t, pattern, tag)
	}

	// The binaries: one source of truth, the Makefile's CLI_TARGETS.
	assert.ElementsMatch(t, cliAssets(t), releaseAssets(t),
		"release.yml's ASSETS are not the binaries the Makefile's cli-all builds")

	// Least privilege: nothing by default, read for the build and the
	// install, write for the job that publishes and no other.
	assert.Equal(t, yaml.MappingNode, wf.Permissions.Kind, "release.yml's permissions are not {}")
	assert.Empty(t, wf.Permissions.Content, "release.yml's permissions are not {}")
	require.Equal(t, []string{"build", "publish", "smoke"}, slices.Sorted(maps.Keys(wf.Jobs)))
	for key, want := range map[string]map[string]string{
		"build":   {"contents": "read"},
		"publish": {"contents": "write"},
		"smoke":   {"contents": "read"},
	} {
		assert.Equal(t, want, wf.Jobs[key].Permissions, "the %s job's permissions", key)
		assert.Positive(t, wf.Jobs[key].Timeout, "the %s job has no timeout-minutes", key)
	}
	assert.Equal(t, "build", wf.Jobs["publish"].Needs.Value)
	assert.Equal(t, "publish", wf.Jobs["smoke"].Needs.Value)

	for key, job := range wf.Jobs {
		for _, s := range job.Steps {
			action, _, _ := strings.Cut(s.Uses, "@")
			if action == "actions/checkout" {
				assert.Equal(t, false, s.With["persist-credentials"], "the %s job's checkout keeps the token", key)
			}
			// What a step runs never has an expression in it: a value
			// from the event reaches a script through the environment.
			assert.NotContains(t, s.Run, "${{", "the %s job's step %q puts an expression in its script", key, s.Name)
			if s.Run != "" {
				assert.NotContains(t, s.Run, "sudo", "the %s job's step %q", key, s.Name)
			}
		}
	}

	// The build: the tag's shape and commit first, then the CLI's checks
	// and tests as the CLI job runs them, then the binaries, stamped with
	// the tag, and their checksums.
	build := wf.Jobs["build"]
	assert.Equal(t, "0", build.Env["CGO_ENABLED"])
	assert.Equal(t, "${{ github.ref_name }}", build.Env["TAG"])
	var runs []string
	for _, s := range build.Steps {
		if s.Uses != "" {
			action, _, _ := strings.Cut(s.Uses, "@")
			if action == "actions/setup-go" {
				assert.Equal(t, "api/go.mod", s.With["go-version-file"], "the build's Go is not api/go.mod's")
				assert.Equal(t, false, s.With["cache"], "the build restores a cache another run saved")
			}
			continue
		}
		runs = append(runs, strings.TrimSpace(s.Run))
	}
	order := []string{"$TAG_PATTERN", "merge-base --is-ancestor HEAD refs/remotes/origin/main", "go mod download",
		"make cli-check", "make cli-test", `make cli-all VERSION="$TAG"`, "sha256sum \"${assets[@]}\" > checksums.txt"}
	last := -1
	for _, want := range order {
		at := slices.IndexFunc(runs, func(r string) bool { return strings.Contains(r, want) })
		if assert.GreaterOrEqual(t, at, 0, "the build never runs %q", want) {
			assert.GreaterOrEqual(t, at, last, "the build runs %q out of order", want)
			last = at
		}
	}

	// The publication: a draft, its files, and only then published.
	publish := wf.Jobs["publish"]
	var created, uploaded, published = -1, -1, -1
	for i, s := range publish.Steps {
		switch {
		case strings.Contains(s.Run, "gh release create"):
			assert.Equal(t, -1, created, "the publish job creates a release twice")
			created = i
			assert.Contains(t, s.Run, "--draft", "the release is created as other than a draft")
			assert.Contains(t, s.Run, "--verify-tag")
		case strings.Contains(s.Run, "gh release upload"):
			uploaded = i
			assert.Contains(t, s.Run, `"${assets[@]}" checksums.txt`)
		case strings.Contains(s.Run, "gh release edit"):
			published = i
			assert.Contains(t, s.Run, "--draft=false")
		}
	}
	assert.True(t, created >= 0 && uploaded > created && published > uploaded,
		"the publish job does not create a draft, upload its files and then publish it, in that order (%d, %d, %d)",
		created, uploaded, published)
	for _, s := range publish.Steps {
		action, _, _ := strings.Cut(s.Uses, "@")
		assert.NotEqual(t, "actions/checkout", action, "the job that can write checks out nothing")
	}

	// The install, from the tagged commit's install.sh, on each system,
	// asking for the tag.
	smoke := wf.Jobs["smoke"]
	assert.ElementsMatch(t, []string{"ubuntu-latest", "macos-latest"}, smoke.Strategy.Matrix.OS)
	assert.Equal(t, "${{ matrix.os }}", smoke.RunsOn)
	var installs, checks int
	for _, s := range smoke.Steps {
		if strings.Contains(s.Run, "sh ./install.sh") {
			installs++
			assert.Contains(t, s.Run, `GRAY_VERSION="$TAG"`)
			assert.Contains(t, s.Run, `GRAY_INSTALL_DIR="$RUNNER_TEMP/`)
		}
		if strings.Contains(s.Run, `/gray" version`) && strings.Contains(s.Run, `== "gray $TAG "*`) {
			checks++
		}
	}
	assert.Equal(t, 1, installs, "the smoke job does not run install.sh once")
	assert.Equal(t, 1, checks, "the smoke job does not check the installed gray's version")
}

// Every workflow's actions are pinned to a full commit SHA, with the version
// in a trailing comment, as pr-checks.yml's are (TestCIBuildsTheCLI).
func TestEveryWorkflowsActionsArePinned(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "..", ".github", "workflows", "*"))
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(files), 2)
	for _, f := range files {
		assert.True(t, strings.HasSuffix(f, ".yml"), "%s: a workflow is a .yml file", f)
		raw, err := os.ReadFile(f)
		require.NoError(t, err)
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.Contains(line, "uses:") && !local.MatchString(line) {
				assert.Regexp(t, pinned, line, f)
			}
		}
	}
}

// Only install.sh knows where the release's binaries are downloaded from,
// so that moving them is a change to one file (documents aside).
func TestOnlyTheInstallScriptKnowsWhereBinariesAre(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	// Written in two parts, so that this file does not hold it.
	needle := "eswan18/gray" + "/releases"
	var holders []string
	checked := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if p != root && (name == "node_modules" || name == "dist" || name == "bin" ||
				(strings.HasPrefix(name, ".") && name != ".github")) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(name, ".md") || !d.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		checked++
		if strings.Contains(string(data), needle) {
			rel, _ := filepath.Rel(root, p)
			holders = append(holders, filepath.ToSlash(rel))
		}
		return nil
	})
	require.NoError(t, err)
	require.Greater(t, checked, 200, "the walk found too few files")
	assert.Equal(t, []string{"install.sh"}, holders)
}
