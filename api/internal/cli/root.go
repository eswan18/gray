package cli

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/eswan18/gray/api/internal/cli/prefs"
)

// annConfigFileOptional marks a command, and every command under it, that
// runs even when config.toml is malformed or holds a bad value, or there is
// no configuration directory, keeping each of the file's values that is
// good (prefs.ResolveLenient): `config`, which is how a bad value is fixed,
// `version`, `help` and `completion`, which need nothing from the file.
// Flags and the environment are checked for every command.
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
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return &UsageError{Msg: err.Error() + titleHint(cmd, err, a.args)}
	})

	pf := root.PersistentFlags()
	pf.StringVar(&a.flags.server, "server", "", "the server's `URL` (default "+prefs.DefaultServer+")")
	pf.BoolVar(&a.flags.json, "json", false, "print the server's JSON, for scripts")
	pf.StringVar(&a.flags.color, "color", "auto", "`WHEN` to use colour: auto, always or never")
	pf.BoolVarP(&a.flags.verbose, "verbose", "v", false, "log each request to standard error")

	root.AddCommand(newVersionCmd(a), newConfigCmd(a), newLoginCmd(a), newLogoutCmd(a), newWhoamiCmd(a),
		newAddCmd(a), newListCmd(a), newShowCmd(a), newEditCmd(a), newDoneCmd(a), newSkipCmd(a), newReopenCmd(a),
		newMoveCmd(a), newRmCmd(a), newCommentCmd(a), newProjectCmd(a), newLabelCmd(a), newFilterCmd(a), newSettingsCmd(a))
	// No command of gray's takes a file: a shell offers none at Tab.
	root.CompletionOptions.SetDefaultShellCompDirective(cobra.ShellCompDirectiveNoFileComp)
	return root
}

// finishTree completes the tree once every command is added: it adds
// cobra's help and completion commands now rather than when the tree runs,
// so that what follows covers them too; it makes every command that only
// holds others a group; and it makes every argument error a *UsageError.
func finishTree(root *cobra.Command) {
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	// Help and the completion scripts need nothing from config.toml, and a
	// completion script sourced from a shell profile must not fail at every
	// shell start because of it.
	for _, c := range root.Commands() {
		if c.Name() == "help" || c.Name() == "completion" {
			if c.Annotations == nil {
				c.Annotations = map[string]string{}
			}
			c.Annotations[annConfigFileOptional] = "true"
		}
	}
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
	if isCompletionRequest(cmd) {
		// A shell's request for completions, at each Tab: cobra has read
		// none of the line's flags yet, so each completion function
		// resolves the preferences itself from its command's, and nothing
		// here may fail (completion.go).
		a.addCompletions(cmd.Root())
		return nil
	}
	if a.flags.verbose {
		a.log = slog.New(slog.NewTextHandler(a.env.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	flags := a.prefsFlags(cmd)
	file, fileErr := a.loadFile()
	var p prefs.Prefs
	err := fileErr
	if err == nil {
		p, err = prefs.Resolve(flags, a.env.LookupEnv, file)
	}
	if err != nil && toleratesBadConfig(cmd) {
		// Keep each of the file's values that is good; a bad or unreadable
		// server leaves none, never the default.
		p, err = prefs.ResolveLenient(flags, a.env.LookupEnv, file, fileErr)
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

// toleratesBadConfig reports whether cmd runs whatever config.toml holds,
// and when there is no configuration directory: a command carrying
// annConfigFileOptional or under one, gray alone (which prints its help),
// and cobra's request for completions, which a shell makes at each Tab.
func toleratesBadConfig(cmd *cobra.Command) bool {
	switch {
	case configFileOptional(cmd), !cmd.HasParent():
		return true
	case cmd.Name() == cobra.ShellCompRequestCmd, cmd.Name() == cobra.ShellCompNoDescRequestCmd:
		return true
	}
	return false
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

// titleHint is, for gray add or gray comment given a flag it does not
// know, how to make that word part of the title or the comment: the
// command as it was given (args, gray's arguments), every word kept, with
// -- before that word. "" for anything else.
func titleHint(cmd *cobra.Command, err error, args []string) string {
	what := map[string]string{"add": "title", "comment": "comment"}[cmd.Name()]
	if what == "" {
		return ""
	}
	msg := err.Error()
	var word string
	switch {
	case strings.HasPrefix(msg, "unknown shorthand flag: "):
		_, word, _ = strings.Cut(msg, " in ")
	case strings.HasPrefix(msg, "unknown flag: "):
		word = strings.TrimPrefix(msg, "unknown flag: ")
	}
	if word == "" || strings.ContainsAny(word, "\t\r\n") {
		return ""
	}
	at := slices.IndexFunc(args, func(arg string) bool { return arg == word || strings.HasPrefix(arg, word+"=") })
	if at < 0 {
		return ""
	}
	fixed := append(append(append([]string(nil), args[:at]...), "--"), args[at:]...)
	return "; to begin the " + what + " with it, put -- before it: gray " + shellLine(fixed)
}

// CommandPaths returns the path of every command gray has, as "gray add"
// and "gray comment list", in the order of the command tree, cobra's help
// and completion commands included and hidden commands (cobra's requests
// for completions) left out: what README.md must document
// (TestReadmeDocumentsEveryCommand), and what the tests that no command
// waits without a terminal must cover (TestNothingWaitsWithoutATerminal).
func CommandPaths() []string {
	root := newRootCmd(&app{env: Env{}.withDefaults()})
	finishTree(root)
	var out []string
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		if c.Hidden {
			return
		}
		out = append(out, c.CommandPath())
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
	return out
}
