package ops

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/internal/filter"
	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/wire"
)

// maxPosition is the longest a saved filter's position may be, in
// characters. A position is the client's to order filters by.
const maxPosition = 100

// invalidFilter is the message of a VALIDATION_ERROR about a filter.
const invalidFilter = "Invalid filter"

// parseFilter parses text with filter.Parse. A refusal comes back as fe,
// for the user; any other error is the parser's own failure, not the
// input's.
func parseFilter(text string) (expr filter.Expr, fe *filter.Error, err error) {
	if !utf8.ValidString(text) {
		return filter.Expr{}, &filter.Error{Kind: filter.KindSyntax, Message: "the filter must be valid UTF-8"}, nil
	}
	expr, err = filter.Parse(text)
	if errors.As(err, &fe) {
		return filter.Expr{}, fe, nil
	}
	return expr, nil, err
}

// filterMessage is fe's message, with its position when it has one.
func filterMessage(fe *filter.Error) string {
	if fe.Position > 0 {
		return fmt.Sprintf("%s (at position %d)", fe.Message, fe.Position)
	}
	return fe.Message
}

// errFilterParser marks a failure of the filter parser itself, which is the
// server's fault; it is logged without the filter.
var errFilterParser = errors.New("ops: the filter parser failed")

// parseWhere parses a filter a request gives, as the field where: a refusal
// is a VALIDATION_ERROR on where.
func parseWhere(text string) (filter.Expr, error) {
	expr, fe, err := parseFilter(text)
	switch {
	case fe != nil:
		return filter.Expr{}, Validation(invalidFilter, map[string][]string{"where": {filterMessage(fe)}})
	case err != nil:
		// %v, not %w: the parser's error is not wrapped, so nothing of it
		// can reach a log by errors.As.
		return filter.Expr{}, fmt.Errorf("%w: %v", errFilterParser, err)
	}
	return expr, nil
}

// parseSaved parses a saved filter again before it runs, since the
// allowlist may have changed since it was saved: a refusal is a
// VALIDATION_ERROR naming the filter.
func parseSaved(f wire.SavedFilter) (filter.Expr, error) {
	expr, fe, err := parseFilter(f.Where)
	switch {
	case fe != nil:
		// The name once, in the message: a name may be 400 bytes.
		msg := fmt.Sprintf("The saved filter %q is no longer valid", f.Name)
		return filter.Expr{}, Validation(msg, map[string][]string{
			"filter_id": {"The saved filter is no longer valid: " + filterMessage(fe)},
		})
	case err != nil:
		return filter.Expr{}, fmt.Errorf("%w: %v", errFilterParser, err)
	}
	return expr, nil
}

// checkWhere adds a problem with a saved filter's text to errs, which may
// be its parse error. It returns an error only for the parser's own
// failure.
func checkWhere(errs fieldErrors, where string) error {
	_, fe, err := parseFilter(where)
	if fe != nil {
		errs.add("where", filterMessage(fe))
	}
	if err != nil {
		return fmt.Errorf("%w: %v", errFilterParser, err)
	}
	return nil
}

// checkPosition adds a problem with a saved filter's position to errs. It is
// stored as given, not trimmed.
func checkPosition(errs fieldErrors, position string) {
	switch {
	case !utf8.ValidString(position):
		errs.add("position", "position must be valid UTF-8")
	case position == "":
		errs.add("position", "position must not be empty; use null for none")
	case utf8.RuneCountInString(position) > maxPosition:
		errs.add("position", fmt.Sprintf("position must be at most %d characters", maxPosition))
	}
	if strings.ContainsRune(position, 0) {
		errs.add("position", "position must not contain the NUL character")
	}
}

// failFilter is fail for the operations on saved filters: a failure of the
// parser is the server's, logged without the filter.
func (o *Ops) failFilter(ctx context.Context, op string, err error) error {
	if errors.Is(err, errFilterParser) {
		o.logger().ErrorContext(ctx, "ops: the filter parser failed", "op", op)
		return Unknown()
	}
	return o.fail(ctx, op, err)
}

// ValidateFilter checks a filter expression as saving it would, without
// saving or running it (POST /filters/validate). It does not touch the
// database. An empty expression is not valid: only a task list treats an
// empty where as the default filter.
func (o *Ops) ValidateFilter(ctx context.Context, userID uuid.UUID, where string) wire.FilterValidation {
	_, fe, err := parseFilter(where)
	switch {
	case fe != nil:
		v := wire.FilterValidation{Error: &wire.FilterError{Kind: string(fe.Kind), Message: fe.Message}}
		if fe.Position > 0 {
			pos := fe.Position
			v.Error.Position = &pos
		}
		return v
	case err != nil:
		o.logger().ErrorContext(ctx, "ops: the filter parser failed", "op", "validate filter")
		return wire.FilterValidation{Error: &wire.FilterError{Kind: "internal", Message: "The filter could not be checked"}}
	}
	return wire.FilterValidation{Valid: true}
}

