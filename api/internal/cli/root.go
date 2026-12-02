package cli

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/spf13/cobra"

	"github.com/eswan18/gray/api/internal/cli/prefs"
)

// annConfigFileOptional marks a command, and every command under it, that
// runs even when config.toml is malformed or holds a bad value, resolving
// its preferences without the file: `config`, which is how a bad value is
// fixed, and `version`, which needs nothing from the file. Flags and the
// environment are checked for every command.
const annConfigFileOptional = "gray:config-file-optional"

// newRootCmd builds the command tree's root: gray's persistent flags, and
// the commands.
func newRootCmd(a *app) *cobra.Command {
	root := &cobra.Command{
		Use:   "gray",
		Short: "Gray Tasks from the command line",
		Long: `gray is the command-line client of Gray Tasks.

It talks to ` + prefs.DefaultServer + ` unless --server, GRAY_SERVER or
'gray config set server URL' names another server.`,
		// Run prints errors itself, and a usage error points at --help
		// rather than printing the whole usage.
		SilenceErrors: true,
		SilenceUsage:  true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			return a.setUp(cmd)
		},
	}
	root.SetIn(a.env.Stdin)
	root.SetOut(a.env.Stdout)
	root.SetErr(a.env.Stderr)
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return &UsageError{Msg: err.Error()}
	})

	pf := root.PersistentFlags()
	pf.StringVar(&a.flags.server, "server", "", "the server's `URL` (default "+prefs.DefaultServer+")")
	pf.BoolVar(&a.flags.json, "json", false, "print the server's JSON, for scripts")
	pf.StringVar(&a.flags.color, "color", "auto", "`WHEN` to use colour: auto, always or never")
	pf.BoolVarP(&a.flags.verbose, "verbose", "v", false, "log each request to standard error")

	root.AddCommand(newVersionCmd(a), newConfigCmd(a))
	return root
}

// finishTree completes the tree once every command is added: it adds
// cobra's help and completion commands now rather than when the tree runs,
// so that what follows covers them too; it makes every command that only
// holds others a group; and it makes every argument error a *UsageError.
func finishTree(root *cobra.Command) {
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		if c.HasSubCommands() && !c.Runnable() {
			group(c)
		}
		wrapArgs(c)
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	group(root)
	walk(root)
}

// group makes c a command that only holds others: alone, it prints its help;
// with an argument, that argument is an unknown command and a usage error.
// Left to cobra, a command without a run of its own prints its help and
// succeeds whatever follows it.
func group(c *cobra.Command) {
	c.Args = func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return nil
		}
		return unknownCommand(cmd, args[0])
	}
	c.RunE = func(cmd *cobra.Command, _ []string) error {
		return cmd.Help()
	}
}

func unknownCommand(c *cobra.Command, name string) error {
	msg := fmt.Sprintf("unknown command %q for %q", name, c.CommandPath())
	if c.SuggestionsMinimumDistance <= 0 {
		// cobra's own default, which it sets only on its own error path.
		c.SuggestionsMinimumDistance = 2
	}
	if suggestions := c.SuggestionsFor(name); len(suggestions) > 0 {
		quoted := make([]string, len(suggestions))
		for i, s := range suggestions {
			quoted[i] = fmt.Sprintf("%q", s)
		}
		msg += "; did you mean " + strings.Join(quoted, " or ") + "?"
	}
	return &UsageError{Msg: msg}
}

// wrapArgs makes the error of c's argument validator a *UsageError.
func wrapArgs(c *cobra.Command) {
	validate := c.Args
	if validate == nil {
		return
	}
	c.Args = func(cmd *cobra.Command, args []string) error {
		err := validate(cmd, args)
		var u *UsageError
		if err == nil || errors.As(err, &u) {
			return err
		}
		return &UsageError{Msg: err.Error()}
	}
}

// setUp runs before every command: it sets up logging and resolves the
// preferences once. Resolving fails only on a bad value, or a config.toml
// that cannot be read; a bad flag value is a usage error.
func (a *app) setUp(cmd *cobra.Command) error {
	if a.flags.verbose {
		a.log = slog.New(slog.NewTextHandler(a.env.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	flags := a.prefsFlags(cmd)
	file, err := prefs.LoadFile(a.env.ConfigDir)
	var p prefs.Prefs
	if err == nil {
		p, err = prefs.Resolve(flags, a.env.LookupEnv, file)
	}
	if err != nil && configFileOptional(cmd) {
		p, err = prefs.Resolve(flags, a.env.LookupEnv, prefs.File{})
	}
	if err != nil {
		var le *prefs.LayerError
		if errors.As(err, &le) && le.FromFlag() {
			return &UsageError{Msg: err.Error()}
		}
		return err
	}
	a.prefs = p
	return nil
}

// prefsFlags returns the preferences the command line gives: a flag that was
// not given is nil, so that a lower layer applies.
func (a *app) prefsFlags(cmd *cobra.Command) prefs.Flags {
	var f prefs.Flags
	fs := cmd.Flags()
	if fs.Changed("server") {
		s := a.flags.server
		f.Server = &s
	}
	if fs.Changed("json") {
		o := "text"
		if a.flags.json {
			o = "json"
		}
		f.Output = &o
	}
	if fs.Changed("color") {
		c := a.flags.color
		f.Color = &c
	}
	return f
}

// configFileOptional reports whether cmd or a command above it carries
// annConfigFileOptional.
func configFileOptional(cmd *cobra.Command) bool {
	for c := cmd; c != nil; c = c.Parent() {
		if c.Annotations[annConfigFileOptional] != "" {
			return true
		}
	}
	return false
}
