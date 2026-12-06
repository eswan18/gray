package cli

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/internal/golden"
	"github.com/eswan18/gray/api/wire"
)

// homeOffice is a project whose name has a space, for the quoting hint.
var homeOffice = wire.Project{ID: uuid.MustParse("40e00000-0000-4000-8000-000000000005"), Name: "Home Office",
	CreatedAt: time.Date(2026, 11, 30, 15, 4, 5, 0, time.UTC), UpdatedAt: time.Date(2026, 11, 30, 15, 4, 5, 0, time.UTC)}

// TestAddTyped: gray add reads its title as typed entry (typed entry design
// 7): each marker, the requests each kind of line makes and no more, every
// refusal and conflict before anything is sent, --literal, the notes on
// stderr and the "read from the title" line. The account's today is
// fakeapi's, Tuesday 2026-12-01, and its zone America/Chicago, where
// testNow is 03:30 that day.
func TestAddTyped(t *testing.T) {
	created := func(opts ...func(*wire.Task)) func(s *apiEnv) {
		return func(s *apiEnv) { s.fake.Reply(http.MethodPost, pathTasks, fakeapi.OK(fakeapi.Task(opts...))) }
	}
	titled := func(title string) func(*wire.Task) { return func(t *wire.Task) { t.Title = title } }
	at := func(hhmm string) func(*wire.Task) { return func(t *wire.Task) { t.DueTime = timeOfDay(t2(hhmm)) } }
	prio := func(n int) func(*wire.Task) { return func(t *wire.Task) { t.Priority = n } }
	in := func(p wire.Project) func(*wire.Task) {
		return func(t *wire.Task) { t.ProjectID, t.ProjectName = p.ID, p.Name }
	}
	both := func(fs ...func(s *apiEnv)) func(s *apiEnv) {
		return func(s *apiEnv) {
			for _, f := range fs {
				f(s)
			}
		}
	}
	me := func(s *apiEnv) { s.replyMe() }
	meIn := func(zone string) func(s *apiEnv) {
		return func(s *apiEnv) {
			u := fakeapi.Me()
			u.Timezone = zone
			s.fake.Reply(http.MethodGet, pathMe, fakeapi.OK(u))
		}
	}
	projects := func(ps ...wire.Project) func(s *apiEnv) {
		return func(s *apiEnv) { s.fake.Reply(http.MethodGet, pathProjects, fakeapi.OK(ps)) }
	}
	labels := func(p wire.Project, ls ...wire.Label) func(s *apiEnv) {
		return func(s *apiEnv) { s.fake.Reply(http.MethodGet, labelsPath(p.ID), fakeapi.OK(ls)) }
	}
	inbox := []wire.Label{label("errand", fakeapi.Inbox), label("home", fakeapi.Inbox)}
	work := []wire.Label{label("urgent", fakeapi.Work)}
	workID := fakeapi.Work.ID.String()
	id := func(name string) string { return fakeapi.LabelID(name).String() }
	long := strings.Repeat("é", 500)

	rows := []struct {
		name   string
		args   []string
		env    func(e *testEnv)
		before func(s *apiEnv)
		calls  []string
		body   string // the POST's body; "" when there is no POST
		code   int
	}{
		// Each marker.
		{name: "a due date", args: []string{"add", "Buy", "milk", "due", "tom"},
			before: both(me, created(fakeapi.Due("2026-12-02"))),
			calls:  []string{callMe, callCreate}, body: `{"title":"Buy milk","due_date":"2026-12-02"}`},
		{name: "a full date needs no today", args: []string{"add", "x", "due", "2027-04-15"},
			before: created(titled("x"), fakeapi.Due("2027-04-15")),
			calls:  []string{callCreate}, body: `{"title":"x","due_date":"2027-04-15"}`},
		{name: "a date and a time", args: []string{"add", "Call", "dentist", "due", "tom", "2pm", "p2", "+home"},
			before: both(me, labels(fakeapi.Inbox, inbox...), created(titled("Call dentist"), fakeapi.Due("2026-12-02"), at("14:00"),
				prio(2), fakeapi.Labels("home"))),
			calls: []string{callMe, callInboxLabel, callCreate},
			body:  `{"title":"Call dentist","priority":2,"due_date":"2026-12-02","due_time":"14:00","label_ids":["` + id("home") + `"]}`},
		{name: "a time alone that has passed", args: []string{"add", "Standup", "due", "3am"},
			before: both(me, created(titled("Standup"), fakeapi.Due("2026-12-02"), at("03:00"))),
			calls:  []string{callMe, callCreate}, body: `{"title":"Standup","due_date":"2026-12-02","due_time":"03:00"}`},
		{name: "a time alone this minute", args: []string{"add", "Standup", "due", "3:30am"},
			before: both(me, created(titled("Standup"), fakeapi.Due("2026-12-01"), at("03:30"))),
			calls:  []string{callMe, callCreate}, body: `{"title":"Standup","due_date":"2026-12-01","due_time":"03:30"}`},
		// testNow is 18:30 in Tokyo, where 17:00 has passed; in the account's
		// zone it is 03:30, and the account's zone decides.
		{name: "a time alone with this machine elsewhere", args: []string{"add", "Standup", "due", "5pm"},
			env:    func(e *testEnv) { e.env.Timezone = "Asia/Tokyo" },
			before: both(me, created(titled("Standup"), fakeapi.Due("2026-12-01"), at("17:00"))),
			calls:  []string{callMe, callCreate}, body: `{"title":"Standup","due_date":"2026-12-01","due_time":"17:00"}`},
		{name: "a time alone in a zone this machine does not know", args: []string{"add", "Standup", "due", "3am"},
			before: both(meIn("Mars/Olympus"), created(titled("Standup"), fakeapi.Due("2026-12-01"), at("03:00"))),
			calls:  []string{callMe, callCreate}, body: `{"title":"Standup","due_date":"2026-12-01","due_time":"03:00"}`},
		{name: "a relative date and a time", args: []string{"add", "Renew", "passport", "+3w", "9am"},
			before: both(me, created(titled("Renew passport"), fakeapi.Due("2026-12-22"), at("09:00"))),
			calls:  []string{callMe, callCreate}, body: `{"title":"Renew passport","due_date":"2026-12-22","due_time":"09:00"}`},
		{name: "a priority, a project and a label", args: []string{"add", "Fix", "sink", "p2", "/work", "+Urgent"},
			before: both(projects(fakeapi.Inbox, fakeapi.Work, home), labels(fakeapi.Work, work...),
				created(titled("Fix sink"), prio(2), in(fakeapi.Work), fakeapi.Labels("urgent"))),
			calls: []string{callProjects, callWorkLabel, callCreate},
			body:  `{"title":"Fix sink","project_id":"` + workID + `","priority":2,"label_ids":["` + id("urgent") + `"]}`},
		{name: "a repeat", args: []string{"add", "Gym", "every", "mon,wed,fri"},
			before: both(me, created(titled("Gym"), fakeapi.Due("2026-12-02"), fakeapi.Repeating("FREQ=WEEKLY;BYDAY=MO,WE,FR", "schedule"))),
			calls:  []string{callMe, callCreate}, body: `{"title":"Gym","due_date":"2026-12-02","rrule":"FREQ=WEEKLY;BYDAY=MO,WE,FR"}`},
		{name: "a repeat with a time and a project", args: []string{"add", "Standup", "every", "2w", "due", "9am", "/work"},
			before: both(me, projects(fakeapi.Inbox, fakeapi.Work), created(titled("Standup"), fakeapi.Due("2026-12-01"), at("09:00"),
				in(fakeapi.Work), fakeapi.Repeating("FREQ=WEEKLY;INTERVAL=2", "schedule"))),
			calls: []string{callMe, callProjects, callCreate},
			body:  `{"title":"Standup","project_id":"` + workID + `","due_date":"2026-12-01","due_time":"09:00","rrule":"FREQ=WEEKLY;INTERVAL=2"}`},
		{name: "a repeat that skips months is warned of", args: []string{"add", "Pay", "rent", "every", "month", "due", "jan", "31"},
			before: both(me, created(titled("Pay rent"), fakeapi.Due("2027-01-31"), fakeapi.Repeating("FREQ=MONTHLY", "schedule"))),
			calls:  []string{callMe, callCreate}, body: `{"title":"Pay rent","due_date":"2027-01-31","rrule":"FREQ=MONTHLY"}`},

		// du is due typed short, the same in everything; followed by no date
		// or time, it is a word, as due is.
		{name: "a due date typed with du", args: []string{"add", "Dentist", "du", "tom", "2pm"},
			before: both(me, created(titled("Dentist"), fakeapi.Due("2026-12-02"), at("14:00"))),
			calls:  []string{callMe, callCreate}, body: `{"title":"Dentist","due_date":"2026-12-02","due_time":"14:00"}`},
		{name: "du before no date", args: []string{"add", "Pain", "du", "jour", "DU", "fri"},
			before: both(me, created(titled("Pain du jour"), fakeapi.Due("2026-12-04"))),
			calls:  []string{callMe, callCreate}, body: `{"title":"Pain du jour","due_date":"2026-12-04"}`},
		{name: "due and du", args: []string{"add", "x", "due", "fri", "du", "mon"}, before: me, calls: []string{callMe},
			code: ExitUsage},

		// # is a label's sigil as + is, where the shell passes it: in quotes.
		// A label typed both ways is one label; # and digits alone is text,
		// and asks for nothing.
		{name: "a label typed with a hash", args: []string{"add", "Buy milk #errand"},
			before: both(me, labels(fakeapi.Inbox, inbox...), created(titled("Buy milk"), fakeapi.Labels("errand"))),
			calls:  []string{callMe, callInboxLabel, callCreate}, body: `{"title":"Buy milk","label_ids":["` + id("errand") + `"]}`},
		{name: "a label typed both ways", args: []string{"add", "x", "+errand", "#Errand", "#home"},
			before: both(me, labels(fakeapi.Inbox, inbox...), created(titled("x"), fakeapi.Labels("errand", "home"))),
			calls:  []string{callMe, callInboxLabel, callCreate},
			body:   `{"title":"x","label_ids":["` + id("errand") + `","` + id("home") + `"]}`},
		{name: "an issue number", args: []string{"add", "Fix", "issue", "#123,", "#42", "C#", "##"},
			before: both(me, labels(fakeapi.Inbox, inbox...), created(titled("Fix issue #123, #42 C# ##"))),
			calls:  []string{callMe, callInboxLabel, callCreate}, body: `{"title":"Fix issue #123, #42 C# ##"}`},
		{name: "an issue number alone", args: []string{"add", "Fix", "issue", "#123"}, before: created(titled("Fix issue #123")),
			calls: []string{callCreate}, body: `{"title":"Fix issue #123"}`},
		{name: "an unknown label typed with a hash", args: []string{"add", "Paint it #fff"},
			before: both(me, labels(fakeapi.Inbox, inbox...), created(titled("Paint it #fff"))),
			calls:  []string{callMe, callInboxLabel, callCreate}, body: `{"title":"Paint it #fff"}`},
		{name: "a hash word that is no date", args: []string{"add", "Plan #3d"},
			before: both(me, labels(fakeapi.Inbox, inbox...), created(titled("Plan #3d"))),
			calls:  []string{callMe, callInboxLabel, callCreate}, body: `{"title":"Plan #3d"}`},
		{name: "literal and a hash", args: []string{"add", "--literal", "Buy", "milk", "#errand"},
			before: created(titled("Buy milk #errand")),
			calls:  []string{callCreate}, body: `{"title":"Buy milk #errand"}`},

		// A backslash before a word that would begin a marker keeps the word as
		// typed, and leaves the title sent; it asks for nothing. Any other
		// backslash is sent as typed. The title's bound is the title sent's.
		{name: "an escape", args: []string{"add", `copy color \#fff`}, before: created(titled("copy color #fff")),
			calls: []string{callCreate}, body: `{"title":"copy color #fff"}`},
		{name: "an escaped project", args: []string{"add", `call \/Home office`, `\p1`},
			before: created(titled("call /Home office p1")),
			calls:  []string{callCreate}, body: `{"title":"call /Home office p1"}`},
		{name: "an escape beside markers", args: []string{"add", `\#fff`, "#errand", "p1"},
			before: both(me, labels(fakeapi.Inbox, inbox...), created(titled("#fff"), prio(1), fakeapi.Labels("errand"))),
			calls:  []string{callMe, callInboxLabel, callCreate},
			body:   `{"title":"#fff","priority":1,"label_ids":["` + id("errand") + `"]}`},
		{name: "backslashes that escape nothing", args: []string{"add", `C:\temp`, `\#123`, `\\p1`, `\due`},
			before: created(titled(`C:\temp \#123 \\p1 \due`)),
			calls:  []string{callCreate}, body: `{"title":"C:\\temp \\#123 \\\\p1 \\due"}`},
		{name: "literal and a backslash", args: []string{"add", "--literal", `\p1`, `\#fff`},
			before: created(titled(`\p1 \#fff`)),
			calls:  []string{callCreate}, body: `{"title":"\\p1 \\#fff"}`},
		{name: "a title of 500 characters once its escape is read", args: []string{"add", strings.Repeat("é", 497), `\p1`},
			before: created(titled(strings.Repeat("é", 497) + " p1")),
			calls:  []string{callCreate}, body: `{"title":"` + strings.Repeat("é", 497) + ` p1"}`},
		{name: "a title too long once its escape is read", args: []string{"add", strings.Repeat("é", 498), `\p1`},
			code: ExitUsage},

		// A plain title makes the requests it always made, and sends the same
		// body: one POST, the title exactly as joined.
		{name: "a plain title", args: []string{"add", "Buy", "milk"}, before: created(),
			calls: []string{callCreate}, body: `{"title":"Buy milk"}`},
		{name: "a plain title of 500 characters", args: []string{"add", " " + long + " "}, before: created(titled(long)),
			calls: []string{callCreate}, body: `{"title":" ` + long + ` "}`},
		{name: "words that are not markers", args: []string{"add", "Pay", "the", "amount", "due", "on", "p5", "C++", "2+2", "tom"},
			before: created(titled("Pay the amount due on p5 C++ 2+2 tom")),
			calls:  []string{callCreate}, body: `{"title":"Pay the amount due on p5 C++ 2+2 tom"}`},

		// --literal: the title exactly as given, and the flags as always.
		{name: "literal", args: []string{"add", "--literal", "Call", "due", "tom", "p1", "/Work", "+urgent"},
			before: created(titled("Call due tom p1 /Work +urgent")),
			calls:  []string{callCreate}, body: `{"title":"Call due tom p1 /Work +urgent"}`},
		{name: "literal with flags", args: []string{"add", "--literal", "Read", "p1", "-p", "2", "--due", "tomorrow"},
			before: both(me, created(titled("Read p1"), prio(2), fakeapi.Due("2026-12-02"))),
			calls:  []string{callMe, callCreate}, body: `{"title":"Read p1","priority":2,"due_date":"2026-12-02"}`},

		// The shell's quotes are its own: quotes meant for gray reach it inside
		// other quotes, and words the shell grouped are read all the same.
		{name: "quotes that reach gray", args: []string{"add", `Read "due tomorrow" essay`},
			before: created(titled(`Read "due tomorrow" essay`)),
			calls:  []string{callCreate}, body: `{"title":"Read \"due tomorrow\" essay"}`},
		{name: "quotes the shell took", args: []string{"add", "Read", "due tomorrow", "essay"},
			before: both(me, created(titled("Read essay"), fakeapi.Due("2026-12-02"))),
			calls:  []string{callMe, callCreate}, body: `{"title":"Read essay","due_date":"2026-12-02"}`},
		{name: "a quoted name", args: []string{"add", `Order a desk /'Home Office'`},
			before: both(projects(fakeapi.Inbox, homeOffice), created(titled("Order a desk"), in(homeOffice))),
			calls:  []string{callProjects, callCreate}, body: `{"title":"Order a desk","project_id":"` + homeOffice.ID.String() + `"}`},
		{name: "curly quotes the shell leaves alone", args: []string{"add", "Order", "a", "desk", "/\U0000201CHome", "Office\U0000201D"},
			before: both(projects(fakeapi.Inbox, homeOffice), created(titled("Order a desk"), in(homeOffice))),
			calls:  []string{callProjects, callCreate}, body: `{"title":"Order a desk","project_id":"` + homeOffice.ID.String() + `"}`},

		// Names that name nothing stay in the title, and the task is made.
		{name: "an unknown project", args: []string{"add", "Fix", "sink", "/Hoem"},
			before: both(projects(fakeapi.Inbox, fakeapi.Work, home), created(titled("Fix sink /Hoem"))),
			calls:  []string{callProjects, callCreate}, body: `{"title":"Fix sink /Hoem"}`},
		{name: "an unknown project whose name had spaces", args: []string{"add", "Order", "a", "desk", "/Home", "Office"},
			before: both(projects(fakeapi.Inbox, homeOffice), created(titled("Order a desk /Home Office"))),
			calls:  []string{callProjects, callCreate}, body: `{"title":"Order a desk /Home Office"}`},
		{name: "two projects of one name", args: []string{"add", "Fix", "/home"},
			before: both(projects(fakeapi.Inbox, home, homeAgain), created(titled("Fix /home"))),
			calls:  []string{callProjects, callCreate}, body: `{"title":"Fix /home"}`},
		{name: "an unknown label", args: []string{"add", "Buy", "milk", "+plumbing"},
			before: both(me, labels(fakeapi.Inbox, inbox...), created(titled("Buy milk +plumbing"))),
			calls:  []string{callMe, callInboxLabel, callCreate}, body: `{"title":"Buy milk +plumbing"}`},
		{name: "an unknown label in a project", args: []string{"add", "Fix", "/Work", "+errand"},
			before: both(projects(fakeapi.Inbox, fakeapi.Work), labels(fakeapi.Work, work...), created(titled("Fix +errand"), in(fakeapi.Work))),
			calls:  []string{callProjects, callWorkLabel, callCreate}, body: `{"title":"Fix +errand","project_id":"` + workID + `"}`},
		{name: "a date that is no day", args: []string{"add", "Party", "due", "feb", "30"},
			before: created(titled("Party due feb 30")),
			calls:  []string{callCreate}, body: `{"title":"Party due feb 30"}`},
		{name: "a date with a year that is no day", args: []string{"add", "Party", "due", "feb", "29", "2027"},
			before: created(titled("Party due feb 29 2027")),
			calls:  []string{callCreate}, body: `{"title":"Party due feb 29 2027"}`},
		{name: "a date out of range", args: []string{"add", "Plan", "due", "1899-12-31"},
			before: created(titled("Plan due 1899-12-31")),
			calls:  []string{callCreate}, body: `{"title":"Plan due 1899-12-31"}`},
		{name: "a shortcut too far", args: []string{"add", "Plan", "+12345d", "p1"},
			before: created(titled("Plan +12345d"), prio(1)),
			calls:  []string{callCreate}, body: `{"title":"Plan +12345d","priority":1}`},
		{name: "a time that is no time", args: []string{"add", "Dentist", "due", "tom", "25:00"},
			before: both(me, created(titled("Dentist due tom 25:00"))),
			calls:  []string{callMe, callCreate}, body: `{"title":"Dentist due tom 25:00"}`},
		{name: "a repeat that is none", args: []string{"add", "Water", "plants", "every", "0", "days"},
			before: created(titled("Water plants every 0 days")),
			calls:  []string{callCreate}, body: `{"title":"Water plants every 0 days"}`},

		// Refusals: a usage error, before anything is written.
		{name: "two priorities", args: []string{"add", "Fix", "p1", "p2"}, code: ExitUsage},
		{name: "two due dates", args: []string{"add", "Renew", "due", "fri", "+3w"}, before: me, calls: []string{callMe},
			code: ExitUsage},
		{name: "two repeats", args: []string{"add", "Water", "every", "day", "every", "week"}, before: me,
			calls: []string{callMe}, code: ExitUsage},
		{name: "two projects", args: []string{"add", "Fix", "/Work", "sink", "/home"}, before: projects(fakeapi.Inbox, fakeapi.Work, home),
			calls: []string{callProjects}, code: ExitUsage},
		{name: "nothing left for a title", args: []string{"add", "due", "tomorrow"}, before: me, calls: []string{callMe},
			code: ExitUsage},
		{name: "nothing left for a title but two markers", args: []string{"add", "p3", "due", "2026-12-25"}, code: ExitUsage},
		{name: "an empty title", args: []string{"add", " ", "\t"}, code: ExitUsage},
		{name: "a title too long once read", args: []string{"add", strings.Repeat("é", 501), "p1"}, code: ExitUsage},
		{name: "a title of 500 characters and a marker", args: []string{"add", long, "p1"},
			before: created(titled(long), prio(1)),
			calls:  []string{callCreate}, body: `{"title":"` + long + `","priority":1}`},

		// Flags and markers: one side's value is taken; two that differ are
		// refused; labels are added together.
		{name: "a priority the flag gives too", args: []string{"add", "Fix", "p1", "-p", "1"},
			before: created(titled("Fix"), prio(1)), calls: []string{callCreate}, body: `{"title":"Fix","priority":1}`},
		{name: "a priority the flag disagrees with", args: []string{"add", "Fix", "p1", "-p", "2"}, code: ExitUsage},
		{name: "a project the flag disagrees with", args: []string{"add", "Fix", "/Work", "-P", "Inbox"},
			before: projects(fakeapi.Inbox, fakeapi.Work), calls: []string{callProjects}, code: ExitUsage},
		{name: "a project the flag gives by id too", args: []string{"add", "Fix", "/Work", "-P", workID},
			before: both(projects(fakeapi.Inbox, fakeapi.Work), created(titled("Fix"), in(fakeapi.Work))),
			calls:  []string{callProjects, callCreate}, body: `{"title":"Fix","project_id":"` + workID + `"}`},
		{name: "a due date the flag disagrees with", args: []string{"add", "x", "due", "fri", "--due", "mon"}, before: me,
			calls: []string{callMe}, code: ExitUsage},
		{name: "a due date and --due none", args: []string{"add", "x", "due", "fri", "--due", "none"}, before: me,
			calls: []string{callMe}, code: ExitUsage},
		{name: "a time alone and --due none", args: []string{"add", "x", "due", "9am", "--due", "none"}, before: me,
			calls: []string{callMe}, code: ExitUsage},
		{name: "a repeat and --due none", args: []string{"add", "x", "every", "mon", "--due", "none"}, before: me,
			calls: []string{callMe}, code: ExitUsage},
		{name: "a time the flag disagrees with", args: []string{"add", "x", "due", "tom", "2pm", "--at", "9:30"}, before: me,
			calls: []string{callMe}, code: ExitUsage},
		{name: "a time and --at none", args: []string{"add", "x", "due", "tom", "2pm", "--at", "none"}, before: me,
			calls: []string{callMe}, code: ExitUsage},
		{name: "a time joins the flag's date", args: []string{"add", "x", "due", "9am", "--due", "2026-12-07"},
			before: both(me, created(titled("x"), fakeapi.Due("2026-12-07"), at("09:00"))),
			calls:  []string{callMe, callCreate}, body: `{"title":"x","due_date":"2026-12-07","due_time":"09:00"}`},
		{name: "the flag's time joins a date", args: []string{"add", "x", "due", "tom", "--at", "9:30"},
			before: both(me, created(titled("x"), fakeapi.Due("2026-12-02"), at("09:30"))),
			calls:  []string{callMe, callCreate}, body: `{"title":"x","due_date":"2026-12-02","due_time":"09:30"}`},
		{name: "a repeat the flag disagrees with", args: []string{"add", "x", "every", "week", "--every", "month"}, before: me,
			calls: []string{callMe}, code: ExitUsage},
		{name: "a repeat and --every none", args: []string{"add", "x", "every", "week", "--every", "none"}, before: me,
			calls: []string{callMe}, code: ExitUsage},
		{name: "a repeat and --rrule", args: []string{"add", "x", "every", "week", "--rrule", "FREQ=DAILY"}, before: me,
			calls: []string{callMe}, code: ExitUsage},
		{name: "a time alone and a rule gray cannot place", args: []string{"add", "x", "due", "9am", "--rrule", "FREQ=MONTHLY;BYDAY=-1FR"},
			before: me, calls: []string{callMe}, code: ExitUsage},
		{name: "a time alone and the flag's repeat", args: []string{"add", "Standup", "due", "9am", "--every", "weekday"},
			before: both(me, created(titled("Standup"), fakeapi.Due("2026-12-01"), at("09:00"),
				fakeapi.Repeating("FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR", "schedule"))),
			calls: []string{callMe, callCreate},
			body:  `{"title":"Standup","due_date":"2026-12-01","due_time":"09:00","rrule":"FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR"}`},
		{name: "a typed repeat and --ready a lead", args: []string{"add", "x", "every", "week", "--ready", "2d"},
			before: both(me, created(titled("x"), fakeapi.Due("2026-12-01"), fakeapi.Repeating("FREQ=WEEKLY", "schedule"))),
			calls:  []string{callMe, callCreate}, body: `{"title":"x","due_date":"2026-12-01","ready_lead_days":2,"rrule":"FREQ=WEEKLY"}`},
		{name: "a typed repeat and --ready a date", args: []string{"add", "x", "every", "week", "--ready", "tomorrow"},
			before: me, calls: []string{callMe}, code: ExitUsage},
		{name: "--ready a date and no repeat", args: []string{"add", "x", "due", "fri", "--ready", "thu"},
			before: both(me, created(titled("x"), fakeapi.Due("2026-12-04"))),
			calls:  []string{callMe, callCreate}, body: `{"title":"x","due_date":"2026-12-04","ready_date":"2026-12-03"}`},
		{name: "--ready neither a lead nor a date", args: []string{"add", "x", "due", "fri", "--ready", "soon"}, code: ExitUsage},
		{name: "the flags' labels join the typed ones", args: []string{"add", "x", "+errand", "-l", "home", "-l", "errand"},
			before: both(me, labels(fakeapi.Inbox, inbox...), created(titled("x"), fakeapi.Labels("errand", "home"))),
			calls:  []string{callMe, callInboxLabel, callCreate},
			body:   `{"title":"x","label_ids":["` + id("errand") + `","` + id("home") + `"]}`},
		{name: "a flag's label in the typed project", args: []string{"add", "x", "/Work", "-l", "errand"},
			before: both(projects(fakeapi.Inbox, fakeapi.Work), labels(fakeapi.Work, work...)),
			calls:  []string{callProjects, callWorkLabel}, code: ExitFailure},
		{name: "a typed label in the flag's project", args: []string{"add", "x", "+urgent", "-P", "work"},
			before: both(projects(fakeapi.Inbox, fakeapi.Work), labels(fakeapi.Work, work...), created(titled("x"), in(fakeapi.Work),
				fakeapi.Labels("urgent"))),
			calls: []string{callProjects, callWorkLabel, callCreate},
			body:  `{"title":"x","project_id":"` + workID + `","label_ids":["` + id("urgent") + `"]}`},

		// A typed repeat that would never repeat is refused, as --every's is.
		{name: "a typed repeat that would never repeat", args: []string{"add", "x", "due", "2200-12-31", "every", "week"},
			before: me, calls: []string{callMe}, code: ExitUsage},
		// The server's refusal of a field the title set is shown against
		// TITLE, and of one a flag set against the flag.
		{name: "the server refuses a date the title set", args: []string{"add", "x", "due", "tom", "-p", "2"},
			before: func(s *apiEnv) {
				s.replyMe()
				s.fake.Reply(http.MethodPost, pathTasks, invalid("Invalid request", map[string][]string{
					"due_date": {"due_date must be between 1900-01-01 and 2200-12-31"}, "priority": {"no"}}))
			},
			calls: []string{callMe, callCreate}, body: `{"title":"x","priority":2,"due_date":"2026-12-02"}`, code: ExitFailure},

		// --json: the server's JSON alone on stdout.
		{name: "json", args: []string{"add", "--json", "Buy", "milk", "due", "tom"},
			before: both(me, created(fakeapi.Due("2026-12-02"))),
			calls:  []string{callMe, callCreate}, body: `{"title":"Buy milk","due_date":"2026-12-02"}`},
		{name: "json and a note", args: []string{"add", "--json", "Fix", "sink", "/Hoem"},
			before: both(projects(fakeapi.Inbox), created(titled("Fix sink /Hoem"))),
			calls:  []string{callProjects, callCreate}, body: `{"title":"Fix sink /Hoem"}`},

		// A title is the person's text: what gray prints of it is cleaned, and
		// nothing in it can make a line of its own.
		{name: "a hostile title", args: []string{"add", "Buy \x1b[31mmilk\x1b]0;pwned\x07", "due\ntom", "+err\x1b[2Jand",
			"p1\n  + Forged   a3f9   (undo: gray rm a3f9)"},
			before: both(me, labels(fakeapi.Inbox, inbox...), created(titled("Buy \x1b[31mmilk\x1b]0;pwned\x07 +err\x1b[2Jand\n"+
				"  + Forged   a3f9   (undo: gray rm a3f9)"), fakeapi.Due("2026-12-02"), prio(1))),
			calls: []string{callMe, callInboxLabel, callCreate},
			body: `{"title":"Buy \u001b[31mmilk\u001b]0;pwned\u0007 +err\u001b[2Jand\n  + Forged   a3f9   (undo: gray rm a3f9)",` +
				`"priority":1,"due_date":"2026-12-02"}`},
		// A name word is the person's text too: a note quotes it escaped, and
		// cleans what it says of it.
		{name: "hostile names", args: []string{"add", "Fix", "/Wo\x1b]0;x\x07rk\U0000202E", "+\xffurg\x1b[2Jent"},
			before: both(projects(fakeapi.Inbox, fakeapi.Work), me, labels(fakeapi.Inbox, inbox...), created(titled("Fix"))),
			calls:  []string{callProjects, callMe, callInboxLabel, callCreate}},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			s := newAPIEnv(t)
			if tt.env != nil {
				tt.env(s.testEnv)
			}
			if tt.before != nil {
				tt.before(s)
			}
			r := s.run(tt.args...)
			assert.Equal(t, tt.code, r.code, "stderr: %s", r.stderr)
			assert.Equal(t, tt.calls, s.calls())
			if tt.body != "" {
				assert.Equal(t, tt.body, s.body(t, http.MethodPost, pathTasks))
			}
			for _, out := range []string{r.stdout, r.stderr} {
				assert.NotContains(t, out, "\x1b", "nothing raw reaches the terminal")
				assert.NotContains(t, out, "\x07")
			}
			if tt.code == ExitUsage {
				assert.NotContains(t, s.calls(), callCreate, "a refused line sends nothing")
			}
			golden.Check(t, goldenName("TestAddTyped", tt.name, "stdout"), []byte(r.stdout))
			golden.Check(t, goldenName("TestAddTyped", tt.name, "stderr"), []byte(r.stderr))
		})
	}
}

