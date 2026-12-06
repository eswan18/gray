package mcp

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/google/uuid"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// The scopes (design 6.4): gray:read lets a token call the read tools,
// gray:write the others; neither implies the other.
const (
	scopeRead  = "gray:read"
	scopeWrite = "gray:write"
)

// toolDef is one tool: what tools/list shows of it, the scope it needs,
// and how it is added to a request's server.
type toolDef struct {
	name, title, description string
	scope                    string
	// The annotations of a write tool (design 7.2). A read tool is
	// readOnlyHint true and leaves destructiveHint out.
	destructive, idempotent bool
	input, output           *jsonschema.Schema
	// add registers the tool, with its handler, on the server of one
	// request.
	add func(s *mcpsdk.Server, h *Handler, st *requestState)
}

func (d *toolDef) write() bool { return d.scope == scopeWrite }

// sdkTool is the tool as tools/list shows it.
func (d *toolDef) sdkTool() *mcpsdk.Tool {
	no := false
	a := &mcpsdk.ToolAnnotations{Title: d.title, OpenWorldHint: &no}
	if d.write() {
		destructive := d.destructive
		a.DestructiveHint = &destructive
		a.IdempotentHint = d.idempotent
	} else {
		// The SDK always writes idempotentHint. A read changes nothing
		// anyone chose (its roll-forward of overdue bump_next tasks is the
		// same whoever reads, and when: design 7.2), so repeating one has
		// no further effect.
		a.ReadOnlyHint, a.IdempotentHint = true, true
	}
	return &mcpsdk.Tool{Name: d.name, Title: d.title, Description: d.description,
		InputSchema: d.input, OutputSchema: d.output, Annotations: a}
}

// call is one tool call that has passed its scope, its budget, its user's
// lookup and its request slot: what a tool's body works with.
type call struct {
	// ctx is the HTTP request's context, which carries its deadline and its
	// id, ended too when the tool call is (by the client).
	ctx  context.Context
	ops  Operations
	user uuid.UUID
}

// define makes d a tool whose arguments are In and whose result is Out,
// run by body: the SDK checks the arguments against d.input and decodes
// them into In before body runs, and checks body's Out against Out's
// schema. body returns its result and the summary line of its text block,
// or an error, which failure turns into the tool error the model reads.
func define[In, Out any](d toolDef, body func(c *call, in In) (Out, string, error)) toolDef {
	d.output = outputSchema[Out]()
	d.add = func(s *mcpsdk.Server, h *Handler, st *requestState) {
		mcpsdk.AddTool(s, d.sdkTool(), func(ctx context.Context, _ *mcpsdk.CallToolRequest, in In) (res *mcpsdk.CallToolResult, _ Out, err error) {
			var zero Out
			rec := recordFrom(ctx)
			// The SDK runs this in a goroutine of its own, outside
			// httpx.Recover: a panic here would end the process. It is
			// recovered here, after the deferred end below has given back
			// what the call took.
			defer func() {
				if r := recover(); r != nil {
					res, err = h.recovered(st, &d, rec, r), nil
				}
			}()
			var check func() error
			if v, ok := any(in).(checked); ok {
				check = v.check
			}
			c, refusal := h.begin(ctx, st, &d, rec, check)
			if refusal != nil {
				return refusal, zero, nil
			}
			defer c.end()
			out, summary, err := body(&c.call, in)
			if err != nil {
				text, outcome := failure(err)
				rec.outcome = outcome
				return errorResult(text), zero, nil
			}
			block, err := resultText(summary, out)
			if err != nil {
				rec.outcome = outcomeProtocol
				return nil, zero, err
			}
			rec.outcome = outcomeOK
			return &mcpsdk.CallToolResult{Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: block}}}, out, nil
		})
	}
	return d
}

// checked is an input that refuses some of its own values, beyond what the
// schema can say; begin checks it before it spends anything.
type checked interface {
	check() error
}

// running is a call under way, with what gives back what it took.
type running struct {
	call
	end func()
}

