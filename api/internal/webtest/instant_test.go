package webtest

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/page"
	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/testdb"
	"github.com/eswan18/gray/api/wire"
)

// Opening at once: the Overview painted from
// the snapshot this browser keeps, before the database has answered; the
// shell and its skeletons where there is none; and never another account's
// titles, at any frame. The server is made cold (Cold) and its database
// held asleep (testdb.Proxy) at the steps a flow chooses; the flows assert
// what the page shows while the proxy holds a connection, and counts,
// never times.

// banner is the page's header; tasks is main, the landmark "Tasks".
var (
	banner = Role("banner", "")
	tasks  = Role("main", "Tasks")
)

// keepSwitch is the account menu's switch for the snapshot.
var keepSwitch = Role("menuitemcheckbox", "Keep my tasks on this device for faster opening")

// The words the page says while it opens.
const (
	updating = "Updating your tasks"
	loading  = "Loading your tasks…"
	rowsWait = "Your tasks are updating."
	nothing  = "Nothing yet"
)

// seedOverview gives u four tasks whose titles begin with who: two due
// today, the Overview's first section, one in three days and one undated
// (Beyond), and returns their titles, today's first.
func seedOverview(t *testing.T, h *Harness, u *User, who string) []string {
	t.Helper()
	today := h.Me(u).Today
	soon := addDays(t, today, 3)
	titles := []string{who + " waters the ferns", who + " calls the plumber", who + " returns the books",
		who + " learns the banjo"}
	h.CreateTask(u, wire.TaskCreate{Title: titles[0], DueDate: &today})
	h.CreateTask(u, wire.TaskCreate{Title: titles[1], DueDate: &today})
	h.CreateTask(u, wire.TaskCreate{Title: titles[2], DueDate: &soon})
	h.CreateTask(u, wire.TaskCreate{Title: titles[3]})
	return titles
}

// keptRecord is what the app keeps under gray:snapshot (web/src/lib/
// snapshot.ts), as far as the flows read it.
type keptRecord struct {
	Tag     string `json:"tag"`
	User    string `json:"user"`
	SavedAt int64  `json:"savedAt"`
	Me      struct {
		Timezone string `json:"timezone"`
	} `json:"me"`
	Home struct {
		Today    string `json:"today"`
		Sections []struct {
			Tasks []struct {
				Title       string  `json:"title"`
				Description *string `json:"description"`
			} `json:"tasks"`
		} `json:"sections"`
	} `json:"home"`
}

// titles are the titles of every task the record holds.
func (r *keptRecord) titles() []string {
	var out []string
	for _, s := range r.Home.Sections {
		for _, t := range s.Tasks {
			out = append(out, t.Title)
		}
	}
	return out
}

// kept is the page's origin's snapshot now, as stored, nil when there is
// none.
func (tab *Tab) kept() *keptRecord {
	tab.t.Helper()
	var raw *string
	tab.Eval(`localStorage.getItem("gray:snapshot")`, &raw)
	if raw == nil {
		return nil
	}
	var r keptRecord
	if err := json.Unmarshal([]byte(*raw), &r); err != nil {
		tab.fail("the stored snapshot is not a record: %v", err)
	}
	return &r
}

// waitKept waits until the stored snapshot holds every one of titles, and
// returns it.
func (tab *Tab) waitKept(titles ...string) *keptRecord {
	tab.t.Helper()
	var got *keptRecord
	tab.waitUntil(fmt.Sprintf("the snapshot to be kept with %q", titles), func(ctx context.Context) (bool, error) {
		raw, err := chromedp.Run(ctx, chromedp.Evaluate[string](`localStorage.getItem("gray:snapshot") || ""`))
		if err != nil || raw == "" {
			return false, err
		}
		var r keptRecord
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			return false, err
		}
		for _, want := range titles {
			found := false
			for _, have := range r.titles() {
				found = found || have == want
			}
			if !found {
				return false, nil
			}
		}
		got = &r
		return true, nil
	})
	return got
}

// pageTag is the account tag the page carries (<meta name="gray-account">),
// "" for none.
func (tab *Tab) pageTag() string {
	tab.t.Helper()
	var tag string
	tab.Eval(`(document.querySelector('meta[name="gray-account"]') || { content: "" }).content`, &tag)
	return tag
}

// spokenText is a function, called on an element, that returns the text
// a screen reader hears of it: every text inside but what is hidden from
// assistive technology.
const spokenText = `function () {
	let s = "";
	const walk = document.createTreeWalker(this, NodeFilter.SHOW_TEXT);
	for (let n = walk.nextNode(); n !== null; n = walk.nextNode()) {
		if (n.parentElement.closest('[aria-hidden="true"]') === null) s += n.data;
	}
	return s.trim();
}`