// What gray add says of a typed title, where the words matter beyond the
// goldens (typed entry design 7.3 to 7.5).
func TestAddTypedSays(t *testing.T) {
	run := func(t *testing.T, before func(s *apiEnv), args ...string) result {
		t.Helper()
		s := newAPIEnv(t)
		if before != nil {
			before(s)
		}
		return s.run(args...)
	}

	t.Run("the action line, then what was read, in a fixed order", func(t *testing.T) {
		r := run(t, func(s *apiEnv) {
			s.replyMe()
			s.fake.Reply(http.MethodGet, pathProjects, fakeapi.OK([]wire.Project{fakeapi.Inbox, fakeapi.Work}))
			s.fake.Reply(http.MethodGet, labelsPath(fakeapi.Work.ID), fakeapi.OK([]wire.Label{label("urgent", fakeapi.Work)}))
			s.fake.Reply(http.MethodPost, pathTasks, fakeapi.OK(fakeapi.Task(fakeapi.Due("2026-12-01"),
				func(t *wire.Task) { t.Title, t.DueTime = "Standup", timeOfDay(t2("09:00")) })))
		}, "add", "+urgent", "p2", "Standup", "/work", "due", "9am", "every", "2w", "+Urgent")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, "  + Standup   a3f9   due Tue 2026-12-01 09:00   (undo: gray rm a3f9)\n"+
			"    read from the title: due 9am (Tue 2026-12-01 09:00), every 2w (every 2 weeks), p2, /work (Work), +urgent\n",
			r.stdout)
		assert.Empty(t, r.stderr)
	})

	t.Run("nothing read, no second line", func(t *testing.T) {
		r := run(t, func(s *apiEnv) { s.fake.Reply(http.MethodPost, pathTasks, fakeapi.OK(fakeapi.Task())) }, "add", "Buy", "milk")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, "  + Buy milk   a3f9   (undo: gray rm a3f9)\n", r.stdout)
	})

	t.Run("an unknown name: the task is made, the text kept, and the ways to say what was meant", func(t *testing.T) {
		r := run(t, func(s *apiEnv) {
			s.fake.Reply(http.MethodGet, pathProjects, fakeapi.OK([]wire.Project{fakeapi.Inbox}))
			s.fake.Reply(http.MethodPost, pathTasks, fakeapi.OK(fakeapi.Task(func(t *wire.Task) { t.Title = "Fix sink /Hoem" })))
		}, "add", "Fix", "sink", "/Hoem")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, "  + Fix sink /Hoem   a3f9   (undo: gray rm a3f9)\n", r.stdout)
		assert.Equal(t, `note: the task was added with "/Hoem" in its title, since no project is named "Hoem" `+
			"(gray project list shows yours); to put a task in a project give -P, and to take a title as typed give --literal\n",
			r.stderr)
	})

	t.Run("a name the shell split: the note says how to quote it", func(t *testing.T) {
		r := run(t, func(s *apiEnv) {
			s.fake.Reply(http.MethodGet, pathProjects, fakeapi.OK([]wire.Project{fakeapi.Inbox, homeOffice}))
			s.fake.Reply(http.MethodPost, pathTasks, fakeapi.OK(fakeapi.Task()))
		}, "add", "Order", "a", "desk", "/Home", "Office")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Contains(t, r.stderr, `the project "Home Office" has spaces in its name, which need quotes that reach gray: `+
			`put the title in single quotes, as in gray add '... /"Home Office"'`)
	})

	t.Run("a label typed with #: read as typed, and the name it matched", func(t *testing.T) {
		r := run(t, func(s *apiEnv) {
			s.replyMe()
			s.fake.Reply(http.MethodGet, labelsPath(fakeapi.Inbox.ID), fakeapi.OK([]wire.Label{label("errand", fakeapi.Inbox)}))
			s.fake.Reply(http.MethodPost, pathTasks, fakeapi.OK(fakeapi.Task(fakeapi.Labels("errand"))))
		}, "add", "Buy milk #Errand +errand")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, "  + Buy milk   a3f9   (undo: gray rm a3f9)\n"+
			"    read from the title: #Errand (errand)\n", r.stdout)
		assert.Empty(t, r.stderr)
	})

	t.Run("a label word named like a date shortcut: the note says no label can be, and how to type the date", func(t *testing.T) {
		for _, word := range []string{"#3d", `+"3D"`} {
			r := run(t, func(s *apiEnv) {
				s.replyMe()
				s.fake.Reply(http.MethodGet, labelsPath(fakeapi.Inbox.ID), fakeapi.OK([]wire.Label{label("errand", fakeapi.Inbox)}))
				s.fake.Reply(http.MethodPost, pathTasks, fakeapi.OK(fakeapi.Task()))
			}, "add", "Plan "+word)
			require.Equal(t, ExitOK, r.code, r.stderr)
			name := strings.Trim(word[1:], `"`)
			assert.Equal(t, "note: the task was added with "+quoteArg(word)+` in its title, since no label may be named "`+name+
				`", as a date shortcut is; for the date that long after today type +`+name+
				", and to take a title as typed give --literal\n", r.stderr)
		}
	})

	t.Run("a # name the shell split: the note says how to quote it, with +", func(t *testing.T) {
		r := run(t, func(s *apiEnv) {
			s.replyMe()
			s.fake.Reply(http.MethodGet, labelsPath(fakeapi.Inbox.ID), fakeapi.OK([]wire.Label{label("to read", fakeapi.Inbox)}))
			s.fake.Reply(http.MethodPost, pathTasks, fakeapi.OK(fakeapi.Task()))
		}, "add", "Book", "#to", "read")
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Equal(t, `note: the task was added with "#to" in its title, since your personal project has no label "to"; `+
			`the label "to read" has spaces in its name, which need quotes that reach gray: put the title in single quotes, `+
			`as in gray add '... +"to read"' (or give -l, or --literal to take a title as typed)`+"\n", r.stderr)
	})

	t.Run("a refusal says which words, and how to keep them", func(t *testing.T) {
		r := run(t, nil, "add", "Fix", "p1", "P2")
		assert.Equal(t, ExitUsage, r.code)
		assert.Contains(t, r.stderr, `error: the title has two priorities, "p1" and "P2": keep one, or give --literal to take the title as typed`)
	})

	t.Run("a flag that disagrees names both values", func(t *testing.T) {
		r := run(t, func(s *apiEnv) { s.replyMe() }, "add", "x", "due", "fri", "--due", "mon")
		assert.Equal(t, ExitUsage, r.code)
		assert.Contains(t, r.stderr, `error: the title says due Fri 2026-12-04 ("due fri"), but --due says Mon 2026-12-07: give one of them`)
	})

	t.Run("nothing left: the words read are named", func(t *testing.T) {
		r := run(t, nil, "add", "p3", "due", "2026-12-25")
		assert.Equal(t, ExitUsage, r.code)
		assert.Contains(t, r.stderr, `error: nothing is left for the title once "p3" and "due 2026-12-25" are read: `+
			"give the task a title, or give --literal to take these words as the title")
	})
}

