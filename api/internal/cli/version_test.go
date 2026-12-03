package cli

import (
	"encoding/json"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVersion(t *testing.T) {
	platform := runtime.GOOS + "/" + runtime.GOARCH

	t.Run("human", func(t *testing.T) {
		r := newTestEnv(t).run("version")
		require.Equal(t, ExitOK, r.code, r.stderr)
		// A test binary carries no version control stamp, so the commit is
		// usually unknown; the format allows either.
		want := `^gray test \((unknown|[0-9a-f]+)(, modified)?\) ` + regexp.QuoteMeta(runtime.Version()+" "+platform) + "\n$"
		assert.Regexp(t, regexp.MustCompile(want), r.stdout)
	})

	for _, args := range [][]string{{"version", "--json"}, {"--json", "version"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			r := newTestEnv(t).run(args...)
			require.Equal(t, ExitOK, r.code, r.stderr)
			var got map[string]any
			require.NoError(t, json.Unmarshal([]byte(r.stdout), &got))
			keys := make([]string, 0, len(got))
			for k := range got {
				keys = append(keys, k)
			}
			assert.ElementsMatch(t, []string{"version", "commit", "modified", "go", "os", "arch"}, keys)
			assert.Equal(t, "test", got["version"])
			assert.Equal(t, runtime.Version(), got["go"])
			assert.Equal(t, runtime.GOOS, got["os"])
			assert.Equal(t, runtime.GOARCH, got["arch"])
			assert.IsType(t, false, got["modified"])
			assert.Regexp(t, `\n$`, r.stdout)
		})
	}

	t.Run("GRAY_OUTPUT=json", func(t *testing.T) {
		e := newTestEnv(t)
		e.vars["GRAY_OUTPUT"] = "json"
		r := e.run("version")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.True(t, json.Valid([]byte(r.stdout)), r.stdout)
	})

	t.Run("--json=false beats GRAY_OUTPUT=json", func(t *testing.T) {
		e := newTestEnv(t)
		e.vars["GRAY_OUTPUT"] = "json"
		r := e.run("version", "--json=false")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Regexp(t, `^gray test `, r.stdout)
	})

	build := func(settings ...debug.BuildSetting) *debug.BuildInfo {
		return &debug.BuildInfo{GoVersion: runtime.Version(), Settings: settings}
	}
	cases := []struct {
		name     string
		info     *debug.BuildInfo
		ok       bool
		human    string
		commit   any
		modified bool
	}{
		{
			name:  "no build information",
			human: "gray v1 (unknown) " + runtime.Version() + " " + platform,
		},
		{
			name:  "no version control stamp",
			info:  build(debug.BuildSetting{Key: "-trimpath", Value: "true"}),
			ok:    true,
			human: "gray v1 (unknown) " + runtime.Version() + " " + platform,
		},
		{
			name:   "a commit",
			info:   build(debug.BuildSetting{Key: "vcs.revision", Value: "0123abcd"}, debug.BuildSetting{Key: "vcs.modified", Value: "false"}),
			ok:     true,
			human:  "gray v1 (0123abcd) " + runtime.Version() + " " + platform,
			commit: "0123abcd",
		},
		{
			name:     "a modified commit",
			info:     build(debug.BuildSetting{Key: "vcs.revision", Value: "0123abcd"}, debug.BuildSetting{Key: "vcs.modified", Value: "true"}),
			ok:       true,
			human:    "gray v1 (0123abcd, modified) " + runtime.Version() + " " + platform,
			commit:   "0123abcd",
			modified: true,
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			v := newVersionInfo("v1", tt.info, tt.ok)
			assert.Equal(t, tt.human, v.String())
			data, err := json.Marshal(v)
			require.NoError(t, err)
			var got map[string]any
			require.NoError(t, json.Unmarshal(data, &got))
			assert.Equal(t, map[string]any{
				"version": "v1", "commit": tt.commit, "modified": tt.modified,
				"go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH,
			}, got)
		})
	}
}