// statuses are what each status inside container says now, rendered or
// not: an empty status has no box.
func (tab *Tab) statuses(ctx context.Context, container El) ([]found, []string, error) {
	all, err := tab.query(ctx, Role("status", "").Within(container))
	if err != nil {
		return nil, nil, err
	}
	says := make([]string, len(all))
	for i, f := range all {
		if err := tab.callOn(ctx, f.backend, spokenText, &says[i]); err != nil {
			return nil, nil, err
		}
	}
	return all, says, nil
}

// waitStatus waits until a status inside container says text, and returns
// it.
func (tab *Tab) waitStatus(container El, text string) found {
	tab.t.Helper()
	var got found
	tab.waitUntil(fmt.Sprintf("a status in %s to say %q", container, text), func(ctx context.Context) (bool, error) {
		all, says, err := tab.statuses(ctx, container)
		if err != nil {
			return false, err
		}
		for i, s := range says {
			if s == text {
				got = all[i]
				return true, nil
			}
		}
		return false, nil
	})
	return got
}

// waitMark waits until the header's updating mark says text: "" when it
// says nothing.
func (tab *Tab) waitMark(text string) {
	tab.t.Helper()
	tab.waitUntil(fmt.Sprintf("the header's mark to say %q", text), func(ctx context.Context) (bool, error) {
		_, says, err := tab.statuses(ctx, banner)
		if err != nil {
			return false, err
		}
		if len(says) != 1 {
			return false, fmt.Errorf("the header holds %d statuses, not one", len(says))
		}
		return says[0] == text, nil
	})
}

// busy reports whether e is inside a region marked aria-busy.
func (tab *Tab) busy(e El) bool {
	tab.t.Helper()
	var b bool
	tab.measure(e, `function () { return this.closest('[aria-busy="true"]') !== null; }`, &b)
	return b
}

// skeletonHeadingTop is the top of the first heading's bar in the skeleton
// whose status says text: where the first section's heading will be. The
// bars are hidden from assistive technology, so no role names them; the
// status does, and the bar is the first data-placeholder of its region
// (web/src/ui/skeleton.tsx), measured as the line it stands for (its
// TextBar, the bar's parent).
func (tab *Tab) skeletonHeadingTop(text string) float64 {
	tab.t.Helper()
	f := tab.waitStatus(tasks, text)
	ctx, cancel := tab.step()
	defer cancel()
	var top *float64
	if err := tab.callOn(ctx, f.backend, `function () {
		const region = this.closest('[aria-busy="true"]');
		const bar = region && region.querySelector("[data-placeholder]");
		return bar ? bar.parentElement.getBoundingClientRect().top : null;
	}`, &top); err != nil {
		tab.fail("the skeleton's first bar: %v", err)
	}
	if top == nil {
		tab.fail("the skeleton saying %q has no bar", text)
	}
	return *top
}

// skeletonFirstRowTop is the top of the first row's shape in the skeleton
// whose status says text: where the first section's first row will be.
func (tab *Tab) skeletonFirstRowTop(text string) float64 {
	tab.t.Helper()
	f := tab.waitStatus(tasks, text)
	ctx, cancel := tab.step()
	defer cancel()
	var top *float64
	if err := tab.callOn(ctx, f.backend, `function () {
		const row = this.closest('[aria-busy="true"]')?.querySelector("li");
		return row ? row.getBoundingClientRect().top : null;
	}`, &top); err != nil {
		tab.fail("the skeleton's first row: %v", err)
	}
	if top == nil {
		tab.fail("the skeleton saying %q has no row", text)
	}
	return *top
}

// shell is where the frame's parts are: quick add's field and the rail's
// width on desktop, the add button on a phone, the header, and the first
// section's heading.
type shell struct {
	Header, QuickAdd, Add Box
	Rail, Heading         float64
}

// shellOf measures the shell, its first section named first.
func (tab *Tab) shellOf(phone bool, first string) shell {
	tab.t.Helper()
	tab.WaitStill()
	s := shell{Header: tab.Box(banner), Heading: tab.Box(Heading(first).Within(Section(first))).Y}
	if phone {
		s.Add = tab.Box(Button("Add a task"))
	} else {
		s.QuickAdd = tab.Box(Field("Add a task"))
		s.Rail = tab.Box(railNav).Width
	}
	return s
}

// requireSameShell fails unless a and b are the same within half a pixel.
func requireSameShell(t *testing.T, what string, a, b shell) {
	t.Helper()
	near := func(x, y float64) bool { return x-y < 0.5 && y-x < 0.5 }
	same := func(p, q Box) bool {
		return near(p.X, q.X) && near(p.Y, q.Y) && near(p.Width, q.Width) && near(p.Height, q.Height)
	}
	if !same(a.Header, b.Header) || !same(a.QuickAdd, b.QuickAdd) || !same(a.Add, b.Add) || !near(a.Rail, b.Rail) ||
		!near(a.Heading, b.Heading) {
		t.Fatalf("webtest: %s: the frame moved:\n  %+v\n  %+v", what, a, b)
	}
}

