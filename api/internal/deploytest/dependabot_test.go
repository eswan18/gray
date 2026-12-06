package deploytest

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"go.yaml.in/yaml/v3"
)

// Dependabot (.github/dependabot.yml) sends security updates only, for the
// Go module, the web app and CI's actions. The file's version updates are off
// by each entry's open-pull-requests-limit of 0; this test holds it there, so
// that turning them on, or adding an ecosystem, is a deliberate edit of the
// file and of this test together. Unknown keys are refused, so a misspelt
// option, which Dependabot would not apply, fails here.

// dependabotGroup is one of an update entry's groups.
type dependabotGroup struct {
	AppliesTo       string   `yaml:"applies-to"`
	Patterns        []string `yaml:"patterns"`
	ExcludePatterns []string `yaml:"exclude-patterns"`
	DependencyType  string   `yaml:"dependency-type"`
	UpdateTypes     []string `yaml:"update-types"`
}

// dependabotUpdate is one entry of the file's updates. Groups stays a node so
// that the groups' order, which decides where a dependency goes, is kept.
type dependabotUpdate struct {
	Ecosystem   string   `yaml:"package-ecosystem"`
	Directory   string   `yaml:"directory"`
	Directories []string `yaml:"directories"`
	Schedule    struct {
		Interval string `yaml:"interval"`
	} `yaml:"schedule"`
	OpenPullRequestsLimit *int `yaml:"open-pull-requests-limit"`
	CommitMessage         struct {
		Prefix  string `yaml:"prefix"`
		Include string `yaml:"include"`
	} `yaml:"commit-message"`
	Cooldown *struct {
		DefaultDays int `yaml:"default-days"`
	} `yaml:"cooldown"`
	Groups yaml.Node `yaml:"groups"`
}

// groups is u's groups' names and contents, in the file's order.
func (u dependabotUpdate) groups(t *testing.T) ([]string, []dependabotGroup) {
	t.Helper()
	if u.Groups.Kind != yaml.MappingNode {
		t.Fatalf("dependabot.yml: %s's groups are not a mapping", u.Ecosystem)
	}
	var names []string
	var groups []dependabotGroup
	for i := 0; i+1 < len(u.Groups.Content); i += 2 {
		var g dependabotGroup
		if err := decodeKnown(u.Groups.Content[i+1], &g); err != nil {
			t.Fatalf("dependabot.yml: %s's group %s: %v", u.Ecosystem, u.Groups.Content[i].Value, err)
		}
		names = append(names, u.Groups.Content[i].Value)
		groups = append(groups, g)
	}
	return names, groups
}

// decodeKnown decodes n into v, refusing a key v has no field for, which a
// node's own Decode does not.
func decodeKnown(n *yaml.Node, v any) error {
	raw, err := yaml.Marshal(n)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	return dec.Decode(v)
}

func readDependabot(t *testing.T) (version int, updates []dependabotUpdate) {
	t.Helper()
	path := filepath.Join(repoRoot(t), ".github", "dependabot.yml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("deploytest: %v", err)
	}
	var file struct {
		Version int                `yaml:"version"`
		Updates []dependabotUpdate `yaml:"updates"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&file); err != nil {
		t.Fatalf("deploytest: %s: %v", path, err)
	}
	return file.Version, file.Updates
}

// TestDependabotSendsSecurityUpdatesOnly: exactly gomod in /api, npm in /web
// and github-actions in / (no docker: the digest pins' comments are kept by
// hand), each with version updates off, commits prefixed build(deps), and
// groups for security updates only, a group of "*" only last, since
// Dependabot puts a dependency in the first group that matches it. npm's
// cooldown keeps the web app's seven days for when version updates are on.
func TestDependabotSendsSecurityUpdatesOnly(t *testing.T) {
	version, updates := readDependabot(t)
	if version != 2 {
		t.Errorf("dependabot.yml: version %d, want 2", version)
	}
	want := map[string]string{"gomod": "/api", "npm": "/web", "github-actions": "/"}
	seen := map[string]bool{}
	for _, u := range updates {
		dir, ok := want[u.Ecosystem]
		switch {
		case !ok:
			t.Errorf("dependabot.yml: ecosystem %q, want only gomod, npm and github-actions", u.Ecosystem)
			continue
		case seen[u.Ecosystem]:
			t.Errorf("dependabot.yml: %s is listed twice", u.Ecosystem)
		}
		seen[u.Ecosystem] = true
		if u.Directory != dir || len(u.Directories) != 0 {
			t.Errorf("dependabot.yml: %s has directory %q and directories %q, want directory %q alone", u.Ecosystem, u.Directory, u.Directories, dir)
		}
		if u.Schedule.Interval == "" {
			t.Errorf("dependabot.yml: %s has no schedule interval, which Dependabot requires", u.Ecosystem)
		}
		if u.OpenPullRequestsLimit == nil || *u.OpenPullRequestsLimit != 0 {
			t.Errorf("dependabot.yml: %s's open-pull-requests-limit is not 0: version updates are on", u.Ecosystem)
		}
		if u.CommitMessage.Prefix != "build" || u.CommitMessage.Include != "scope" {
			t.Errorf("dependabot.yml: %s's commit-message is prefix %q, include %q; want build and scope, for build(deps):",
				u.Ecosystem, u.CommitMessage.Prefix, u.CommitMessage.Include)
		}
		names, groups := u.groups(t)
		if len(groups) == 0 {
			t.Errorf("dependabot.yml: %s has no groups", u.Ecosystem)
		}
		for i, g := range groups {
			if g.AppliesTo != "security-updates" {
				t.Errorf("dependabot.yml: %s's group %s applies to %q, want security-updates", u.Ecosystem, names[i], g.AppliesTo)
			}
			if slices.Contains(g.Patterns, "*") && i != len(groups)-1 {
				t.Errorf("dependabot.yml: %s's group %s matches every dependency but is not the last, so the groups after it receive nothing", u.Ecosystem, names[i])
			}
		}
		if u.Ecosystem == "npm" && (u.Cooldown == nil || u.Cooldown.DefaultDays < 7) {
			t.Errorf("dependabot.yml: npm's cooldown is not at least 7 days, the web app's rule for a release (web/CLAUDE.md)")
		}
	}
	for eco := range want {
		if !seen[eco] {
			t.Errorf("dependabot.yml: no %s entry", eco)
		}
	}
}
