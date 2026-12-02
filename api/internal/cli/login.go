package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"text/tabwriter"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/signin"
	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/wire"
)

func newLoginCmd(a *app) *cobra.Command {
	var noBrowser bool
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Sign in to the server through your browser",
		Long: `Sign in to the server through your browser, and stay signed in on this
machine.

gray opens your browser at the identity service's sign-in page and waits
up to 3 minutes for it to come back to gray, on 127.0.0.1. With
--no-browser it prints the address to open instead, in any browser on any
machine, and reads back the address the browser ends at, which you paste.
It needs a terminal either way.

The sign-in is stored in this machine's keychain where there is one, and
otherwise in a file in gray's configuration directory that only you can
read. GRAY_TOKEN_STORE chooses:

  GRAY_TOKEN_STORE=file       the file, never the keychain (for example over
                              SSH, where the keychain cannot be unlocked)
  GRAY_TOKEN_STORE=keychain   the keychain; where there is none, an error

gray login prints which it used, and the account it signed in as.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return a.login(cmd.Context(), noBrowser) },
	}
	cmd.Flags().BoolVar(&noBrowser, "no-browser", false, "print the address to open in a browser, and read back the address it ends at")
	return cmd
}

func newLogoutCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Remove this machine's sign-in for the server",
		Long: `Removes this machine's stored sign-in for the server. The session at the
identity service is not revoked; it ends when its refresh token expires.

It sends nothing to the server or to the identity service, and succeeds
when there is no sign-in to remove.`,
		Args: cobra.NoArgs,
		// Signing out must work whatever config.toml holds, as long as the
		// server is known.
		Annotations: map[string]string{annConfigFileOptional: "true"},
		RunE:        func(cmd *cobra.Command, _ []string) error { return a.logout(cmd.Context()) },
	}
}

func newWhoamiCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Show the server and the account signed in to it",
		Long: `Show the server, the account signed in to it (its username at the identity
service), and the account's time zone. With --json, print the server's
answer to GET /api/v1/me.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return a.whoami(cmd.Context()) },
	}
}

// msgNeedsTerminal is login's refusal without a terminal: it would open a
// browser and wait, or read a pasted address, with nobody there.
const msgNeedsTerminal = "gray login needs a terminal: it opens a browser and waits for it to come back"

func (a *app) login(ctx context.Context, noBrowser bool) error {
	if !a.env.StdinTerminal || !a.env.StderrTerminal {
		return &UsageError{Msg: msgNeedsTerminal}
	}
	server, err := a.server()
	if err != nil {
		return err
	}
	st, err := a.store(server)
	if err != nil {
		return err
	}
	id, err := checkedIdentity(ctx, a.publicClient(server), server)
	if err != nil {
		return err
	}
	o := signin.LoginOptions{
		Identity:    id,
		OpenBrowser: a.env.OpenBrowser,
		Paste:       a.env.Stdin,
		Prompt:      a.env.Stderr,
		Listen:      a.env.Listen,
		HTTP:        a.env.HTTP,
		Wait:        a.env.LoginWait,
		Now:         a.env.Now,
		After:       a.env.After,
	}
	if noBrowser {
		o.OpenBrowser = nil
	}
	pending, err := signin.LoginOpen(ctx, o)
	if err != nil {
		return err
	}
	// The listener serves until login has its result: a second request
	// for the sign-in address before then means the sign-in may not be
	// this person's, and nothing of it is kept.
	defer func() { _ = pending.Close() }()

	// The server confirms the sign-in before anything is stored, so that
	// no other gray can use it, and no crash can leave it, before it is
	// known to be this person's: GET /me with the tokens in memory (a
	// refresh meanwhile stays in memory too).
	mem := signin.NewMemorySession(pending.Tokens(), signin.SessionOptions{
		Identity: func(context.Context) (signin.Identity, error) { return id, nil },
		HTTP:     a.env.HTTP,
		Now:      a.env.Now,
		Notice:   a.notice,
	})
	me, meErr := a.newClient(server, mem).Me(ctx)
	// Whatever GET /me answered, an intruded sign-in ends here, with
	// nothing stored.
	if err := pending.Taken(); err != nil {
		return err
	}
	if meErr != nil && refusedSignIn(meErr) {
		// Not invited, or refused even after renewing: nothing to keep.
		var api *client.APIError
		errors.As(meErr, &api)
		return &notKeptError{err: api}
	}
	tokens, ok := mem.Tokens()
	if !ok {
		return fmt.Errorf("signed in to %s, but the sign-in ended before it could be stored: %w", server, meErr)
	}
	// Only the store's write holds the lock: the browser's wait and the
	// check with the server spend nothing another gray could be spending.
	if err := a.withLock(ctx, server, func() error { return st.Save(tokens) }); err != nil {
		return fmt.Errorf("storing the sign-in: %w", err)
	}
	// The last check, as the listener closes: a second request for the
	// address since the store's write means it must go again.
	if err := pending.Close(); err != nil {
		if derr := a.withLock(ctx, server, st.Delete); derr != nil {
			return errors.Join(fmt.Errorf("%w; and the sign-in stored meanwhile could not be removed", err), derr)
		}
		return fmt.Errorf("%w (the sign-in stored meanwhile was removed)", err)
	}
	if meErr != nil {
		// Any other failure may be the server's passing trouble: the
		// sign-in is kept.
		return fmt.Errorf("signed in to %s, but it could not say as whom: %w", server, meErr)
	}

	name := whoName(me.Value)
	if last, ok, err := st.LastAccount(); err == nil && ok && last.ID != me.Value.ID.String() {
		a.notice(fmt.Sprintf("This is a different account from the one last signed in here (%s → %s).",
			cleanLine(last.Name, maxShown), name))
	}
	if err := st.SaveAccount(store.Account{ID: me.Value.ID.String(), Name: name}); err != nil {
		a.notice("note: could not record which account signed in: " + err.Error())
	}
	if a.prefs.JSON {
		return writeRaw(a.env.Stdout, me.Raw)
	}
	where := "The sign-in is stored in the keychain."
	if k, _, err := st.Kind(); err == nil && k == store.KindFile {
		where = "The sign-in is stored in " + st.TokensPath() + ", readable only by you."
	}
	// The account is the last line, where a sign-in as the wrong person is
	// noticed.
	_, err = fmt.Fprintf(a.env.Stdout, "%s\nSigned in to %s as %s.\n", where, server, name)
	return err
}

