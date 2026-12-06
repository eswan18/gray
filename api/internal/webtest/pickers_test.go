package webtest

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/chromedp/cdproto/accessibility"
	"github.com/chromedp/chromedp"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/wire"
)

// A new project or label from the pickers (web design 6, "A new project
// or label"): a project or a label is made where one is
// chosen. The names are docs/web-accessible-names.md's, "A new project or
// label".

// projectNamed is u's one live project named name, as GET /api/v1/projects
// lists it for them; the test fails when there is none, or more than one.
func (h *Harness) projectNamed(u *User, name string) wire.Project {
	h.T.Helper()
	ps, err := h.Ops.ListProjects(context.Background(), u.ID, ops.ListParams{})
	if err != nil {
		h.T.Fatalf("webtest: the projects of %s: %v", u.Username, err)
	}
	var found []wire.Project
	for _, p := range ps {
		if p.Name == name {
			found = append(found, p)
		}
	}
	if len(found) != 1 {
		h.T.Fatalf("webtest: %s has %d projects named %q, not one", u.Username, len(found), name)
	}
	return found[0]
}

// waitOption waits until the select e lists an option shown as label: a
// select's options are its own, not elements the accessibility tree names
// as the suite finds others.
func (tab *Tab) waitOption(e El, label string) {
	tab.t.Helper()
	tab.waitUntil(fmt.Sprintf("%s to list %q", e.desc, label), func(ctx context.Context) (bool, error) {
		f, err := tab.only(ctx, e)
		if err != nil || f == nil {
			return false, err
		}
		var listed bool
		err = tab.callOn(ctx, f.backend, `function (label) {
			return [...this.options].some((o) => o.text.trim() === label);
		}`, &listed, label)
		return listed, err
	})
}

// labelNames are the names of the live labels of u's project, as GET
// /api/v1/projects/{id}/labels lists them for u.
func (h *Harness) labelNames(u *User, project uuid.UUID) []string {
	h.T.Helper()
	ls, err := h.Ops.ListLabels(context.Background(), u.ID, project, ops.ListParams{})
	if err != nil {
		h.T.Fatalf("webtest: the labels of %s's project %s: %v", u.Username, project, err)
	}
	names := make([]string, 0, len(ls))
	for _, l := range ls {
		names = append(names, l.Name)
	}
	return names
}

// labelsPosted is how many times the browser has sent POST
// /api/v1/projects/{project}/labels.
func (h *Harness) labelsPosted(project uuid.UUID) int {
	path := "/api/v1/projects/" + project.String() + "/labels"
	n := 0
	for _, r := range h.Served() {
		if r.Method == "POST" && r.Path == path {
			n++
		}
	}
	return n
}

// waitDescribed waits until e's accessible description, as the browser
// computes it (from aria-describedby), is want.
func (tab *Tab) waitDescribed(e El, want string) {
	tab.t.Helper()
	tab.waitUntil(fmt.Sprintf("%s to be described as %q", e.desc, want), func(ctx context.Context) (bool, error) {
		f, err := tab.only(ctx, e)
		if err != nil || f == nil {
			return false, err
		}
		res, err := chromedp.Call(ctx, accessibility.GetPartialAXTree,
			accessibility.GetPartialAXTreeParams{BackendNodeID: f.backend, FetchRelatives: new(false)})
		if err != nil {
			return false, err
		}
		for _, n := range res.Nodes {
			if n.BackendDOMNodeID == f.backend {
				return axString(n.Description) == want, nil
			}
		}
		return false, nil
	})
}

