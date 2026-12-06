package mcp

import (
	"github.com/google/jsonschema-go/jsonschema"

	"github.com/eswan18/gray/api/wire"
)

// The writes of projects, labels and saved filters (design 7.4):
// create_project, rename_project, create_label, rename_label, save_filter
// and update_filter. A rename and update_filter take an id, never a name:
// a name that matched two things could not pick one (design 7.1).

func nameSchema(description string) *jsonschema.Schema { return text(description, 1, maxNameOrID) }

type projectResult struct {
	Project project `json:"project"`
}

type labelResult struct {
	Label label `json:"label"`
}

type filterResult struct {
	Filter savedFilter `json:"filter"`
}

// create_project

type nameIn struct {
	Name string `json:"name"`
}

func createProject() toolDef {
	return define(toolDef{
		name: "create_project", title: "Create a project", description: describeCreateProject, scope: scopeWrite,
		destructive: false, idempotent: false,
		input: object(required("name", nameSchema("the project's name, 1 to 100 characters"))),
	}, func(c *call, in nameIn) (projectResult, string, error) {
		p, err := c.ops.CreateProject(c.ctx, c.user, wire.ProjectCreate{Name: in.Name})
		if err != nil {
			return projectResult{}, "", change("project", err)
		}
		return projectResult{Project: projectOf(p)}, "Created a project", nil
	})
}

// rename_project and rename_label

type renameIn struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func renameProject() toolDef {
	return define(toolDef{
		name: "rename_project", title: "Rename a project", description: describeRenameProject, scope: scopeWrite,
		destructive: false, idempotent: true,
		input: object(
			required("id", id("the project's id")),
			required("name", nameSchema("the new name, 1 to 100 characters")),
		),
	}, func(c *call, in renameIn) (projectResult, string, error) {
		projectID, err := parseID("id", in.ID)
		if err != nil {
			return projectResult{}, "", err
		}
		p, err := c.ops.UpdateProject(c.ctx, c.user, projectID, wire.ProjectPatch{Name: wire.Some(in.Name)})
		if err != nil {
			return projectResult{}, "", change("project", err)
		}
		return projectResult{Project: projectOf(p)}, "Renamed the project", nil
	})
}

// create_label

type createLabelIn struct {
	Project string `json:"project"`
	Name    string `json:"name"`
}

func createLabel() toolDef {
	return define(toolDef{
		name: "create_label", title: "Create a label", description: describeCreateLabel, scope: scopeWrite,
		destructive: false, idempotent: false,
		input: object(
			required("project", nameOrID("the project's name or id")),
			required("name", nameSchema("the label's name, 1 to 100 characters")),
		),
	}, func(c *call, in createLabelIn) (labelResult, string, error) {
		p, err := c.ops.ResolveProject(c.ctx, c.user, in.Project)
		if err != nil {
			return labelResult{}, "", read("project", err)
		}
		l, err := c.ops.CreateLabel(c.ctx, c.user, p.ID, wire.LabelCreate{Name: in.Name})
		if err != nil {
			return labelResult{}, "", change("project", err)
		}
		return labelResult{Label: labelOf(l)}, "Created a label", nil
	})
}

func renameLabel() toolDef {
	return define(toolDef{
		name: "rename_label", title: "Rename a label", description: describeRenameLabel, scope: scopeWrite,
		destructive: false, idempotent: true,
		input: object(
			required("id", id("the label's id")),
			required("name", nameSchema("the new name, 1 to 100 characters")),
		),
	}, func(c *call, in renameIn) (labelResult, string, error) {
		labelID, err := parseID("id", in.ID)
		if err != nil {
			return labelResult{}, "", err
		}
		l, err := c.ops.UpdateLabel(c.ctx, c.user, labelID, wire.LabelPatch{Name: wire.Some(in.Name)})
		if err != nil {
			return labelResult{}, "", change("label", err)
		}
		return labelResult{Label: labelOf(l)}, "Renamed the label", nil
	})
}

// save_filter and update_filter

type saveFilterIn struct {
	Name  string `json:"name"`
	Where string `json:"where"`
}

func whereSchema() *jsonschema.Schema {
	return text("a where clause over api.tasks, as list_tasks takes one", 1, maxWhere)
}

func saveFilter() toolDef {
	return define(toolDef{
		name: "save_filter", title: "Save a filter", description: describeSaveFilter, scope: scopeWrite,
		destructive: false, idempotent: false,
		input: object(
			required("name", nameSchema("the filter's name, 1 to 100 characters")),
			required("where", whereSchema()),
		),
	}, func(c *call, in saveFilterIn) (filterResult, string, error) {
		f, err := c.ops.CreateFilter(c.ctx, c.user, wire.FilterCreate{Name: in.Name, Where: in.Where})
		if err != nil {
			return filterResult{}, "", change("saved filter", err)
		}
		return filterResult{Filter: filterOf(f)}, "Saved a filter", nil
	})
}

type updateFilterIn struct {
	ID    string  `json:"id"`
	Name  *string `json:"name"`
	Where *string `json:"where"`
}

// check refuses an update that names nothing to change, as update_task's
// does.
func (in updateFilterIn) check() error {
	if in.Name == nil && in.Where == nil {
		return &argError{message: "Nothing to change: give name, where or both. Nothing was done"}
	}
	return nil
}

func updateFilter() toolDef {
	return define(toolDef{
		name: "update_filter", title: "Change a saved filter", description: describeUpdateFilter, scope: scopeWrite,
		destructive: false, idempotent: true,
		input: object(
			required("id", id("the saved filter's id")),
			optional("name", nameSchema("its new name, 1 to 100 characters")),
			optional("where", whereSchema()),
		),
	}, func(c *call, in updateFilterIn) (filterResult, string, error) {
		filterID, err := parseID("id", in.ID)
		if err != nil {
			return filterResult{}, "", err
		}
		var patch wire.FilterPatch
		if in.Name != nil {
			patch.Name = wire.Some(*in.Name)
		}
		if in.Where != nil {
			patch.Where = wire.Some(*in.Where)
		}
		f, err := c.ops.UpdateFilter(c.ctx, c.user, filterID, patch)
		if err != nil {
			return filterResult{}, "", change("saved filter", err)
		}
		return filterResult{Filter: filterOf(f)}, "Changed the saved filter", nil
	})
}
