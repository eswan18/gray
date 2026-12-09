package webtest

import (
	"fmt"
	"testing"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"

	"github.com/eswan18/gray/api/wire"
)

// What a phone's screen and its sheets measure, at phones' sizes. iOS
// zooms a page in when a field whose type is under 16 px takes focus, and
// leaves it zoomed and panned sideways once the keyboard has gone; a page
// wider than the screen pans sideways too. The pinned browser does
// neither, so these measure what would make iOS do it: every field's type,
// and the document's and the sheets' widths. What only iOS shows (the
// zoom itself, the keyboard, Safari's bars over the page) the iOS
// simulator does, by hand.

// minFieldType is the least type of a field typed in on a phone, in CSS
// pixels: under it iOS zooms the page in as the field takes focus.
const minFieldType = 16.0

// fieldType is one text field shown on the page: its name and its type's
// size.
type fieldType struct {
	Name string
	Size float64
}

// fieldTypes are the sizes of the type of every field shown on the page
// that the keyboard comes up for: inputs that take text, textareas and
// selects, as index.css's rule for a touch screen names them.
func (tab *Tab) fieldTypes() []fieldType {
	tab.t.Helper()
	var out []fieldType
	tab.Eval(`[...document.querySelectorAll("input, textarea, select")]
		.filter((el) => !["checkbox", "radio", "range", "color", "file", "hidden", "button", "submit", "reset", "image"]
			.includes(el.type) && el.getClientRects().length > 0)
		.map((el) => ({
			Name: el.getAttribute("aria-label") || (el.labels && el.labels[0] ? el.labels[0].textContent : "") ||
				el.placeholder || el.tagName,
			Size: parseFloat(getComputedStyle(el).fontSize),
		}))`, &out)
	return out
}

// requireFieldTypes fails unless the page shows each field named in want,
// and every field shown is at least minFieldType; it returns the sizes by
// name.
func (tab *Tab) requireFieldTypes(where string, want ...string) map[string]float64 {
	tab.t.Helper()
	sizes := map[string]float64{}
	for _, f := range tab.fieldTypes() {
		sizes[f.Name] = f.Size
		assert.GreaterOrEqual(tab.t, f.Size, minFieldType,
			"%s: the field %q's type is %.1f px, under which iOS zooms the page as it takes focus", where, f.Name, f.Size)
	}
	for _, name := range want {
		_, ok := sizes[name]
		assert.True(tab.t, ok, "%s: no field %q among %v", where, name, sizes)
	}
	return sizes
}

