package webtest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/chromedp/cdproto/accessibility"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/network"
	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/storage"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// An El names an element as a person using a screen reader finds it: by
// its role and its accessible name, as the browser computes them
// (Accessibility.queryAXTree), never by a CSS class, a test id or the
// shape of the DOM. A fixed name ("Add a task", `Complete “Pay
// rent”`) is a stable hook the screens already owe their users; the
// selectors the screens are asked to keep are in the suite's report and in
// the flows below.
type El struct {
	roles  []string // any of these; none: any role
	name   string   // the exact accessible name, when re is nil
	re     *regexp.Regexp
	within *El // only inside this element
	has    *El // only an element holding this one
	// innermost: of the elements that match, only those holding no other
	// that matches.
	innermost bool
	// level: only a heading of this level (1 to 6); 0, any.
	level int
	desc  string
}

func (e El) String() string { return e.desc }

// Role is the element of role named exactly name.
func Role(role, name string) El {
	return El{roles: []string{role}, name: name, desc: fmt.Sprintf("the %s %q", role, name)}
}

// RoleMatching is the element of role whose name matches the regular
// expression pattern.
func RoleMatching(role, pattern string) El {
	return El{roles: []string{role}, re: regexp.MustCompile(pattern), desc: fmt.Sprintf("the %s matching /%s/", role, pattern)}
}

// Button, Link, Heading, Checkbox, Dialog, Region and the rest are Role
// for the roles the screens use.
func Button(name string) El   { return Role("button", name) }
func Link(name string) El     { return Role("link", name) }
func Checkbox(name string) El { return Role("checkbox", name) }
func MenuItem(name string) El { return Role("menuitem", name) }
func Menu(name string) El     { return Role("menu", name) }
func Region(name string) El   { return Role("region", name) }

// Heading is the heading named name, ignoring case: Chrome names a heading
// by its text as shown, and the sections' headings are styled in capitals.
func Heading(name string) El {
	return El{roles: []string{"heading"}, re: regexp.MustCompile(`(?i)^` + regexp.QuoteMeta(name) + `$`),
		desc: fmt.Sprintf("the heading %q", name)}
}

// ScreenHeading is a screen's level-one heading named name, ignoring case
// as Heading does: the screen's name, which a
// section's level-two heading of the same name ("Today" on Today) is not.
func ScreenHeading(name string) El {
	e := Heading(name)
	e.level = 1
	e.desc = fmt.Sprintf("the level-one heading %q", name)
	return e
}

// Dialog is the dialog or alert dialog named name.
func Dialog(name string) El {
	return El{roles: []string{"dialog", "alertdialog"}, name: name, desc: fmt.Sprintf("the dialog %q", name)}
}

// Panel is the task panel: the complementary landmark (an aside) named by
// its task's title.
func Panel(title string) El { return Role("complementary", title) }

// fieldRoles are the roles of form controls. Chrome gives native date,
// time and date-time inputs roles of its own (Date, InputTime, DateTime).
var fieldRoles = []string{"textbox", "searchbox", "combobox", "spinbutton", "listbox", "checkbox", "radio", "switch",
	"slider", "Date", "InputTime", "DateTime"}

// Field is the form control labelled label, of any kind: a text field, a
// search field, a select, a number, a date or a time, a checkbox or a radio
// button.
func Field(label string) El {
	return El{roles: fieldRoles, name: label, desc: fmt.Sprintf("the field %q", label)}
}

// Row is the row of the task titled title: the list item that holds the
// link to it, and no list item that does (Coming up's days are list items
// holding their rows).
func Row(title string) El {
	link := Link(title)
	return El{roles: []string{"listitem"}, has: &link, innermost: true, desc: fmt.Sprintf("the row of %q", title)}
}

// Within narrows e to the inside of container, which must be one element.
func (e El) Within(container El) El {
	e.within = &container
	e.desc += " in " + container.desc
	return e
}

// found is one element that matched.
type found struct {
	backend     cdp.BackendNodeID
	role        string
	name        string
	description string            // its accessible description, as the browser computes it
	props       map[string]string // the node's accessibility properties: checked, expanded, pressed, disabled…
}

func (f found) String() string { return fmt.Sprintf("%s %q", f.role, f.name) }

// query returns the elements e names now, ignoring those hidden from the
// accessibility tree (display: none, visibility: hidden, aria-hidden).
func (tab *Tab) query(ctx context.Context, e El) ([]found, error) {
	var root cdp.BackendNodeID
	if e.within != nil {
		containers, err := tab.query(ctx, *e.within)
		if err != nil {
			return nil, err
		}
		if len(containers) != 1 {
			return nil, nil
		}
		root = containers[0].backend
	} else {
		doc, err := chromedp.Call(ctx, dom.GetDocument, dom.GetDocumentParams{Depth: new(int64(0))})
		if err != nil {
			return nil, err
		}
		root = doc.Root.BackendNodeID
	}
	params := accessibility.QueryAXTreeParams{BackendNodeID: root}
	if e.re == nil && e.name != "" {
		params.AccessibleName = e.name
	}
	if len(e.roles) == 1 {
		params.Role = e.roles[0]
	}
	res, err := chromedp.Call(ctx, accessibility.QueryAXTree, params)
	if err != nil {
		return nil, err
	}
	var out []found
	for _, n := range res.Nodes {
		if n.Ignored || n.BackendDOMNodeID == 0 {
			continue
		}
		f := found{backend: n.BackendDOMNodeID, role: axString(n.Role), name: axString(n.Name),
			description: axString(n.Description), props: map[string]string{}}
		for _, p := range n.Properties {
			f.props[string(p.Name)] = axString(p.Value)
		}
		if len(e.roles) > 1 && !slices.Contains(e.roles, f.role) {
			continue
		}
		if e.re != nil && !e.re.MatchString(f.name) {
			continue
		}
		if e.re == nil && e.name != "" && f.name != e.name {
			continue
		}
		if e.level != 0 && f.props["level"] != fmt.Sprint(e.level) {
			continue
		}
		if e.has != nil {
			inner := *e.has
			inner.within = nil
			held, err := tab.queryUnder(ctx, f.backend, inner)
			if err != nil {
				return nil, err
			}
			if len(held) == 0 {
				continue
			}
		}
		out = append(out, f)
	}
	if e.innermost && len(out) > 1 {
		return tab.innermost(ctx, out)
	}
	return out, nil
}

