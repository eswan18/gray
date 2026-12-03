package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// failingReader fails the test that reads it: stdin must not be read.
type failingReader struct{ t *testing.T }

func (r failingReader) Read([]byte) (int, error) {
	r.t.Errorf("stdin was read")
	return 0, io.EOF
}

// confirmCmd is a test command that asks confirm's question, as a deleting
// command does, and prints the answer.
func confirmCmd(a *app) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use: "ask",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ok, err := a.confirm(cmd.Context(), `"Buy milk" (a3f9)`, `Delete "Buy milk" (a3f9)?`, yes)
			if err != nil {
				return err
			}
			if !ok {
				return a.cancelled()
			}
			_, err = io.WriteString(a.env.Stdout, "deleted\n")
			return err
		},
	}
	addConfirmFlags(cmd, &yes)
	return cmd
}

func TestConfirm(t *testing.T) {
	const question = `Delete "Buy milk" (a3f9)? [y/N] `
	terminal := func(e *Env) { e.StdinTerminal, e.StderrTerminal = true, true }
	rows := []struct {
		name   string
		stdin  string
		flags  []string
		env    func(*Env)
		noRead bool // stdin must not be read
		code   int
		stdout string
		stderr string
	}{
		{name: "y", stdin: "y\n", env: terminal, stdout: "deleted\n", stderr: question},
		{name: "yes", stdin: "yes\n", env: terminal, stdout: "deleted\n", stderr: question},
		{name: "Y", stdin: "Y\n", env: terminal, stdout: "deleted\n", stderr: question},
		{name: "YES", stdin: "YES\n", env: terminal, stdout: "deleted\n", stderr: question},
		{name: "spaces around y", stdin: " y \n", env: terminal, stdout: "deleted\n", stderr: question},
		{name: "y and a carriage return", stdin: "y\r\n", env: terminal, stdout: "deleted\n", stderr: question},
		{name: "n", stdin: "n\n", env: terminal, code: ExitFailure, stderr: question + "Nothing was deleted.\n"},
		{name: "an empty line", stdin: "\n", env: terminal, code: ExitFailure, stderr: question + "Nothing was deleted.\n"},
		{name: "maybe", stdin: "maybe\n", env: terminal, code: ExitFailure, stderr: question + "Nothing was deleted.\n"},
		{name: "yy", stdin: "yy\n", env: terminal, code: ExitFailure, stderr: question + "Nothing was deleted.\n"},
		{name: "yes please", stdin: "yes please\n", env: terminal, code: ExitFailure, stderr: question + "Nothing was deleted.\n"},
		{name: "end of input", stdin: "", env: terminal, code: ExitFailure, stderr: question + "\nNothing was deleted.\n"},
		{name: "y then end of input, no newline", stdin: "y", env: terminal, code: ExitFailure,
			stderr: question + "\nNothing was deleted.\n"},
		{name: "-y", flags: []string{"-y"}, env: terminal, noRead: true, stdout: "deleted\n"},
		{name: "--yes", flags: []string{"--yes"}, env: terminal, noRead: true, stdout: "deleted\n"},
		{name: "--force", flags: []string{"--force"}, env: terminal, noRead: true, stdout: "deleted\n"},
		{name: "no terminal, no flag", noRead: true, code: ExitUsage,
			stderr: `error: not deleting "Buy milk" (a3f9): there is no terminal to ask on; pass --yes to delete without asking` + "\n" +
				"Run 'gray ask --help' for usage.\n"},
		{name: "stdin a terminal, stderr not", env: func(e *Env) { e.StdinTerminal = true }, noRead: true, code: ExitUsage,
			stderr: `error: not deleting "Buy milk" (a3f9): there is no terminal to ask on; pass --yes to delete without asking` + "\n" +
				"Run 'gray ask --help' for usage.\n"},
		{name: "stderr a terminal, stdin not", env: func(e *Env) { e.StderrTerminal = true }, noRead: true, code: ExitUsage,
			stderr: `error: not deleting "Buy milk" (a3f9): there is no terminal to ask on; pass --yes to delete without asking` + "\n" +
				"Run 'gray ask --help' for usage.\n"},
		{name: "no terminal, --yes", flags: []string{"--yes"}, noRead: true, stdout: "deleted\n"},
		{name: "no terminal, --force", flags: []string{"--force"}, noRead: true, stdout: "deleted\n"},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			if tt.noRead {
				e.env.Stdin = failingReader{t}
			} else {
				e.env.Stdin = strings.NewReader(tt.stdin)
			}
			if tt.env != nil {
				tt.env(&e.env)
			}
			r := e.runWith(context.Background(), []func(*app) *cobra.Command{confirmCmd}, append([]string{"ask"}, tt.flags...)...)
			assert.Equal(t, tt.code, r.code, "stderr: %s", r.stderr)
			assert.Equal(t, tt.stdout, r.stdout, "the question never goes to stdout")
			assert.Equal(t, tt.stderr, r.stderr)
		})
	}
}

