package cli

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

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
		Example: "  gray add Buy milk --due tomorrow\n  gray ls\n  gray done a3f9",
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
		newMoveCmd(a), newRmCmd(a), newCommentCmd(a), newProjectCmd(a), newLabelCmd(a), newFilterCmd(a), newSettingsCmd(a),
		newFeedbackCmd(a))
	// No command of gray's takes a file: a shell offers none at Tab.
	root.CompletionOptions.SetDefaultShellCompDirective(cobra.ShellCompDirectiveNoFileComp)
	return root
}

// completionExamples are each shell's example of installing its
// completion script, as docs/cli.md gives them.
var completionExamples = map[string]string{
	"zsh":        `  gray completion zsh > "${fpath[1]}/_gray"`,
	"bash":       "  gray completion bash > ~/.local/share/bash-completion/completions/gray",
	"fish":       "  gray completion fish > ~/.config/fish/completions/gray.fish",
	"powershell": "  gray completion powershell | Out-String | Invoke-Expression",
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
		switch c.Name() {
		case "completion":
			// In gray's words, beside its other commands; docs/cli.md says
			// how to install each shell's script.
			c.Short = "Print a shell's completion script"
			c.Example = strings.Join([]string{completionExamples["zsh"], completionExamples["bash"],
				completionExamples["fish"]}, "\n")
			for _, sub := range c.Commands() {
				sub.Example = completionExamples[sub.Name()]
			}
		case "help":
			c.Example = "  gray help\n  gray help add"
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
// command as it was given (args, gray's arguments), rearranged to do what
// was meant (Task 10 review, M3). For add, the flags gray knows come
// first, with their values, then --, then every other word, the title. For
// comment, which reads no flag after its first other word, the text is
// given after --, either alone (the task then picked) or after REF, the
// reference, which gray comment takes before -- as well. Where the words
// cannot be told apart for certain (a flag missing its value, short flags
// run together), the hint gives the general form instead. "" for any other
// command or error.
func titleHint(cmd *cobra.Command, err error, args []string) string {
	name := cmd.Name()
	what := map[string]string{"add": "title", "comment": "comment"}[name]
	if what == "" {
		return ""
	}
	word := unknownFlagWord(err)
	if word == "" || strings.ContainsAny(word, "\t\r\n") {
		return ""
	}
	general := map[string]string{
		"add":     "; to begin the title with it, give the flags first, then --, then the title: gray add [flags] -- TITLE...",
		"comment": "; to begin the comment with it, give the flags first, then the reference and --, then the text: gray comment [flags] REF -- TEXT...",
	}[name]
	at := slices.Index(args, name)
	if at < 0 {
		return general
	}
	flags, words, ok := splitFlags(cmd.Flags(), args[at+1:], name == "comment")
	if !ok || !slices.Contains(words, word) && !slices.ContainsFunc(words, func(w string) bool { return strings.HasPrefix(w, word+"=") }) {
		return general
	}
	head := append(append([]string(nil), args[:at+1]...), flags...)
	if name == "comment" {
		text := strings.Join(words, " ")
		return "; to begin the comment with it, put -- before it: gray " + shellLine(append(append(head, "--"), text)) +
			" (to pick the task), or gray " + shellLine(head) + " REF -- " + shellLine(words)
	}
	return "; to begin the title with it, put -- before it: gray " + shellLine(append(append(head, "--"), words...))
}

// unknownFlagWord is the word of args pflag's error err says it does not
// know as a flag ("-x", "--frob"), or "".
func unknownFlagWord(err error) string {
	msg := err.Error()
	var word string
	switch {
	case strings.HasPrefix(msg, "unknown shorthand flag: "):
		_, word, _ = strings.Cut(msg, " in ")
	case strings.HasPrefix(msg, "unknown flag: "):
		word = strings.TrimPrefix(msg, "unknown flag: ")
	}
	return word
}

// splitFlags parts args, the words after a command's name, into the flags
// fs knows, each with its value, and every other word, in order. --
// ends the flags. With stopAtWord (comment, which reads no flag after its
// first other word), everything from the first other word on is words. ok
// is false where the parts cannot be told for certain: a flag missing its
// value, or short flags run together.
func splitFlags(fs *pflag.FlagSet, args []string, stopAtWord bool) (flags, words []string, ok bool) {
	for i := 0; i < len(args); i++ {
		w := args[i]
		if w == "--" {
			return flags, append(words, args[i+1:]...), true
		}
		f, attached := knownFlag(fs, w)
		switch {
		case f == nil:
			words = append(words, w)
			if stopAtWord {
				return flags, append(words, args[i+1:]...), true
			}
		case strings.HasPrefix(w, "--") || len(w) == 2:
			if f.NoOptDefVal != "" || attached {
				flags = append(flags, w)
				continue
			}
			if i+1 == len(args) {
				return nil, nil, false
			}
			flags = append(flags, w, args[i+1])
			i++
		case f.NoOptDefVal == "":
			flags = append(flags, w) // a short flag and its value, as -p1
		default:
			return nil, nil, false // short flags run together, as -pP
		}
	}
	return flags, words, true
}

// knownFlag is the flag of fs that w, a word of the command line, names:
// --name, --name=value, -n or -nvalue. attached is whether its value is in
// w. nil for a word that names none.
func knownFlag(fs *pflag.FlagSet, w string) (f *pflag.Flag, attached bool) {
	switch {
	case strings.HasPrefix(w, "--") && len(w) > 2:
		name, _, has := strings.Cut(w[2:], "=")
		return fs.Lookup(name), has
	case strings.HasPrefix(w, "-") && len(w) > 1 && w[1] != '-':
		return fs.ShorthandLookup(w[1:2]), len(w) > 2
	}
	return nil, false
}

// CommandPaths returns the path of every command gray has, as "gray add"
// and "gray comment list", in the order of the command tree, cobra's help
// and completion commands included and hidden commands (cobra's requests
// for completions) left out: what docs/cli.md must document
// (TestManualDocumentsEveryCommand), and what the tests that no command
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