// innermost is those of all that hold none of the others.
func (tab *Tab) innermost(ctx context.Context, all []found) ([]found, error) {
	var out []found
	for i, outer := range all {
		holds := false
		for j, inner := range all {
			if i == j {
				continue
			}
			obj, err := tab.object(ctx, inner.backend)
			if err != nil {
				return nil, err
			}
			var under bool
			var what string
			if err := tab.callOnObject(ctx, outer.backend, obj, &under, &what); err != nil {
				return nil, err
			}
			if under {
				holds = true
				break
			}
		}
		if !holds {
			out = append(out, outer)
		}
	}
	return out, nil
}

// queryUnder is query inside the element backend.
func (tab *Tab) queryUnder(ctx context.Context, backend cdp.BackendNodeID, e El) ([]found, error) {
	params := accessibility.QueryAXTreeParams{BackendNodeID: backend, Role: e.roles[0]}
	if e.re == nil {
		params.AccessibleName = e.name
	}
	res, err := chromedp.Call(ctx, accessibility.QueryAXTree, params)
	if err != nil {
		return nil, err
	}
	var out []found
	for _, n := range res.Nodes {
		if n.Ignored || n.BackendDOMNodeID == 0 || (e.re != nil && !e.re.MatchString(axString(n.Name))) {
			continue
		}
		out = append(out, found{backend: n.BackendDOMNodeID, role: axString(n.Role), name: axString(n.Name)})
	}
	return out, nil
}

// axString is an accessibility value as text.
func axString(v *accessibility.Value) string {
	if v == nil || len(v.Value) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(v.Value, &s); err == nil {
		return s
	}
	return string(v.Value)
}

// waitUntil checks cond until it holds, at most stepTimeout, and fails the
// test saying what it waited for when it never does. It is the one way the
// suite waits: on a condition, never for a time.
func (tab *Tab) waitUntil(what string, cond func(ctx context.Context) (bool, error)) {
	tab.t.Helper()
	ctx, cancel := tab.step()
	defer cancel()
	ticker := time.NewTicker(pollEvery)
	defer ticker.Stop()
	var last error
	for {
		ok, err := cond(ctx)
		if ok && err == nil {
			return
		}
		// The step's own deadline, reached mid-check, says nothing of why
		// the condition did not hold: the error before it does.
		if err != nil && ctx.Err() == nil {
			last = err
		}
		select {
		case <-ctx.Done():
			if last != nil {
				tab.fail("waited %s for %s; the last error: %v", stepTimeout, what, last)
			}
			tab.fail("waited %s for %s", stepTimeout, what)
		case <-ticker.C:
		}
	}
}

// one waits until e names exactly one element that is rendered (has a box)
// and returns it.
func (tab *Tab) one(e El) found {
	tab.t.Helper()
	var got found
	tab.waitUntil(e.desc+" to be the one such element on screen", func(ctx context.Context) (bool, error) {
		f, err := tab.only(ctx, e)
		if err != nil || f == nil {
			return false, err
		}
		got = *f
		return true, nil
	})
	return got
}

// center is the middle of the element's first box, in the viewport's
// coordinates, and false when it has none (it is not rendered).
func (tab *Tab) center(ctx context.Context, backend cdp.BackendNodeID) ([2]float64, bool) {
	q, err := chromedp.Call(ctx, dom.GetContentQuads, dom.GetContentQuadsParams{BackendNodeID: backend})
	if err != nil || len(q.Quads) == 0 || len(q.Quads[0]) < 8 {
		return [2]float64{}, false
	}
	quad := q.Quads[0]
	x := (quad[0] + quad[2] + quad[4] + quad[6]) / 4
	y := (quad[1] + quad[3] + quad[5] + quad[7]) / 4
	return [2]float64{x, y}, true
}

// object is a handle on the element for runtime calls.
func (tab *Tab) object(ctx context.Context, backend cdp.BackendNodeID) (cdpruntime.RemoteObjectID, error) {
	r, err := chromedp.Call(ctx, dom.ResolveNode, dom.ResolveNodeParams{BackendNodeID: backend})
	if err != nil {
		return "", err
	}
	return r.Object.ObjectID, nil
}

// callOn calls the JavaScript function fn with this the element and args,
// and decodes its result into out (nil: ignored).
func (tab *Tab) callOn(ctx context.Context, backend cdp.BackendNodeID, fn string, out any, args ...any) error {
	id, err := tab.object(ctx, backend)
	if err != nil {
		return err
	}
	// Every argument goes in one array, spread into fn: an argument alone
	// that encodes as an empty JSON value ("", 0, false) is left out of the
	// protocol's message (its Value is omitempty), and fn would see
	// undefined.
	if args == nil {
		args = []any{}
	}
	all, err := json.Marshal(args)
	if err != nil {
		return err
	}
	res, err := chromedp.Call(ctx, cdpruntime.CallFunctionOn, cdpruntime.CallFunctionOnParams{
		FunctionDeclaration: "function (args) { return (" + fn + ").apply(this, args); }",
		ObjectID:            id, Arguments: []*cdpruntime.CallArgument{{Value: all}},
		ReturnByValue: new(true), AwaitPromise: new(true),
	})
	if err != nil {
		return err
	}
	if res.ExceptionDetails != nil {
		return fmt.Errorf("the page threw: %s", res.ExceptionDetails.Text)
	}
	if out != nil && res.Result != nil && len(res.Result.Value) > 0 {
		return json.Unmarshal(res.Result.Value, out)
	}
	return nil
}

// Click clicks e, as a person would: it waits until e is the one such
// element, enabled and not covered by another (a dialog's overlay, a
// toast), scrolls it into view and presses at its middle: the mouse on a
// desktop, a tap after Phone.
func (tab *Tab) Click(e El) {
	tab.t.Helper()
	tab.press(e, tab.clickable(e))
}

// clickable waits until e is clickable, as Click does, and returns the
// middle of it, where Click presses.
func (tab *Tab) clickable(e El) [2]float64 {
	tab.t.Helper()
	var at [2]float64
	tab.waitUntil(e.desc+" to be clickable", func(ctx context.Context) (bool, error) {
		f, err := tab.only(ctx, e)
		if err != nil || f == nil {
			return false, err
		}
		if f.props["disabled"] == "true" {
			return false, fmt.Errorf("%s is disabled", e.desc)
		}
		if _, err := chromedp.Call(ctx, dom.ScrollIntoViewIfNeeded, dom.ScrollIntoViewIfNeededParams{BackendNodeID: f.backend}); err != nil {
			return false, err
		}
		c, ok := tab.center(ctx, f.backend)
		if !ok {
			return false, nil
		}
		if err := tab.uncovered(ctx, f.backend, e, c); err != nil {
			return false, err
		}
		at = c
		return true, nil
	})
	return at
}

