package typed

import (
	"slices"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/wire"
)

// resolver is one Resolve: design 5.10's steps 2 (what needs today or the
// kept texts) to 8.
type resolver struct {
	s       *Scanned
	in      Input
	today   wire.Date  // in.Today, or zero when it is not known (design 6)
	kept    []string   // the kept texts not yet used
	cands   []cand     // the markers taken, in text order
	notes   []Note     // in the order found; finish puts them in text order
	project *uuid.UUID // the first project word that named a project
}

// cand is a marker taken in step 2. A name not found in steps 3 and 4 is
// no longer taken (ok false), and its words are text.
type cand struct {
	seg  int
	part Part
	ok   bool
}

// Resolve finishes the parse (design 5.10, steps 2 to 8) with what in
// gives. in.Labels must be the labels of the project ProjectInEffect
// gives for in.Projects, in.Given and in.Default.
func (s *Scanned) Resolve(in Input) Result {
	r := &resolver{s: s, in: in, kept: slices.Clone(s.kept)}
	if !in.Today.IsZero() && inRange(in.Today) {
		r.today = in.Today
	}
	r.read()
	r.names()
	return r.finish()
}

// read is step 2 for each marker Scan found: what it names, or a note when
// it names nothing, and whether a kept text puts it back. A marker that
// names nothing is not compared with the kept texts: only a marker that
// would be taken is put back (design 5.14). Names are looked up in steps 3
// and 4, after the kept texts.
func (r *resolver) read() {
	for i, seg := range r.s.segs {
		p, note := r.value(seg)
		if note != nil {
			r.notes = append(r.notes, *note)
			continue
		}
		if k := slices.Index(r.kept, p.Text); k >= 0 {
			r.kept = slices.Delete(r.kept, k, k+1)
			continue
		}
		r.cands = append(r.cands, cand{seg: i, part: p, ok: true})
	}
}

// value is the part seg would be, or the note that says why its words,
// which name nothing, are text.
func (r *resolver) value(seg segment) (Part, *Note) {
	p := Part{Kind: seg.kind, Span: r.s.span(seg), Text: r.s.source(seg)}
	switch seg.kind {
	case KindDue, KindDate:
		if note := r.when(seg, &p, r.today); note != nil {
			return Part{}, note
		}
	case KindRepeat:
		if seg.badPeriod != "" {
			return Part{}, &Note{Kind: NoteNotAPeriod, Span: p.Span, Text: r.s.between(seg.periodFirst, seg.last),
				Why: seg.badPeriod, Reason: ReasonInterval}
		}
		p.Rule, p.Preset = seg.rule, seg.preset
	case KindPriority:
		p.Priority = seg.priority
	}
	return p, nil
}

