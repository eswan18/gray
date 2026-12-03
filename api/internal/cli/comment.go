package cli

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/wire"
)

// gray comment and gray comment list (design 6). A comment's text is its
// arguments, joined by single spaces. Comments are not edited or deleted
// from the command line: the design does not have it.

// maxCommentChars is the most characters a comment's text may have, after
// the white space around it, as the server counts them.
const maxCommentChars = 20000

// commentFieldNames are a comment's fields, against comment's arguments.
var commentFieldNames = render.FieldNames{
	{Field: "body", Shown: "TEXT"},
	{Field: "task", Shown: "REF"},
}

const msgCommentForm = "as in: gray comment a3f9 Need the oat kind"

func newCommentCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "comment [REF] TEXT...",
		Short: "Comment on a task",
		Long: `Add a comment to a task. With two or more arguments, the first is the task's
reference and the rest, joined by single spaces, is the comment. With one,
it is the comment, and the task is picked. Quote text that holds
characters your shell treats specially.

gray comment list shows a task's comments, oldest first.`,
		Example: "  gray comment a3f9 Need the oat kind\n  gray comment a3f9 \"Two cartons, not one\"\n  gray comment list a3f9",
		Args: func(_ *cobra.Command, args []string) error {
			switch {
			case len(args) == 0:
				return &UsageError{Msg: "comment needs the comment's text, " + msgCommentForm}
			case len(args) == 1:
				if _, err := parseRef(args[0]); err == nil {
					return &UsageError{Msg: quoteArg(args[0]) + " is a task reference: give the comment's text after it, " +
						msgCommentForm}
				}
				return checkComment(args[0])
			}
			if _, err := parseRef(args[0]); err != nil {
				return err
			}
			return checkComment(strings.Join(args[1:], " "))
		},
		RunE: func(cmd *cobra.Command, args []string) error { return a.comment(cmd.Context(), args) },
	}
	cmd.AddCommand(newCommentListCmd(a))
	return cmd
}

// checkComment refuses, before any request, a comment the server would
// refuse for its length: none after trimming, or more than 20,000
// characters.
func checkComment(text string) error {
	switch n := utf8.RuneCountInString(strings.TrimSpace(text)); {
	case n == 0:
		return &UsageError{Msg: "the comment is empty: give its text, " + msgCommentForm}
	case n > maxCommentChars:
		return &UsageError{Msg: fmt.Sprintf("the comment has %d characters; a comment may have at most 20,000", n)}
	}
	return nil
}

// comment is gray comment: the task, then one POST, never sent twice.
func (a *app) comment(ctx context.Context, args []string) error {
	refs, text := args[:1], strings.Join(args[1:], " ")
	if len(args) == 1 {
		refs, text = nil, args[0]
	}
	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	a.fields = commentFieldNames
	t, err := a.oneTask(ctx, c, refs, pickDefault)
	if err != nil {
		return err
	}
	r, err := c.CreateComment(ctx, t.ID.String(), wire.CommentCreate{Body: text})
	if err != nil {
		return render.Unknown(err, "the comment may or may not have been added", "gray comment list "+shortRef(t))
	}
	return a.print(outcome{raw: r.Raw, line: &render.ActionLine{Mark: render.MarkAdded, Before: "Comment on", Title: t.Title}}, true)
}

func newCommentListCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "list [REF]",
		Short: "Show a task's comments",
		Long: `Show a task's comments, oldest first: who wrote each ("you" for yours, the
first 8 digits of the author's id for anyone else's), when, in your
account's time zone, and the text.`,
		Example: "  gray comment list a3f9\n  gray comment list a3f9 --json",
		Args:    refsOnly("comment list", 1),
		RunE:    func(cmd *cobra.Command, args []string) error { return a.commentList(cmd.Context(), args) },
	}
}

// commentList is gray comment list: the task, then its comments and, for a
// person, GET /me beside them.
func (a *app) commentList(ctx context.Context, refs []string) error {
	c, err := a.apiClient(ctx)
	if err != nil {
		return err
	}
	a.fields = refFieldNames
	t, err := a.oneTask(ctx, c, refs, pickDefault)
	if err != nil {
		return err
	}
	var r client.Result[[]wire.Comment]
	me, err := a.withMe(ctx, c, func(ctx context.Context) error {
		var err error
		r, err = c.ListComments(ctx, t.ID.String(), wire.ListParams{Limit: pageSize})
		return err
	})
	if err != nil {
		return err
	}
	if len(r.Value) == pageSize {
		a.notice("Showing the first 1000 comments.")
	}
	if a.prefs.JSON {
		return render.JSON(a.env.Stdout, r.Raw)
	}
	var mine uuid.UUID // with no GET /me, no comment is shown as "you"
	if me != nil {
		mine = me.ID
	}
	return render.Comments(a.env.Stdout, t, r.Value, mine, a.renderOptions(me))
}