// press presses e at the point at, which clickable found: the mouse on a
// desktop, a tap after Phone.
func (tab *Tab) press(e El, at [2]float64) {
	tab.t.Helper()
	if tab.phone {
		tab.do("tap "+e.desc, chromedp.TapXY(at[0], at[1]))
	} else {
		tab.do("click "+e.desc, chromedp.MouseClickXY(at[0], at[1]))
	}
}

// uncovered fails when the point at, in the viewport, is not on the element
// backend or inside it, saying what covers it. The hit is the page's own
// (document.elementFromPoint): the element that a ::before or ::after
// belongs to (a row's link stretched over its line), and the input itself
// for the browser's own shadow trees (a date input's fields).
func (tab *Tab) uncovered(ctx context.Context, backend cdp.BackendNodeID, e El, at [2]float64) error {
	var hit struct {
		Inside bool
		What   string
	}
	if err := tab.callOn(ctx, backend, `function (x, y) {
		const hit = document.elementFromPoint(x, y);
		return { Inside: hit !== null && (this === hit || this.contains(hit)),
			What: hit ? hit.outerHTML.slice(0, 120) : "nothing" };
	}`, &hit, at[0], at[1]); err != nil {
		return err
	}
	if !hit.Inside {
		return fmt.Errorf("%s is covered by %s", e.desc, hit.What)
	}
	return nil
}

// callOnObject reports whether hit, an object, is the element backend or
// inside it, and if not, what hit is.
func (tab *Tab) callOnObject(ctx context.Context, backend cdp.BackendNodeID, hit cdpruntime.RemoteObjectID, under *bool, what *string) error {
	id, err := tab.object(ctx, backend)
	if err != nil {
		return err
	}
	res, err := chromedp.Call(ctx, cdpruntime.CallFunctionOn, cdpruntime.CallFunctionOnParams{
		FunctionDeclaration: `function (hit) {
			const inside = this === hit || this.contains(hit);
			const el = hit.nodeType === 1 ? hit : hit.parentElement;
			return [inside, el ? el.outerHTML.slice(0, 120) : String(hit)];
		}`,
		ObjectID: id, Arguments: []*cdpruntime.CallArgument{{ObjectID: hit}}, ReturnByValue: new(true),
	})
	if err != nil {
		return err
	}
	if res.ExceptionDetails != nil {
		return errors.New(res.ExceptionDetails.Text)
	}
	var pair []json.RawMessage
	if err := json.Unmarshal(res.Result.Value, &pair); err != nil || len(pair) != 2 {
		return fmt.Errorf("hit test: %s", res.Result.Value)
	}
	if err := json.Unmarshal(pair[0], under); err != nil {
		return err
	}
	return json.Unmarshal(pair[1], what)
}

// only is the one rendered element e names now, nil when there is none,
// and an error when there are several.
func (tab *Tab) only(ctx context.Context, e El) (*found, error) {
	all, err := tab.query(ctx, e)
	if err != nil {
		return nil, err
	}
	var shown []found
	for _, f := range all {
		if _, ok := tab.center(ctx, f.backend); ok {
			shown = append(shown, f)
		}
	}
	switch len(shown) {
	case 0:
		return nil, nil
	case 1:
		return &shown[0], nil
	}
	return nil, fmt.Errorf("%d elements match %s: %v", len(shown), e.desc, shown)
}

// WaitVisible waits until e is the one such element on screen.
func (tab *Tab) WaitVisible(e El) {
	tab.t.Helper()
	tab.one(e)
}

// WaitGone waits until nothing e names is on screen.
func (tab *Tab) WaitGone(e El) {
	tab.t.Helper()
	tab.waitUntil(e.desc+" to be gone", func(ctx context.Context) (bool, error) {
		all, err := tab.query(ctx, e)
		if err != nil {
			return false, err
		}
		for _, f := range all {
			if _, ok := tab.center(ctx, f.backend); ok {
				return false, nil
			}
		}
		return true, nil
	})
}

// Count is how many elements e names on screen now, without waiting.
func (tab *Tab) Count(e El) int {
	tab.t.Helper()
	ctx, cancel := tab.step()
	defer cancel()
	all, err := tab.query(ctx, e)
	if err != nil {
		tab.fail("count %s: %v", e.desc, err)
	}
	n := 0
	for _, f := range all {
		if _, ok := tab.center(ctx, f.backend); ok {
			n++
		}
	}
	return n
}

// State is e's accessibility state: checked, expanded, pressed, disabled,
// focused and the rest, by the names the protocol gives them, each "true",
// "false" or "mixed"; absent when the element has no such state.
func (tab *Tab) State(e El) map[string]string {
	tab.t.Helper()
	return tab.one(e).props
}

// Description is e's accessible description, as the browser computes it
// (aria-describedby's text): what a screen reader says after its name.
func (tab *Tab) Description(e El) string {
	tab.t.Helper()
	return tab.one(e).description
}

// WaitState waits until e's state name is value, such as
// WaitState(Checkbox(…), "checked", "true").
func (tab *Tab) WaitState(e El, name, value string) {
	tab.t.Helper()
	tab.waitUntil(fmt.Sprintf("%s to be %s=%s", e.desc, name, value), func(ctx context.Context) (bool, error) {
		f, err := tab.only(ctx, e)
		if err != nil || f == nil {
			return false, err
		}
		got := f.props[name]
		if got == "" {
			got = "false"
		}
		return got == value, nil
	})
}

// Text is e's text as shown (innerText).
func (tab *Tab) Text(e El) string {
	tab.t.Helper()
	f := tab.one(e)
	ctx, cancel := tab.step()
	defer cancel()
	var s string
	if err := tab.callOn(ctx, f.backend, `function () { return this.innerText; }`, &s); err != nil {
		tab.fail("the text of %s: %v", e.desc, err)
	}
	return s
}

// Value is the value of the field e.
func (tab *Tab) Value(e El) string {
	tab.t.Helper()
	f := tab.one(e)
	ctx, cancel := tab.step()
	defer cancel()
	var s string
	if err := tab.callOn(ctx, f.backend, `function () { return String(this.value); }`, &s); err != nil {
		tab.fail("the value of %s: %v", e.desc, err)
	}
	return s
}

// Attr is e's attribute name, "" when it has none.
func (tab *Tab) Attr(e El, name string) string {
	tab.t.Helper()
	f := tab.one(e)
	ctx, cancel := tab.step()
	defer cancel()
	var s string
	if err := tab.callOn(ctx, f.backend, `function (n) { return this.getAttribute(n) || ""; }`, &s, name); err != nil {
		tab.fail("the attribute %s of %s: %v", name, e.desc, err)
	}
	return s
}

