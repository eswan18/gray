package typed

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// want is what a row expects, compared whole: every member of the result.
type want struct {
	title    string // "" when refused
	due, at  string // "2026-12-05", "14:00"; "" for none
	priority int    // 0 for none
	rule     string
	project  string   // the project in effect, by name, when named; "" for the default, not named
	labels   []string // by name
	parts    []string // partString's: "kind:source=value", in text order
	notes    []string // noteString's, in text order
	refusal  string   // refusalString's: "", "duplicate:priority:p1|p2", "conflict:project:/Home", "needs-date", "no-title"
	usesNow  bool
	unused   []string
	escapes  []int // the code point offsets of the backslashes escapes removed
}

type caseRow struct {
	id, text    string
	today       string // "" for the world's
	now         *int   // nil for the world's
	given       givenRow
	kept        []string
	notLookedUp string // "", "projects" or "labels"
	want        want
}

func at(n int) *int { return &n }

// caseRows are every row of the cases (docs/superpowers/specs/
// 2026-12-04-typed-entry-cases.md), by number, and the plan's own (w.N).
var caseRows = []caseRow{
	// 1. Dates
	{id: "1.1", text: "Buy milk due tomorrow", want: want{title: "Buy milk", due: "2026-12-05",
		parts: []string{"due:due tomorrow=2026-12-05"}}},
	{id: "1.2", text: "Buy milk due tom", want: want{title: "Buy milk", due: "2026-12-05",
		parts: []string{"due:due tom=2026-12-05"}}},
	{id: "1.3", text: "Buy milk due today", want: want{title: "Buy milk", due: "2026-12-04",
		parts: []string{"due:due today=2026-12-04"}}},
	{id: "1.4", text: "Call mom due fri", want: want{title: "Call mom", due: "2026-12-11",
		parts: []string{"due:due fri=2026-12-11"}}},
	{id: "1.5", text: "Call mom due friday", want: want{title: "Call mom", due: "2026-12-11",
		parts: []string{"due:due friday=2026-12-11"}}},
	{id: "1.6", text: "Call mom due mon", want: want{title: "Call mom", due: "2026-12-07",
		parts: []string{"due:due mon=2026-12-07"}}},
	{id: "1.7", text: "File taxes due apr 15", want: want{title: "File taxes", due: "2027-04-15",
		parts: []string{"due:due apr 15=2027-04-15"}}},
	{id: "1.8", text: "File taxes due 15 apr", want: want{title: "File taxes", due: "2027-04-15",
		parts: []string{"due:due 15 apr=2027-04-15"}}},
	{id: "1.9", text: "File taxes due april 15", want: want{title: "File taxes", due: "2027-04-15",
		parts: []string{"due:due april 15=2027-04-15"}}},
	{id: "1.10", text: "File taxes due 4/15", want: want{title: "File taxes", due: "2027-04-15",
		parts: []string{"due:due 4/15=2027-04-15"}}},
	{id: "1.11", text: "File taxes due 2027-04-15", want: want{title: "File taxes", due: "2027-04-15",
		parts: []string{"due:due 2027-04-15=2027-04-15"}}},
	{id: "1.12", text: "File taxes due 12-05", want: want{title: "File taxes", due: "2026-12-05",
		parts: []string{"due:due 12-05=2026-12-05"}}},
	{id: "1.13", text: "Renew passport +3w", want: want{title: "Renew passport", due: "2026-12-25",
		parts: []string{"date:+3w=2026-12-25"}}},
	{id: "1.14", text: "Renew passport due +3w", want: want{title: "Renew passport", due: "2026-12-25",
		parts: []string{"due:due +3w=2026-12-25"}}},
	{id: "1.15", text: "Wrap gifts due dec 4", want: want{title: "Wrap gifts", due: "2026-12-04",
		parts: []string{"due:due dec 4=2026-12-04"}}},
	{id: "1.16", text: "Wrap gifts due dec 3", want: want{title: "Wrap gifts", due: "2027-12-03",
		parts: []string{"due:due dec 3=2027-12-03"}}},
	{id: "1.17", text: "due fri Call mom", want: want{title: "Call mom", due: "2026-12-11",
		parts: []string{"due:due fri=2026-12-11"}}},
	{id: "1.18", text: "Call due fri mom", want: want{title: "Call mom", due: "2026-12-11",
		parts: []string{"due:due fri=2026-12-11"}}},

	// 2. Times
	{id: "2.1", text: "Dentist due tom 2pm", want: want{title: "Dentist", due: "2026-12-05", at: "14:00",
		parts: []string{"due:due tom 2pm=2026-12-05@14:00"}}},
	{id: "2.2", text: "Dentist due tom at 2pm", want: want{title: "Dentist", due: "2026-12-05", at: "14:00",
		parts: []string{"due:due tom at 2pm=2026-12-05@14:00"}}},
	{id: "2.3", text: "Dentist due tom 2:30pm", want: want{title: "Dentist", due: "2026-12-05", at: "14:30",
		parts: []string{"due:due tom 2:30pm=2026-12-05@14:30"}}},
	{id: "2.4", text: "Dentist due tom 14:30", want: want{title: "Dentist", due: "2026-12-05", at: "14:30",
		parts: []string{"due:due tom 14:30=2026-12-05@14:30"}}},
	{id: "2.5", text: "Dentist due tom noon", want: want{title: "Dentist", due: "2026-12-05", at: "12:00",
		parts: []string{"due:due tom noon=2026-12-05@12:00"}}},
	{id: "2.6", text: "Standup due 2pm", want: want{title: "Standup", due: "2026-12-04", at: "14:00",
		parts: []string{"due:due 2pm=-@14:00"}, usesNow: true}},
	{id: "2.7", text: "Standup due 9am", want: want{title: "Standup", due: "2026-12-05", at: "09:00",
		parts: []string{"due:due 9am=-@09:00"}, usesNow: true}},
	{id: "2.8", text: "Dentist due tom 2", want: want{title: "Dentist 2", due: "2026-12-05",
		parts: []string{"due:due tom=2026-12-05"}}},
	{id: "2.9", text: "Call at 5pm", want: want{title: "Call at 5pm"}},
	{id: "2.10", text: "Dentist due tom 2PM", want: want{title: "Dentist", due: "2026-12-05", at: "14:00",
		parts: []string{"due:due tom 2PM=2026-12-05@14:00"}}},
	{id: "2.11", text: "Dentist due tom 12am", want: want{title: "Dentist", due: "2026-12-05", at: "00:00",
		parts: []string{"due:due tom 12am=2026-12-05@00:00"}}},

	// 3. Priority
	{id: "3.1", text: "Fix sink p1", want: want{title: "Fix sink", priority: 1, parts: []string{"priority:p1=1"}}},
	{id: "3.2", text: "p2 Fix sink", want: want{title: "Fix sink", priority: 2, parts: []string{"priority:p2=2"}}},
	{id: "3.3", text: "Fix sink P1", want: want{title: "Fix sink", priority: 1, parts: []string{"priority:P1=1"}}},
	{id: "3.4", text: "Fix sink p4", want: want{title: "Fix sink", priority: 4, parts: []string{"priority:p4=4"}}},
	{id: "3.5", text: "Fix sink p5", want: want{title: "Fix sink p5"}},
	{id: "3.6", text: "Fix sink p1 p2", want: want{refusal: "duplicate:priority:p1|p2",
		parts: []string{"priority:p1=1", "priority:p2=2"}}},

	// 4. Project and labels
	{id: "4.1", text: "Fix sink /Home", want: want{title: "Fix sink", project: "Home",
		parts: []string{"project:/Home=Home"}}},
	{id: "4.2", text: "Fix sink /home", want: want{title: "Fix sink", project: "Home",
		parts: []string{"project:/home=Home"}}},
	{id: "4.3", text: "Fix sink /Home +plumbing +urgent", want: want{title: "Fix sink", project: "Home",
		labels: []string{"plumbing", "urgent"},
		parts:  []string{"project:/Home=Home", "label:+plumbing=plumbing", "label:+urgent=urgent"}}},
	{id: "4.4", text: "Buy milk +errand", want: want{title: "Buy milk", labels: []string{"errand"},
		parts: []string{"label:+errand=errand"}}},
	{id: "4.5", text: "Fix sink /Hoem", want: want{title: "Fix sink /Hoem",
		notes: []string{"unknown-project:/Hoem;name=Hoem"}}},
	{id: "4.6", text: "Buy milk +plumbing", want: want{title: "Buy milk +plumbing",
		notes: []string{"unknown-label:+plumbing;name=plumbing;project=Personal"}}},
	{id: "4.7", text: `Email /"Side project"`, want: want{title: "Email", project: "Side project",
		parts: []string{`project:/"Side project"=Side project`}}},
	{id: "4.8", text: `Book +"to read"`, want: want{title: "Book", labels: []string{"to read"},
		parts: []string{`label:+"to read"=to read`}}},
	{id: "4.9", text: "Fix /Home sink /Work", want: want{refusal: "duplicate:project:/Home|/Work", project: "Home",
		parts: []string{"project:/Home=Home", "project:/Work=Work"}}},
	{id: "4.10", text: "Fix the /api/v1 route", want: want{title: "Fix the /api/v1 route",
		notes: []string{"unknown-project:/api/v1;name=api/v1"}}},
	{id: "4.11", text: "Buy milk +errand +errand", want: want{title: "Buy milk", labels: []string{"errand"},
		parts: []string{"label:+errand=errand", "label:+errand=errand"}}},

	// 5. Repeats
	{id: "5.1", text: "Water plants every day", want: want{title: "Water plants", rule: "FREQ=DAILY",
		due: "2026-12-04", parts: []string{"repeat:every day=FREQ=DAILY"}}},
	{id: "5.2", text: "Water plants every 3 days", want: want{title: "Water plants",
		rule: "FREQ=DAILY;INTERVAL=3", due: "2026-12-04", parts: []string{"repeat:every 3 days=FREQ=DAILY;INTERVAL=3"}}},
	{id: "5.3", text: "Standup every weekday due 9am", want: want{title: "Standup",
		rule: "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR", due: "2026-12-07", at: "09:00", usesNow: true,
		parts: []string{"repeat:every weekday=FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR", "due:due 9am=-@09:00"}}},
	// Design 5.11: a repeat with no date starts on the first day on or after today
	// that it lands on (namedDaysStartToday).
	{id: "5.4", text: "Gym every mon,wed,fri", want: want{title: "Gym", rule: "FREQ=WEEKLY;BYDAY=MO,WE,FR",
		due: "2026-12-04", parts: []string{"repeat:every mon,wed,fri=FREQ=WEEKLY;BYDAY=MO,WE,FR"}}},
	{id: "5.5", text: "Team sync every tue", want: want{title: "Team sync", rule: "FREQ=WEEKLY;BYDAY=TU",
		due: "2026-12-08", parts: []string{"repeat:every tue=FREQ=WEEKLY;BYDAY=TU"}}},
	{id: "5.6", text: "Pay rent every month due jan 1", want: want{title: "Pay rent", rule: "FREQ=MONTHLY",
		due: "2027-01-01", parts: []string{"repeat:every month=FREQ=MONTHLY", "due:due jan 1=2027-01-01"}}},
	{id: "5.7", text: "Close books every month-end", want: want{title: "Close books",
		rule: "FREQ=MONTHLY;BYMONTHDAY=-1", due: "2026-12-31",
		parts: []string{"repeat:every month-end=FREQ=MONTHLY;BYMONTHDAY=-1"}}},
	{id: "5.8", text: "Review goals every 2 weeks due mon", want: want{title: "Review goals",
		rule: "FREQ=WEEKLY;INTERVAL=2", due: "2026-12-07",
		parts: []string{"repeat:every 2 weeks=FREQ=WEEKLY;INTERVAL=2", "due:due mon=2026-12-07"}}},
	{id: "5.9", text: "Birthday card every year due mar 3", want: want{title: "Birthday card",
		rule: "FREQ=YEARLY", due: "2027-03-03", parts: []string{"repeat:every year=FREQ=YEARLY", "due:due mar 3=2027-03-03"}}},
	{id: "5.10", text: "Call mom every now and then", want: want{title: "Call mom every now and then"}},
	{id: "5.11", text: "Water plants every week", want: want{title: "Water plants", rule: "FREQ=WEEKLY",
		due: "2026-12-04", parts: []string{"repeat:every week=FREQ=WEEKLY"}}},
	{id: "5.12", text: "Water plants every 2w", want: want{title: "Water plants", rule: "FREQ=WEEKLY;INTERVAL=2",
		due: "2026-12-04", parts: []string{"repeat:every 2w=FREQ=WEEKLY;INTERVAL=2"}}},

	// 6. Combined
	{id: "6.1", text: "Call dentist due tom 2pm p2 +health", want: want{title: "Call dentist",
		due: "2026-12-05", at: "14:00", priority: 2, labels: []string{"health"},
		parts: []string{"due:due tom 2pm=2026-12-05@14:00", "priority:p2=2", "label:+health=health"}}},
	{id: "6.2", text: "p1 /Home Fix sink due fri +plumbing", want: want{title: "Fix sink", due: "2026-12-11",
		priority: 1, project: "Home", labels: []string{"plumbing"},
		parts: []string{"priority:p1=1", "project:/Home=Home", "due:due fri=2026-12-11", "label:+plumbing=plumbing"}}},
	{id: "6.3", text: "Pay rent every month due jan 1 p1 /Home", want: want{title: "Pay rent",
		rule: "FREQ=MONTHLY", due: "2027-01-01", priority: 1, project: "Home",
		parts: []string{"repeat:every month=FREQ=MONTHLY", "due:due jan 1=2027-01-01", "priority:p1=1", "project:/Home=Home"}}},

	// 7. Left alone
	{id: "7.1", text: "Watch Friday Night Lights", want: want{title: "Watch Friday Night Lights"}},
	{id: "7.2", text: "Buy the May issue", want: want{title: "Buy the May issue"}},
	{id: "7.3", text: "Pay the amount due", want: want{title: "Pay the amount due"}},
	{id: "7.4", text: `Read "due tomorrow" essay`, want: want{title: `Read "due tomorrow" essay`}},
	{id: "7.5", text: "Follow up on overdue invoice", want: want{title: "Follow up on overdue invoice"}},
	{id: "7.6", text: "Email sat@example.com", want: want{title: "Email sat@example.com"}},
	{id: "7.7", text: "Order 4/5 of the parts", want: want{title: "Order 4/5 of the parts"}},
	{id: "7.8", text: "C++ homework", want: want{title: "C++ homework"}},
	{id: "7.9", text: "2+2 worksheet", want: want{title: "2+2 worksheet"}},
	{id: "7.10", text: "Check what's due tomorrow", want: want{title: "Check what's", due: "2026-12-05",
		parts: []string{"due:due tomorrow=2026-12-05"}}},
	{id: "7.11", text: "due tomorrow", want: want{refusal: "no-title", parts: []string{"due:due tomorrow=2026-12-05"}}},

	// 8. More of the grammar
	{id: "8.1", text: "Buy milk due tod", want: want{title: "Buy milk", due: "2026-12-04",
		parts: []string{"due:due tod=2026-12-04"}}},
	{id: "8.2", text: "Standup due tod 2pm", want: want{title: "Standup", due: "2026-12-04", at: "14:00",
		parts: []string{"due:due tod 2pm=2026-12-04@14:00"}}},
	{id: "8.3", text: "Buy milk tom", want: want{title: "Buy milk tom"}},
	{id: "8.4", text: "Pick a tod", want: want{title: "Pick a tod"}},
	{id: "8.5", text: "Buy milk due tmrw", want: want{title: "Buy milk due tmrw"}},
	{id: "8.6", text: "File taxes due apr 15 2028", want: want{title: "File taxes", due: "2028-04-15",
		parts: []string{"due:due apr 15 2028=2028-04-15"}}},
	{id: "8.7", text: "File taxes due 4/15/2028", want: want{title: "File taxes", due: "2028-04-15",
		parts: []string{"due:due 4/15/2028=2028-04-15"}}},
	{id: "8.8", text: "Dentist due 2pm tomorrow", want: want{title: "Dentist", due: "2026-12-05", at: "14:00",
		parts: []string{"due:due 2pm tomorrow=2026-12-05@14:00"}}},
	{id: "8.9", text: "Standup due at 2pm", want: want{title: "Standup", due: "2026-12-04", at: "14:00",
		usesNow: true, parts: []string{"due:due at 2pm=-@14:00"}}},
	{id: "8.10", text: "Renew passport +3w 9am", want: want{title: "Renew passport", due: "2026-12-25",
		at: "09:00", parts: []string{"date:+3w 9am=2026-12-25@09:00"}}},
	{id: "8.11", text: "Pay bills due yesterday", want: want{title: "Pay bills", due: "2026-12-03",
		parts: []string{"due:due yesterday=2026-12-03"}}},
	{id: "8.12", text: "Party due feb 30", want: want{title: "Party due feb 30",
		notes: []string{"not-a-date:due feb 30;text=feb 30;why=no-such-day"}}},
	{id: "8.13", text: "Plan due +12345d", want: want{title: "Plan due +12345d",
		notes: []string{"not-a-date:due +12345d;text=+12345d;why=too-far"}}},
	{id: "8.14", text: "Water plants every 0 days", want: want{title: "Water plants every 0 days",
		notes: []string{"not-a-period:every 0 days;text=0 days;why=too-small"}}},
	{id: "8.15", text: "Dentist due tom 25:00", want: want{title: "Dentist due tom 25:00",
		notes: []string{"not-a-time:due tom 25:00;text=25:00"}}},
	{id: "8.16", text: "Plan due 1899-12-31", want: want{title: "Plan due 1899-12-31",
		notes: []string{"not-a-date:due 1899-12-31;text=1899-12-31;why=out-of-range"}}},
	{id: "8.17", text: "Gym every mon, wed, fri", want: want{title: "Gym", rule: "FREQ=WEEKLY;BYDAY=MO,WE,FR",
		due: "2026-12-04", parts: []string{"repeat:every mon, wed, fri=FREQ=WEEKLY;BYDAY=MO,WE,FR"}}},
	{id: "8.18", text: "Standup every weekday due 2pm", want: want{title: "Standup",
		rule: "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR", due: "2026-12-04", at: "14:00", usesNow: true,
		parts: []string{"repeat:every weekday=FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR", "due:due 2pm=-@14:00"}}},
	{id: "8.19", text: "Standup due 10am", want: want{title: "Standup", due: "2026-12-04", at: "10:00",
		usesNow: true, parts: []string{"due:due 10am=-@10:00"}}},
	{id: "8.20", text: "Email /\U0000201CSide project\U0000201D", want: want{title: "Email",
		project: "Side project", parts: []string{"project:/\U0000201CSide project\U0000201D=Side project"}}},
	{id: "8.21", text: "Email /'Side project'", want: want{title: "Email", project: "Side project",
		parts: []string{"project:/'Side project'=Side project"}}},
	{id: "8.22", text: "Read \U0000201Cdue tomorrow\U0000201D essay",
		want: want{title: "Read \U0000201Cdue tomorrow\U0000201D essay"}},
	{id: "8.23", text: "Fix Anna's bike due fri", want: want{title: "Fix Anna's bike", due: "2026-12-11",
		parts: []string{"due:due fri=2026-12-11"}}},
	{id: "8.24", text: "Plant /garden", want: want{title: "Plant /garden",
		notes: []string{"ambiguous-project:/garden;name=garden;count=2"}}},
	{id: "8.25", text: "Triage /Work +urgent", want: want{title: "Triage +urgent", project: "Work",
		parts: []string{"project:/Work=Work"}, notes: []string{"ambiguous-label:+urgent;name=urgent;project=Work;count=2"}}},
	{id: "8.26", text: "Fix sink /Hoem +plumbing", want: want{title: "Fix sink /Hoem +plumbing",
		notes: []string{"unknown-project:/Hoem;name=Hoem", "unknown-label:+plumbing;name=plumbing;project=Personal"}}},
	{id: "8.27", text: "Fix sink p1 p1", want: want{refusal: "duplicate:priority:p1|p1",
		parts: []string{"priority:p1=1", "priority:p1=1"}}},
	{id: "8.28", text: "Renew passport due fri +3w", want: want{refusal: "duplicate:due:due fri|+3w",
		parts: []string{"due:due fri=2026-12-11", "date:+3w=2026-12-25"}}},
	{id: "8.29", text: "Water plants every day every week", want: want{
		refusal: "duplicate:repeat:every day|every week",
		parts:   []string{"repeat:every day=FREQ=DAILY", "repeat:every week=FREQ=WEEKLY"}}},
	{id: "8.30", text: "Due diligence due fri", want: want{title: "Due diligence", due: "2026-12-11",
		parts: []string{"due:due fri=2026-12-11"}}},
	{id: "8.31", text: "Pay   rent  due fri", want: want{title: "Pay   rent", due: "2026-12-11",
		parts: []string{"due:due fri=2026-12-11"}}},
	{id: "8.32", text: "Call mom due fri.", want: want{title: "Call mom due fri."}},
	{id: "8.33", text: "Fix sink /Hoem /Home", want: want{title: "Fix sink /Hoem", project: "Home",
		parts: []string{"project:/Home=Home"}, notes: []string{"unknown-project:/Hoem;name=Hoem"}}},
	{id: "8.34", text: "+health p3", want: want{refusal: "no-title",
		parts: []string{"label:+health=health", "priority:p3=3"}}},
	{id: "8.35", text: `Read "due tomorrow`, want: want{title: `Read "due tomorrow`}},

	// 9. With flags (CLI) or the expander (web)
	{id: "9.1", text: "Fix sink /Home", given: givenRow{project: "Work"}, want: want{
		refusal: "conflict:project:/Home", project: "Home", parts: []string{"project:/Home=Home"}}},
	{id: "9.2", text: "Fix sink /Home", given: givenRow{project: "Home"}, want: want{title: "Fix sink",
		project: "Home", parts: []string{"project:/Home=Home"}}},
	{id: "9.3", text: "Standup due 9am", given: givenRow{due: "2026-12-07"}, want: want{title: "Standup",
		due: "2026-12-07", at: "09:00", parts: []string{"due:due 9am=-@09:00"}}},
	{id: "9.4", text: "Standup due fri", given: givenRow{due: "2026-12-07"}, want: want{
		refusal: "conflict:due_date:due fri", parts: []string{"due:due fri=2026-12-11"}}},
	{id: "9.5", text: "Standup every weekday", given: givenRow{due: "2026-12-08"}, want: want{title: "Standup",
		rule: "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR", due: "2026-12-08",
		parts: []string{"repeat:every weekday=FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR"}}},
	{id: "9.6", text: "Dentist due tom", given: givenRow{at: "09:30"}, want: want{title: "Dentist",
		due: "2026-12-05", at: "09:30", parts: []string{"due:due tom=2026-12-05"}}},
	{id: "9.7", text: "Dentist due tom 2pm", given: givenRow{at: "09:30"}, want: want{
		refusal: "conflict:due_time:due tom 2pm", parts: []string{"due:due tom 2pm=2026-12-05@14:00"}}},
	{id: "9.8", text: "Fix sink p1", given: givenRow{priority: 2}, want: want{refusal: "conflict:priority:p1",
		parts: []string{"priority:p1=1"}}},
	{id: "9.9", text: "Fix sink p1", given: givenRow{priority: 1}, want: want{title: "Fix sink", priority: 1,
		parts: []string{"priority:p1=1"}}},
	{id: "9.10", text: "Water plants every week", given: givenRow{rrule: "none"}, want: want{
		refusal: "conflict:repeat:every week", parts: []string{"repeat:every week=FREQ=WEEKLY"}}},
	{id: "9.11", text: "Standup due 9am", given: givenRow{rrule: "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR"},
		want: want{title: "Standup", rule: "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR", due: "2026-12-07", at: "09:00",
			usesNow: true, parts: []string{"due:due 9am=-@09:00"}}},
	{id: "9.12", text: "Buy milk +errand", given: givenRow{project: "Home"}, want: want{
		title: "Buy milk +errand", project: "Home", notes: []string{"unknown-label:+errand;name=errand;project=Home"}}},

	// 10. Chips put back (web)
	{id: "10.1", text: "Call dentist due tom 2pm p2", kept: []string{"p2"}, want: want{
		title: "Call dentist p2", due: "2026-12-05", at: "14:00", parts: []string{"due:due tom 2pm=2026-12-05@14:00"}}},
	{id: "10.2", text: "Check what's due tomorrow", kept: []string{"due tomorrow"}, want: want{
		title: "Check what's due tomorrow"}},
	{id: "10.3", text: "Check what's due tomorrow", kept: []string{"due tom"}, want: want{
		title: "Check what's", due: "2026-12-05", parts: []string{"due:due tomorrow=2026-12-05"},
		unused: []string{"due tom"}}},
	{id: "10.4", text: "Buy milk +errand +errand", kept: []string{"+errand", "+errand"}, want: want{
		title: "Buy milk +errand +errand"}},
	{id: "10.5", text: "Fix sink p1 p2", kept: []string{"p2"}, want: want{title: "Fix sink p2", priority: 1,
		parts: []string{"priority:p1=1"}}},

	// 11. Finer points (the cases' section 11)
	{id: "11.1", text: "Fix p1", kept: []string{"x", "p1", "y", "p1"}, want: want{title: "Fix p1",
		unused: []string{"x", "y", "p1"}}},
	{id: "11.2", text: "p3", want: want{refusal: "no-title", parts: []string{"priority:p3=3"}}},
	{id: "11.3", text: "Plan due 1899-01-01 2pm", want: want{title: "Plan due 1899-01-01 2pm",
		notes: []string{"not-a-date:due 1899-01-01 2pm;text=1899-01-01;why=out-of-range"}}},
	{id: "11.4", text: "Party due feb 30 25:00", want: want{title: "Party due feb 30 25:00",
		notes: []string{"not-a-date:due feb 30 25:00;text=feb 30;why=no-such-day"}}},
	{id: "11.5", text: "Meet due 25:00 feb 30", want: want{title: "Meet due 25:00 feb 30",
		notes: []string{"not-a-time:due 25:00 feb 30;text=25:00"}}},
	{id: "11.6", text: "Plan due +12345d p1", want: want{title: "Plan due +12345d", priority: 1,
		parts: []string{"priority:p1=1"}, notes: []string{"not-a-date:due +12345d;text=+12345d;why=too-far"}}},
	{id: "11.7", text: "Plan due 1899-02-29", want: want{title: "Plan due 1899-02-29",
		notes: []string{"not-a-date:due 1899-02-29;text=1899-02-29;why=no-such-day"}}},
	{id: "11.8", text: "Plan due 0000-01-01", want: want{title: "Plan due 0000-01-01",
		notes: []string{"not-a-date:due 0000-01-01;text=0000-01-01;why=out-of-range"}}},
	{id: "11.9", text: "Stretch every 007 days", want: want{title: "Stretch", rule: "FREQ=DAILY;INTERVAL=7",
		due: "2026-12-04", parts: []string{"repeat:every 007 days=FREQ=DAILY;INTERVAL=7"}}},
	{id: "11.10", text: "Pay every 00001000d", want: want{title: "Pay", rule: "FREQ=DAILY;INTERVAL=1000",
		due: "2026-12-04", parts: []string{"repeat:every 00001000d=FREQ=DAILY;INTERVAL=1000"}}},
	{id: "11.11", text: "Gym every mon,Mon,MON,monday,Monday,MONDAY,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon", want: want{title: "Gym", rule: "FREQ=WEEKLY;BYDAY=MO",
		due: "2026-12-07", parts: []string{"repeat:every mon,Mon,MON,monday,Monday,MONDAY,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon,mon=FREQ=WEEKLY;BYDAY=MO"}}},
	{id: "11.12", text: "Party due feb 30", kept: []string{"due feb 30"}, want: want{title: "Party due feb 30",
		notes: []string{"not-a-date:due feb 30;text=feb 30;why=no-such-day"}, unused: []string{"due feb 30"}}},
	{id: "11.13", text: "Standup due 9am", today: "2200-12-31", want: want{title: "Standup", due: "2201-01-01",
		at: "09:00", usesNow: true, parts: []string{"due:due 9am=-@09:00"}}},
	{id: "11.14", text: "Fix sink /Home +plumbing", notLookedUp: "projects", want: want{title: "Fix sink /Home +plumbing",
		notes: []string{"not-looked-up:/Home;name=Home;why=projects", "not-looked-up:+plumbing;name=plumbing;why=labels"}}},
	{id: "11.15", text: "Standup every day due 9am", given: givenRow{due: "none"}, want: want{
		refusal: "conflict:due_date:due 9am", parts: []string{"repeat:every day=FREQ=DAILY", "due:due 9am=-@09:00"}}},
	{id: "11.16", text: "Fix /Work p1 p1", want: want{refusal: "duplicate:priority:p1|p1", project: "Work",
		parts: []string{"project:/Work=Work", "priority:p1=1", "priority:p1=1"}}},
	{id: "11.17", text: "Fix sink +plumbing /Home", kept: []string{"/Home"}, want: want{title: "Fix sink +plumbing /Home",
		notes: []string{"unknown-label:+plumbing;name=plumbing;project=Personal"}}},

	// The plan's rows (Task 1).
	{id: "w.1", text: "", want: want{refusal: "no-title"}},
	{id: "w.2", text: "   ", want: want{refusal: "no-title"}},
	{id: "w.3", text: "  Buy   oat  milk  ", want: want{title: "Buy   oat  milk"}},
	{id: "w.4", text: "p1", want: want{refusal: "no-title", parts: []string{"priority:p1=1"}}},
	{id: "w.5", text: `Fix "p1" sink`, want: want{title: `Fix "p1" sink`}},
	{id: "w.6", text: "Fix sink p1", kept: []string{"p1"}, want: want{title: "Fix sink p1"}},
	{id: "w.7", text: "p1 Fix p1", kept: []string{"p1"}, want: want{title: "p1 Fix", priority: 1,
		parts: []string{"priority:p1=1"}}},

	// The plan's rows (Task 2).
	{id: "w.8", text: "Dentist due tom at", want: want{title: "Dentist at", due: "2026-12-05",
		parts: []string{"due:due tom=2026-12-05"}}},
	{id: "w.9", text: "Meet due fri 2pm 3pm", want: want{title: "Meet 3pm", due: "2026-12-11", at: "14:00",
		parts: []string{"due:due fri 2pm=2026-12-11@14:00"}}},
	{id: "w.10", text: "Gym every mon,", want: want{title: "Gym every mon,"}},
	{id: "w.11", text: "Gym every mon, then rest", want: want{title: "Gym every mon, then rest"}},
	{id: "w.12", text: "Gym every monday,FRIDAY", want: want{title: "Gym", rule: "FREQ=WEEKLY;BYDAY=MO,FR",
		due: "2026-12-04", parts: []string{"repeat:every monday,FRIDAY=FREQ=WEEKLY;BYDAY=MO,FR"}}},
	{id: "w.13", text: "Run every mon,tue,wed,thu,fri,sat,sun", want: want{title: "Run", rule: "FREQ=DAILY",
		due: "2026-12-04", parts: []string{"repeat:every mon,tue,wed,thu,fri,sat,sun=FREQ=DAILY"}}},
	{id: "w.14", text: "Pay every 1001 days", want: want{title: "Pay every 1001 days",
		notes: []string{"not-a-period:every 1001 days;text=1001 days;why=too-large"}}},
	{id: "w.15", text: "Pay every 3", want: want{title: "Pay every 3"}},
	{id: "w.16", text: `Read due "fri"`, want: want{title: `Read due "fri"`}},
	{id: "w.17", text: "Plan due apr 15 1430", want: want{title: "Plan due apr 15 1430",
		notes: []string{"not-a-date:due apr 15 1430;text=apr 15 1430;why=out-of-range"}}},
	{id: "w.18", text: "Call +0d", want: want{title: "Call", due: "2026-12-04", parts: []string{"date:+0d=2026-12-04"}}},
	{id: "w.19", text: "Due due due fri", want: want{title: "Due due", due: "2026-12-11",
		parts: []string{"due:due fri=2026-12-11"}}},
	{id: "w.20", text: "Renew +3w 2pm +1d", want: want{refusal: "duplicate:due:+3w 2pm|+1d",
		parts: []string{"date:+3w 2pm=2026-12-25@14:00", "date:+1d=2026-12-05"}}},

	// The plan's rows (Task 3).
	{id: "w.21", text: "Fix sink /Home", notLookedUp: "projects", want: want{title: "Fix sink /Home",
		notes: []string{"not-looked-up:/Home;name=Home;why=projects"}}},
	{id: "w.22", text: "Buy milk +errand", notLookedUp: "labels", want: want{title: "Buy milk +errand",
		notes: []string{"not-looked-up:+errand;name=errand;why=labels"}}},
	{id: "w.23", text: "+plumbing Fix sink /Home", want: want{title: "Fix sink", project: "Home",
		labels: []string{"plumbing"}, parts: []string{"label:+plumbing=plumbing", "project:/Home=Home"}}},
	{id: "w.24", text: "Fix /Home sink /home", want: want{refusal: "duplicate:project:/Home|/home", project: "Home",
		parts: []string{"project:/Home=Home", "project:/home=Home"}}},
	{id: "w.25", text: "Standup due 9am", given: givenRow{due: "none"}, want: want{refusal: "conflict:due_date:due 9am",
		parts: []string{"due:due 9am=-@09:00"}}},
	{id: "w.26", text: "Gym every mon", given: givenRow{due: "none"}, want: want{refusal: "conflict:due_date:every mon",
		parts: []string{"repeat:every mon=FREQ=WEEKLY;BYDAY=MO"}}},
	{id: "w.27", text: "Standup due 9am", given: givenRow{rrule: "FREQ=MONTHLY;BYDAY=-1FR"}, want: want{
		refusal: "needs-date", parts: []string{"due:due 9am=-@09:00"}}},
	{id: "w.28", text: "Standup due fri 9am", given: givenRow{rrule: "FREQ=MONTHLY;BYDAY=-1FR"}, want: want{
		title: "Standup", due: "2026-12-11", at: "09:00", rule: "FREQ=MONTHLY;BYDAY=-1FR",
		parts: []string{"due:due fri 9am=2026-12-11@09:00"}}},
	{id: "w.29", text: "Fix sink p1 p2 /Home /Work", want: want{refusal: "duplicate:priority:p1|p2", project: "Home",
		parts: []string{"priority:p1=1", "priority:p2=2", "project:/Home=Home", "project:/Work=Work"}}},
	{id: "w.30", text: "p1 due fri", given: givenRow{priority: 2}, want: want{refusal: "conflict:priority:p1",
		parts: []string{"priority:p1=1", "due:due fri=2026-12-11"}}},

	// The rules a caller may give that gray places, beyond what dates.Every
	// writes, and two it does not (design 5.11's expression; review I1).
	{id: "w.31", text: "Standup due 9am", given: givenRow{rrule: "FREQ=WEEKLY;BYDAY=FR,MO"}, want: want{title: "Standup",
		rule: "FREQ=WEEKLY;BYDAY=FR,MO", due: "2026-12-07", at: "09:00", usesNow: true, parts: []string{"due:due 9am=-@09:00"}}},
	{id: "w.32", text: "Standup due 9am", given: givenRow{rrule: "FREQ=DAILY;INTERVAL=1"}, want: want{title: "Standup",
		rule: "FREQ=DAILY;INTERVAL=1", due: "2026-12-05", at: "09:00", usesNow: true, parts: []string{"due:due 9am=-@09:00"}}},
	{id: "w.33", text: "Standup due 9am", given: givenRow{rrule: "FREQ=DAILY;INTERVAL=5000"}, want: want{title: "Standup",
		rule: "FREQ=DAILY;INTERVAL=5000", due: "2026-12-05", at: "09:00", usesNow: true, parts: []string{"due:due 9am=-@09:00"}}},
	{id: "w.34", text: "Standup due 9am", given: givenRow{rrule: "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR,SA,SU"}, want: want{
		title: "Standup", rule: "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR,SA,SU", due: "2026-12-05", at: "09:00", usesNow: true,
		parts: []string{"due:due 9am=-@09:00"}}},
	{id: "w.35", text: "Standup due 9am", given: givenRow{rrule: "freq=daily"}, want: want{refusal: "needs-date",
		parts: []string{"due:due 9am=-@09:00"}}},
	{id: "w.36", text: "Standup due 9am", given: givenRow{rrule: "FREQ=DAILY;INTERVAL=01"}, want: want{refusal: "needs-date",
		parts: []string{"due:due 9am=-@09:00"}}},

	// The order of conflicts and duplicates, agreement, the caller's time
	// and a period's digits, each pinned (review I4).
	{id: "w.37", text: "x due 9am p1", given: givenRow{at: "08:00", priority: 2}, want: want{
		refusal: "conflict:due_time:due 9am", parts: []string{"due:due 9am=-@09:00", "priority:p1=1"}}},
	{id: "w.38", text: "x p1 p2 p3", want: want{refusal: "duplicate:priority:p1|p2",
		parts: []string{"priority:p1=1", "priority:p2=2", "priority:p3=3"}}},
	{id: "w.39", text: "x every day", given: givenRow{at: "09:00"}, want: want{title: "x", rule: "FREQ=DAILY",
		due: "2026-12-05", at: "09:00", usesNow: true, parts: []string{"repeat:every day=FREQ=DAILY"}}},
	{id: "w.40", text: "x due fri", given: givenRow{due: "2026-12-11"}, want: want{title: "x", due: "2026-12-11",
		parts: []string{"due:due fri=2026-12-11"}}},
	{id: "w.41", text: "x due tom 2pm", given: givenRow{at: "14:00"}, want: want{title: "x", due: "2026-12-05",
		at: "14:00", parts: []string{"due:due tom 2pm=2026-12-05@14:00"}}},
	{id: "w.42", text: "x every week", given: givenRow{rrule: "FREQ=WEEKLY"}, want: want{title: "x", rule: "FREQ=WEEKLY",
		due: "2026-12-04", parts: []string{"repeat:every week=FREQ=WEEKLY"}}},
	{id: "w.43", text: "x every 18446744073709551623 days", want: want{title: "x every 18446744073709551623 days",
		notes: []string{"not-a-period:every 18446744073709551623 days;text=18446744073709551623 days;why=too-large"}}},
	{id: "w.44", text: "x p\U0000007F1", want: want{title: "x p\U0000007F1"}},
	{id: "w.45", text: "x every day every week p1 p2", want: want{refusal: "duplicate:repeat:every day|every week",
		parts: []string{"repeat:every day=FREQ=DAILY", "repeat:every week=FREQ=WEEKLY", "priority:p1=1", "priority:p2=2"}}},
	{id: "w.46", text: "due 9am", given: givenRow{rrule: "FREQ=MONTHLY;BYDAY=-1FR"}, want: want{refusal: "needs-date",
		parts: []string{"due:due 9am=-@09:00"}}},

	// Words a port's plain object would find among its months, weekdays and
	// units: text (design 9.1).
	{id: "w.47", text: "due toString 5", want: want{title: "due toString 5"}},
	{id: "w.48", text: "every 3 constructor", want: want{title: "every 3 constructor"}},
	{id: "w.49", text: "x due __proto__ 5", want: want{title: "x due __proto__ 5"}},
	{id: "w.50", text: "x every 2 hasOwnProperty", want: want{title: "x every 2 hasOwnProperty"}},

	// A name word put back is compared before it is looked up: no note,
	// whatever its name would have named (design 5.14; review I2).
	{id: "11.18", text: "Plant /garden", kept: []string{"/garden"}, want: want{title: "Plant /garden"}},
	{id: "w.51", text: "x /Hoem", kept: []string{"/Hoem"}, want: want{title: "x /Hoem"}},
	{id: "w.52", text: "Buy milk +plumbing", kept: []string{"+plumbing"}, want: want{title: "Buy milk +plumbing"}},
	{id: "w.53", text: "Fix sink /Home", kept: []string{"/Home"}, notLookedUp: "projects", want: want{title: "Fix sink /Home"}},

	// Rows the mutation check found missing (m.N).
	{id: "m.1", text: "Call +1 555 0100", want: want{title: "Call +1 555 0100",
		notes: []string{"unknown-label:+1;name=1;project=Personal"}}},
	{id: "m.2", text: "Fix /H", want: want{title: "Fix /H", notes: []string{"unknown-project:/H;name=H"}}},
	{id: "m.3", text: "Dentist due tom 12am", given: givenRow{at: "none"}, want: want{
		refusal: "conflict:due_time:due tom 12am", parts: []string{"due:due tom 12am=2026-12-05@00:00"}}},

	// 12. # for a label: + in everything a label word does, but # and only
	// digits (or #) is text, with no note.
	{id: "12.1", text: "Buy milk #errand", want: want{title: "Buy milk", labels: []string{"errand"},
		parts: []string{"label:#errand=errand"}}},
	{id: "12.2", text: "Fix sink /Home #plumbing +urgent", want: want{title: "Fix sink", project: "Home",
		labels: []string{"plumbing", "urgent"},
		parts:  []string{"project:/Home=Home", "label:#plumbing=plumbing", "label:+urgent=urgent"}}},
	{id: "12.3", text: "Buy milk #plumbing", want: want{title: "Buy milk #plumbing",
		notes: []string{"unknown-label:#plumbing;name=plumbing;project=Personal"}}},
	{id: "12.4", text: `Book #"to read"`, want: want{title: "Book", labels: []string{"to read"},
		parts: []string{`label:#"to read"=to read`}}},
	{id: "12.5", text: "Book #\U0000201Cto read\U0000201D", want: want{title: "Book", labels: []string{"to read"},
		parts: []string{"label:#\U0000201Cto read\U0000201D=to read"}}},
	{id: "12.6", text: "Buy milk +errand #errand #ERRAND", want: want{title: "Buy milk", labels: []string{"errand"},
		parts: []string{"label:+errand=errand", "label:#errand=errand", "label:#ERRAND=errand"}}},
	{id: "12.7", text: "Triage /Work #urgent", want: want{title: "Triage #urgent", project: "Work",
		parts: []string{"project:/Work=Work"}, notes: []string{"ambiguous-label:#urgent;name=urgent;project=Work;count=2"}}},
	{id: "12.8", text: "#health p3", want: want{refusal: "no-title",
		parts: []string{"label:#health=health", "priority:p3=3"}}},
	{id: "12.9", text: "#plumbing Fix sink /Home", want: want{title: "Fix sink", project: "Home",
		labels: []string{"plumbing"}, parts: []string{"label:#plumbing=plumbing", "project:/Home=Home"}}},
	{id: "12.10", text: "Buy milk #errand", given: givenRow{project: "Home"}, want: want{
		title: "Buy milk #errand", project: "Home", notes: []string{"unknown-label:#errand;name=errand;project=Home"}}},
	{id: "12.11", text: "Buy milk +errand #errand", kept: []string{"+errand", "#errand"}, want: want{
		title: "Buy milk +errand #errand"}},
	{id: "12.12", text: "Buy milk #errand", kept: []string{"+errand"}, want: want{title: "Buy milk",
		labels: []string{"errand"}, parts: []string{"label:#errand=errand"}, unused: []string{"+errand"}}},
	{id: "12.13", text: "Fix sink /Home #plumbing", notLookedUp: "projects", want: want{title: "Fix sink /Home #plumbing",
		notes: []string{"not-looked-up:/Home;name=Home;why=projects", "not-looked-up:#plumbing;name=plumbing;why=labels"}}},
	{id: "12.14", text: "Fix issue #123", want: want{title: "Fix issue #123"}},
	{id: "12.15", text: "Reply to PR #42", want: want{title: "Reply to PR #42"}},
	{id: "12.16", text: "Read chapter #3", want: want{title: "Read chapter #3"}},
	{id: "12.17", text: "Sort #123 and +123", want: want{title: "Sort #123 and +123",
		notes: []string{"unknown-label:+123;name=123;project=Personal"}}},
	{id: "12.18", text: `Fix #"123"`, want: want{title: `Fix #"123"`,
		notes: []string{`unknown-label:#"123";name=123;project=Personal`}}},
	{id: "12.19", text: "Heading # and ## and ###", want: want{title: "Heading # and ## and ###"}},
	{id: "12.20", text: "Learn C# in F# minor", want: want{title: "Learn C# in F# minor"}},
	{id: "12.21", text: "Fix a#b and x#errand", want: want{title: "Fix a#b and x#errand"}},
	{id: "12.22", text: "Paint it #fff", want: want{title: "Paint it #fff",
		notes: []string{"unknown-label:#fff;name=fff;project=Personal"}}},
	{id: "12.23", text: "Paint it #123456", want: want{title: "Paint it #123456"}},
	{id: "12.24", text: "Plan #3d", want: want{title: "Plan #3d",
		notes: []string{"unknown-label:#3d;name=3d;project=Personal"}}},
	{id: "12.25", text: "Buy milk #errand.", want: want{title: "Buy milk #errand.",
		notes: []string{"unknown-label:#errand.;name=errand.;project=Personal"}}},
	{id: "12.26", text: "Fix issues #123, #124", want: want{title: "Fix issues #123, #124",
		notes: []string{"unknown-label:#123,;name=123,;project=Personal"}}},
	{id: "12.27", text: "Buy milk (#errand)", want: want{title: "Buy milk (#errand)"}},
	{id: "12.28", text: `Buy "#errand" milk`, want: want{title: `Buy "#errand" milk`}},
	{id: "12.29", text: "x ##errand", want: want{title: "x ##errand",
		notes: []string{"unknown-label:##errand;name=#errand;project=Personal"}}},
	// 13. A backslash keeps a word as typed: before a word that would begin
	// a marker, by shape, it makes the word plain text and leaves the title;
	// every other backslash stays.
	{id: "13.1", text: `copy color \#fff`, want: want{title: "copy color #fff", escapes: []int{11}}},
	{id: "13.2", text: `finish \p1 draft`, want: want{title: "finish p1 draft", escapes: []int{7}}},
	{id: "13.3", text: `call \/Home office`, want: want{title: "call /Home office", escapes: []int{5}}},
	{id: "13.4", text: `Buy \+errand`, want: want{title: "Buy +errand", escapes: []int{4}}},
	{id: "13.5", text: `\due tomorrow`, want: want{title: "due tomorrow", escapes: []int{0}}},
	{id: "13.6", text: `Water plants \every week`, want: want{title: "Water plants every week", escapes: []int{13}}},
	{id: "13.7", text: `Read \+3d notes`, want: want{title: "Read +3d notes", escapes: []int{5}}},
	{id: "13.8", text: `Email \/"Side project"`, want: want{title: `Email /"Side project"`, escapes: []int{6}}},
	{id: "13.9", text: `Book \#"to read"`, want: want{title: `Book #"to read"`, escapes: []int{5}}},
	{id: "13.10", text: `\p1`, want: want{title: "p1", escapes: []int{0}}},
	{id: "13.11", text: `\due +3d`, want: want{title: "due", due: "2026-12-07", parts: []string{"date:+3d=2026-12-07"},
		escapes: []int{0}}},
	{id: "13.12", text: `\#fff #errand p1`, want: want{title: "#fff", labels: []string{"errand"}, priority: 1,
		parts: []string{"label:#errand=errand", "priority:p1=1"}, escapes: []int{0}}},
	{id: "13.13", text: `p1 \p1`, want: want{title: "p1", priority: 1, parts: []string{"priority:p1=1"}, escapes: []int{3}}},
	{id: "13.14", text: `Party \due feb 30`, want: want{title: "Party due feb 30", escapes: []int{6}}},
	{id: "13.15", text: `Call \/Hoem`, want: want{title: "Call /Hoem", escapes: []int{5}}},
	{id: "13.16", text: `Copy C:\temp to \\server\share`, want: want{title: `Copy C:\temp to \\server\share`}},
	{id: "13.17", text: `Draw \o/ and a\b`, want: want{title: `Draw \o/ and a\b`}},
	{id: "13.18", text: `Print \n and \hello`, want: want{title: `Print \n and \hello`}},
	{id: "13.19", text: `Fix \ and trailing \`, want: want{title: `Fix \ and trailing \`}},
	{id: "13.20", text: `Fix issue \#123`, want: want{title: `Fix issue \#123`}},
	{id: "13.21", text: `Pay \due`, want: want{title: `Pay \due`}},
	{id: "13.22", text: `Call mom \every now and then`, want: want{title: `Call mom \every now and then`}},
	{id: "13.23", text: `Fix \p5`, want: want{title: `Fix \p5`}},
	{id: "13.24", text: `x \\#fff`, want: want{title: `x \\#fff`}},
	{id: "13.25", text: `x \/ \+ \# \/""`, want: want{title: `x \/ \+ \# \/""`}},
	{id: "13.26", text: `due \tomorrow`, want: want{title: `due \tomorrow`}},
	{id: "13.27", text: `x (\p1) "\p1" '\p1`, want: want{title: `x (\p1) "\p1" '\p1`}},
	{id: "13.28", text: "x \U0000FF3Cp1 \U000000A5p1 \U000020A9p1 \U00002216p1",
		want: want{title: "x \U0000FF3Cp1 \U000000A5p1 \U000020A9p1 \U00002216p1"}},
	{id: "13.29", text: `\p1 p1`, kept: []string{"p1"}, want: want{title: "p1 p1", escapes: []int{0}}},
	{id: "13.30", text: `\due tomorrow`, kept: []string{"due tomorrow"}, want: want{title: "due tomorrow",
		unused: []string{"due tomorrow"}, escapes: []int{0}}},
	{id: "13.31", text: "\U0001F95B \\#fff \U000005E9\U000005DC\U000005D5\U000005DD p2", want: want{
		title: "\U0001F95B #fff \U000005E9\U000005DC\U000005D5\U000005DD", priority: 2, parts: []string{"priority:p2=2"},
		escapes: []int{2}}},
	{id: "13.32", text: `x \/Home \+errand`, notLookedUp: "projects", want: want{title: "x /Home +errand",
		escapes: []int{2, 9}}},

	// 14. du is due typed short: the same in everything, and text, as due
	// is, when no date or time follows it.
	{id: "14.1", text: "Call mom du fri", want: want{title: "Call mom", due: "2026-12-11",
		parts: []string{"due:du fri=2026-12-11"}}},
	{id: "14.2", text: "Dentist du tom 2pm", want: want{title: "Dentist", due: "2026-12-05", at: "14:00",
		parts: []string{"due:du tom 2pm=2026-12-05@14:00"}}},
	{id: "14.3", text: "Standup du 9am", want: want{title: "Standup", due: "2026-12-05", at: "09:00",
		parts: []string{"due:du 9am=-@09:00"}, usesNow: true}},
	{id: "14.4", text: "Standup du fri at 9:30", want: want{title: "Standup", due: "2026-12-11", at: "09:30",
		parts: []string{"due:du fri at 9:30=2026-12-11@09:30"}}},
	{id: "14.5", text: "Standup du at 2pm", want: want{title: "Standup", due: "2026-12-04", at: "14:00",
		parts: []string{"due:du at 2pm=-@14:00"}, usesNow: true}},
	{id: "14.6", text: "Dentist du 2pm tomorrow", want: want{title: "Dentist", due: "2026-12-05", at: "14:00",
		parts: []string{"due:du 2pm tomorrow=2026-12-05@14:00"}}},
	{id: "14.7", text: "Call mom Du Fri", want: want{title: "Call mom", due: "2026-12-11",
		parts: []string{"due:Du Fri=2026-12-11"}}},
	{id: "14.8", text: "Call mom DU fri", want: want{title: "Call mom", due: "2026-12-11",
		parts: []string{"due:DU fri=2026-12-11"}}},
	{id: "14.9", text: "Pain du jour", want: want{title: "Pain du jour"}},
	{id: "14.10", text: "Buy du pain", want: want{title: "Buy du pain"}},
	{id: "14.11", text: "Pain du jour du fri", want: want{title: "Pain du jour", due: "2026-12-11",
		parts: []string{"due:du fri=2026-12-11"}}},
	{id: "14.12", text: "Pay the amount du", want: want{title: "Pay the amount du"}},
	{id: "14.13", text: "Watch dune fri", want: want{title: "Watch dune fri"}},
	{id: "14.14", text: "Hire a duo mon", want: want{title: "Hire a duo mon"}},
	{id: "14.15", text: "Hike to Kathmandu fri", want: want{title: "Hike to Kathmandu fri"}},
	{id: "14.16", text: "x /du fri +due tom", want: want{title: "x /du fri +due tom",
		notes: []string{"unknown-project:/du;name=du", "unknown-label:+due;name=due;project=Personal"}}},
	{id: "14.17", text: `Call mom \du fri`, want: want{title: "Call mom du fri", escapes: []int{9}}},
	{id: "14.18", text: `Pay \du`, want: want{title: `Pay \du`}},
	{id: "14.19", text: "Fix sink due fri du mon", want: want{refusal: "duplicate:due:due fri|du mon",
		parts: []string{"due:due fri=2026-12-11", "due:du mon=2026-12-07"}}},
	{id: "14.20", text: "Fix sink du fri du mon", want: want{refusal: "duplicate:due:du fri|du mon",
		parts: []string{"due:du fri=2026-12-11", "due:du mon=2026-12-07"}}},
	{id: "14.21", text: "Renew passport du fri +3w", want: want{refusal: "duplicate:due:du fri|+3w",
		parts: []string{"due:du fri=2026-12-11", "date:+3w=2026-12-25"}}},
	{id: "14.22", text: "Party du feb 30", want: want{title: "Party du feb 30",
		notes: []string{"not-a-date:du feb 30;text=feb 30;why=no-such-day"}}},
	{id: "14.23", text: "Dentist du tom 25:00", want: want{title: "Dentist du tom 25:00",
		notes: []string{"not-a-time:du tom 25:00;text=25:00"}}},
	{id: "14.24", text: `Read "du fri" essay`, want: want{title: `Read "du fri" essay`}},
	{id: "14.25", text: "du fri", want: want{refusal: "no-title", parts: []string{"due:du fri=2026-12-11"}}},
	{id: "14.26", text: "x due du fri", want: want{title: "x due", due: "2026-12-11",
		parts: []string{"due:du fri=2026-12-11"}}},
	{id: "14.27", text: "Call dentist du tom 2pm p2", kept: []string{"du tom 2pm"}, want: want{
		title: "Call dentist du tom 2pm", priority: 2, parts: []string{"priority:p2=2"}}},
	{id: "14.28", text: "Dentist du tom 2pm", kept: []string{"due tom 2pm"}, want: want{title: "Dentist",
		due: "2026-12-05", at: "14:00", parts: []string{"due:du tom 2pm=2026-12-05@14:00"},
		unused: []string{"due tom 2pm"}}},
	{id: "14.29", text: "Standup du 9am", given: givenRow{due: "2026-12-07"}, want: want{title: "Standup",
		due: "2026-12-07", at: "09:00", parts: []string{"due:du 9am=-@09:00"}}},
	{id: "14.30", text: "Standup du fri", given: givenRow{due: "2026-12-07"}, want: want{
		refusal: "conflict:due_date:du fri", parts: []string{"due:du fri=2026-12-11"}}},
	{id: "14.31", text: "Standup every weekday du 9am", want: want{title: "Standup",
		rule: "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR", due: "2026-12-07", at: "09:00", usesNow: true,
		parts: []string{"repeat:every weekday=FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR", "due:du 9am=-@09:00"}}},
}

// parseRow parses a row in the world.
func parseRow(t testing.TB, row caseRow) Result {
	now := -1
	if row.now != nil {
		now = *row.now
	}
	return parseIn(t, row.text, row.kept, worldInput(t, row.today, now, row.given), row.notLookedUp)
}

// got is a result as a want, for comparing.
func got(text string, r Result) want {
	var w want
	w.title = r.Title
	if r.DueDate != nil {
		w.due = r.DueDate.String()
	}
	if r.DueTime != nil {
		w.at = r.DueTime.String()
	}
	if r.Priority != nil {
		w.priority = *r.Priority
	}
	if r.RRule != nil {
		w.rule = *r.RRule
	}
	if r.ProjectNamed {
		w.project = worldName(r.Project)
	}
	for _, l := range r.Labels {
		w.labels = append(w.labels, worldName(l))
	}
	for _, p := range r.Parts {
		w.parts = append(w.parts, partString(p))
	}
	for _, n := range r.Notes {
		w.notes = append(w.notes, noteString(text, n))
	}
	w.refusal = refusalString(r.Refusal)
	w.usesNow = r.UsesNow
	if len(r.UnusedKept) > 0 {
		w.unused = r.UnusedKept
	}
	if len(r.Escapes) > 0 {
		w.escapes = r.Escapes
	}
	return w
}

func TestCases(t *testing.T) {
	ran := 0
	seen := map[string]bool{}
	for _, row := range caseRows {
		require.False(t, seen[row.id], "row %s twice", row.id)
		seen[row.id] = true
		ran++
		t.Run(row.id, func(t *testing.T) {
			r := parseRow(t, row)
			require.Equal(t, row.want, got(row.text, r), "%s: %q", row.id, row.text)
			if !r.ProjectNamed {
				require.Equal(t, worldDefault, r.Project, "an unnamed project is the default")
			}
			requireSpansIn(t, row.text, r)
			require.Equal(t, r, parseRow(t, row), "deterministic")
		})
	}
	require.Positive(t, ran)
}

// TestResultsAreNeverNil: every list of a result is empty, never nil, so
// that a result is encoded as the fixture writes it ([] and not null).
func TestResultsAreNeverNil(t *testing.T) {
	for _, text := range []string{"", "Buy milk", "p1", "p1 p2", `\p1`} {
		r := Parse(text, nil, Input{Default: uuid.New()}, func(uuid.UUID) []Name { return nil })
		require.NotNil(t, r.Labels, "%q", text)
		require.NotNil(t, r.Parts, "%q", text)
		require.NotNil(t, r.Notes, "%q", text)
		require.NotNil(t, r.UnusedKept, "%q", text)
		require.NotNil(t, r.Escapes, "%q", text)
	}
}