// asleep makes the server cold with its database asleep and reloads the
// page, and waits until the proxy holds one of its connections: the page
// as it opens after a quiet spell, the database waking.
func (h *Harness) asleep(tab *Tab) *testdb.Proxy {
	h.T.Helper()
	proxy := h.Cold(generousConnect)
	proxy.Sleep()
	tab.Reload()
	proxy.WaitFor(h.T, stepTimeout, "a connection held", func(s testdb.ProxyStats) bool { return s.Held >= 1 })
	return proxy
}

// stillHeld fails unless the proxy still holds a connection: what the flow
// checked, it checked before the database answered.
func stillHeld(t *testing.T, proxy *testdb.Proxy) {
	t.Helper()
	require.GreaterOrEqual(t, proxy.Stats().Held, 1, "the database answered before the flow's checks ended")
}

// TestTheSnapshotOpensBeforeTheDatabaseAnswers: the Overview opened once
// is kept; opened again on a cold server whose database sleeps, its rows
// are there while the proxy holds the page's first connection, the header
// saying "Updating…", the sections busy and each row's check disabled; a
// task added meanwhile appears once the database wakes, the mark goes and
// the checks work. Quick add's box, the header, the rail's width and the
// first section's heading stay where they were before, during and after,
// and the welcome never shows, at any frame.
func TestTheSnapshotOpensBeforeTheDatabaseAnswers(t *testing.T) {
	snapshotBeforeTheDatabase(t, false)
}

// TestTheSnapshotOpensBeforeTheDatabaseAnswersOnAPhone is the same on a
// phone, whose frame is its header and add button.
func TestTheSnapshotOpensBeforeTheDatabaseAnswersOnAPhone(t *testing.T) {
	snapshotBeforeTheDatabase(t, true)
}