// Box is e's size and place, in CSS pixels, as getBoundingClientRect gives
// them.
type Box struct{ X, Y, Width, Height float64 }

// Box is e's box.
func (tab *Tab) Box(e El) Box {
	tab.t.Helper()
	f := tab.one(e)
	ctx, cancel := tab.step()
	defer cancel()
	var b Box
	if err := tab.callOn(ctx, f.backend, `function () {
		const r = this.getBoundingClientRect();
		return { X: r.x, Y: r.y, Width: r.width, Height: r.height };
	}`, &b); err != nil {
		tab.fail("the box of %s: %v", e.desc, err)
	}
	return b
}

// Style is e's computed style property prop.
func (tab *Tab) Style(e El, prop string) string {
	tab.t.Helper()
	f := tab.one(e)
	ctx, cancel := tab.step()
	defer cancel()
	var s string
	if err := tab.callOn(ctx, f.backend, `function (p) { return getComputedStyle(this).getPropertyValue(p); }`, &s, prop); err != nil {
		tab.fail("the style %s of %s: %v", prop, e.desc, err)
	}
	return s
}

// Focus moves the keyboard's focus to e, as Tab or a click would.
func (tab *Tab) Focus(e El) {
	tab.t.Helper()
	f := tab.one(e)
	tab.do("focus "+e.desc, call(dom.Focus, dom.FocusParams{BackendNodeID: f.backend}))
}

// Focused is what has the keyboard's focus now: its role and name.
func (tab *Tab) Focused() string {
	tab.t.Helper()
	ctx, cancel := tab.step()
	defer cancel()
	f, err := tab.focused(ctx)
	if err != nil {
		tab.fail("what has focus: %v", err)
	}
	return f.String()
}

func (tab *Tab) focused(ctx context.Context) (found, error) {
	r, err := chromedp.Run(ctx, chromedp.Evaluate[*cdpruntime.RemoteObject](`document.activeElement`))
	if err != nil {
		return found{}, err
	}
	if r == nil || r.ObjectID == "" {
		return found{}, errors.New("nothing has focus")
	}
	d, err := chromedp.Call(ctx, dom.DescribeNode, dom.DescribeNodeParams{ObjectID: r.ObjectID})
	if err != nil {
		return found{}, err
	}
	ax, err := chromedp.Call(ctx, accessibility.GetPartialAXTree, accessibility.GetPartialAXTreeParams{
		BackendNodeID: d.Node.BackendNodeID, FetchRelatives: new(false)})
	if err != nil {
		return found{}, err
	}
	f := found{backend: d.Node.BackendNodeID, role: strings.ToLower(d.Node.NodeName)}
	if len(ax.Nodes) > 0 {
		f.role, f.name = axString(ax.Nodes[0].Role), axString(ax.Nodes[0].Name)
	}
	return f, nil
}

// HasFocus reports whether e names one element on screen now, and it has
// the keyboard's focus, without waiting.
func (tab *Tab) HasFocus(e El) bool {
	tab.t.Helper()
	ctx, cancel := tab.step()
	defer cancel()
	want, err := tab.only(ctx, e)
	if err != nil {
		tab.fail("%v", err)
	}
	if want == nil {
		return false
	}
	got, err := tab.focused(ctx)
	if err != nil {
		return false
	}
	return got.backend == want.backend
}

// WaitFocus waits until e has the keyboard's focus.
func (tab *Tab) WaitFocus(e El) {
	tab.t.Helper()
	tab.waitUntil(e.desc+" to have focus", func(ctx context.Context) (bool, error) {
		want, err := tab.only(ctx, e)
		if err != nil || want == nil {
			return false, err
		}
		got, err := tab.focused(ctx)
		if err != nil {
			return false, err
		}
		return got.backend == want.backend, nil
	})
}

// HasFocusWithin reports whether the keyboard's focus is on e or inside
// it, without waiting; e names one element, shown or not (a region whose
// own box is empty).
func (tab *Tab) HasFocusWithin(e El) bool {
	tab.t.Helper()
	ctx, cancel := tab.step()
	defer cancel()
	in, err := tab.focusWithin(ctx, e)
	if err != nil {
		tab.fail("%v", err)
	}
	return in
}

// WaitFocusWithin waits until the keyboard's focus is on e or inside it.
func (tab *Tab) WaitFocusWithin(e El) {
	tab.t.Helper()
	tab.waitUntil("focus in "+e.desc, func(ctx context.Context) (bool, error) {
		return tab.focusWithin(ctx, e)
	})
}

func (tab *Tab) focusWithin(ctx context.Context, e El) (bool, error) {
	all, err := tab.query(ctx, e)
	if err != nil {
		return false, err
	}
	if len(all) != 1 {
		return false, fmt.Errorf("%d elements match %s", len(all), e.desc)
	}
	var in bool
	err = tab.callOn(ctx, all[0].backend, `function () { return this.contains(document.activeElement); }`, &in)
	return in, err
}

// FocusLook says how what has the keyboard's focus shows it, once the
// page's transitions have ended (WaitStill): "ring", an outline of its own
// (index.css's :focus-visible, or the element's own ring); "frame", a
// framed field's look (web/src/ui/field-frame.ts): no outline of its own,
// and its frame, the nearest element around it with a border (every
// element has a border style, Tailwind's preflight's, but only a frame a
// width), bordered on every side and shadowed 1 px outside that in the
// focus colour; or else what it shows instead.
func (tab *Tab) FocusLook() string {
	tab.t.Helper()
	tab.WaitStill()
	var look string
	tab.Eval(`(() => {
		const el = document.activeElement;
		if (!el || el === document.body) return "nothing: nothing has focus";
		const own = getComputedStyle(el);
		if (!el.hasAttribute("data-framed-field")) return own.outlineStyle !== "none" ? "ring" : "no outline";
		if (own.outlineStyle !== "none") return "a ring of its own, inside its frame";
		let frame = el.parentElement;
		while (frame && getComputedStyle(frame).borderTopWidth === "0px") frame = frame.parentElement;
		if (!frame) return "no frame";
		// The focus colour where the frame is: a slab's is the other theme's.
		const probe = document.createElement("i");
		probe.style.color = "var(--gray-focus)";
		frame.append(probe);
		const focus = getComputedStyle(probe).color;
		probe.remove();
		const f = getComputedStyle(frame);
		const sides = [f.borderTopColor, f.borderRightColor, f.borderBottomColor, f.borderLeftColor];
		if (sides.some((c) => c !== focus)) return "a frame bordered " + sides.join(" / ") + ", not " + focus;
		if (!f.boxShadow.includes(focus + " 0px 0px 0px 1px")) return "a frame shadowed " + f.boxShadow;
		return "frame";
	})()`, &look)
	return look
}

