package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/internal/cli/signin"
	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/internal/cli/termtext"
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

gray login prints which it used, and the account it signed in as.

On macOS gray cannot tell before you sign in whether the keychain is
locked where macOS cannot ask for its password, as in a session over SSH:
storing the sign-in then fails after the browser. In such a session, set
GRAY_TOKEN_STORE=file, or unlock the keychain first with
security unlock-keychain.`,
		Example: "  gray login\n  gray login --no-browser",
		Args:    cobra.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return a.login(cmd.Context(), noBrowser) },
	}
	cmd.Flags().BoolVar(&noBrowser, "no-browser", false, "print the address to open in a browser, and read back the address it ends at")
	return cmd
}

func newLogoutCmd(a *app) *cobra.Command {
	var forget bool
	cmd := &cobra.Command{
		Use:   "logout",
		Short: "Remove this machine's sign-in for the server",
		Long: `Removes this machine's stored sign-in for the server. The session at the
identity service is not revoked; it ends when its refresh token expires.

It sends nothing to the server or to the identity service, and succeeds
when there is no sign-in to remove. It removes every copy, in the keychain
and in the file, whatever GRAY_TOKEN_STORE says.

gray also remembers which account last signed in to the server: its id at
the server and its name, no secret, in a file named account in the
server's directory under gray's configuration directory
(servers/<a hash of the server's address>/account). logout keeps it, since
it is how the next gray login can tell you that a different account signed
in. --forget removes it too.`,
		Example: "  gray logout\n  gray logout --forget",
		Args:    cobra.NoArgs,
		// Signing out must work whatever config.toml holds, as long as the
		// server is known.
		Annotations: map[string]string{annConfigFileOptional: "true"},
		RunE:        func(cmd *cobra.Command, _ []string) error { return a.logout(cmd.Context(), forget) },
	}
	cmd.Flags().BoolVar(&forget, "forget", false, "also forget the account last signed in to the server")
	return cmd
}

func newWhoamiCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Show the server and the account signed in to it",
		Long: `Show the server, the account signed in to it (its username at the identity
service), and the account's time zone. With --json, print the server's
answer to GET /api/v1/me.`,
		Example: "  gray whoami\n  gray whoami --json",
		Args:    cobra.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return a.whoami(cmd.Context()) },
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
	// A sign-in that could not be kept is refused now, before the browser
	// opens and identity spends a code on it.
	if err := st.Ready(); err != nil {
		return err
	}
	id, err := checkedIdentity(ctx, a.publicClient(server), server)
	if err != nil {
		return err
	}
	o := signin.LoginOptions{
		Identity:    id,
		OpenBrowser: a.env.OpenBrowser,
		PageDir:     a.env.PageDir,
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
	// The decision: the listener closes, and with it the last word on
	// whether the sign-in address was asked for twice. Nothing that comes
	// later can change it, and nothing is stored before it. An intruded
	// sign-in ends here, whatever GET /me answered.
	if err := pending.Close(); err != nil {
		return err
	}
	if meErr != nil {
		if refusedSignIn(meErr) {
			// Not invited, or refused even after renewing: nothing to keep.
			var api *client.APIError
			errors.As(meErr, &api)
			return &notKeptError{err: api}
		}
		// The account the sign-in is for is what gray names on its last
		// line, the person's one sign of a sign-in as someone else: one the
		// server did not confirm is not kept, whatever kept the server from
		// answering.
		return &unconfirmedError{err: meErr}
	}
	tokens, ok := mem.Tokens()
	if !ok {
		return fmt.Errorf("signed in to %s, but the sign-in ended before it could be stored; nothing was stored: run gray login again", server)
	}
	// Only the store's write holds the lock: the browser's wait and the
	// check with the server spend nothing another gray could be spending.
	if err := a.withLock(ctx, server, func() error { return st.Save(tokens) }); err != nil {
		return fmt.Errorf("storing the sign-in: %w", err)
	}

	name := whoName(me.Value)
	if last, ok, err := st.LastAccount(); err == nil && ok && last.ID != me.Value.ID.String() {
		a.notice(fmt.Sprintf("This is a different account from the one last signed in here (%s → %s).",
			termtext.CleanCut(last.Name, maxShown), name))
	}
	if err := st.SaveAccount(store.Account{ID: me.Value.ID.String(), Name: name}); err != nil {
		a.notice("note: could not record which account signed in: " + err.Error())
	}
	if a.prefs.JSON {
		return render.JSON(a.env.Stdout, me.Raw)
	}
	where := "The sign-in is stored in the keychain."
	if k, _, err := st.Kind(); err == nil && k == store.KindFile {
		where = "The sign-in is stored in " + termtext.CleanCut(st.TokensPath(), maxShown) + ", readable only by you."
	}
	// The account is the last line, where a sign-in as the wrong person is
	// noticed.
	_, err = fmt.Fprintf(a.env.Stdout, "%s\nSigned in to %s as %s.\n", where, termtext.Clean(server.String()), name)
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

// unconfirmedError is a sign-in whose account the server did not confirm
// (GET /me failed without refusing it): it is not kept.
type unconfirmedError struct{ err error }

func (e *unconfirmedError) Error() string {
	return "could not confirm which account signed in; nothing was stored; run gray login again (" + e.err.Error() + ")"
}
func (e *unconfirmedError) Unwrap() error { return e.err }

// notKeptError is the server's refusal of a sign-in login has just made,
// and removed again.
type notKeptError struct{ err *client.APIError }

func (e *notKeptError) Error() string { return e.err.Error() + "; the sign-in was not kept" }
func (e *notKeptError) Unwrap() error { return e.err }

func (a *app) logout(ctx context.Context, forget bool) error {
	server, err := a.server()
	if err != nil {
		return err
	}
	// logout removes every copy whatever GRAY_TOKEN_STORE says, so a value
	// it cannot read does not stop it.
	st, err := a.storeChoosing(server, true)
	if err != nil {
		return err
	}
	var was bool
	err = a.withLock(ctx, server, func() error {
		_, recorded, kerr := st.Kind()
		was = recorded || kerr != nil
		if err := st.Delete(); err != nil {
			return err
		}
		if forget {
			return st.ForgetAccount()
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("signing out of %s: %w", server, err)
	}
	if a.prefs.JSON {
		return nil
	}
	var msg string
	switch {
	case was && forget:
		msg = "Signed out of %s on this machine, and forgot the account last signed in here.\n"
	case was:
		msg = "Signed out of %s on this machine.\n"
	case forget:
		msg = "Not signed in to %s; forgot the account last signed in here.\n"
	default:
		msg = "Not signed in to %s.\n"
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
		return render.JSON(a.env.Stdout, me.Raw)
	}
	server, err := a.server()
	if err != nil {
		return err
	}
	return render.KeyValues(a.env.Stdout, [][2]string{
		{"Server", server.String()},
		{"User", whoName(me.Value)},
		{"Timezone", termtext.CleanCut(me.Value.Timezone, maxShown)},
	}, a.renderOptions(&me.Value))
}

// whoName is the name gray shows for the signed-in account: its username
// at the identity service, else its display name (an account created
// before the server returned usernames), else "(no username)". It is the
// server's text, cleaned for the terminal; a name that shows nothing
// visible (white space, invisible characters, only what cleaning
// replaced) counts as none.
func whoName(u wire.User) string {
	if name := termtext.CleanCut(u.Username, maxShown); termtext.Visible(name) {
		return name
	}
	if u.DisplayName != nil {
		if name := termtext.CleanCut(*u.DisplayName, maxShown); termtext.Visible(name) {
			return name
		}
	}
	return "(no username)"
}

// maxShown bounds one value of the server's that gray shows on a line, in
// columns.
const maxShown = 200