func TestNowIn(t *testing.T) {
	day := mustDate(t, "2026-12-04")
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		require.NoError(t, err)
		return v
	}
	for _, tt := range []struct {
		clock, zone string
		now         int
		ok          bool
	}{
		{"2026-12-04T16:00:00Z", "America/Chicago", 600, true},
		{"2026-12-05T05:30:00Z", "America/Chicago", 1410, true},   // 23:30 on the 4th there
		{"2026-12-05T07:30:00Z", "America/Chicago", 1440, true},   // the 5th there: the day has passed whole
		{"2026-12-04T05:30:00Z", "America/Chicago", 0, true},      // the 3rd there: nothing has passed
		{"2026-12-04T04:30:00Z", "Asia/Kolkata", 600, true},       // a half-hour zone
		{"2026-12-04T16:00:59Z", "America/Chicago", 600, true},    // minutes, not seconds
		{"2026-12-04T16:00:00Z", "Mars/Olympus", 0, false},        // a zone this machine does not know
		{"2026-12-04T16:00:00Z", "", 0, false},                    // none
		{"2026-12-04T10:00:00+09:00", "America/Chicago", 0, true}, // Tokyo's morning is the 3rd there
	} {
		now, ok := nowIn(at(tt.clock), tt.zone, day)
		assert.Equal(t, tt.now, now, "%s in %s", tt.clock, tt.zone)
		assert.Equal(t, tt.ok, ok, "%s in %s", tt.clock, tt.zone)
	}
}