// finish is steps 5 to 8, and the result. The first refusal ends it
// (design 5.12's order): a refused result keeps its parts, notes and
// unused kept texts and the project in effect, and has no title and no
// other field (design 5.15).
func (r *resolver) finish() Result {
	var parts []Part
	for _, c := range r.cands {
		if c.ok {
			parts = append(parts, c.part)
		}
	}
	slices.SortStableFunc(r.notes, func(a, b Note) int { return a.Span.Start - b.Span.Start })
	res := Result{
		Project:      r.projectInEffect(),
		ProjectNamed: r.project != nil || r.in.Given.Project != nil,
		Labels:       []uuid.UUID{},
		Parts:        nonNil(parts),
		Notes:        nonNil(r.notes),
		UnusedKept:   nonNil(r.kept),
		Escapes:      r.s.escapeOffsets(),
	}
	refuse := func(ref Refusal) Result {
		res.Refusal = &ref
		return res
	}

	// Step 5: duplicates.
	if ref := duplicates(parts); ref != nil {
		return refuse(*ref)
	}

	// The text's values: after step 5, at most one marker of each kind but
	// labels.
	var due, repeat, priority, project *Part
	labels := []uuid.UUID{}
	for i, p := range parts {
		switch p.Kind {
		case KindDue, KindDate:
			due = &parts[i]
		case KindRepeat:
			repeat = &parts[i]
		case KindPriority:
			priority = &parts[i]
		case KindProject:
			project = &parts[i]
		case KindLabel:
			if !slices.Contains(labels, p.ID) {
				labels = append(labels, p.ID)
			}
		}
	}

	// Step 6: the caller's values. A value the text and the caller both
	// give, differently, is refused; a flag's none differs from any value;
	// and an implied date is the text's (design 5.12).
	g := r.in.Given
	explicit := due != nil && due.Date != nil
	givenDate := g.DueDate.Set && !g.DueDate.Null
	conflict := func(field string, p *Part) Result {
		return refuse(Refusal{Kind: RefusalConflict, Field: field, Texts: []string{p.Text}})
	}
	switch {
	case explicit && g.DueDate.Set && (g.DueDate.Null || g.DueDate.Value != *due.Date):
		return conflict(FieldDueDate, due)
	case !explicit && (due != nil || repeat != nil) && g.DueDate.Set && g.DueDate.Null:
		// The date the text implies: the time alone's, else the repeat's.
		if due != nil {
			return conflict(FieldDueDate, due)
		}
		return conflict(FieldDueDate, repeat)
	case due != nil && due.Time != nil && g.DueTime.Set && (g.DueTime.Null || g.DueTime.Value != *due.Time):
		return conflict(FieldDueTime, due)
	case priority != nil && g.Priority != nil && *g.Priority != priority.Priority:
		return conflict(FieldPriority, priority)
	case project != nil && g.Project != nil && *g.Project != project.ID:
		return conflict(FieldProject, project)
	case repeat != nil && g.RRule.Set && (g.RRule.Null || g.RRule.Value != repeat.Rule):
		return conflict(FieldRepeat, repeat)
	}

	// The fields, the text's else the caller's.
	var (
		dueDate *wire.Date
		dueTime *wire.TimeOfDay
		prio    *int
		rrule   *string
	)
	switch {
	case explicit:
		dueDate = clone(due.Date)
	case givenDate:
		dueDate = clone(&g.DueDate.Value)
	}
	switch {
	case due != nil && due.Time != nil:
		dueTime = clone(due.Time)
	case g.DueTime.Set && !g.DueTime.Null:
		dueTime = clone(&g.DueTime.Value)
	}
	switch {
	case priority != nil:
		prio = clone(&priority.Priority)
	case g.Priority != nil:
		prio = clone(g.Priority)
	}
	switch {
	case repeat != nil:
		rrule = clone(&repeat.Rule)
	case g.RRule.Set && !g.RRule.Null:
		rrule = clone(&g.RRule.Value)
	}

	// Step 7: a date the text implies (design 5.11): no date is explicit,
	// and the text took a repeat or a time alone. The repeat in effect is
	// the text's, else the caller's; the time, the text's, else the
	// caller's.
	usesNow := false
	if dueDate == nil && (due != nil || repeat != nil) {
		l := anyDay
		if rrule != nil {
			var ok bool
			if l, ok = landsOn(*rrule); !ok {
				return refuse(Refusal{Kind: RefusalNeedsDate})
			}
		}
		d, ok := r.implied(l, dueTime)
		if !ok {
			return refuse(Refusal{Kind: RefusalNeedsDate})
		}
		dueDate, usesNow = &d, dueTime != nil
	}

	// Step 8: the title.
	taken := make([]bool, len(r.s.words))
	for _, c := range r.cands {
		if c.ok {
			seg := r.s.segs[c.seg]
			for w := seg.first; w <= seg.last; w++ {
				taken[w] = true
			}
		}
	}
	title := r.s.title(taken)
	if title == "" {
		return refuse(Refusal{Kind: RefusalNoTitle})
	}
	res.Title, res.DueDate, res.DueTime, res.Priority, res.RRule = title, dueDate, dueTime, prio, rrule
	res.Labels, res.UsesNow = labels, usesNow
	return res
}

// implied is the implied date with l's landing days and the time at in
// effect (design 5.11), or false when today is not known (design 6) or no
// such day can be written.
func (r *resolver) implied(l landing, at *wire.TimeOfDay) (wire.Date, bool) {
	if r.today.IsZero() {
		return wire.Date{}, false
	}
	return implied(l, r.today, at, r.in.Now)
}

// nonNil is s, or an empty slice for nil: a result's lists are never nil.
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// clone is a copy of *p, or nil, so that a result's fields and its parts
// share nothing.
func clone[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// duplicateOrder is the order in which kinds are checked for two markers
// (design 5.12): a relative date counts as a due date.
var duplicateOrder = []Kind{KindDue, KindRepeat, KindPriority, KindProject}

// duplicates is the refusal of two markers of one kind, or nil (design
// 5.12, A): the first kind, in duplicateOrder, taken twice or more, with
// the first two markers' source texts. Labels are not counted.
func duplicates(parts []Part) *Refusal {
	for _, kind := range duplicateOrder {
		var texts []string
		for _, p := range parts {
			k := p.Kind
			if k == KindDate {
				k = KindDue
			}
			if k == kind {
				texts = append(texts, p.Text)
			}
		}
		if len(texts) >= 2 {
			return &Refusal{Kind: RefusalDuplicate, Of: kind, Texts: texts[:2]}
		}
	}
	return nil
}