// keyNames are the keys Press knows by name.
var keyNames = map[string]string{
	"Enter": kb.Enter, "Escape": kb.Escape, "Tab": kb.Tab, "Backspace": kb.Backspace, "Delete": kb.Delete,
	"ArrowDown": kb.ArrowDown, "ArrowUp": kb.ArrowUp, "ArrowLeft": kb.ArrowLeft, "ArrowRight": kb.ArrowRight,
	"Home": kb.Home, "End": kb.End, "Space": " ", "F8": kb.F8, "F10": kb.F10, "ContextMenu": kb.ContextMenu,
}

// Press presses key, by name (Enter, Escape, Tab, ArrowDown, Space, F8…)
// or as the one character it types ("j", "?", "/"), on whatever has focus,
// with modifiers held (chromedp.ModifierShift and the rest). Any other
// string fails the test: typed letter by letter, a name it does not know
// ("F8" as F, then 8) presses nothing it names, and the flow goes on as if
// it had.
func (tab *Tab) Press(key string, modifiers ...chromedp.Modifier) {
	tab.t.Helper()
	k, ok := keyNames[key]
	if !ok {
		if utf8.RuneCountInString(key) != 1 {
			tab.t.Fatalf("webtest: Press knows no key named %q: add it to keyNames, or Type the text", key)
		}
		k = key
	}
	var mods kb.Modifier
	for _, m := range modifiers {
		mods |= m
	}
	tab.do("press "+key, keys(k, mods)...)
}

// Type focuses the field e and types text into it, key by key, as a person
// would; "\n" is the Enter key.
func (tab *Tab) Type(e El, text string) {
	tab.t.Helper()
	tab.Focus(e)
	tab.do(fmt.Sprintf("type %q into %s", text, e.desc), keys(strings.ReplaceAll(text, "\n", kb.Enter), 0)...)
}

// keys are the events a keyboard sends for each key of text, with
// modifiers held: a key down carrying the text it types, then a key up.
// The text rides on the key down, as a real key's does, so a page that
// prevents the key down's default (a shortcut, a field's own Enter) stops
// the typing too; chromedp's KeyEvent sends the text as a separate event,
// which the browser types whatever the key down's handler did.
func keys(text string, modifiers kb.Modifier) []chromedp.Action[chromedp.Void] {
	var out []chromedp.Action[chromedp.Void]
	for _, r := range text {
		for _, ev := range kb.Encode(r) {
			switch ev.Type {
			case kb.KeyChar:
				continue // its text goes on the key down below
			case kb.KeyDown:
				if t := charText(r); t != "" {
					ev.Text, ev.UnmodifiedText = t, t
				} else {
					ev.Type = kb.KeyRawDown
				}
			}
			ev.Modifiers |= int64(modifiers)
			if modifiers&(kb.ModifierCtrl|kb.ModifierAlt|kb.ModifierMeta) != 0 {
				ev.Text, ev.UnmodifiedText = "", "" // a shortcut of the browser's types nothing
				if ev.Type == kb.KeyDown {
					ev.Type = kb.KeyRawDown
				}
			}
			out = append(out, call(input.DispatchKeyEvent, *ev))
		}
	}
	return out
}

// charText is the text the key r types, "" for a key that types none.
func charText(r rune) string {
	if k, ok := kb.Keys[r]; ok {
		if k.Print {
			return k.Text
		}
		return ""
	}
	return string(r)
}

// SetInputValue sets the field e's value as a person's edit would end, by
// the element's own value setter (which React's change tracking sees) and
// then input and change events: for native date, time and number inputs
// and selects, whose typing and pickers depend on the browser's locale.
func (tab *Tab) SetInputValue(e El, value string) {
	tab.t.Helper()
	f := tab.one(e)
	ctx, cancel := tab.step()
	defer cancel()
	err := tab.callOn(ctx, f.backend, `function (v) {
		const proto = this instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype
			: this instanceof HTMLSelectElement ? HTMLSelectElement.prototype : HTMLInputElement.prototype;
		this.focus();
		Object.getOwnPropertyDescriptor(proto, "value").set.call(this, v);
		this.dispatchEvent(new Event("input", { bubbles: true }));
		this.dispatchEvent(new Event("change", { bubbles: true }));
		return this.value;
	}`, nil, value)
	if err != nil {
		tab.fail("set %s to %q: %v", e.desc, value, err)
	}
}

// Choose picks the option shown as label in the native select e.
func (tab *Tab) Choose(e El, label string) {
	tab.t.Helper()
	f := tab.one(e)
	ctx, cancel := tab.step()
	defer cancel()
	var value string
	err := tab.callOn(ctx, f.backend, `function (label) {
		const o = [...this.options].find((o) => o.text.trim() === label);
		if (!o) throw new Error("no option " + label);
		return o.value;
	}`, &value, label)
	if err != nil {
		tab.fail("choose %q in %s: %v", label, e.desc, err)
	}
	cancel()
	tab.SetInputValue(e, value)
}

// RightClick presses the mouse's right button on e at fx of its width
// across and halfway down, with modifiers held, and returns that point, in
// the viewport: the browser sends the page a contextmenu event there. It
// waits, as Click does, until e is uncovered where it presses.
func (tab *Tab) RightClick(e El, fx float64, modifiers ...chromedp.Modifier) [2]float64 {
	tab.t.Helper()
	at := tab.pressPoint(e, fx, -1)
	tab.do("right-click "+e.desc, chromedp.MouseClickXY(at[0], at[1], chromedp.ButtonRight,
		chromedp.ButtonModifiers(modifiers...)))
	return at
}

// Hover moves the mouse to the middle of e, as a person's pointer resting
// on it, waiting as Click does until e is uncovered there.
func (tab *Tab) Hover(e El) {
	tab.t.Helper()
	at := tab.clickable(e)
	tab.do("hover "+e.desc, chromedp.MouseEvent(chromedp.MouseMoved, at[0], at[1]))
}