func snapshotBeforeTheDatabase(t *testing.T, phone bool) {
	h := New(t)
	u := h.SignIn("kept")
	if phone {
		h.Phone()
	}
	titles := seedOverview(t, h, u, "Kept")
	shown := titles[:2]
	h.Go("/")
	h.WaitVisible(Row(shown[0]).Within(Section("Today")))
	kept := h.waitKept(titles...)
	for _, s := range kept.Home.Sections {
		for _, task := range s.Tasks {
			assert.Nil(t, task.Description, "the snapshot keeps no description (%q)", task.Title)
		}
	}
	before := h.shellOf(phone, "Today")

	h.Watch()
	proxy := h.asleep(h.Tab)
	for _, title := range shown {
		h.WaitVisible(Row(title).Within(Section("Today")))
		assert.Equal(t, "true", h.State(Checkbox("Complete “" + title + "”"))["disabled"], "%q's check waits", title)
	}
	h.waitMark(updating)
	assert.True(t, h.busy(Section("Today")), "the sections are busy")
	during := h.shellOf(phone, "Today")
	today := h.Me(u).Today
	added := h.CreateTask(u, wire.TaskCreate{Title: "Added while it slept", DueDate: &today})
	assert.Zero(t, h.Count(Row(added.Title)))
	assert.Zero(t, h.Count(Heading(welcome)))
	stillHeld(t, proxy)

	proxy.Wake()
	h.WaitVisible(Row(added.Title).Within(Section("Today")))
	h.waitMark("")
	for _, title := range shown {
		h.WaitState(Checkbox("Complete “"+title+"”"), "disabled", "false")
	}
	after := h.shellOf(phone, "Today")
	requireSameShell(t, "the snapshot painted", before, during)
	requireSameShell(t, "the answer replacing the snapshot", during, after)
	h.requireNeverHeld(welcome)
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestWithoutASnapshotTheShellComesFirst: an account whose Overview was
// never kept here, opened on a cold server whose database sleeps: before
// GET /me has answered, the header with "Gray" and the search, the rail,
// and in main the skeleton, busy, its status saying "Loading your tasks…";
// no row, no account button, no "Nothing yet", no welcome. Once the
// database wakes the rows come, the first section's heading and first row
// where the skeleton's were.
func TestWithoutASnapshotTheShellComesFirst(t *testing.T) {
	shellBeforeMe(t, false)
}

// TestWithoutASnapshotTheShellComesFirstOnAPhone is the same on a phone,
// whose header holds "Go to" and the search's button.
func TestWithoutASnapshotTheShellComesFirstOnAPhone(t *testing.T) {
	shellBeforeMe(t, true)
}

// unkept signs a new person in, who has never had a task, so nothing is
// kept, waits for their welcome, and then gives them the Overview's tasks:
// their next open has a tag and no snapshot.
func unkept(t *testing.T, h *Harness, name string, phone bool) (*User, []string) {
	t.Helper()
	u := h.SignIn(name)
	if phone {
		h.Phone()
	}
	h.WaitVisible(Heading(welcome))
	h.WaitAPIIdle()
	titles := seedOverview(t, h, u, "Unkept")
	require.Nil(t, h.kept(), "an account that has never had a task is not kept")
	return u, titles
}

func shellBeforeMe(t *testing.T, phone bool) {
	h := New(t)
	_, titles := unkept(t, h, "skeleton", phone)

	h.Watch()
	proxy := h.asleep(h.Tab)
	h.WaitVisible(Link("Gray").Within(banner))
	if phone {
		h.WaitVisible(Button("Search").Within(banner))
		h.WaitVisible(Button("Go to: Overview").Within(banner))
	} else {
		h.WaitVisible(Field("Search").Within(banner))
		h.WaitVisible(railNav)
	}
	top, rowTop := h.skeletonHeadingTop(loading), h.skeletonFirstRowTop(loading)
	assert.Zero(t, h.Count(Button("Account")), "the account button waits for /me")
	for _, title := range titles {
		assert.Zero(t, h.Count(Row(title)), "%q shown before /me", title)
	}
	assert.Zero(t, h.Count(Heading(welcome)))
	assert.Nil(t, h.kept())
	stillHeld(t, proxy)

	proxy.Wake()
	h.WaitVisible(Row(titles[0]).Within(Section("Today")))
	h.WaitVisible(Button("Account"))
	h.WaitStill()
	assert.InDelta(t, top, h.Box(Heading("Today").Within(Section("Today"))).Y, 0.5,
		"the first section's heading is where the skeleton's was")
	var firstRow float64
	h.measure(Section("Today"), `function () { return this.querySelector("li").getBoundingClientRect().top; }`, &firstRow)
	assert.InDelta(t, rowTop, firstRow, 0.5, "the first section's first row is where the skeleton's was")
	h.requireNeverHeld(nothing, welcome)
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestAnotherAccountNeverSeesTheSnapshot: one browser; the first person's
// Overview is kept; a second signs in through /oauth/login in the same
// tab while the database sleeps. Their page, a probe recording every text
// and name it ever holds and every frame, never holds one of the first
// person's titles, before the database answers or after; the first
// person's record is gone from storage while the second's page waits for
// the database, and no record holding their titles is written again.
func TestAnotherAccountNeverSeesTheSnapshot(t *testing.T) {
	h := New(t)
	first := h.SignIn("first")
	titles := seedOverview(t, h, first, "First")
	h.Go("/")
	h.WaitVisible(Row(titles[0]))
	h.waitKept(titles...)

	h.Watch()
	proxy := h.Cold(generousConnect)
	proxy.Sleep()
	h.SignIn("second")
	proxy.WaitFor(t, stepTimeout, "a connection held", func(s testdb.ProxyStats) bool { return s.Held >= 1 })
	h.waitStatus(tasks, loading)
	assert.Nil(t, h.kept(), "the first person's record outlived the second's page")
	stillHeld(t, proxy)

	proxy.Wake()
	h.WaitVisible(Heading(welcome))
	h.requireNeverHeld(titles...)
	for _, s := range h.Sightings() {
		for _, title := range titles {
			assert.False(t, s.Kind == "stored" && strings.Contains(s.Text, title), "%q was written again", title)
		}
	}
	assert.Nil(t, h.kept())
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// An already open form submits before the original tab has refetched /me.
func TestAnOldTabsQuickAddCannotWriteToTheNewAccount(t *testing.T) {
	h := New(t)
	first := h.SignIn("first")
	title := "First account's draft"
	h.Type(Field("Add a task"), title)
	h.WaitAPIIdle()

	other := h.Beside()
	second := other.SignIn("second")
	today := h.Me(second).Today
	secondTask := h.CreateTask(second, wire.TaskCreate{Title: "Second account's task", DueDate: &today})
	require.NotEqual(t, other.pageTag(), h.pageTag())
	h.Press("Enter")
	h.WaitVisible(Row(secondTask.Title))
	assert.Equal(t, other.pageTag(), h.pageTag())
	creates := 0
	for _, req := range h.Requests() {
		if req.Method == "POST" && req.URL == h.URL+"/api/v1/tasks" {
			creates++
		}
	}
	require.Equal(t, 1, creates, "the old page sent its quick-add once")
	for _, u := range []*User{first, second} {
		var count int
		require.NoError(t, h.DB.Owner.QueryRow(context.Background(),
			`SELECT count(*) FROM gray.tasks WHERE created_by = $1 AND title = $2`, u.ID, title).Scan(&count))
		assert.Zero(t, count, u.Username)
	}
}

// TestAnOldTabReloadsForAnotherAccount: two tabs of one browser, the
// first person in both; the second person signs in through the second
// tab. The first tab's next request (the refetch as its window regains
// focus) is answered for the second person, which it never uses: it loads
// afresh, as the second person. No page carrying the first person's tag
// ever holds the second's titles, and no record under the first's tag
// holds them.
func TestAnOldTabReloadsForAnotherAccount(t *testing.T) {
	h := New(t)
	h.Watch()
	first := h.SignIn("first")
	firstTitles := seedOverview(t, h, first, "First")
	h.Go("/")
	h.WaitVisible(Row(firstTitles[0]))
	h.waitKept(firstTitles...)
	firstTag := h.pageTag()
	require.NotEmpty(t, firstTag)

	other := h.Beside()
	other.Watch()
	other.Go("/")
	other.WaitVisible(Row(firstTitles[0]))
	require.Equal(t, firstTag, other.pageTag(), "one browser, one session")

	second := other.SignIn("second")
	secondTitles := seedOverview(t, h, second, "Second")
	other.Reload()
	other.WaitVisible(Row(secondTitles[0]))
	other.waitKept(secondTitles...)
	secondTag := other.pageTag()
	require.NotEqual(t, firstTag, secondTag)

	documents := len(h.Documents())
	assert.Equal(t, firstTag, h.pageTag(), "the first tab still holds the first person's page")
	h.Eval(`window.dispatchEvent(new Event("focus"))`, nil)
	h.WaitVisible(Row(secondTitles[0]))
	assert.Greater(t, len(h.Documents()), documents, "the first tab loaded afresh")
	assert.Equal(t, secondTag, h.pageTag())
	var reloaded string
	h.Eval(`sessionStorage.getItem("gray:account-reload") || ""`, &reloaded)
	assert.NotEmpty(t, reloaded, "the first tab loaded afresh for another account's answer (api/client.ts)")

	written := map[string]int{}
	for _, tab := range []*Tab{h.Tab, other} {
		tags := tab.documentTags()
		for _, s := range tab.Sightings() {
			if s.Kind == "stored" {
				if s.Key != "gray:snapshot" {
					continue
				}
				var r keptRecord
				require.NoError(t, json.Unmarshal([]byte(s.Text), &r))
				written[r.Tag]++
				if r.Tag == firstTag {
					for _, title := range secondTitles {
						assert.NotContains(t, r.titles(), title, "a record under the first person's tag holds the second's tasks")
					}
				}
				continue
			}
			if tags[s.Doc] != firstTag {
				continue
			}
			for _, title := range secondTitles {
				assert.NotContains(t, s.Text, title, "a page of the first person's held the second's title (%s)", s.Kind)
			}
		}
	}
	// So that the checks above saw something: each person's record was
	// written, and seen written.
	assert.Positive(t, written[firstTag], "no record of the first person's was seen written")
	assert.Positive(t, written[secondTag], "no record of the second person's was seen written")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
	other.RequireNoCSPViolations()
	other.RequireCleanConsole()
}

// TestSignOutRemovesTheSnapshot: signing out removes what was kept; the
// page opened again, the database asleep, is the sign-in screen, which
// asks nothing of the database, and never holds a title.
func TestSignOutRemovesTheSnapshot(t *testing.T) {
	h := New(t)
	u := h.SignIn("leaver")
	titles := seedOverview(t, h, u, "Leaver")
	h.Go("/")
	h.WaitVisible(Row(titles[0]))
	h.waitKept(titles...)

	h.Click(Button("Account"))
	h.Click(MenuItem("Sign out"))
	h.WaitText("Sign in to see your tasks.")
	assert.Nil(t, h.kept(), "sign-out left the snapshot")

	h.Watch()
	proxy := h.Cold(generousConnect)
	proxy.Sleep()
	h.Reload()
	h.WaitText("Sign in to see your tasks.")
	assert.Zero(t, proxy.Stats().Accepted, "signed out, the page asked something of the database")
	assert.Empty(t, h.pageTag())
	h.requireNeverHeld(titles...)
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestTheSnapshotCanBeTurnedOff: the account menu's switch, on by default,
// turned off removes what was kept and stays off; the page then opens on
// skeletons while the database sleeps, and keeps nothing once it has
// answered, after a reload too.
func TestTheSnapshotCanBeTurnedOff(t *testing.T) {
	h := New(t)
	u := h.SignIn("private")
	titles := seedOverview(t, h, u, "Private")
	h.Go("/")
	h.WaitVisible(Row(titles[0]))
	h.waitKept(titles...)

	h.Click(Button("Account"))
	h.WaitState(keepSwitch, "checked", "true")
	h.Click(keepSwitch)
	h.WaitState(keepSwitch, "checked", "false")
	assert.Nil(t, h.kept(), "turned off, the snapshot is removed at once")
	var off string
	h.Eval(`localStorage.getItem("gray:snapshot-off") || ""`, &off)
	assert.Equal(t, "off", off)
	h.Press("Escape")
	h.WaitGone(keepSwitch)

	h.Watch()
	proxy := h.asleep(h.Tab)
	h.waitStatus(tasks, loading)
	for _, title := range titles {
		assert.Zero(t, h.Count(Row(title)), "%q painted with the switch off", title)
	}
	stillHeld(t, proxy)
	proxy.Wake()
	h.WaitVisible(Row(titles[0]))
	h.Reload() // the page's last write, if it had one waiting, is made as it goes
	h.WaitVisible(Row(titles[0]))
	assert.Nil(t, h.kept())
	for _, s := range h.Sightings() {
		assert.False(t, s.Kind == "stored" && s.Key == "gray:snapshot", "the snapshot was written with the switch off")
	}
	h.Click(Button("Account"))
	h.WaitState(keepSwitch, "checked", "false")
	h.Press("Escape")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestASnapshotOfAnotherDayIsNotShown: a snapshot is shown only on the
// account's date it was taken, in the zone it holds. The account's zone is
// moved elsewhere (another client's change) to one where it is another
// day, and the Overview read again, as adding a task reads it, before the
// page reads /me: the record then holds the new day under the old zone.
// Opened again, the database asleep, it is removed unread: skeletons, no
// row.
func TestASnapshotOfAnotherDayIsNotShown(t *testing.T) {
	h := New(t)
	u := h.SignIn("traveller")
	titles := seedOverview(t, h, u, "Traveller")
	h.Go("/")
	h.WaitVisible(Row(titles[0]))
	kept := h.waitKept(titles...)
	require.Equal(t, testZone, kept.Me.Timezone)

	// Kiritimati is 5 hours ahead of Tokyo and Pago Pago 20 behind: in one
	// of the two it is another day than in Tokyo, whenever this runs.
	var zone, day string
	for _, z := range []string{"Pacific/Kiritimati", "Pacific/Pago_Pago"} {
		require.NoError(t, h.DB.Owner.QueryRow(context.Background(),
			`SELECT to_char(now() AT TIME ZONE $1, 'YYYY-MM-DD')`, z).Scan(&day))
		if day != kept.Home.Today {
			zone = z
			break
		}
	}
	require.NotEmpty(t, zone)
	_, err := h.Ops.UpdateMe(context.Background(), u.ID, wire.UserPatch{Timezone: wire.Optional[string]{Set: true, Value: zone}})
	require.NoError(t, err)
	h.Type(Field("Add a task"), "Read the Overview again\n")
	h.WaitText("Added “Read the Overview again”")
	h.waitUntil("the snapshot to hold the new day", func(ctx context.Context) (bool, error) {
		r := h.kept()
		return r != nil && r.Home.Today == day && r.Me.Timezone == testZone, nil
	})

	proxy := h.asleep(h.Tab)
	h.waitStatus(tasks, loading)
	for _, title := range titles {
		assert.Zero(t, h.Count(Row(title)), "%q painted from another day's snapshot", title)
	}
	assert.Nil(t, h.kept(), "another day's snapshot was kept")
	stillHeld(t, proxy)
	proxy.Wake()
	h.WaitVisible(Section("Today"))
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestAFailedRefreshSaysWhenTheTasksWereKept: the snapshot painted, and
// the database not answering in time (the cold server's connect_timeout
// short, the proxy never woken): once the client's one retry has failed
// too, the mark says "As of HH:MM", when the snapshot was taken, on the
// account's clock, beside "Try again", and the rows still wait. Woken, Try
// again reads everything afresh: a task added meanwhile appears, the mark
// goes and the checks work.
func TestAFailedRefreshSaysWhenTheTasksWereKept(t *testing.T) {
	h := New(t)
	u := h.SignIn("patient")
	titles := seedOverview(t, h, u, "Patient")
	h.Go("/")
	h.WaitVisible(Row(titles[0]))
	h.waitKept(titles...)

	proxy := h.Cold(time.Second)
	proxy.Sleep()
	h.Reload()
	kept := h.kept()
	require.NotNil(t, kept)
	zone, err := time.LoadLocation(testZone)
	require.NoError(t, err)
	at := time.UnixMilli(kept.SavedAt).In(zone).Format("15:04")
	h.waitMark("Showing your tasks as of " + at)
	h.WaitVisible(Button("Try again").Within(banner))
	h.WaitVisible(Row(titles[0]).Within(Section("Today")))
	assert.Equal(t, "true", h.State(Checkbox("Complete “" + titles[0] + "”"))["disabled"], "the rows still wait")
	assert.Positive(t, proxy.Stats().Accepted, "the page asked the database")
	assert.Zero(t, proxy.Stats().Passed, "the database answered")

	today := h.Me(u).Today
	added := h.CreateTask(u, wire.TaskCreate{Title: "Added while it was down", DueDate: &today})
	proxy.Wake()
	h.Click(Button("Try again").Within(banner))
	h.WaitVisible(Row(added.Title).Within(Section("Today")))
	h.waitMark("")
	h.WaitState(Checkbox("Complete “"+titles[0]+"”"), "disabled", "false")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestTheSnapshotsRowsWait: while the rows are the snapshot's, a row's
// check and its ⋮ are disabled, a press on the check does nothing, and x
// and "." on the selected row say "Your tasks are updating." instead of
// acting: no completion reaches the server, and no menu opens.
func TestTheSnapshotsRowsWait(t *testing.T) {
	h := New(t)
	u := h.SignIn("waiter")
	titles := seedOverview(t, h, u, "Waiter")
	h.Go("/")
	h.WaitVisible(Row(titles[0]))
	h.waitKept(titles...)

	proxy := h.asleep(h.Tab)
	box := Checkbox("Complete “" + titles[0] + "”")
	h.WaitVisible(box)
	assert.Equal(t, "true", h.State(box)["disabled"])
	assert.Equal(t, "true", h.State(More(titles[0]))["disabled"])
	b := h.Box(box)
	h.do("click the disabled check", chromedp.MouseClickXY(b.X+b.Width/2, b.Y+b.Height/2))
	h.Press("j")
	h.WaitFocus(Link(titles[0]))
	h.Press("x")
	h.WaitText(rowsWait)
	h.Press(".")
	assert.Zero(t, h.Count(Role("menu", "")), "a row's menu opened while the rows wait")
	assert.Equal(t, "false", h.State(box)["checked"])
	stillHeld(t, proxy)
	for _, s := range h.Served() {
		assert.False(t, strings.HasSuffix(s.Path, "/complete"), "%s %s reached the server", s.Method, s.Path)
	}
	assert.Nil(t, h.Task(u, h.taskID(u, titles[0])).CompletedAt, "the task was completed")

	proxy.Wake()
	h.WaitState(box, "disabled", "false")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestANewAccountIsWelcomedWithoutAFlash: a person signing in for the
// first time, the database asleep, sees the skeleton until it answers and
// then the welcome, never "Nothing yet" at any frame.
func TestANewAccountIsWelcomedWithoutAFlash(t *testing.T) {
	h := New(t)
	h.Watch()
	proxy := h.Cold(generousConnect)
	proxy.Sleep()
	h.SignIn("first-visit")
	proxy.WaitFor(t, stepTimeout, "a connection held", func(s testdb.ProxyStats) bool { return s.Held >= 1 })
	h.waitStatus(tasks, loading)
	stillHeld(t, proxy)
	proxy.Wake()
	h.WaitVisible(Heading(welcome))
	h.requireNeverHeld(nothing)
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestOpeningIsAccessible: axe finds nothing, in either theme, on the
// snapshot while it updates and on the skeleton before /me, on desktop
// and on a phone. The skeleton has no level-one heading, which axe's best
// practices ask of a page: no screen mounts before /me, and only a screen
// names the page.
func TestOpeningIsAccessible(t *testing.T) {
	for _, phone := range []bool{false, true} {
		layout := map[bool]string{false: "desktop", true: "phone"}[phone]
		t.Run(layout, func(t *testing.T) {
			h := New(t)
			_, titles := unkept(t, h, "axe", phone)
			proxy := h.asleep(h.Tab)
			h.waitStatus(tasks, loading)
			h.Axe("the skeleton before /me, " + layout)
			h.waitStatus(tasks, loading)
			stillHeld(t, proxy)
			proxy.Wake()
			h.WaitVisible(Row(titles[0]))
			h.waitKept(titles...)

			proxy = h.asleep(h.Tab)
			h.WaitVisible(Row(titles[0]))
			h.waitMark(updating)
			h.Axe("the snapshot, updating, " + layout)
			h.waitMark(updating)
			stillHeld(t, proxy)
			proxy.Wake()
			h.waitMark("")
			h.RequireNoCSPViolations()
			h.RequireCleanConsole()
		})
	}
}

// watchBinding is the name through which Watch's probe reports to the
// test: a binding of the protocol's (Runtime.addBinding), which the page's
// policy does not govern.
const watchBinding = "__webtestWatch"

// watchProbe runs in every document a watched tab loads, before any of the
// page's own scripts. It reports, once each, every text the document ever
// holds: each node added (its whole text, and the names and titles of it
// and everything in it), each text and name changed, and the whole
// document's text at every animation frame; and every write to local
// storage, its key and value. Each report names the document (its time
// origin) and the account tag it carried then.
const watchProbe = `(() => {
  const send = window.` + watchBinding + `;
  if (typeof send !== "function" || window.__webtestWatching) return;
  window.__webtestWatching = true;
  const doc = String(performance.timeOrigin);
  const tag = () => {
    const m = document.querySelector('meta[name="gray-account"]');
    return m ? m.getAttribute("content") || "" : "";
  };
  const sent = new Set();
  const say = (kind, text) => {
    if (!text) return;
    const key = kind + "\u0000" + text;
    if (sent.has(key)) return;
    sent.add(key);
    send(JSON.stringify({ doc, tag: tag(), kind, text }));
  };
  const named = ["aria-label", "aria-description", "title", "alt", "placeholder", "value"];
  const look = (node) => {
    if (node.nodeType === Node.TEXT_NODE) return say("text", node.data);
    if (node.nodeType !== Node.ELEMENT_NODE) return;
    say("text", node.textContent);
    for (const el of [node, ...node.querySelectorAll("*")]) {
      for (const a of named) if (el.hasAttribute(a)) say("attr", el.getAttribute(a));
    }
  };
  new MutationObserver((records) => {
    for (const r of records) {
      if (r.type === "childList") r.addedNodes.forEach(look);
      else if (r.type === "characterData") say("text", r.target.data);
      else say("attr", r.target.getAttribute(r.attributeName));
    }
  }).observe(document, { subtree: true, childList: true, characterData: true, attributes: true, attributeFilter: named });
  const frame = () => {
    if (document.documentElement) say("frame", document.documentElement.textContent);
    requestAnimationFrame(frame);
  };
  requestAnimationFrame(frame);
  const setItem = Storage.prototype.setItem;
  Storage.prototype.setItem = function (key, value) {
    if (this === window.localStorage) {
      send(JSON.stringify({ doc, tag: tag(), kind: "stored", key: String(key), text: String(value) }));
    }
    return setItem.call(this, key, value);
  };
  window.__webtestSeen = (mark) => send(JSON.stringify({ doc, tag: tag(), kind: "mark", text: mark }));
})();`

// sighting is one report of Watch's probe.
type sighting struct {
	Doc  string `json:"doc"`  // the document's time origin
	Tag  string `json:"tag"`  // the page's account tag then, "" before its <meta> is parsed
	Kind string `json:"kind"` // text, attr, frame, stored or mark
	Key  string `json:"key"`  // stored: the key
	Text string `json:"text"`
}

// Watch puts watchProbe in every document this tab loads from now on.
func (tab *Tab) Watch() {
	tab.t.Helper()
	tab.do("watch what the page holds",
		call(cdpruntime.AddBinding, cdpruntime.AddBindingParams{Name: watchBinding}),
		call(page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: watchProbe}),
	)
}

// Sightings are what Watch's probe has reported, every report the page
// had sent when it was asked included: the probe's reports reach the test
// as events, in order, so a mark sent last and received says every one
// before it was.
func (tab *Tab) Sightings() []sighting {
	tab.t.Helper()
	mark := fmt.Sprintf("seen-%d", time.Now().UnixNano())
	var watched bool
	tab.Eval(`typeof window.__webtestSeen === "function" ? (window.__webtestSeen(`+fmt.Sprintf("%q", mark)+`), true) : false`,
		&watched)
	if !watched {
		tab.fail("the page on show is not watched: call Watch before it loads")
	}
	var out []sighting
	tab.waitUntil("the probe's reports to arrive", func(context.Context) (bool, error) {
		out = out[:0]
		got := false
		for _, raw := range tab.rec.allSightings() {
			var s sighting
			if err := json.Unmarshal([]byte(raw), &s); err != nil {
				return false, err
			}
			if s.Kind == "mark" {
				got = got || s.Text == mark
				continue
			}
			out = append(out, s)
		}
		return got, nil
	})
	return out
}

// documentTags are the account tag of each document the probe watched:
// the first it reported.
func (tab *Tab) documentTags() map[string]string {
	tab.t.Helper()
	tags := map[string]string{}
	for _, s := range tab.Sightings() {
		if s.Tag != "" && tags[s.Doc] == "" {
			tags[s.Doc] = s.Tag
		}
	}
	return tags
}

// requireNeverHeld fails if any document the probe watched ever held any
// of words, in its text, a name or a title, at any frame.
func (tab *Tab) requireNeverHeld(words ...string) {
	tab.t.Helper()
	seen := tab.Sightings()
	if len(seen) == 0 {
		tab.fail("the probe reported nothing: was the tab watched (Watch) before the page loaded?")
	}
	for _, s := range seen {
		if s.Kind == "stored" {
			continue
		}
		for _, w := range words {
			if strings.Contains(s.Text, w) {
				tab.fail("the page held %q (%s): %.200q", w, s.Kind, s.Text)
			}
		}
	}
}
