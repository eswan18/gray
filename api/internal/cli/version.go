package cli

import (
	"fmt"
	"runtime"
	"runtime/debug"

	"github.com/spf13/cobra"
)

func newVersionCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:         "version",
		Short:       "Print gray's version",
		Example:     "  gray version\n  gray version --json",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{annConfigFileOptional: "true"},
		RunE: func(*cobra.Command, []string) error {
			info, ok := debug.ReadBuildInfo()
			v := newVersionInfo(a.env.Version, info, ok)
			if a.prefs.JSON {
				return writeJSON(a.env.Stdout, v)
			}
			if _, err := fmt.Fprintln(a.env.Stdout, v); err != nil {
				return fmt.Errorf("writing: %w", err)
			}
			return nil
		},
	}
}

// versionInfo is what `gray version` prints: the version the build was
// given, and the commit and Go toolchain it was built from.
type versionInfo struct {
	Version  string  `json:"version"`
	Commit   *string `json:"commit"` // null when the build carries no commit
	Modified bool    `json:"modified"`
	Go       string  `json:"go"`
	OS       string  `json:"os"`
	Arch     string  `json:"arch"`
}

// newVersionInfo reads the commit from the build's version control stamp
// (vcs.revision and vcs.modified), which `go build` adds in a repository.
func newVersionInfo(version string, info *debug.BuildInfo, ok bool) versionInfo {
	v := versionInfo{Version: version, Go: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH}
	if !ok || info == nil {
		return v
	}
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			if s.Value != "" {
				rev := s.Value
				v.Commit = &rev
			}
		case "vcs.modified":
			v.Modified = s.Value == "true"
		}
	}
	return v
}

// String is the human form: "gray <version> (<commit or unknown>[,
// modified]) <go version> <os>/<arch>".
func (v versionInfo) String() string {
	commit := "unknown"
	if v.Commit != nil {
		commit = *v.Commit
	}
	if v.Modified {
		commit += ", modified"
	}
	return fmt.Sprintf("gray %s (%s) %s %s/%s", v.Version, commit, v.Go, v.OS, v.Arch)
}