// Without a terminal, confirm refuses at once: it never waits on a pipe
// that nobody writes.
func TestConfirmNeverWaitsWithoutATerminal(t *testing.T) {
	for _, env := range []func(*Env){
		func(*Env) {},
		func(e *Env) { e.StdinTerminal = true },
		func(e *Env) { e.StderrTerminal = true },
	} {
		pr, pw := io.Pipe()
		t.Cleanup(func() { _ = pw.Close() })
		e := newTestEnv(t)
		e.env.Stdin = pr
		env(&e.env)
		done := make(chan result, 1)
		go func() {
			done <- e.runWith(context.Background(), []func(*app) *cobra.Command{confirmCmd}, "ask")
		}()
		select {
		case r := <-done:
			assert.Equal(t, ExitUsage, r.code)
			assert.Contains(t, r.stderr, "pass --yes")
		case <-time.After(2 * time.Second):
			t.Fatal("confirm waited for input without a terminal")
		}
	}
}

// confirm reads one line, and nothing after it.
func TestConfirmReadsOneLine(t *testing.T) {
	e := newTestEnv(t)
	stdin := strings.NewReader("y\nmore input\n")
	e.env.Stdin = stdin
	e.env.StdinTerminal, e.env.StderrTerminal = true, true
	var stderr bytes.Buffer
	e.env.Stderr = &stderr
	a := &app{env: e.env.withDefaults()}
	ok, err := a.confirm(context.Background(), "x", "Delete x?", false)
	require.NoError(t, err)
	assert.True(t, ok)
	rest, err := io.ReadAll(stdin)
	require.NoError(t, err)
	assert.Equal(t, "more input\n", string(rest))
}

// An interrupt while the question waits ends it at once, deleting nothing.
func TestConfirmHonoursCancellation(t *testing.T) {
	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pw.Close() })
	e := newTestEnv(t)
	e.env.Stdin = pr
	e.env.StdinTerminal, e.env.StderrTerminal = true, true
	a := &app{env: e.env.withDefaults()}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := a.confirm(ctx, "x", "Delete x?", false)
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		assert.True(t, errors.Is(err, context.Canceled), "%v", err)
	case <-time.After(deadline):
		t.Fatal("confirm did not end when interrupted")
	}
}

// The question is cleaned, and on a narrow terminal wrapped, every line
// after its first indented, so that a title cannot forge a line of its
// own.
func TestConfirmCleansTheQuestion(t *testing.T) {
	ask := func(question string, width int) string {
		e := newTestEnv(t)
		e.env.Stdin = strings.NewReader("n\n")
		e.env.StdinTerminal, e.env.StderrTerminal = true, true
		e.env.ErrWidth = width
		var stderr bytes.Buffer
		e.env.Stderr = &stderr
		a := &app{env: e.env.withDefaults()}
		ok, err := a.confirm(context.Background(), "x", question, false)
		require.NoError(t, err)
		assert.False(t, ok)
		return stderr.String()
	}
	assert.Equal(t, "Delete \"Buy \U0000FFFD[31mmilk error: forged\" (a3f9)? [y/N] ",
		ask("Delete \"Buy \x1b[31mmilk\nerror: forged\" (a3f9)?", 0))
	assert.Equal(t, "Delete 2 tasks: \"Buy milk\" (a3f9),\n  \"Water plants\" (7c21)? [y/N] ",
		ask(`Delete 2 tasks: "Buy milk" (a3f9), "Water plants" (7c21)?`, 40))
}

func TestConfirmFlagsHelp(t *testing.T) {
	e := newTestEnv(t)
	r := e.runWith(context.Background(), []func(*app) *cobra.Command{confirmCmd}, "ask", "--help")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Contains(t, r.stdout, "-y, --yes")
	assert.Contains(t, r.stdout, "--force")
}
