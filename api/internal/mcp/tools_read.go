package mcp

import (
	"fmt"

	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/wire"
)

// The read tools (design 7.4): list_tasks, get_task, list_projects,
// list_labels and list_filters; get_overview is in tools.go.

// The sizes of design 7.4's pages.
const (
	defaultTaskLimit = 25
	maxTaskLimit     = 100
	// maxListLimit is the most, and the default, of a page of projects,
	// labels or saved filters.
	maxListLimit    = 100
	defaultComments = 10
	maxComments     = 50
	historyEvents   = 20
)

// pageIn is the paging of list_projects, list_labels and list_filters.
type pageIn struct {
	Limit  *int `json:"limit"`
	Offset *int `json:"offset"`
}

// pageInput is pageIn's members, many what a page holds.
func pageInput(many string) []property {
	return []property{
		optional("limit", withDefault(integer("how many "+many+", 1 to 100", 1, maxListLimit), maxListLimit)),
		optional("offset", withDefault(atLeast("how many "+many+" to skip", 0), 0)),
	}
}

// paging is a page's place in its list, as list_tasks gives it.
type paging struct {
	HasMore    bool `json:"has_more"`
	NextOffset *int `json:"next_offset" jsonschema:"the offset of the next page, or null when there is none"`
}

// pageOf reads the page in names from a list of ops, in one read: one more
// than the page is asked for, so that whether there are more needs no
// count. It returns the page, its paging, and the summary line, which
// counts the page in ones.
func pageOf[T any](in pageIn, one string, list func(ops.ListParams) ([]T, error)) ([]T, paging, string, error) {
	limit, offset := maxListLimit, 0
	if in.Limit != nil {
		limit = *in.Limit
	}
	if in.Offset != nil {
		offset = *in.Offset
	}
	items, err := list(ops.ListParams{Limit: limit + 1, Offset: offset})
	if err != nil {
		return nil, paging{}, "", err
	}
	page := items[:min(len(items), limit)]
	if len(items) <= limit {
		return page, paging{}, plural(len(page), one) + "; no more", nil
	}
	next := offset + limit
	return page, paging{HasMore: true, NextOffset: &next},
		fmt.Sprintf("%s; more from offset %d", plural(len(page), one), next), nil
}

// list_tasks

type listTasksIn struct {
	Where   *string `json:"where"`
	Filter  *string `json:"filter"`
	Q       *string `json:"q"`
	Project *string `json:"project"`
	Sort    *string `json:"sort"`
	Order   *string `json:"order"`
	Limit   *int    `json:"limit"`
	Offset  *int    `json:"offset"`
}

type taskList struct {
	Tasks      []taskRow `json:"tasks"`
	HasMore    bool      `json:"has_more"`
	NextOffset *int      `json:"next_offset" jsonschema:"the offset of the next page, or null when there is none"`
}

// taskSorts are the sort keys ops.ListTasks takes.
var taskSorts = []string{"due_date", "priority", "created_at", "updated_at", "title", "completed_at"}

func listTasks() toolDef {
	return define(toolDef{
		name: "list_tasks", title: "List tasks", description: describeListTasks, scope: scopeRead,
		input: object(
			optional("where", text("a SQL where clause over api.tasks (see the description)", 1, maxWhere)),
			optional("filter", nameOrID("a saved filter's name or id, to run it")),
			optional("q", text("text the titles contain, ignoring case", 1, maxSearch)),
			optional("project", nameOrID("a project's name or id: keeps only its tasks")),
			optional("sort", enum("the sort key", taskSorts...)),
			optional("order", enum("asc or desc", "asc", "desc")),
			optional("limit", withDefault(integer("how many tasks, 1 to 100", 1, maxTaskLimit), defaultTaskLimit)),
			optional("offset", withDefault(atLeast("how many tasks to skip", 0), 0)),
		),
	}, func(c *call, in listTasksIn) (taskList, string, error) {
		limit, offset := defaultTaskLimit, 0
		if in.Limit != nil {
			limit = *in.Limit
		}
		if in.Offset != nil {
			offset = *in.Offset
		}
		p := wire.TaskListParams{Where: in.Where, Q: in.Q,
			ListParams: wire.ListParams{Limit: limit + 1, Offset: offset}}
		if in.Sort != nil {
			p.Sort = *in.Sort
		}
		if in.Order != nil {
			p.Order = *in.Order
		}
		if in.Project != nil {
			project, err := c.ops.ResolveProject(c.ctx, c.user, *in.Project)
			if err != nil {
				return taskList{}, "", read("project", err)
			}
			p.ProjectID = &project.ID
		}
		if in.Filter != nil {
			f, err := c.ops.ResolveFilter(c.ctx, c.user, *in.Filter)
			if err != nil {
				return taskList{}, "", read("saved filter", err)
			}
			p.FilterID = &f.ID
		}
		tasks, err := c.ops.ListTasks(c.ctx, c.user, p)
		if err != nil {
			return taskList{}, "", read("project or saved filter", err)
		}
		out := taskList{Tasks: rowsOf(tasks[:min(len(tasks), limit)]), HasMore: len(tasks) > limit}
		summary := plural(len(out.Tasks), "task") + "; no more"
		if out.HasMore {
			next := offset + limit
			out.NextOffset = &next
			summary = fmt.Sprintf("%s; more from offset %d", plural(len(out.Tasks), "task"), next)
		}
		return out, summary, nil
	})
}