// LongPress holds a finger still on e, at two fifths of its width and
// halfway down, for hold, and lifts it: a long press, on a phone. The hold
// is a finger's, not a wait for anything.
func (tab *Tab) LongPress(e El, hold time.Duration) {
	tab.t.Helper()
	at := tab.pressPoint(e, 0.4, -1)
	point := []*input.TouchPoint{{X: at[0], Y: at[1], ID: new(1.0)}}
	tab.do("hold a finger on "+e.desc,
		call(input.DispatchTouchEvent, input.DispatchTouchEventParams{Type: input.DispatchTouchEventTypeTouchStart, TouchPoints: point}),
		chromedp.Sleep(hold),
		call(input.DispatchTouchEvent, input.DispatchTouchEventParams{Type: input.DispatchTouchEventTypeTouchEnd, TouchPoints: []*input.TouchPoint{}}),
	)
}

// Swipe drags a finger across e by dx CSS pixels (right when positive), at
// a finger's pace: a touch at two fifths of its width, moves of at most
// 4 px each a frame (16 ms) apart, a rest, and a lift. The page sees pointer
// events of type touch, as on a phone. A drag sent all at once would read as
// a flick, which completes however short it is. It waits, as Click does,
// until e is uncovered where the finger lands (not under a toast).
//
// The finger is still when it lifts (swipeRest), so that nothing of the
// swipe outlives it. Lifted while moving, it is a fling to Chrome, which
// runs on after the lift though e's touch-action (pan-y) drops every scroll
// it makes, so the page sees none of it; and a tap that lands while a fling
// runs is the tap that stops it, which Chrome on Linux swallows (on macOS
// it does not): its touch events reach the page, its click never comes. A
// tap at once after such a swipe was lost in most runs on CI's Linux
// runner: the fling of a lift at this pace lasts under 100 ms, a fast
// one's half a second. Neither the page nor the protocol shows when a
// fling ends, so nothing could wait for it; a finger lifted still starts
// none. A swipe that lifts while moving, as people's do, is Flick.
func (tab *Tab) Swipe(e El, dx float64) {
	tab.t.Helper()
	tab.drag(e, dx, 0, swipeStepPx, swipeRest, fmt.Sprintf("swipe %s by %.0f px", e.desc, dx))
}

// Flick drags a finger across e by dx CSS pixels (right when positive) at
// about speed CSS pixels a second, from where Swipe starts, one move a frame
// (16 ms) apart, and lifts it a frame after its last move, still moving: a
// person flicking a row away. The app reads it by swipe.ts's rules, as any
// gesture: its first move past 10 px decides it, a swipe when more across
// than down; released at least the threshold to the right (35% of the row,
// 80 px or more) or flicked (0.5 px/ms or faster over its last 100 ms, and
// 40 px or more from where it began), the row is completed; a press within
// 16 px of the window's sides is never a swipe, and only one row follows a
// finger at a time.
//
// Unlike Swipe's, this lift leaves Chrome a fling that runs on after it, and
// a tap while it runs is swallowed (see Swipe) unless the page has stopped
// the fling: the app's rows do, by preventing the default of the touch's
// moves once the gesture is decided sideways (use-swipe.ts). The browser
// stamps each event as it takes it, so a slow machine makes a flick slower,
// never faster; one whose lift came 80 ms or more after its last move would
// be a finger at rest, which starts no fling.
func (tab *Tab) Flick(e El, dx, speed float64) {
	tab.t.Helper()
	step := speed * swipeStepGap.Seconds()
	tab.drag(e, dx, 0, step, swipeStepGap, fmt.Sprintf("flick %s by %.0f px at %.0f px/s", e.desc, dx, speed))
}

// DragVertically draws a finger dy CSS pixels down the page (up when
// negative) from where Swipe starts on e, at Swipe's pace, and lifts it at
// rest: a scroll that starts on e, and must be the browser's, not e's.
func (tab *Tab) DragVertically(e El, dy float64) {
	tab.t.Helper()
	tab.drag(e, 0, dy, swipeStepPx, swipeRest, fmt.Sprintf("drag a finger %.0f px down from %s", dy, e.desc))
}

// drag presses a finger on e at two fifths of its width, moves it dx CSS
// pixels across and dy down in moves of at most stepPx, one frame
// (swipeStepGap) apart, and lifts it lift after its last move.
func (tab *Tab) drag(e El, dx, dy, stepPx float64, lift time.Duration, what string) {
	tab.t.Helper()
	tab.dragFrom(tab.pressPoint(e, 0.4, -1), dx, dy, stepPx, lift, what)
}

// pressPoint waits until e is uncovered where a finger presses on it, and
// returns that point: fx of its width across, and fy px below its top, or
// halfway down when fy is negative.
func (tab *Tab) pressPoint(e El, fx, fy float64) [2]float64 {
	tab.t.Helper()
	var at [2]float64
	tab.waitUntil(e.desc+" to be uncovered where a swipe starts", func(ctx context.Context) (bool, error) {
		f, err := tab.only(ctx, e)
		if err != nil || f == nil {
			return false, err
		}
		if _, err := chromedp.Call(ctx, dom.ScrollIntoViewIfNeeded, dom.ScrollIntoViewIfNeededParams{BackendNodeID: f.backend}); err != nil {
			return false, err
		}
		var b Box
		if err := tab.callOn(ctx, f.backend, `function () {
			const r = this.getBoundingClientRect();
			return { X: r.x, Y: r.y, Width: r.width, Height: r.height };
		}`, &b); err != nil {
			return false, err
		}
		y := b.Y + b.Height/2
		if fy >= 0 {
			y = b.Y + fy
		}
		at = [2]float64{b.X + b.Width*fx, y}
		return true, tab.uncovered(ctx, f.backend, e, at)
	})
	return at
}

// dragFrom presses a finger at the point at, in the viewport, moves it dx
// CSS pixels across and dy down in moves of at most stepPx, one frame
// (swipeStepGap) apart, and lifts it lift after its last move.
func (tab *Tab) dragFrom(at [2]float64, dx, dy, stepPx float64, lift time.Duration, what string) {
	tab.t.Helper()
	x, y := at[0], at[1]
	touch := func(typ input.DispatchTouchEventType, f float64) chromedp.Action[chromedp.Void] {
		points := []*input.TouchPoint{{X: x + dx*f, Y: y + dy*f, ID: new(1.0)}}
		if typ == input.DispatchTouchEventTypeTouchEnd {
			points = []*input.TouchPoint{}
		}
		return call(input.DispatchTouchEvent, input.DispatchTouchEventParams{Type: typ, TouchPoints: points})
	}
	steps := []chromedp.Action[chromedp.Void]{touch(input.DispatchTouchEventTypeTouchStart, 0)}
	n := int(math.Ceil(math.Hypot(dx, dy) / stepPx))
	for i := 1; i <= n; i++ {
		// The pace of a finger, not a wait for anything: the page reads a
		// gesture's speed from its events' times.
		steps = append(steps, chromedp.Sleep(swipeStepGap), touch(input.DispatchTouchEventTypeTouchMove, float64(i)/float64(n)))
	}
	// The finger lifts, still or moving: a pace, not a wait for anything.
	steps = append(steps, chromedp.Sleep(lift), touch(input.DispatchTouchEventTypeTouchEnd, 1))
	tab.do(what, steps...)
}

