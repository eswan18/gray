package render

import (
	"io"
	"strings"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/internal/cli/termtext"
	"github.com/eswan18/gray/api/wire"
)

// minNameWidth is the fewest columns a name or an expression is cut to.
const minNameWidth = 10

// personal marks the personal project in the list of projects.
const personal = "(personal)"

// Projects writes the projects, one to a line, indented by two: the name,
// "(personal)" for the personal project, and the full id, which names a
// project unambiguously. Names are cut to fit o.Width at their widest, to
// no fewer than 10 columns, and padded by Width (fitColumn). None is "No
// projects.".
func Projects(w io.Writer, ps []wire.Project, o Options) error {
	if len(ps) == 0 {
		_, err := io.WriteString(w, "No projects.\n")
		return err
	}
	names := make([]string, len(ps))
	nameW, nameMax, markW := 0, 0, 0
	for i, p := range ps {
		names[i] = termtext.Squeeze(termtext.Clean(p.Name))
		nameW = max(nameW, termtext.Width(names[i]))
		nameMax = max(nameMax, termtext.MaxWidth(names[i]))
		if p.IsPersonal {
			markW = termtext.Width(personal)
		}
	}
	if o.Width > 0 {
		others := 2 + 2 + 36 + cost(markW)
		names, nameW = fitColumn(names, max(o.Width-others, min(nameMax, minNameWidth)))
	}
	var b strings.Builder
	for i, p := range ps {
		line := []cell{{names[i], ""}}
		widths := []int{nameW}
		if markW > 0 {
			mark := ""
			if p.IsPersonal {
				mark = personal
			}
			line, widths = append(line, cell{mark, ""}), append(widths, markW)
		}
		line, widths = append(line, cell{p.ID.String(), dim}), append(widths, 36)
		writeRow(&b, "  ", line, widths, o)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// LabelGroup is one project's labels, for Labels.
type LabelGroup struct {
	Project string
	Labels  []wire.Label
}

// Labels writes each group's project name, indented by two, and under it
// its labels, indented by four, or "(no labels)". Names are cut to fit
// o.Width, to no fewer than 10 columns. No groups is "No labels.".
func Labels(w io.Writer, groups []LabelGroup, o Options) error {
	if len(groups) == 0 {
		_, err := io.WriteString(w, "No labels.\n")
		return err
	}
	cut := func(s string, indent int) string {
		return o.fitLine(termtext.Clean(s), max(o.Width-indent, minNameWidth))
	}
	var b strings.Builder
	for _, g := range groups {
		b.WriteString("  " + paint(cut(g.Project, 2), o.Color, bold) + "\n")
		if len(g.Labels) == 0 {
			b.WriteString("    (no labels)\n")
		}
		for _, l := range g.Labels {
			b.WriteString(strings.TrimRight("    "+paint(cut(l.Name, 4), o.Color, cyan), " ") + "\n")
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// Filters writes the saved filters, one to a line, indented by two: the
// name and the expression, each made one line. To fit o.Width at its
// widest the expression is cut first and then the name, each to no fewer
// than 10 columns; the names are padded by Width (fitColumn), and each
// expression cut to the room its own line leaves it. None is "No saved
// filters.".
func Filters(w io.Writer, fs []wire.SavedFilter, o Options) error {
	if len(fs) == 0 {
		_, err := io.WriteString(w, "No saved filters.\n")
		return err
	}
	names, exprs := make([]string, len(fs)), make([]string, len(fs))
	nameW, nameMax, exprMax := 0, 0, 0
	for i, f := range fs {
		names[i], exprs[i] = termtext.Squeeze(termtext.Clean(f.Name)), termtext.Clean(f.Where)
		nameW = max(nameW, termtext.Width(names[i]))
		nameMax = max(nameMax, termtext.MaxWidth(names[i]))
		exprMax = max(exprMax, termtext.MaxWidth(exprs[i]))
	}
	if o.Width > 0 {
		exprRoom := fit(exprMax, 2+nameMax+2+exprMax, o.Width, minNameWidth)
		names, nameW = fitColumn(names, max(o.Width-2-2-exprRoom, min(nameMax, minNameWidth)))
		for i := range exprs {
			exprs[i] = termtext.CutMax(exprs[i], max(o.Width-2-nameW-termtext.Slack(names[i])-2, min(exprMax, minNameWidth)))
		}
	}
	var b strings.Builder
	for i := range fs {
		writeRow(&b, "  ", []cell{{names[i], bold}, {exprs[i], ""}}, []int{nameW, 0}, o)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// Comments writes a task's comments, oldest first as given: the task's
// short id and title, then for each comment its author ("you" for me, else
// the first 8 hex digits of the author's id) and time in the account's
// zone, indented by two, and its body below, every line indented by four,
// so that no line of a body can pass for a comment's heading. On a terminal
// of known width the title is cut to fit and each line of a body wrapped,
// every line of it still indented by four (Options.wrap).
func Comments(w io.Writer, t wire.Task, cs []wire.Comment, me uuid.UUID, o Options) error {
	var b strings.Builder
	id := termtext.CleanCut(t.ShortID, maxIDWidth)
	title := o.fitLine(termtext.Clean(t.Title), max(o.Width-2-termtext.MaxWidth(id)-2, minTitleWidth))
	b.WriteString(strings.TrimRight("  "+paint(id, o.Color, dim)+"  "+title, " ") + "\n")
	if len(cs) == 0 {
		b.WriteString("\n  No comments.\n")
	}
	for _, c := range cs {
		who := strings.ReplaceAll(c.AuthorID.String(), "-", "")[:8]
		if c.AuthorID == me {
			who = "you"
		}
		b.WriteString("\n  " + paint(who+" · "+Timestamp(c.CreatedAt, o.Location), o.Color, dim) + "\n")
		lines := termtext.Lines(c.Body)
		for len(lines) > 1 && !termtext.Visible(lines[len(lines)-1]) {
			lines = lines[:len(lines)-1]
		}
		for _, line := range lines {
			for _, l := range o.wrap(line, o.Width-4) {
				b.WriteString(strings.TrimRight("    "+l, " ") + "\n")
			}
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// KeyValues writes rows of a key and a value, both cleaned, the keys padded
// to the longest so that the values line up, as `gray whoami` and `gray
// settings` show them. It is not indented. On a terminal of known width
// each value is cut to fit.
func KeyValues(w io.Writer, rows [][2]string, o Options) error {
	kvs := make([]kv, len(rows))
	for i, r := range rows {
		kvs[i] = kv{termtext.Clean(r[0]), termtext.Clean(r[1]), ""}
	}
	var b strings.Builder
	writeKeyValues(&b, "", kvs, o)
	_, err := io.WriteString(w, b.String())
	return err
}

// Line writes s, a value gray prints alone on its line (as gray settings
// get prints one), cleaned, its runs of spaces made one and without the
// white space around it, and a newline.
func Line(w io.Writer, s string) error {
	_, err := io.WriteString(w, strings.TrimSpace(termtext.Squeeze(termtext.Clean(s)))+"\n")
	return err
}
