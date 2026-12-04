package typed

import (
	"slices"

	"github.com/google/uuid"
)

// resolver is one Resolve: design 5.10's steps 2 (what needs today or the
// kept texts) to 8.
type resolver struct {
	s     *Scanned
	in    Input
	kept  []string // the kept texts not yet used
	cands []cand   // the markers taken, in text order
	notes []Note
}

// cand is a marker taken in step 2. A name not found in steps 3 and 4 is
// no longer taken (ok false), and its words are text.
type cand struct {
	seg  int
	part Part
	ok   bool
}

// Resolve finishes the parse (design 5.10, steps 2 to 8) with what in
// gives. in.Labels must be the labels of ProjectInEffect's project.
func (s *Scanned) Resolve(in Input) Result {
	r := &resolver{s: s, in: in, kept: slices.Clone(s.kept)}
	r.read()
	return r.finish()
}

// projectInEffect is the project the task goes to (design 5.8).
func (s *Scanned) projectInEffect(_ []Name, g Given, def uuid.UUID) uuid.UUID {
	if g.Project != nil {
		return *g.Project
	}
	return def
}

// read is step 2 for each marker Scan found: what it names, or a note when
// it names nothing, and whether a kept text puts it back. A marker that
// names nothing is not compared with the kept texts: only a marker that
// would be taken is put back (design 5.14).
func (r *resolver) read() {
	for i, seg := range r.s.segs {
		p, ok := r.value(seg)
		if !ok {
			continue
		}
		if k := slices.Index(r.kept, p.Text); k >= 0 {
			r.kept = slices.Delete(r.kept, k, k+1)
			continue
		}
		r.cands = append(r.cands, cand{seg: i, part: p, ok: true})
	}
}

// value is the part seg would be, or false when its words are text.
func (r *resolver) value(seg segment) (Part, bool) {
	p := Part{Kind: seg.kind, Span: r.s.span(seg), Text: r.s.source(seg)}
	switch seg.kind {
	case KindPriority:
		p.Priority = seg.priority
		return p, true
	}
	return Part{}, false
}

// parts are the markers taken.
func (r *resolver) parts() []Part {
	parts := []Part{}
	for _, c := range r.cands {
		if c.ok {
			parts = append(parts, c.part)
		}
	}
	return parts
}

// finish is steps 5 to 8, and the result.
func (r *resolver) finish() Result {
	parts := r.parts()
	res := Result{
		Labels:     []uuid.UUID{},
		Parts:      parts,
		Notes:      r.notes,
		UnusedKept: r.kept,
	}
	if res.Notes == nil {
		res.Notes = []Note{}
	}
	if res.UnusedKept == nil {
		res.UnusedKept = []string{}
	}
	res.Project = r.s.projectInEffect(r.in.Projects, r.in.Given, r.in.Default)
	res.ProjectNamed = r.in.Given.Project != nil

	// Step 5: duplicates.
	if ref := duplicates(parts); ref != nil {
		res.Refusal = ref
		return res
	}

	// The fields.
	var priority *int
	for _, p := range parts {
		switch p.Kind {
		case KindPriority:
			n := p.Priority
			priority = &n
		}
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
		res.Refusal = &Refusal{Kind: RefusalNoTitle}
		return res
	}
	res.Title = title
	res.Priority = priority
	return res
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