// DragSheet draws a finger dy CSS pixels down from the top of e, a phone's
// task sheet: from its grab handle, in its middle, 8 px below its top edge,
// where the sheet's header takes the drag (use-sheet-drag.ts), at Swipe's
// pace, lifted at rest.
func (tab *Tab) DragSheet(e El, dy float64) {
	tab.t.Helper()
	tab.dragFrom(tab.pressPoint(e, 0.5, 8), 0, dy, swipeStepPx, swipeRest,
		fmt.Sprintf("drag %s down by %.0f px", e.desc, dy))
}

// FlickSheet draws a finger dy CSS pixels down from where DragSheet starts
// on e at about speed CSS pixels a second, and lifts it a frame after its
// last move, still moving, as Flick does.
func (tab *Tab) FlickSheet(e El, dy, speed float64) {
	tab.t.Helper()
	step := speed * swipeStepGap.Seconds()
	tab.dragFrom(tab.pressPoint(e, 0.5, 8), 0, dy, step, swipeStepGap,
		fmt.Sprintf("flick %s down by %.0f px at %.0f px/s", e.desc, dy, speed))
}

// TapAbove taps the page above e, in the middle of the strip between the
// window's top and e's: where a phone's task sheet leaves the page behind
// it in sight, dimmed, its backdrop.
func (tab *Tab) TapAbove(e El) {
	tab.t.Helper()
	b := tab.Box(e)
	if b.Y < 2 {
		tab.fail("%s has no room above it to tap: its top is at %.0f px", e.desc, b.Y)
	}
	tab.do("tap above "+e.desc, chromedp.TapXY(b.X+b.Width/2, b.Y/2))
}

// A swipe's moves: at most this far, this long apart (one frame); and how
// long the finger is still before it lifts. Chrome reads a lift that comes
// 80 ms or more after the last move as a finger at rest, starting no fling
// (measured: 78 ms apart flung, 83 ms did not). The browser stamps each
// event as it takes it, so a slow machine only lengthens the still. A
// flick's moves are as far apart as its speed makes them, and it lifts a
// frame after its last.
const (
	swipeStepPx  = 4.0
	swipeStepGap = 16 * time.Millisecond
	swipeRest    = 150 * time.Millisecond
)

// Phone makes the tab a 390 × 844 touch phone (the phone layout is below
// 768 px), from now on: a click is then a tap.
func (tab *Tab) Phone() {
	tab.t.Helper()
	tab.phone = true
	tab.do("emulate a phone", chromedp.EmulateViewport(phoneWidth, phoneHeight,
		chromedp.EmulateMobile, chromedp.EmulateTouch, chromedp.EmulateScale(3)))
}

// TouchScreen makes the tab a touch screen at the desktop's size, from now
// on: a tablet's, or a laptop's used by a finger. Its pointer is coarse and
// does not hover, as a phone's; its layout is the desktop's, and a click
// is a tap.
func (tab *Tab) TouchScreen() {
	tab.t.Helper()
	tab.phone = true
	tab.do("emulate a touch screen", chromedp.EmulateViewport(desktopWidth, desktopHeight, chromedp.EmulateTouch))
}

// Pointer is what the page's media queries say of its pointing devices:
// the primary pointer's hover and pointer, and any pointer's, as "hover
// fine / hover fine" or "none coarse / none coarse".
func (tab *Tab) Pointer() string {
	tab.t.Helper()
	var s string
	tab.Eval(`(() => {
		const pick = (f, vs) => vs.find((v) => matchMedia("(" + f + ": " + v + ")").matches) || "?";
		return pick("hover", ["hover", "none"]) + " " + pick("pointer", ["fine", "coarse", "none"]) + " / " +
			pick("any-hover", ["hover", "none"]) + " " + pick("any-pointer", ["fine", "coarse", "none"]);
	})()`, &s)
	return s
}

// Viewport makes the page width × height CSS pixels, as a desktop window
// of that size: a narrower desktop than the tab's own (desktopWidth), such
// as one where the task panel lies over the page (768 to 1,099 px).
func (tab *Tab) Viewport(width, height int64) {
	tab.t.Helper()
	tab.do(fmt.Sprintf("make the window %d × %d", width, height), chromedp.EmulateViewport(width, height))
}

// Go opens path on the server in this tab, as typing its address would,
// waits for the page's load event and returns the document's response.
func (tab *Tab) Go(path string) *network.Response {
	tab.t.Helper()
	ctx, cancel := tab.step()
	defer cancel()
	resp, err := chromedp.Run(ctx, chromedp.NavigateResponse(tab.h.URL+path))
	if err != nil {
		tab.fail("open %s: %v", path, err)
	}
	return resp
}

// Reload reloads the page and waits for its load event.
func (tab *Tab) Reload() {
	tab.t.Helper()
	tab.do("reload", chromedp.Reload())
}

// Back goes back in the tab's history, as the browser's Back button.
func (tab *Tab) Back() {
	tab.t.Helper()
	tab.do("go back", chromedp.NavigateBack())
}

// Forward goes forward in the tab's history, as the browser's Forward
// button.
func (tab *Tab) Forward() {
	tab.t.Helper()
	tab.do("go forward", chromedp.NavigateForward())
}

// Location is the page's path and query.
func (tab *Tab) Location() string {
	tab.t.Helper()
	var loc string
	tab.Eval(`location.pathname + location.search`, &loc)
	return loc
}

// WaitURL waits until the page's path and query are pathAndQuery, on the
// server's origin.
func (tab *Tab) WaitURL(pathAndQuery string) {
	tab.t.Helper()
	tab.waitUntil("the address "+tab.h.URL+pathAndQuery, func(ctx context.Context) (bool, error) {
		loc, err := chromedp.Run(ctx, chromedp.Evaluate[string](`location.origin + location.pathname + location.search`))
		return loc == tab.h.URL+pathAndQuery, err
	})
}