// ListFilters lists the caller's live saved filters. Sort keys are name,
// position, created_at and updated_at; the default is name ascending.
func (o *Ops) ListFilters(ctx context.Context, userID uuid.UUID, lp wire.ListParams) ([]wire.SavedFilter, error) {
	page, err := listPage(lp, store.CheckFilterSort)
	if err != nil {
		return nil, err
	}
	var list []wire.SavedFilter
	err = o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		var err error
		list, err = store.ListFilters(ctx, tx, page)
		return err
	})
	if err != nil {
		return nil, o.fail(ctx, "list filters", err)
	}
	return list, nil
}

// CreateFilter saves a filter for the caller. The name is trimmed, must be
// 1 to 100 characters and must not be the name of another of the caller's
// live filters. The expression must pass filter.Parse, and is stored
// exactly as given. The position, when given, is 1 to 100 characters.
func (o *Ops) CreateFilter(ctx context.Context, userID uuid.UUID, in wire.FilterCreate) (wire.SavedFilter, error) {
	errs := fieldErrors{}
	name := normalizeText(errs, "name", in.Name, maxName)
	if err := checkWhere(errs, in.Where); err != nil {
		return wire.SavedFilter{}, o.failFilter(ctx, "create filter", err)
	}
	if in.Position != nil {
		checkPosition(errs, *in.Position)
	}
	if err := errs.err(); err != nil {
		return wire.SavedFilter{}, err
	}
	var f wire.SavedFilter
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		var err error
		f, err = store.CreateFilter(ctx, tx, name, in.Where, in.Position)
		return err
	})
	if err != nil {
		return wire.SavedFilter{}, o.fail(ctx, "create filter", err)
	}
	return f, nil
}

// GetFilter returns one of the caller's live saved filters; anyone else's
// is NOT_FOUND.
func (o *Ops) GetFilter(ctx context.Context, userID, filterID uuid.UUID) (wire.SavedFilter, error) {
	var f wire.SavedFilter
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		var err error
		f, err = store.GetFilter(ctx, tx, filterID)
		return err
	})
	if err != nil {
		return wire.SavedFilter{}, o.fail(ctx, "get filter", err)
	}
	return f, nil
}

// UpdateFilter changes the fields of a saved filter that patch sets, under
// CreateFilter's rules. Name and Where may not be null; a null Position
// clears it. An empty patch changes nothing and returns the filter.
func (o *Ops) UpdateFilter(ctx context.Context, userID, filterID uuid.UUID, patch wire.FilterPatch) (wire.SavedFilter, error) {
	errs := fieldErrors{}
	if patch.Name.Set {
		notNull(errs, "name", patch.Name.Null)
		if !patch.Name.Null {
			patch.Name.Value = normalizeText(errs, "name", patch.Name.Value, maxName)
		}
	}
	if patch.Where.Set {
		notNull(errs, "where", patch.Where.Null)
		if !patch.Where.Null {
			if err := checkWhere(errs, patch.Where.Value); err != nil {
				return wire.SavedFilter{}, o.failFilter(ctx, "update filter", err)
			}
		}
	}
	if patch.Position.Set && !patch.Position.Null {
		checkPosition(errs, patch.Position.Value)
	}
	if err := errs.err(); err != nil {
		return wire.SavedFilter{}, err
	}
	empty := !patch.Name.Set && !patch.Where.Set && !patch.Position.Set
	var f wire.SavedFilter
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		var err error
		if empty {
			f, err = store.GetFilter(ctx, tx, filterID)
		} else {
			f, err = store.UpdateFilter(ctx, tx, filterID, patch)
		}
		return err
	})
	if err != nil {
		return wire.SavedFilter{}, o.fail(ctx, "update filter", err)
	}
	return f, nil
}

// DeletedFilter is what DeleteFilter deleted, as it was just before.
type DeletedFilter struct {
	ID   uuid.UUID
	Name string
}

// DeleteFilter soft-deletes one of the caller's saved filters. It returns
// the filter, read in the delete's own transaction.
func (o *Ops) DeleteFilter(ctx context.Context, userID, filterID uuid.UUID) (DeletedFilter, error) {
	var d DeletedFilter
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		f, err := store.GetFilter(ctx, tx, filterID)
		if err != nil {
			return err
		}
		if err := store.DeleteFilter(ctx, tx, filterID); err != nil {
			return err
		}
		d = DeletedFilter{ID: f.ID, Name: f.Name}
		return nil
	})
	if err != nil {
		return DeletedFilter{}, o.fail(ctx, "delete filter", err)
	}
	return d, nil
}