// refusedSignIn reports whether GET /me's error is the server refusing the
// account (403: not invited) or the sign-in itself (401 even after
// renewing it): a sign-in with nothing worth keeping.
func refusedSignIn(err error) bool {
	var api *client.APIError
	return errors.As(err, &api) &&
		((api.Status == http.StatusForbidden && api.Code == client.CodeUnauthorized) || api.SignInRejected())
}

// notKeptError is the server's refusal of a sign-in login has just made,
// and removed again.
type notKeptError struct{ err *client.APIError }

func (e *notKeptError) Error() string { return e.err.Error() + "; the sign-in was not kept" }
func (e *notKeptError) Unwrap() error { return e.err }

func (a *app) logout(ctx context.Context) error {
	server, err := a.server()
	if err != nil {
		return err
	}
	st, err := a.store(server)
	if err != nil {
		return err
	}
	var was bool
	err = a.withLock(ctx, server, func() error {
		_, recorded, kerr := st.Kind()
		was = recorded || kerr != nil
		return st.Delete()
	})
	if err != nil {
		return fmt.Errorf("signing out of %s: %w", server, err)
	}
	if a.prefs.JSON {
		return nil
	}
	msg := "Not signed in to %s.\n"
	if was {
		msg = "Signed out of %s on this machine.\n"
	}
	_, err = fmt.Fprintf(a.env.Stdout, msg, server)
	return err
}

func (a *app) whoami(ctx context.Context) error {
	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	me, err := c.Me(ctx)
	if err != nil {
		return err
	}
	if a.prefs.JSON {
		return writeRaw(a.env.Stdout, me.Raw)
	}
	server, err := a.server()
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(a.env.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "Server\t%s\n", server)
	fmt.Fprintf(tw, "User\t%s\n", whoName(me.Value))
	fmt.Fprintf(tw, "Timezone\t%s\n", cleanLine(me.Value.Timezone, maxShown))
	return tw.Flush()
}

// whoName is the name gray shows for the signed-in account: its username
// at the identity service, else its display name (an account created
// before the server returned usernames), else "(no username)". It is the
// server's text, cleaned for the terminal.
func whoName(u wire.User) string {
	if name := cleanLine(u.Username, maxShown); strings.TrimSpace(name) != "" {
		return name
	}
	if u.DisplayName != nil {
		if name := cleanLine(*u.DisplayName, maxShown); strings.TrimSpace(name) != "" {
			return name
		}
	}
	return "(no username)"
}

// writeRaw writes a body the server sent exactly, ending with one newline:
// --json output is never altered.
func writeRaw(w io.Writer, raw []byte) error {
	if len(raw) == 0 || raw[len(raw)-1] != '\n' {
		raw = append(raw[:len(raw):len(raw)], '\n')
	}
	if _, err := w.Write(raw); err != nil {
		return fmt.Errorf("writing: %w", err)
	}
	return nil
}

// maxShown bounds one value of the server's that gray shows on a line.
const maxShown = 200

// cleanLine makes text from the server or identity one line that is safe
// on a terminal, of at most max runes (Global Constraints): control
// characters (C0, DEL, C1), Unicode's bidirectional controls and invalid
// UTF-8 become U+FFFD; tab, carriage return and newline become a space;
// text cut short ends in "…". Task 6's render.Clean takes its place.
func cleanLine(s string, max int) string {
	keep := max
	if utf8.RuneCountInString(s) > max {
		keep = max - 1
	}
	var b strings.Builder
	n := 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if n == keep {
			b.WriteRune('…')
			break
		}
		n++
		switch {
		case r == '\t' || r == '\r' || r == '\n':
			b.WriteByte(' ')
		case r == utf8.RuneError && size <= 1, unicode.IsControl(r), isBidiControl(r):
			b.WriteRune(utf8.RuneError)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// isBidiControl reports whether r is one of Unicode's bidirectional
// formatting characters.
func isBidiControl(r rune) bool {
	switch {
	case r == 0x061C, r == 0x200E, r == 0x200F:
		return true
	case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
		return true
	}
	return false
}
