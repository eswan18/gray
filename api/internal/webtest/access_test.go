package webtest

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
)

// grayUsers counts the server's users for identity's sub.
func (h *Harness) grayUsers(sub string) int {
	h.T.Helper()
	var n int
	require.NoError(h.T, h.DB.Owner.QueryRow(context.Background(),
		`SELECT count(*) FROM gray.users WHERE idp_user_id = $1`, sub).Scan(&n))
	return n
}

// ownerTab is a browser of the owner's own, signed in, on the Access page,
// reached from the account menu.
func (h *Harness) ownerTab(sub string) *Tab {
	h.T.Helper()
	owner := h.NewTab()
	owner.Go("/")
	owner.ClickToSignIn(Button("Sign in"), sub, "owner")
	owner.signedIn(sub, "owner")
	owner.WaitVisible(Field("Add a task"))
	owner.Click(Button("Account"))
	owner.Click(MenuItem("Access"))
	owner.WaitURL("/access")
	owner.WaitVisible(ScreenHeading("Access"))
	return owner
}

// TestAskingForAccess: an account that may not use Gray signs in, comes
// back to /?error=not_invited signed in but with no Gray user, and asks,
// with a note; coming back later it sees its request waiting, not the
// button. The owner, in a browser of their own, approves it on the Access
// page; the account's page, asked to check again, then opens Gray, and
// only now has the server made it a user.
func TestAskingForAccess(t *testing.T) {
	ownerSub := idptest.NewSub()
	h := New(t, Owners(ownerSub))
	h.Go("/")
	stranger := idptest.NewSub()
	h.ClickToSignIn(Button("Sign in"), stranger, "sam")
	h.WaitVisible(ScreenHeading("Ask to use Gray"))
	// The app takes the error out of the address, so the address is
	// checked in the documents the tab loaded.
	h.WaitURL("/")
	var refusedAt []string
	for _, d := range h.Documents() {
		if strings.HasSuffix(d.URL, "/?error=not_invited") {
			refusedAt = append(refusedAt, d.URL)
		}
	}
	assert.Equal(t, []string{h.URL + "/?error=not_invited"}, refusedAt, "sign-in came back to /?error=not_invited")
	h.Axe("asking for access")
	h.Type(Field("A note for the owner (optional)"), "It's Sam, from the climbing gym.")
	h.Click(Button("Request access"))
	h.WaitVisible(ScreenHeading("Your request is waiting"))
	assert.Zero(t, h.grayUsers(stranger), "an account without access got a Gray user")

	// Coming back: the request, not the button.
	h.Reload()
	h.WaitVisible(ScreenHeading("Your request is waiting"))
	assert.Zero(t, h.Count(Button("Request access")))
	h.Axe("a request waiting")

	owner := h.ownerTab(ownerSub)
	owner.WaitText("It's Sam, from the climbing gym.")
	owner.Axe("the Access page")
	owner.Click(Button("Approve “sam”").Within(Section("Requests")))
	owner.WaitText("Let in “sam”.")
	owner.WaitVisible(Button("Revoke “sam”").Within(Section("Let in")))

	// Reloaded since the sign-in, the page holds no refusal: once /me
	// answers, the app opens.
	h.Click(Button("Check again"))
	h.WaitVisible(Field("Add a task"))
	assert.Equal(t, 1, h.grayUsers(stranger), "let in, the account is a Gray user")

	for _, tab := range []*Tab{h.Tab, owner} {
		tab.RequireNoCSPViolations()
		tab.RequireCleanConsole()
	}
}

// TestADeclinedRequest: the owner declines a request; the account is then
// told only that it is not invited, and cannot ask again, now or after a
// reload, and has no Gray user.
func TestADeclinedRequest(t *testing.T) {
	ownerSub := idptest.NewSub()
	h := New(t, Owners(ownerSub))
	h.Go("/")
	stranger := idptest.NewSub()
	h.ClickToSignIn(Button("Sign in"), stranger, "kim")
	h.Click(Button("Request access"))
	h.WaitVisible(ScreenHeading("Your request is waiting"))

	owner := h.ownerTab(ownerSub)
	owner.Click(Button("Decline “kim”").Within(Section("Requests")))
	owner.WaitText("Declined “kim”.")
	owner.WaitVisible(Button("Approve “kim”").Within(Section("Turned away")))

	h.Click(Button("Check again"))
	h.WaitVisible(ScreenHeading("This account isn't invited"))
	h.WaitText("Gray is invite-only, and the account you signed in with isn't on the list.")
	assert.Zero(t, h.Count(Button("Request access")))
	h.Reload()
	h.WaitVisible(ScreenHeading("This account isn't invited"))
	assert.Zero(t, h.Count(Button("Request access")))
	h.WaitVisible(Button("Sign out"))
	assert.Zero(t, h.grayUsers(stranger))

	for _, tab := range []*Tab{h.Tab, owner} {
		tab.RequireNoCSPViolations()
		tab.RequireCleanConsole()
	}
}