// TestALabelsNameIgnoresCase: a project's live labels never share a name
// ignoring case (migration 0014). In the panel's "New label…", a name the
// project has a label of in another case sends nothing: the form says so
// beside the field, naming the label as it is spelled, and offers it, and
// Use puts it on the task. A label of the name made elsewhere after the
// page read the project's labels is refused by the server; the app reads
// the labels again and offers that one the same way. Each project keeps
// one label of the name.
func TestALabelsNameIgnoresCase(t *testing.T) {
	h := New(t)
	u := h.SignIn("labelcase")
	home := h.CreateProject(u, "Home")
	work := h.CreateProject(u, "Work")
	bank := h.CreateTask(u, wire.TaskCreate{Title: "Call the bank", ProjectID: &home.ID})
	report := h.CreateTask(u, wire.TaskCreate{Title: "File the report", ProjectID: &work.ID})
	labels := Dialog("Labels")
	field := Field("Name of the new label")
	newLabel := Button("New label…").Within(labels)
	alert := Role("alert", "").Within(labels)

	// The cached list holds the label: Urgent is urgent, and nothing is sent.
	h.Go("/task/" + bank.ID.String())
	h.WaitVisible(Panel("Call the bank"))
	h.Click(Button("Change labels"))
	h.WaitVisible(labels)
	h.WaitText("This project has no labels yet.")
	h.Click(newLabel)
	h.WaitFocus(field)
	h.Type(field, "urgent")
	h.Press("Enter")
	h.WaitText("Created “urgent” and put it on the task.")
	h.waitUntil("the server to hold urgent on the task", func(context.Context) (bool, error) {
		return slices.Equal(h.Task(u, bank.ID).Labels, []string{"urgent"}), nil
	})
	// Off the task again, so that Use has something to do.
	h.Click(Checkbox("urgent").Within(labels))
	h.waitUntil("the server to take urgent off the task", func(context.Context) (bool, error) {
		return len(h.Task(u, bank.ID).Labels) == 0, nil
	})
	h.Click(newLabel)
	h.WaitFocus(field)
	h.Type(field, "Urgent")
	h.Press("Enter")
	taken := "There's already a label “urgent” in this project."
	h.WaitText(taken)
	assert.Equal(t, taken, h.Text(alert), "the refusal names the label as it is spelled")
	h.waitDescribed(field, taken)
	h.WaitVisible(Button("Use “urgent”").Within(labels))
	assert.Zero(t, h.Count(Button("Use “Urgent”")), "the label is offered by its own name")
	assert.Equal(t, 1, h.labelsPosted(home.ID), "a name the cached list has, in another case, was sent")
	h.Axe("a label's name taken in another case, the label offered")
	h.Click(Button("Use “urgent”").Within(labels))
	h.WaitText("Put “urgent” on the task.")
	h.WaitState(Checkbox("urgent").Within(labels), "checked", "true")
	h.waitUntil("the server to hold urgent on the task again", func(context.Context) (bool, error) {
		return slices.Equal(h.Task(u, bank.ID).Labels, []string{"urgent"}), nil
	})
	assert.Equal(t, []string{"urgent"}, h.labelNames(u, home.ID), "Home has one label of the name")
	h.Press("Escape")
	h.WaitGone(labels)

	// A label made elsewhere after the page read the labels: the server
	// refuses the name, and the labels read again offer it.
	h.WaitAPIIdle()
	h.Go("/task/" + report.ID.String())
	h.WaitVisible(Panel("File the report"))
	h.Click(Button("Change labels"))
	h.WaitVisible(labels)
	h.WaitText("This project has no labels yet.")
	h.CreateLabel(u, work.ID, "Urgent")
	h.Click(newLabel)
	h.WaitFocus(field)
	h.Type(field, "urgent")
	require.Zero(t, h.Count(Checkbox("Urgent").Within(labels)), "the page has not read the label made elsewhere")
	h.Press("Enter")
	taken = "There's already a label “Urgent” in this project."
	h.WaitText(taken)
	assert.Equal(t, taken, h.Text(alert), "the refusal names the label as it is spelled")
	h.waitDescribed(field, taken)
	h.WaitVisible(Button("Use “Urgent”").Within(labels))
	h.WaitState(Checkbox("Urgent").Within(labels), "checked", "false")
	assert.Equal(t, 1, h.labelsPosted(work.ID), "the name was sent once, and refused")
	h.Click(Button("Use “Urgent”").Within(labels))
	h.WaitText("Put “Urgent” on the task.")
	h.WaitState(Checkbox("Urgent").Within(labels), "checked", "true")
	h.waitUntil("the server to hold Urgent on the task", func(context.Context) (bool, error) {
		return slices.Equal(h.Task(u, report.ID).Labels, []string{"Urgent"}), nil
	})
	assert.Equal(t, []string{"Urgent"}, h.labelNames(u, work.ID), "Work has one label of the name")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestCreateFromThePickers: quick add's "New project…" makes a project and
// chooses it, and the task added goes there; in that task's panel, "New
// label…" makes a label in its project and puts it on the task; and the
// panel's "New project…" makes a project and then asks, as any move of a
// task with labels does, naming the label the move removes, moving the
// task only on Move. Each new form passes axe in both themes.
func TestCreateFromThePickers(t *testing.T) {
	h := New(t)
	u := h.SignIn("pickers")
	h.Go("/")
	h.WaitVisible(Field("Add a task"))

	// Quick add: a new project, chosen for the task about to be added.
	h.Click(RoleMatching("button", `^More($| ·)`))
	project := Field("Project")
	h.waitOption(project, "New project…")
	h.Choose(project, "New project…")
	name := Field("Name of the new project")
	h.WaitFocus(name)
	assert.Equal(t, h.Me(u).PersonalProjectID.String(), h.Value(project), "opening the form chose no project")
	h.Axe("quick add's new project")
	h.Type(name, "Garden")
	h.Press("Enter")
	h.WaitGone(name)
	garden := h.projectNamed(u, "Garden")
	h.waitUntil("quick add to choose Garden", func(context.Context) (bool, error) {
		return h.Value(project) == garden.ID.String(), nil
	})
	h.WaitFocus(project)
	h.Type(Field("Add a task"), "Plant bulbs")
	h.Press("Enter")
	h.WaitText("Added “Plant bulbs”")
	id := h.taskID(u, "Plant bulbs")
	assert.Equal(t, garden.ID, h.Task(u, id).ProjectID, "the task went to the project made for it")

	// The panel: a new label, made in the task's project and put on it.
	h.Go("/task/" + id.String())
	h.WaitVisible(Panel("Plant bulbs"))
	h.Click(Button("Change labels"))
	labels := Dialog("Labels")
	h.WaitVisible(labels)
	h.WaitText("This project has no labels yet.")
	h.Click(Button("New label…").Within(labels))
	label := Field("Name of the new label")
	h.WaitFocus(label)
	h.Axe("the labels' new label")
	h.Type(label, "bulbs")
	h.Press("Enter")
	h.WaitText("Created “bulbs” and put it on the task.")
	h.WaitState(Checkbox("bulbs").Within(labels), "checked", "true")
	h.WaitFocus(Button("New label…").Within(labels))
	h.waitUntil("the server to hold the label on the task", func(context.Context) (bool, error) {
		return slices.Equal(h.Task(u, id).Labels, []string{"bulbs"}), nil
	})
	h.Press("Escape")
	h.WaitGone(labels)
	assert.Contains(t, h.Text(Panel("Plant bulbs")), "bulbs", "the label shows on the task")

	// The panel's move: a new project, then the question any move of a task
	// with labels asks, naming the label it removes.
	h.Click(ValueButton("Project"))
	h.waitOption(Field("Project"), "New project…")
	h.Choose(Field("Project"), "New project…")
	name = Field("Name of the new project")
	h.WaitFocus(name)
	h.Type(name, "Greenhouse")
	h.Press("Enter")
	dialog := Dialog("Move to Greenhouse?")
	h.WaitVisible(dialog)
	h.WaitText("Its labels (bulbs) will be removed, since labels belong to a project.")
	h.WaitFocus(Button("Cancel").Within(dialog))
	greenhouse := h.projectNamed(u, "Greenhouse")
	assert.Equal(t, garden.ID, h.Task(u, id).ProjectID, "the task moved before Move")
	h.Axe("the move to a project just made")
	h.Click(Button("Move").Within(dialog))
	h.WaitText("Moved to Greenhouse")
	h.WaitText("Removed labels: bulbs")
	h.waitUntil("the server to hold the move", func(context.Context) (bool, error) {
		return h.Task(u, id).ProjectID == greenhouse.ID, nil
	})
	assert.Empty(t, h.Task(u, id).Labels, "the move removed the label")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestCreateFromThePickersOnAPhone: in the phone's add sheet, "New
// project…" opens its form, whose controls are 44 px targets, and which
// passes axe in both themes; Escape there closes the form and not the
// sheet; in the task's sheet, Cancel in the move's question after a project
// was made leaves the project made and the task where it was, and says so.
func TestCreateFromThePickersOnAPhone(t *testing.T) {
	h := New(t)
	u := h.SignIn("phonepicker")
	home := h.CreateProject(u, "Home")
	h.CreateLabel(u, home.ID, "chore")
	task := h.CreateTask(u, wire.TaskCreate{Title: "Sweep", ProjectID: &home.ID})
	h.Phone()
	h.Go("/")
	h.WaitVisible(Row("Sweep"))

	h.Click(Button("Add a task"))
	sheet := Dialog("Add a task")
	h.WaitVisible(sheet)
	h.Click(RoleMatching("button", `^More($| ·)`).Within(sheet))
	project := Field("Project").Within(sheet)
	h.waitOption(project, "New project…")
	h.Choose(project, "New project…")
	name := Field("Name of the new project").Within(sheet)
	h.WaitFocus(name)
	for _, e := range []El{name, Button("Add project").Within(sheet), Button("Cancel").Within(sheet)} {
		b := h.Box(e)
		assert.GreaterOrEqual(t, b.Width, minTarget, "%s is %.0f px wide", e, b.Width)
		assert.GreaterOrEqual(t, b.Height, minTarget, "%s is %.0f px high", e, b.Height)
	}
	h.Axe("the phone's sheet, a new project's form")
	h.Press("Escape")
	h.WaitGone(name)
	h.WaitVisible(sheet)
	h.WaitFocus(project)
	h.Press("Escape")
	h.WaitGone(sheet)

	// The task's sheet: a label on the task, then a project made from its
	// Project, and the move's question cancelled.
	h.Go("/task/" + task.ID.String())
	h.WaitVisible(Dialog("Sweep"))
	h.Click(Button("Change labels"))
	h.WaitVisible(Dialog("Labels"))
	h.Click(Checkbox("chore"))
	h.waitUntil("the server to hold the label", func(context.Context) (bool, error) {
		return len(h.Task(u, task.ID).Labels) == 1, nil
	})
	h.Press("Escape")
	h.WaitGone(Dialog("Labels"))
	h.WaitVisible(Dialog("Sweep")) // the popover's Escape closed it alone
	h.Click(ValueButton("Project"))
	h.waitOption(Field("Project"), "New project…")
	h.Choose(Field("Project"), "New project…")
	name = Field("Name of the new project")
	h.WaitFocus(name)
	h.Type(name, "Shed")
	h.Click(Button("Add project"))
	dialog := Dialog("Move to Shed?")
	h.WaitVisible(dialog)
	h.Axe("the phone's move to a project just made")
	h.Click(Button("Cancel").Within(dialog))
	h.WaitGone(dialog)
	h.WaitText("Created the project “Shed”")
	h.WaitText("The task stays in Home.")
	shed := h.projectNamed(u, "Shed")
	require.NotEqual(t, uuid.Nil, shed.ID)
	got := h.Task(u, task.ID)
	assert.Equal(t, home.ID, got.ProjectID, "Cancel moved the task")
	assert.Equal(t, []string{"chore"}, got.Labels, "Cancel took the label off")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}