// TestPhoneFieldsAreAtLeast16px: every field a phone shows, in quick add's
// sheet (its title, its details, More's date, time and project), in a
// task's sheet (the title's editor, the description's, the comment box)
// and on the search (its title field and its WHERE clause), is typed at 16
// px or more, so that iOS does not zoom the page as it takes focus; the
// title's editor keeps the heading's 21 px. On a touch screen the
// desktop's quick add is 16 px too (a phone turned sideways is that
// layout).
func TestPhoneFieldsAreAtLeast16px(t *testing.T) {
	h := New(t)
	u := h.SignIn("typesizes")
	today := h.Me(u).Today
	h.CreateTask(u, wire.TaskCreate{Title: "Call the bank", DueDate: &today})
	h.Phone()
	h.Go("/")
	h.WaitVisible(Row("Call the bank"))

	h.Click(Button("Add a task"))
	add := Dialog("Add a task")
	h.WaitVisible(add)
	h.Type(Field("Add a task").Within(add), "Buy milk")
	h.WaitVisible(Field("Details").Within(add))
	h.Click(Button("More").Within(add))
	h.WaitVisible(Field("Project").Within(add))
	h.requireFieldTypes("quick add's sheet", "Add a task", "Details", "Due date", "Due time", "Project")
	h.Click(Button("Close").Within(add))
	h.WaitGone(add)

	h.Click(Link("Call the bank"))
	sheet := Dialog("Call the bank")
	h.WaitVisible(sheet)
	h.Click(ValueButton("Title").Within(sheet))
	h.WaitFocus(Field("Title").Within(sheet))
	sizes := h.requireFieldTypes("the task's sheet, its title edited", "Title", "Add a comment")
	assert.InDelta(t, 21, sizes["Title"], 0.01, "the title's editor keeps the heading's type")
	h.Press("Escape")
	h.WaitGone(Field("Title").Within(sheet))
	h.Click(Button("Add a description").Within(sheet))
	h.WaitFocus(Field("Description").Within(sheet))
	h.requireFieldTypes("the task's sheet, its description edited", "Description", "Add a comment")
	h.Press("Escape")
	h.Click(Button("Close").Within(sheet))
	h.WaitGone(sheet)

	h.Go("/search")
	h.WaitVisible(Field("Search titles"))
	h.requireFieldTypes("the search", "Search titles")
	h.Click(Button("SQL"))
	h.WaitVisible(Field("WHERE clause"))
	h.requireFieldTypes("the search's SQL", "WHERE clause")

	tablet := h.NewTab()
	tablet.SignIn("typesizes-touch")
	tablet.TouchScreen()
	tablet.Go("/")
	tablet.WaitVisible(Field("Add a task"))
	tablet.requireFieldTypes("the desktop's quick add on a touch screen", "Add a task")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// phoneSize is a phone's screen, in CSS pixels, and its safe area's right
// inset, as env(safe-area-inset-right) reads it.
type phoneSize struct {
	name          string
	width, height int64
	insetRight    int64
}

// phoneSizes are the screens TestPhoneSheetsFitTheScreen measures: the
// narrowest phones, the suite's own, the largest iPhones, the page Safari
// leaves beside its side toolbar on the iPhone Duo's cover screen (466 ×
// 678 points, less the toolbar's 84), and that screen whole with the
// toolbar's band as a safe-area inset; and what shows above the on-screen
// keyboard and Safari's bars over it: an iPhone 17e's 362 px, read in
// Safari, and the Duo cover's, which no simulator has, taken as 340.
var phoneSizes = []phoneSize{
	{"a 360 × 740 phone", 360, 740, 0},
	{"the suite's 390 × 844 phone", phoneWidth, phoneHeight, 0},
	{"a 440 × 956 phone", 440, 956, 0},
	{"the iPhone Duo's cover, beside Safari's toolbar", 382, 678, 0},
	{"the iPhone Duo's cover, with an 84 px right inset", 466, 678, 84},
	{"an iPhone 17e above its keyboard", 390, 362, 0},
	{"the iPhone Duo's cover above its keyboard", 382, 340, 0},
}

// sizeTo makes the tab a touch phone of size p, from now on.
func (tab *Tab) sizeTo(p phoneSize) {
	tab.t.Helper()
	tab.phone = true
	tab.do("emulate "+p.name, chromedp.EmulateViewport(p.width, p.height,
		chromedp.EmulateMobile, chromedp.EmulateTouch, chromedp.EmulateScale(3)))
	insets := &emulation.SafeAreaInsets{}
	if p.insetRight > 0 {
		insets.Right = ptr(p.insetRight)
	}
	tab.do(fmt.Sprintf("set the right safe-area inset to %d px", p.insetRight),
		call(emulation.SetSafeAreaInsetsOverride, emulation.SetSafeAreaInsetsOverrideParams{Insets: insets}))
}

// sheetFit is what TestPhoneSheetsFitTheScreen reads of the page and its
// one phone sheet.
type sheetFit struct {
	Client, Scroll         float64 // the document's width and scrollWidth
	Left, Right, Bottom    float64 // the sheet's edges
	Height, Visible        float64 // the sheet's height, and the visual viewport's
	FootTop, FootW         float64 // the sheet's foot, under it
	FootColor, SheetColor  string
	InsetRight             float64
	ContentLeft, ContentRt float64 // the leftmost and rightmost of the sheet's controls
}

// fit reads sheetFit.
func (tab *Tab) fit() sheetFit {
	tab.t.Helper()
	var f sheetFit
	tab.Eval(`(() => {
		const sheet = document.querySelector("[data-phone-sheet]");
		const foot = document.querySelector("[data-sheet-foot]");
		const s = sheet.getBoundingClientRect(), r = foot.getBoundingClientRect();
		const probe = document.createElement("div");
		probe.style.cssText = "position:fixed;padding-right:env(safe-area-inset-right)";
		document.body.append(probe);
		const inset = parseFloat(getComputedStyle(probe).paddingRight);
		probe.remove();
		const controls = [...sheet.querySelectorAll("input, textarea, select, button")]
			.map((el) => el.getBoundingClientRect()).filter((b) => b.width > 0);
		return {
			Client: document.documentElement.clientWidth, Scroll: document.documentElement.scrollWidth,
			Left: s.left, Right: s.right, Bottom: s.bottom, Height: s.height, Visible: visualViewport.height,
			FootTop: r.top, FootW: r.width,
			FootColor: getComputedStyle(foot).backgroundColor, SheetColor: getComputedStyle(sheet).backgroundColor,
			InsetRight: inset,
			ContentLeft: Math.min(...controls.map((b) => b.left)), ContentRt: Math.max(...controls.map((b) => b.right)),
		};
	})()`, &f)
	return f
}

// requireFits fails unless the document is no wider than the screen and
// the sheet lies across it from edge to edge, within its height, its
// controls inside it, and its foot of its colour right under it.
func (tab *Tab) requireFits(where string, p phoneSize) {
	tab.t.Helper()
	f := tab.fit()
	t := tab.t
	assert.LessOrEqual(t, f.Scroll, f.Client, "%s, %s: the document is %v px wide on a %v px screen: iOS pans it sideways",
		where, p.name, f.Scroll, f.Client)
	assert.InDelta(t, float64(p.width), f.Client, 0.5, "%s, %s: the screen's width", where, p.name)
	assert.InDelta(t, 0, f.Left, 0.5, "%s, %s: the sheet's left edge is not the screen's", where, p.name)
	assert.InDelta(t, f.Client, f.Right, 0.5, "%s, %s: the sheet's right edge is not the screen's", where, p.name)
	assert.LessOrEqual(t, f.Height, f.Visible+0.5, "%s, %s: the sheet is taller than the screen", where, p.name)
	assert.GreaterOrEqual(t, f.ContentLeft, 0.0, "%s, %s: a control of the sheet starts off the screen", where, p.name)
	assert.LessOrEqual(t, f.ContentRt, f.Client+0.5, "%s, %s: a control of the sheet ends off the screen", where, p.name)
	assert.InDelta(t, float64(p.insetRight), f.InsetRight, 0.5, "%s, %s: the right inset", where, p.name)
	assert.InDelta(t, f.Bottom, f.FootTop, 0.5, "%s, %s: the sheet's foot does not start at its bottom", where, p.name)
	assert.InDelta(t, f.Client, f.FootW, 0.5, "%s, %s: the sheet's foot is not the screen's width", where, p.name)
	assert.Equal(t, f.SheetColor, f.FootColor, "%s, %s: the sheet's foot is not the sheet's colour", where, p.name)
}

// inSight fails unless e is wholly within the sheet and the part of it
// that scrolls does not hide it: a press at its middle reaches it.
func (tab *Tab) inSight(where string, p phoneSize, e El) {
	tab.t.Helper()
	b := tab.Box(e)
	var hit bool
	tab.Eval(fmt.Sprintf(`(() => {
		const s = document.querySelector("[data-phone-sheet]").getBoundingClientRect();
		const el = document.elementFromPoint(%f, %f);
		const c = el && el.closest("button, input, select, textarea");
		return %f >= s.top - 0.5 && %f <= s.bottom + 0.5 && !!c && Math.abs(c.getBoundingClientRect().top - %f) < 0.5;
	})()`, b.X+b.Width/2, b.Y+b.Height/2, b.Y, b.Y+b.Height, b.Y), &hit)
	assert.True(tab.t, hit, "%s, %s: %s is not in sight (%+v)", where, p.name, e, b)
}

// TestPhoneSheetsFitTheScreen: at each phone's size (phoneSizes), quick
// add's sheet as it opens, with a long title, a date read from it, several
// lines of details and More open, and a task's sheet, each lie across the
// screen from edge to edge, no taller than it, with nothing wider than the
// screen. Quick add's More and Add stay in sight at its foot while what is
// above them scrolls, the details typed in are in sight, and Add adds the
// task, at the shortest screen too.
func TestPhoneSheetsFitTheScreen(t *testing.T) {
	h := New(t)
	u := h.SignIn("sheetfit")
	today := h.Me(u).Today
	work := h.CreateProject(u, "Work and the long-named things that go with it")
	for i := range 12 {
		in := wire.TaskCreate{Title: fmt.Sprintf("Renew the registration of the car, part %d of twelve", i+1)}
		if i%2 == 0 {
			in.DueDate = &today
		}
		if i%3 == 0 {
			in.ProjectID = &work.ID
		}
		h.CreateTask(u, in)
	}
	first := "Renew the registration of the car, part 1 of twelve"
	for i, p := range phoneSizes {
		h.sizeTo(p)
		h.Go("/")
		h.WaitVisible(Row(first))

		h.Click(Link(first))
		sheet := Dialog(first)
		h.WaitVisible(sheet)
		h.WaitStill()
		h.requireFits("a task's sheet", p)
		h.Click(Button("Close").Within(sheet))
		h.WaitGone(sheet)

		h.Click(Button("Add a task"))
		add := Dialog("Add a task")
		h.WaitVisible(add)
		h.WaitStill()
		h.requireFits("quick add, opened", p)
		title := fmt.Sprintf("Renew the passport and the travel insurance before the trip %d", i)
		h.Type(Field("Add a task").Within(add), title+" due tom ")
		h.WaitVisible(Button("Keep “due tom” in the title").Within(add))
		h.Type(Field("Details").Within(add), "Bring the old passport\nPhotos from the booth\nCheck the fee online\nAsk about express")
		h.WaitStill()
		h.inSight("quick add, its details typed", p, Button("More").Within(add))
		h.inSight("quick add, its details typed", p, Button("Add").Within(add))
		var caret Box
		h.Eval(`(() => { const r = document.activeElement.getBoundingClientRect(),
			b = (document.querySelector("[data-phone-sheet] [data-sheet-body]") ??
				document.querySelector("[data-phone-sheet]")).getBoundingClientRect();
			return { X: r.x, Y: Math.max(r.y, b.y), Width: r.width, Height: Math.min(r.bottom, b.bottom) - Math.max(r.y, b.y) }; })()`, &caret)
		assert.Greater(t, caret.Height, 20.0, "%s: the details typed in are out of sight", p.name)
		h.Click(Button("More").Within(add))
		h.WaitVisible(Field("Project").Within(add))
		h.WaitStill()
		h.requireFits("quick add, with its fields filled and More open", p)
		h.inSight("quick add, More open", p, Button("More").Within(add))
		h.inSight("quick add, More open", p, Button("Add").Within(add))
		h.inSight("quick add, More open: its rows scrolled into sight", p, Field("Due date").Within(add))
		h.Click(Button("Add").Within(add))
		h.WaitGone(add)
		h.WaitText("Added “" + title + "”")
	}
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}