// get_task

type getTaskIn struct {
	Task     string `json:"task"`
	Comments *int   `json:"comments"`
	History  *bool  `json:"history"`
}

type taskInFull struct {
	Task         fullTask  `json:"task"`
	Comments     []comment `json:"comments" jsonschema:"its most recent comments, newest first"`
	MoreComments bool      `json:"more_comments" jsonschema:"whether it has older comments than these"`
	History      []event   `json:"history" jsonschema:"its last 20 events, newest first, when history was asked for"`
}

func getTask() toolDef {
	return define(toolDef{
		name: "get_task", title: "Get a task", description: describeGetTask, scope: scopeRead,
		input: object(
			required("task", ref("the task's ref or id")),
			optional("comments", withDefault(integer("how many of its most recent comments, 0 to 50", 0, maxComments),
				defaultComments)),
			optional("history", withDefault(boolean("whether to give its last 20 events"), false)),
		),
	}, func(c *call, in getTaskIn) (taskInFull, string, error) {
		n := defaultComments
		if in.Comments != nil {
			n = *in.Comments
		}
		t, err := c.ops.GetTask(c.ctx, c.user, in.Task)
		if err != nil {
			return taskInFull{}, "", read("task", err)
		}
		// The rest by the task's full id, so that every read names the
		// task the first one found.
		id := t.ID.String()
		comments, err := c.ops.ListComments(c.ctx, c.user, id,
			ops.ListParams{Limit: n + 1, Sort: "created_at", Order: "desc"})
		if err != nil {
			return taskInFull{}, "", read("task", err)
		}
		out := taskInFull{Task: fullOf(t), MoreComments: len(comments) > n, Comments: []comment{}, History: []event{}}
		for _, cm := range comments[:min(len(comments), n)] {
			out.Comments = append(out.Comments, commentOf(cm, c.user))
		}
		if in.History != nil && *in.History {
			events, err := c.ops.ListTaskEvents(c.ctx, c.user, id, ops.ListParams{Limit: historyEvents})
			if err != nil {
				return taskInFull{}, "", read("task", err)
			}
			for _, e := range events {
				out.History = append(out.History, eventOf(e, c.user))
			}
		}
		state := "open"
		if t.CompletedAt != nil {
			state = "done"
		}
		return out, fmt.Sprintf("Task %s, %s: %s shown, %s", t.ShortID, state, plural(len(out.Comments), "comment"),
			plural(len(out.History), "event")), nil
	})
}

// list_projects

type projectList struct {
	Projects []project `json:"projects"`
	paging
}

func listProjects() toolDef {
	return define(toolDef{
		name: "list_projects", title: "List projects", description: describeListProjects, scope: scopeRead,
		input: object(pageInput("projects")...),
	}, func(c *call, in pageIn) (projectList, string, error) {
		ps, pg, summary, err := pageOf(in, "project", func(lp ops.ListParams) ([]wire.Project, error) {
			return c.ops.ListProjects(c.ctx, c.user, lp)
		})
		if err != nil {
			return projectList{}, "", read("project", err)
		}
		out := projectList{Projects: make([]project, 0, len(ps)), paging: pg}
		for _, p := range ps {
			out.Projects = append(out.Projects, projectOf(p))
		}
		return out, summary, nil
	})
}

// list_labels

type listLabelsIn struct {
	Project string `json:"project"`
	pageIn
}

type labelList struct {
	Project label   `json:"project" jsonschema:"the project, its id and name"`
	Labels  []label `json:"labels"`
	paging
}

func listLabels() toolDef {
	return define(toolDef{
		name: "list_labels", title: "List a project's labels", description: describeListLabels, scope: scopeRead,
		input: object(append([]property{required("project", nameOrID("the project's name or id"))},
			pageInput("labels")...)...),
	}, func(c *call, in listLabelsIn) (labelList, string, error) {
		p, err := c.ops.ResolveProject(c.ctx, c.user, in.Project)
		if err != nil {
			return labelList{}, "", read("project", err)
		}
		ls, pg, summary, err := pageOf(in.pageIn, "label", func(lp ops.ListParams) ([]wire.Label, error) {
			return c.ops.ListLabels(c.ctx, c.user, p.ID, lp)
		})
		if err != nil {
			return labelList{}, "", read("project", err)
		}
		out := labelList{Project: label{ID: p.ID.String(), Name: p.Name}, Labels: make([]label, 0, len(ls)), paging: pg}
		for _, l := range ls {
			out.Labels = append(out.Labels, labelOf(l))
		}
		return out, summary, nil
	})
}

// list_filters

type filterList struct {
	Filters []savedFilter `json:"filters"`
	paging
}

func listFilters() toolDef {
	return define(toolDef{
		name: "list_filters", title: "List saved filters", description: describeListFilters, scope: scopeRead,
		input: object(pageInput("saved filters")...),
	}, func(c *call, in pageIn) (filterList, string, error) {
		fs, pg, summary, err := pageOf(in, "saved filter", func(lp ops.ListParams) ([]wire.SavedFilter, error) {
			return c.ops.ListFilters(c.ctx, c.user, lp)
		})
		if err != nil {
			return filterList{}, "", read("saved filter", err)
		}
		out := filterList{Filters: make([]savedFilter, 0, len(fs)), paging: pg}
		for _, f := range fs {
			out.Filters = append(out.Filters, filterOf(f))
		}
		return out, summary, nil
	})
}