// begin is everything a tool call does before its body, in this order
// (design 5.1): the scope check, which the server's middleware has already
// made before the arguments were checked and which is made again here, at
// the tool, the authority; the input's own check, when it has one (an
// update that changes nothing), so that a call refused for its arguments
// alone spends nothing; the write budget, for a write; the Gray user,
// looked up through auth's cached, single-flight lookup; and one of the
// user's request slots, the same slots the web app's and the CLI's
// requests take, taken with no connection held. Anything refused is a tool
// error that ran nothing. The call's work runs under the HTTP request's
// context, so that the request's deadline reaches the database, and ends
// too when the SDK ends the call.
func (h *Handler) begin(ctx context.Context, st *requestState, d *toolDef, rec *callRecord, check func() error) (*running, *mcpsdk.CallToolResult) {
	if !st.claims.has(d.scope) {
		rec.outcome = outcomeScope
		return nil, errorResult(needsScope(d.scope))
	}
	if check != nil {
		if err := check(); err != nil {
			text, outcome := failure(err)
			rec.outcome = outcome
			return nil, errorResult(text)
		}
	}
	if d.write() && !h.budget.take(st.claims.Sub) {
		rec.outcome = outcomeBudget
		return nil, errorResult(msgBudget)
	}
	work, cancel := context.WithCancel(st.ctx)
	stop := context.AfterFunc(ctx, cancel)
	quit := func() {
		stop()
		cancel()
	}
	// Until the call is handed over, every way out, a panic included,
	// ends the context it made.
	handed := false
	defer func() {
		if !handed {
			quit()
		}
	}()
	user, err := h.o.User(work)
	if err != nil {
		text, outcome := failure(err)
		rec.outcome = outcome
		return nil, errorResult(text)
	}
	rec.user = user
	release, err := h.o.Slots.Acquire(work, user.String())
	if err != nil {
		text, outcome := failure(err)
		rec.outcome = outcome
		return nil, errorResult(text)
	}
	handed = true
	return &running{
		call: call{ctx: work, ops: h.o.Ops, user: user},
		end: func() {
			release()
			quit()
		},
	}, nil
}

// tools are the tools every caller is offered, in order of name, which is
// the SDK's order in tools/list. Each is defined once, at start-up, with
// its schemas, so that the SDK's schema cache resolves each schema once.
var tools = sortedTools(
	getOverview(), listTasks(), getTask(), listProjects(), listLabels(), listFilters(),
	addTask(), updateTask(), completeTask(), skipTask(), reopenTask(), moveTask(), setTaskLabels(), addComment(),
	createProject(), renameProject(), createLabel(), renameLabel(), saveFilter(), updateFilter(),
	deleteTask(), deleteProject(), deleteLabel(), deleteFilter(),
)

func sortedTools(defs ...toolDef) []toolDef {
	slices.SortFunc(defs, func(a, b toolDef) int { return strings.Compare(a.name, b.name) })
	for i := 1; i < len(defs); i++ {
		if defs[i].name == defs[i-1].name {
			panic("mcp: two tools named " + defs[i].name)
		}
	}
	return defs
}

// toolNamed is the tool named name, or nil.
func toolNamed(name string) *toolDef {
	i, found := slices.BinarySearchFunc(tools, name, func(d toolDef, n string) int { return strings.Compare(d.name, n) })
	if !found {
		return nil
	}
	return &tools[i]
}

// get_overview (design 7.4): the home screen's sections and the account's
// today, time zone and new-task defaults.

type overviewIn struct {
	PerSection *int `json:"per_section"`
}

const defaultPerSection = 10

func getOverview() toolDef {
	return define(toolDef{
		name: "get_overview", title: "Today's overview", description: describeGetOverview, scope: scopeRead,
		input: object(
			optional("per_section", withDefault(integer("how many tasks each section lists, 0 to 50", 0, 50), defaultPerSection)),
		),
	}, func(c *call, in overviewIn) (overview, string, error) {
		per := defaultPerSection
		if in.PerSection != nil {
			per = *in.PerSection
		}
		me, err := c.ops.Me(c.ctx, c.user)
		if err != nil {
			return overview{}, "", read("account", err)
		}
		home, err := c.ops.Home(c.ctx, c.user)
		if err != nil {
			return overview{}, "", read("account", err)
		}
		out := overviewOf(me, home, per)
		counts := make([]string, 0, len(out.Sections))
		for _, s := range out.Sections {
			counts = append(counts, fmt.Sprintf("%s %d", s.Key, s.Count))
		}
		return out, fmt.Sprintf("Today is %s (%s): %s", out.Today, out.Timezone, strings.Join(counts, ", ")), nil
	})
}