// WaitAt waits until the page's path is path and its query has each of
// params, decoded, whatever else it has and however it is encoded.
func (tab *Tab) WaitAt(path string, params map[string]string) {
	tab.t.Helper()
	tab.waitUntil(fmt.Sprintf("the page to be at %s with %v", path, params), func(ctx context.Context) (bool, error) {
		var at struct {
			Origin, Path string
			Query        map[string]string
		}
		raw, err := chromedp.Run(ctx, chromedp.Evaluate[[]byte](`({ Origin: location.origin, Path: location.pathname,
			Query: Object.fromEntries(new URLSearchParams(location.search)) })`))
		if err != nil {
			return false, err
		}
		if err := json.Unmarshal(raw, &at); err != nil {
			return false, err
		}
		if at.Origin != tab.h.URL || at.Path != path {
			return false, nil
		}
		for k, v := range params {
			if at.Query[k] != v {
				return false, nil
			}
		}
		return true, nil
	})
}

// WaitText waits until the page's text, as shown, holds s.
func (tab *Tab) WaitText(s string) {
	tab.t.Helper()
	tab.waitUntil(fmt.Sprintf("the page to show %q", s), func(ctx context.Context) (bool, error) {
		return tab.pageHas(ctx, s)
	})
}

// WaitNoText waits until the page's text no longer holds s.
func (tab *Tab) WaitNoText(s string) {
	tab.t.Helper()
	tab.waitUntil(fmt.Sprintf("the page to stop showing %q", s), func(ctx context.Context) (bool, error) {
		has, err := tab.pageHas(ctx, s)
		return !has, err
	})
}

func (tab *Tab) pageHas(ctx context.Context, s string) (bool, error) {
	arg, _ := json.Marshal(s)
	return chromedp.Run(ctx, chromedp.Evaluate[bool](`(document.body ? document.body.innerText : "").includes(`+string(arg)+`)`))
}

// WaitAttr waits until the element the CSS selector sel names has the
// attribute name equal to value: for the page's own state, such as <html>'s
// data-theme, which no role names.
func (tab *Tab) WaitAttr(sel, name, value string) {
	tab.t.Helper()
	s, _ := json.Marshal(sel)
	n, _ := json.Marshal(name)
	tab.waitUntil(fmt.Sprintf("%s to have %s=%q", sel, name, value), func(ctx context.Context) (bool, error) {
		got, err := chromedp.Run(ctx, chromedp.Evaluate[string](
			`(() => { const e = document.querySelector(`+string(s)+`); return e ? (e.getAttribute(`+string(n)+`) || "") : ""; })()`))
		return got == value, err
	})
}

// WaitSettled waits until the page has loaded, its app has rendered into
// #root, its fonts are loaded and no CSS transition is running: what a
// person sees once the page stops changing on its own.
func (tab *Tab) WaitSettled() {
	tab.t.Helper()
	tab.waitUntil("the page to load, render the app and load its fonts", func(ctx context.Context) (bool, error) {
		return chromedp.Run(ctx, chromedp.Evaluate[bool](`document.readyState === "complete" &&
			document.fonts.status === "loaded" &&
			(document.getElementById("root") || { childElementCount: 0 }).childElementCount > 0`))
	})
	tab.WaitStill()
}

// WaitStill waits until no CSS transition is running in the page, so that
// every computed style is its final value. Under reduced motion, which
// every tab emulates, the app's styles make every transition 0.01 ms long,
// but a property read in the frame a transition starts still has its old
// value: a colour read, or checked by axe, right after a change of theme
// would be the old theme's.
func (tab *Tab) WaitStill() {
	tab.t.Helper()
	tab.waitUntil("the page's CSS transitions to end", func(ctx context.Context) (bool, error) {
		return chromedp.Run(ctx, chromedp.Evaluate[bool](
			`!document.getAnimations().some((a) => a instanceof CSSTransition && a.playState === "running")`))
	})
}

// Eval evaluates the JavaScript expression js in the page, awaiting it if
// it is a promise, and decodes its value into out (nil: ignored).
func (tab *Tab) Eval(js string, out any) {
	tab.t.Helper()
	ctx, cancel := tab.step()
	defer cancel()
	raw, err := chromedp.Run(ctx, chromedp.Evaluate[[]byte](js, chromedp.EvalAwaitPromise))
	if err != nil {
		tab.fail("evaluate %s: %v", js, err)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			tab.fail("evaluate %s: decoding %s: %v", js, raw, err)
		}
	}
}

// Fetched is a response the page's own fetch got.
type Fetched struct {
	Status      int    `json:"status"`
	ContentType string `json:"contentType"`
	Body        string `json:"body"`
}

// Fetch makes a request from the page, with fetch, as the app's client
// does: to the page's own origin, with its session cookie and nothing else
// that authenticates, and Content-Type: application/json on anything but a
// GET (the server's cross-site rule). body is JSON, or "" for none.
func (tab *Tab) Fetch(method, path, body string) Fetched {
	tab.t.Helper()
	m, _ := json.Marshal(method)
	p, _ := json.Marshal(path)
	b := []byte("null")
	if body != "" {
		b, _ = json.Marshal(body)
	}
	var f Fetched
	tab.Eval(`(async () => {
		const init = { method: `+string(m)+`, credentials: "same-origin", headers: {} };
		if (init.method !== "GET") init.headers["Content-Type"] = "application/json";
		const body = `+string(b)+`;
		if (body !== null) init.body = body;
		const r = await fetch(`+string(p)+`, init);
		return { status: r.status, contentType: r.headers.get("content-type") || "", body: await r.text() };
	})()`, &f)
	return f
}

// Cookies are the cookies the browser holds for the server's origin, as
// the protocol sees them, HttpOnly ones included.
func (tab *Tab) Cookies() []*network.Cookie {
	tab.t.Helper()
	ctx, cancel := tab.step()
	defer cancel()
	res, err := chromedp.Call(ctx, network.GetCookies, network.GetCookiesParams{URLs: []string{tab.h.URL + "/"}})
	if err != nil {
		tab.fail("the cookies: %v", err)
	}
	return res.Cookies
}

// ClearCookies removes every cookie of this tab's browser context, and no
// other's, as a session that expired or was signed out elsewhere.
func (tab *Tab) ClearCookies() {
	tab.t.Helper()
	ctx, cancel := tab.step()
	defer cancel()
	id := chromedp.FromContext(tab.ctx).BrowserContextID
	if id == "" {
		tab.fail("the tab has no browser context of its own")
	}
	if _, err := chromedp.CallBrowser(ctx, storage.ClearCookies, storage.ClearCookiesParams{BrowserContextID: id}); err != nil {
		tab.fail("clear the cookies: %v", err)
	}
}
