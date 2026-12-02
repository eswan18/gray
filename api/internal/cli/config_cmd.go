package cli

import (
	"fmt"
	"path/filepath"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/eswan18/gray/api/internal/cli/prefs"
)

// newConfigCmd builds `gray config`, which reads and writes config.toml in
// Env.ConfigDir and nothing else (design 9). It shows what the file sets,
// not the preferences in effect.
func newConfigCmd(a *app) *cobra.Command {
	path := filepath.Join(a.env.ConfigDir, prefs.FileName)
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Read and write this machine's preferences",
		Long: `Read and write this machine's preferences, in ` + path + `.

The keys are server, output (text or json) and color (auto, always or
never). A flag beats an environment variable (GRAY_SERVER, GRAY_OUTPUT,
GRAY_COLOR), which beats the file, which beats the default. Settings of your
account, kept on the server, are 'gray settings'.`,
		Annotations: map[string]string{annConfigFileOptional: "true"},
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "get [KEY]",
			Short: "Print what config.toml sets, or one key's value",
			Long: `Print each key config.toml sets, as key = "value", or with KEY only its
value. A key the file does not set prints nothing.`,
			Args: cobra.MaximumNArgs(1),
			RunE: a.configGet,
		},
		&cobra.Command{
			Use:   "set KEY VALUE",
			Short: "Set a key in config.toml",
			Long:  `Set a key in config.toml. An empty VALUE ("") removes the key, so that the default applies again.`,
			Args:  cobra.ExactArgs(2),
			RunE:  a.configSet,
		},
	)
	return cmd
}

// configEntry is a key config.toml sets, and its value.
type configEntry struct{ key, value string }

func (a *app) configGet(_ *cobra.Command, args []string) error {
	keys := prefs.Keys
	if len(args) == 1 {
		if _, err := (prefs.File{}).Get(args[0]); err != nil {
			return &UsageError{Msg: err.Error()}
		}
		keys = args
	}
	f, err := prefs.LoadFile(a.env.ConfigDir)
	if err != nil {
		return err
	}
	var entries []configEntry
	for _, k := range keys {
		v, err := f.Get(k)
		if err != nil {
			return err
		}
		// A server written as "" by hand is set: it empties the server.
		if v != "" || (k == "server" && f.Server != nil) {
			entries = append(entries, configEntry{k, v})
		}
	}

	if a.prefs.JSON {
		// A struct, so that the members keep Keys' order.
		var obj struct {
			Server *string `json:"server,omitempty"`
			Output *string `json:"output,omitempty"`
			Color  *string `json:"color,omitempty"`
		}
		for _, e := range entries {
			v := e.value
			switch e.key {
			case "server":
				obj.Server = &v
			case "output":
				obj.Output = &v
			case "color":
				obj.Color = &v
			}
		}
		return writeJSON(a.env.Stdout, obj)
	}
	for _, e := range entries {
		line := e.key + " = " + strconv.Quote(e.value)
		if len(args) == 1 {
			line = e.value
		}
		if _, err := fmt.Fprintln(a.env.Stdout, line); err != nil {
			return fmt.Errorf("writing: %w", err)
		}
	}
	return nil
}

func (a *app) configSet(_ *cobra.Command, args []string) error {
	key, value := args[0], args[1]
	// Check the key and value before touching the file, so that a mistake
	// is a usage error whatever the file holds.
	var check prefs.File
	if err := check.Set(key, value); err != nil {
		return &UsageError{Msg: err.Error()}
	}
	f, err := prefs.LoadFile(a.env.ConfigDir)
	if err != nil {
		return err
	}
	if err := f.Set(key, value); err != nil {
		return &UsageError{Msg: err.Error()}
	}
	return f.Save(a.env.ConfigDir)
}
