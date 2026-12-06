package mcp

import (
	"fmt"

	"github.com/google/jsonschema-go/jsonschema"
)

// The deletes (design 8): delete_task, delete_project, delete_label and
// delete_filter, the only tools marked destructiveHint true, which is
// the whole of the confirmation (the owner's decisions 5 and 8): a client
// that honours annotations asks its person first. Each takes one full id,
// never a name, a short ref, a filter or a list, so a typo is "not found"
// and a name that matches two things cannot pick one; and each returns
// what it deleted, as ops read it in the delete's own transaction.

// The deletes' reports.
type deletedTask struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Project string `json:"project" jsonschema:"its project's name"`
}

type deletedProject struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	OpenTasks int    `json:"open_tasks" jsonschema:"how many open tasks went with it"`
	DoneTasks int    `json:"done_tasks" jsonschema:"how many done tasks went with it"`
	Labels    int    `json:"labels" jsonschema:"how many labels went with it"`
}

type deletedLabel struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Project string `json:"project" jsonschema:"its project's name"`
	Tasks   int    `json:"tasks" jsonschema:"how many tasks it was taken off"`
}

type deletedFilter struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type deleted[T any] struct {
	Deleted T `json:"deleted"`
}

type idIn struct {
	ID string `json:"id"`
}

func deleteInput(what string) *jsonschema.Schema {
	return object(required("id", id(what)))
}

func deleteTask() toolDef {
	return define(toolDef{
		name: "delete_task", title: "Delete a task", description: describeDeleteTask, scope: scopeWrite,
		destructive: true, idempotent: true,
		input: deleteInput("the task's full id, as get_task gives it; a ref is not accepted"),
	}, func(c *call, in idIn) (deleted[deletedTask], string, error) {
		taskID, err := parseID("id", in.ID)
		if err != nil {
			return deleted[deletedTask]{}, "", err
		}
		d, err := c.ops.DeleteTask(c.ctx, c.user, taskID.String())
		if err != nil {
			return deleted[deletedTask]{}, "", change("task", err)
		}
		return deleted[deletedTask]{Deleted: deletedTask{ID: d.ID.String(), Title: d.Title, Project: d.Project}},
			"Deleted the task", nil
	})
}

func deleteProject() toolDef {
	return define(toolDef{
		name: "delete_project", title: "Delete a project and everything in it", description: describeDeleteProject,
		scope: scopeWrite, destructive: true, idempotent: true,
		input: deleteInput("the project's id"),
	}, func(c *call, in idIn) (deleted[deletedProject], string, error) {
		projectID, err := parseID("id", in.ID)
		if err != nil {
			return deleted[deletedProject]{}, "", err
		}
		d, err := c.ops.DeleteProject(c.ctx, c.user, projectID)
		if err != nil {
			return deleted[deletedProject]{}, "", change("project", err)
		}
		return deleted[deletedProject]{Deleted: deletedProject{ID: d.ID.String(), Name: d.Name, OpenTasks: d.OpenTasks,
				DoneTasks: d.DoneTasks, Labels: d.Labels}},
			fmt.Sprintf("Deleted the project, with %s open, %s done and %s", plural(d.OpenTasks, "task"),
				plural(d.DoneTasks, "task"), plural(d.Labels, "label")), nil
	})
}

func deleteLabel() toolDef {
	return define(toolDef{
		name: "delete_label", title: "Delete a label", description: describeDeleteLabel, scope: scopeWrite,
		destructive: true, idempotent: true,
		input: deleteInput("the label's id"),
	}, func(c *call, in idIn) (deleted[deletedLabel], string, error) {
		labelID, err := parseID("id", in.ID)
		if err != nil {
			return deleted[deletedLabel]{}, "", err
		}
		d, err := c.ops.DeleteLabel(c.ctx, c.user, labelID)
		if err != nil {
			return deleted[deletedLabel]{}, "", change("label", err)
		}
		return deleted[deletedLabel]{Deleted: deletedLabel{ID: d.ID.String(), Name: d.Name, Project: d.Project,
			Tasks: d.Tasks}}, "Deleted the label, taken off " + plural(d.Tasks, "task"), nil
	})
}

func deleteFilter() toolDef {
	return define(toolDef{
		name: "delete_filter", title: "Delete a saved filter", description: describeDeleteFilter, scope: scopeWrite,
		destructive: true, idempotent: true,
		input: deleteInput("the saved filter's id"),
	}, func(c *call, in idIn) (deleted[deletedFilter], string, error) {
		filterID, err := parseID("id", in.ID)
		if err != nil {
			return deleted[deletedFilter]{}, "", err
		}
		d, err := c.ops.DeleteFilter(c.ctx, c.user, filterID)
		if err != nil {
			return deleted[deletedFilter]{}, "", change("saved filter", err)
		}
		return deleted[deletedFilter]{Deleted: deletedFilter{ID: d.ID.String(), Name: d.Name}}, "Deleted the saved filter", nil
	})
}
