package dbtest

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/migrate"
	"github.com/eswan18/gray/api/internal/schemacheck"
	"github.com/eswan18/gray/api/internal/testdb"
)

// The schema the server needs on top of the first five migrations: saved
// filters, the reopened event, labelled tasks that can move, attribution,
// ensure_user's lookup, label ids in gray.tasks_computed, no temporary
// objects for the weak roles, bounds on tasks' dates, column-level INSERT,
// the task_labels unique index and due_time needing due_date.

// labelInProject is the constraint name the task_labels trigger raises with.
const labelInProject = "task_labels_label_in_project"

// insertFilterSQL is an ordinary insert of a saved filter.
const insertFilterSQL = `INSERT INTO gray.filters (user_id, name, where_clause) VALUES ($1, $2, 'true')`

// A user's saved filters are the user's alone: another user can neither read,
// change nor delete them, nor create one in their name, and nobody sees any.
func TestFiltersAreIsolated(t *testing.T) {
	db := testdb.Fresh(t)
	a, b := newAccount(t, db), newAccount(t, db)

	var asA, asNobody []uuid.UUID
	require.NoError(t, db.AsUser(t, a.user, selectIDs("filters", &asA)))
	require.NoError(t, db.AsNobody(t, selectIDs("filters", &asNobody)))
	assert.ElementsMatch(t, []uuid.UUID{a.rows["filters"]}, asA, "A's filters")
	assert.Empty(t, asNobody, "nobody's filters")

	for _, c := range []struct{ name, sql string }{
		{"update", `UPDATE gray.filters SET where_clause = 'false' WHERE id = $1`},
		{"rename", `UPDATE gray.filters SET name = 'taken' WHERE id = $1`},
		{"soft delete", `UPDATE gray.filters SET deleted_at = now() WHERE id = $1`},
	} {
		t.Run(c.name, func(t *testing.T) {
			n, err := execAs(t, db, a.user, c.sql, b.rows["filters"])
			require.NoError(t, err)
			assert.Zero(t, n, "B's filters A changed")
		})
	}

	t.Run("insert in B's name", func(t *testing.T) {
		_, err := execAs(t, db, a.user, insertFilterSQL, b.user, "intruder")
		requirePolicyViolation(t, err)
	})

	// user_id is not updatable, so a filter cannot be handed to someone else.
	t.Run("give own filter to B", func(t *testing.T) {
		_, err := execAs(t, db, a.user, `UPDATE gray.filters SET user_id = $1 WHERE id = $2`,
			b.user, a.rows["filters"])
		requirePermissionDenied(t, err)
	})
}

// A live filter's name is unique per user. A soft-deleted filter gives up its
// name, and two users may each have a filter of the same name.
func TestFilterNameUniquePerUser(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	a, b := db.NewUser(t, "UTC"), db.NewUser(t, "UTC")

	var first uuid.UUID
	require.NoError(t, db.AsUser(t, a, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, insertFilterSQL+` RETURNING id`, a, "Today").Scan(&first)
	}))

	_, err := execAs(t, db, a, insertFilterSQL, a, "Today")
	requirePgError(t, err, uniqueViolation, "filters_user_id_name_live_key")

	_, err = execAs(t, db, b, insertFilterSQL, b, "Today")
	require.NoError(t, err, "the same name for another user")

	require.NoError(t, db.AsUser(t, a, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE gray.filters SET deleted_at = now() WHERE id = $1`, first)
		return err
	}))
	_, err = execAs(t, db, a, insertFilterSQL, a, "Today")
	require.NoError(t, err, "a soft-deleted filter's name reused")
}

func TestReopenedEventKindAllowed(t *testing.T) {
	db := testdb.Fresh(t)
	a := newAccount(t, db)
	n, err := execAs(t, db, a.user, `
		INSERT INTO gray.task_events (task_id, project_id, kind, occurrence_date, actor_id)
		VALUES ($1, $2, 'reopened', current_date, $3)`, a.task, a.project, a.user)
	require.NoError(t, err)
	assert.Equal(t, int64(1), n, "rows inserted")
}

// labelledTask is a user with two projects and a task in the personal one
// that has a label, a comment and an event.
type labelledTask struct {
	user, personal, work              uuid.UUID
	task, label, link, comment, event uuid.UUID
	workLabel                         uuid.UUID // a label of the other project
}

// newLabelledTask seeds a labelledTask as its user, through gray_app.
func newLabelledTask(t *testing.T, db *testdb.DB) labelledTask {
	t.Helper()
	user := db.NewUser(t, "UTC")
	l := labelledTask{user: user, personal: db.PersonalProject(t, user)}
	require.NoError(t, db.AsUser(t, user, func(tx pgx.Tx) error {
		s := idScanner{tx: tx}
		l.work = s.id(`SELECT gray.create_project('Work')`)
		l.task = s.id(`
			INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
			VALUES ($1, 'labelled', 'stay', $2) RETURNING id`, l.personal, user)
		l.label = s.id(`INSERT INTO gray.labels (project_id, name) VALUES ($1, 'home') RETURNING id`,
			l.personal)
		l.workLabel = s.id(`INSERT INTO gray.labels (project_id, name) VALUES ($1, 'office') RETURNING id`,
			l.work)
		l.link = s.id(`
			INSERT INTO gray.task_labels (task_id, label_id, project_id)
			VALUES ($1, $2, $3) RETURNING id`, l.task, l.label, l.personal)
		l.comment = s.id(`
			INSERT INTO gray.comments (task_id, project_id, author_id, body)
			VALUES ($1, $2, $3, 'a comment') RETURNING id`, l.task, l.personal, user)
		l.event = s.id(`
			INSERT INTO gray.task_events (task_id, project_id, kind, actor_id)
			VALUES ($1, $2, 'completed', $3) RETURNING id`, l.task, l.personal, user)
		return s.err
	}), "seed a labelled task")
	return l
}

const (
	insertTaskLabelSQL = `INSERT INTO gray.task_labels (task_id, label_id, project_id) VALUES ($1, $2, $3)`
	moveTaskSQL        = `UPDATE gray.tasks SET project_id = $1 WHERE id = $2`
)

// A live task_labels row's label must be in the row's project. A label the
// caller cannot see counts as not in it, whether or not it exists.
func TestLabelMustBeInTaskProject(t *testing.T) {
	db := testdb.Fresh(t)
	l := newLabelledTask(t, db)
	stranger := newAccount(t, db)

	for _, c := range []struct {
		name  string
		label uuid.UUID
	}{
		{"label of the user's other project", l.workLabel},
		{"label the user cannot see", stranger.rows["labels"]},
		{"label that does not exist", uuid.New()},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := execAs(t, db, l.user, insertTaskLabelSQL, l.task, c.label, l.personal)
			requirePgError(t, err, checkViolation, labelInProject)
		})
	}

	t.Run("label of the task's own project", func(t *testing.T) {
		var spare uuid.UUID
		require.NoError(t, db.AsUser(t, l.user, func(tx pgx.Tx) error {
			return tx.QueryRow(context.Background(), `
				INSERT INTO gray.labels (project_id, name) VALUES ($1, 'spare') RETURNING id`,
				l.personal).Scan(&spare)
		}))
		n, err := execAs(t, db, l.user, insertTaskLabelSQL, l.task, spare, l.personal)
		require.NoError(t, err)
		assert.Equal(t, int64(1), n, "rows inserted")
	})

	// The rule is the trigger's, so it binds the owner too, but only for live
	// rows.
	t.Run("owner, live row", func(t *testing.T) {
		_, err := db.Owner.Exec(context.Background(), insertTaskLabelSQL, l.task, l.workLabel, l.personal)
		requirePgError(t, err, checkViolation, labelInProject)
	})
	t.Run("owner, soft-deleted row", func(t *testing.T) {
		_, err := db.Owner.Exec(context.Background(), `
			INSERT INTO gray.task_labels (task_id, label_id, project_id, deleted_at)
			VALUES ($1, $2, $3, now())`, l.task, l.workLabel, l.personal)
		require.NoError(t, err)
	})
}

// Removing a task's labels, which soft-deletes their rows, lets it move to
// another project: the dead rows follow it without pinning it. Its comments
// and events follow too. A removed label cannot then come back, because it
// belongs to the old project.
func TestLabelledTaskCanMoveAfterLabelsRemoved(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	l := newLabelledTask(t, db)

	require.NoError(t, db.AsUser(t, l.user, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE gray.task_labels SET deleted_at = now() WHERE id = $1`, l.link)
		return err
	}), "remove the label")

	var moved int64
	require.NoError(t, db.AsUser(t, l.user, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, moveTaskSQL, l.work, l.task)
		moved = tag.RowsAffected()
		return err
	}), "move the task")
	assert.Equal(t, int64(1), moved, "tasks moved")

	var taskProject, linkProject, commentProject, eventProject uuid.UUID
	require.NoError(t, db.Owner.QueryRow(ctx, `
		SELECT (SELECT project_id FROM gray.tasks WHERE id = $1),
		       (SELECT project_id FROM gray.task_labels WHERE id = $2),
		       (SELECT project_id FROM gray.comments WHERE id = $3),
		       (SELECT project_id FROM gray.task_events WHERE id = $4)`,
		l.task, l.link, l.comment, l.event).Scan(
		&taskProject, &linkProject, &commentProject, &eventProject))
	assert.Equal(t, l.work, taskProject, "task's project_id")
	assert.Equal(t, l.work, linkProject, "removed label row's project_id")
	assert.Equal(t, l.work, commentProject, "comment's project_id")
	assert.Equal(t, l.work, eventProject, "event's project_id")

	_, err := execAs(t, db, l.user, `UPDATE gray.task_labels SET deleted_at = NULL WHERE id = $1`, l.link)
	requirePgError(t, err, checkViolation, labelInProject)

	n, err := execAs(t, db, l.user, insertTaskLabelSQL, l.task, l.workLabel, l.work)
	require.NoError(t, err, "a label of the new project")
	assert.Equal(t, int64(1), n, "rows inserted")
}

// A task with a live label still cannot move: the move carries the label row
// to a project its label is not in. The server removes labels first.
func TestLiveLabelStillBlocksMove(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	l := newLabelledTask(t, db)

	_, err := execAs(t, db, l.user, moveTaskSQL, l.work, l.task)
	requirePgError(t, err, checkViolation, labelInProject)

	// The owner is refused too.
	_, err = db.Owner.Exec(ctx, moveTaskSQL, l.work, l.task)
	requirePgError(t, err, checkViolation, labelInProject)

	var project uuid.UUID
	require.NoError(t, db.Owner.QueryRow(ctx,
		`SELECT project_id FROM gray.tasks WHERE id = $1`, l.task).Scan(&project))
	assert.Equal(t, l.personal, project, "task's project_id")
}

// A user can create tasks, comments and events only in their own name, even
// in a project they share with the user they name.
func TestCannotAttributeRowsToAnotherUser(t *testing.T) {
	db := testdb.Fresh(t)
	a, b := newAccount(t, db), newAccount(t, db)
	_, err := db.Owner.Exec(context.Background(), `
		INSERT INTO gray.project_members (project_id, user_id, role)
		VALUES ($1, $2, 'member')`, a.project, b.user)
	require.NoError(t, err, "share A's project with B")

	for _, c := range []struct {
		table, sql string
		args       []any // the attributed user is appended
	}{
		{"tasks", `INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
			VALUES ($1, 'shared', 'stay', $2)`, []any{a.project}},
		{"comments", `INSERT INTO gray.comments (task_id, project_id, body, author_id)
			VALUES ($1, $2, 'shared', $3)`, []any{a.task, a.project}},
		{"task_events", `INSERT INTO gray.task_events (task_id, project_id, kind, actor_id)
			VALUES ($1, $2, 'completed', $3)`, []any{a.task, a.project}},
	} {
		t.Run(c.table, func(t *testing.T) {
			as := func(caller uuid.UUID, by any) (int64, error) {
				return execAs(t, db, caller, c.sql, append(append([]any{}, c.args...), by)...)
			}
			_, err := as(a.user, b.user)
			requirePolicyViolation(t, err)
			_, err = as(a.user, nil)
			requirePolicyViolation(t, err)

			for _, caller := range []uuid.UUID{a.user, b.user} {
				n, err := as(caller, caller)
				require.NoError(t, err, "in the caller's own name")
				assert.Equal(t, int64(1), n, "rows inserted")
			}
		})
	}
}

// A returning user is looked up, not inserted, so the time zone they sign in
// with is not checked and changes nothing.
func TestEnsureUserReturningUserIgnoresTimezone(t *testing.T) {
	db := testdb.Fresh(t)
	idp := "returning|" + uuid.NewString()
	first, err := ensureUser(db, idp, "America/Chicago")
	require.NoError(t, err)

	second, err := ensureUser(db, idp, "EST")
	require.NoError(t, err)
	assert.Equal(t, first, second)

	var stored string
	require.NoError(t, db.Owner.QueryRow(context.Background(),
		`SELECT timezone FROM gray.users WHERE id = $1`, first).Scan(&stored))
	assert.Equal(t, "America/Chicago", stored, "stored time zone")
	requireOneUserAndProject(t, db, idp, first)
}

func TestEnsureUserNewUserBadTimezone(t *testing.T) {
	db := testdb.Fresh(t)
	idp := "new|" + uuid.NewString()
	_, err := ensureUser(db, idp, "EST")
	requirePgError(t, err, invalidParameterValue, "")

	var users int
	require.NoError(t, db.Owner.QueryRow(context.Background(),
		`SELECT count(*) FROM gray.users WHERE idp_user_id = $1`, idp).Scan(&users))
	assert.Zero(t, users, "users created")
}

// gray.tasks_computed.label_ids lists the ids of the labels in labels, in the
// same order, and is empty, not NULL, for a task with none.
func TestTasksComputedLabelIDs(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	user := db.NewUser(t, "UTC")
	personal := db.PersonalProject(t, user)

	type row struct {
		Labels   []string
		LabelIDs []uuid.UUID
	}
	var labelled, bare row
	var ids map[string]uuid.UUID
	err := db.AsUser(t, user, func(tx pgx.Tx) error {
		s := idScanner{tx: tx}
		task := s.id(`INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
			VALUES ($1, 'labelled', 'stay', $2) RETURNING id`, personal, user)
		none := s.id(`INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
			VALUES ($1, 'bare', 'stay', $2) RETURNING id`, personal, user)
		// Created out of name order; gone and unlinked are removed below.
		ids = map[string]uuid.UUID{}
		for _, name := range []string{"zeta", "alpha", "mid", "gone", "unlinked"} {
			ids[name] = s.id(`INSERT INTO gray.labels (project_id, name) VALUES ($1, $2) RETURNING id`,
				personal, name)
			s.id(`INSERT INTO gray.task_labels (task_id, label_id, project_id)
				VALUES ($1, $2, $3) RETURNING id`, task, ids[name], personal)
		}
		if s.err != nil {
			return s.err
		}
		if _, err := tx.Exec(ctx, `UPDATE gray.labels SET deleted_at = now() WHERE id = $1`,
			ids["gone"]); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE gray.task_labels SET deleted_at = now() WHERE label_id = $1`,
			ids["unlinked"]); err != nil {
			return err
		}
		read := `SELECT labels, label_ids FROM gray.tasks_computed WHERE id = $1`
		if err := tx.QueryRow(ctx, read, task).Scan(&labelled.Labels, &labelled.LabelIDs); err != nil {
			return err
		}
		return tx.QueryRow(ctx, read, none).Scan(&bare.Labels, &bare.LabelIDs)
	})
	require.NoError(t, err)

	assert.Equal(t, []string{"alpha", "mid", "zeta"}, labelled.Labels)
	assert.Equal(t, []uuid.UUID{ids["alpha"], ids["mid"], ids["zeta"]}, labelled.LabelIDs)
	assert.NotNil(t, bare.LabelIDs, "label_ids of a task with no label is NULL")
	assert.Empty(t, bare.LabelIDs, "label_ids of a task with no label")
}

// A task's lead is at most ten years and its dates lie between 1900 and 2200,
// so the views' date arithmetic cannot leave the range of a date.
func TestDateAndLeadBounds(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	project := insertProject(t, db, insertUser(t, db))

	for _, c := range []struct {
		name       string
		cols       cols
		constraint string
	}{
		{"lead 0", repeating(cols{"ready_lead_days": 0}), ""},
		{"lead 3660", repeating(cols{"ready_lead_days": 3660}), ""},
		{"lead 3661", repeating(cols{"ready_lead_days": 3661}), "tasks_ready_lead_days_check"},
		{"lead -1", repeating(cols{"ready_lead_days": -1}), "tasks_ready_lead_days_check"},
		{"due 1900-01-01", cols{"due_date": "1900-01-01"}, ""},
		{"due 2200-12-31", cols{"due_date": "2200-12-31"}, ""},
		{"due 1899-12-31", cols{"due_date": "1899-12-31"}, "tasks_due_date_range"},
		{"due 2201-01-01", cols{"due_date": "2201-01-01"}, "tasks_due_date_range"},
		{"due infinity", cols{"due_date": "infinity"}, "tasks_due_date_range"},
		{"due -infinity", cols{"due_date": "-infinity"}, "tasks_due_date_range"},
		{"ready 1900-01-01", cols{"ready_date": "1900-01-01"}, ""},
		{"ready 2200-12-31", cols{"ready_date": "2200-12-31"}, ""},
		{"ready 1899-12-31", cols{"ready_date": "1899-12-31"}, "tasks_ready_date_range"},
		{"ready 2201-01-01", cols{"ready_date": "2201-01-01"}, "tasks_ready_date_range"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := insertTask(ctx, db, project, c.cols)
			if c.constraint == "" {
				require.NoError(t, err)
				return
			}
			requirePgError(t, err, checkViolation, c.constraint)
		})
	}
}

// A time of day means nothing without a date, so a task cannot have one
// without the other, whether it is inserted so or its date is cleared later.
func TestDueTimeNeedsDueDate(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	project := insertProject(t, db, insertUser(t, db))
	const constraint = "tasks_due_time_needs_due_date"

	_, err := insertTask(ctx, db, project, cols{"due_time": "09:00"})
	requirePgError(t, err, checkViolation, constraint)

	_, err = insertTask(ctx, db, project, nil)
	require.NoError(t, err, "neither")

	timed, err := insertTask(ctx, db, project, cols{"due_date": "2026-12-01", "due_time": "09:00"})
	require.NoError(t, err, "both")

	_, err = db.Owner.Exec(ctx, `UPDATE gray.tasks SET due_date = NULL WHERE id = $1`, timed)
	requirePgError(t, err, checkViolation, constraint)
}

// Tasks at the edges of the bounds do not break either view for the server or
// for a filter, whatever the viewer's time zone.
func TestViewsSurviveExtremeAllowedValues(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	repeating := func(due, lead string) map[string]string {
		return map[string]string{"rrule": "'FREQ=DAILY'", "repeat_mode": "'schedule'",
			"due_date": due, "ready_lead_days": lead}
	}
	extremes := []map[string]string{
		repeating("'1900-01-01'", "3660"),
		repeating("'2200-12-31'", "3660"),
		repeating("'1900-01-01'", "0"),
		{"due_date": "'1900-01-01'", "overdue_mode": "'bump_today'", "due_time": "'23:59'"},
		{"due_date": "'2200-12-31'", "overdue_mode": "'expire'", "ready_date": "'2200-12-31'"},
		{"due_date": "'1900-01-01'", "overdue_mode": "'expire'", "ready_date": "'1900-01-01'"},
	}

	for _, zone := range []string{"Pacific/Kiritimati", "Etc/GMT+12"} {
		t.Run(zone, func(t *testing.T) {
			user := db.NewUser(t, zone)
			require.NoError(t, db.AsUser(t, user, func(tx pgx.Tx) error {
				for i, set := range extremes {
					if _, err := insertTaskAt(ctx, tx, fmt.Sprintf("extreme %d", i), set); err != nil {
						return fmt.Errorf("seed extreme %d: %w", i, err)
					}
				}
				return nil
			}))

			// Every column of every row is read, so each computed one is
			// evaluated.
			readAll := func(view string, n *int) func(pgx.Tx) error {
				return func(tx pgx.Tx) error {
					rows, err := tx.Query(ctx, "SELECT * FROM "+view)
					if err != nil {
						return err
					}
					defer rows.Close()
					for rows.Next() {
						if _, err := rows.Values(); err != nil {
							return err
						}
						*n++
					}
					return rows.Err()
				}
			}
			var asApp, asAppPublic, asFilterPublic int
			require.NoError(t, db.AsUser(t, user, readAll("gray.tasks_computed", &asApp)), "gray.tasks_computed")
			require.NoError(t, db.AsUser(t, user, readAll("api.tasks", &asAppPublic)), "api.tasks")
			require.NoError(t, asFilter(t, db, user, readAll("api.tasks", &asFilterPublic)), "api.tasks as filter")
			assert.Equal(t, len(extremes), asApp, "rows in gray.tasks_computed")
			// The task that expired in 1900 is not in api.tasks.
			assert.Equal(t, len(extremes)-1, asAppPublic, "rows in api.tasks")
			assert.Equal(t, asAppPublic, asFilterPublic, "rows in api.tasks as filter")
		})
	}
}

// The live unique index on task_labels includes project_id, so an insert
// into a user's own project cannot collide with another user's row and so
// reveal whether that user's task carries a label.
func TestTaskLabelsUniqueIndexRevealsNothing(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	a, b := newAccount(t, db), newAccount(t, db)
	label := a.rows["labels"] // a.task carries it
	var bare uuid.UUID        // carries nothing
	require.NoError(t, db.AsUser(t, a.user, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
			VALUES ($1, 'bare', 'stay', $2) RETURNING id`, a.project, a.user).Scan(&bare)
	}))
	tasks := map[string]uuid.UUID{"carries the label": a.task, "does not": bare}

	// B cannot see A's label, so the label trigger refuses it before the
	// unique index is reached.
	t.Run("label B cannot see", func(t *testing.T) {
		for name, task := range tasks {
			t.Run(name, func(t *testing.T) {
				_, err := execAs(t, db, b.user, insertTaskLabelSQL, task, label, b.project)
				requirePgError(t, err, checkViolation, labelInProject)
			})
		}
	})

	// To reach the index itself, the owner moves A's label into B's project,
	// leaving A's row live: a state no write by gray_app can make. B now sees
	// the label, the trigger lets B's row through, and the index must not
	// tell A's two tasks apart; the task's foreign key refuses both.
	t.Run("label B can see", func(t *testing.T) {
		// Renamed too: B's project has a live label of the same name.
		_, err := db.Owner.Exec(ctx,
			`UPDATE gray.labels SET project_id = $1, name = 'moved' WHERE id = $2`, b.project, label)
		require.NoError(t, err)
		for name, task := range tasks {
			t.Run(name, func(t *testing.T) {
				_, err := execAs(t, db, b.user, insertTaskLabelSQL, task, label, b.project)
				requirePgError(t, err, foreignKeyViolation, "task_labels_task_fkey")
			})
		}
	})
}

// The task_labels INSERT policy beneath the label trigger. The trigger
// refuses any label the caller cannot see, which includes every label of a
// project the caller is not a member of, so no insert as gray_app reaches the
// policy. Disabling the trigger in this test's own database shows the policy
// still refuses a foreign project should the trigger change.
func TestTaskLabelsInsertPolicyBeneathTrigger(t *testing.T) {
	db := testdb.Fresh(t)
	a, b := newAccount(t, db), newAccount(t, db)
	_, err := db.Owner.Exec(context.Background(),
		`ALTER TABLE gray.task_labels DISABLE TRIGGER check_task_label_in_project`)
	require.NoError(t, err)
	_, err = execAs(t, db, a.user, insertTaskLabelSQL, b.task, b.rows["labels"], b.project)
	requirePolicyViolation(t, err)
}

// No weak role may create temporary objects, which could shadow names on a
// search_path that lists pg_temp first.
func TestNoTemporaryObjects(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	user := db.NewUser(t, "UTC")

	for _, role := range []string{"public", "gray_app", "gray_views", "gray_filter"} {
		var temporary bool
		require.NoError(t, db.Owner.QueryRow(ctx,
			`SELECT has_database_privilege($1, current_database(), 'TEMPORARY')`, role).Scan(&temporary))
		assert.False(t, temporary, "%s may create temporary objects", role)
	}

	for _, sql := range []string{
		`CREATE TEMP TABLE scratch (id int)`,
		`CREATE TYPE pg_temp.uuid AS (shadow int)`,
	} {
		t.Run("gray_app "+sql, func(t *testing.T) {
			_, err := execAs(t, db, user, sql)
			requirePermissionDenied(t, err)
		})
		t.Run("gray_filter "+sql, func(t *testing.T) {
			requirePermissionDenied(t, asFilter(t, db, user, func(tx pgx.Tx) error {
				_, err := tx.Exec(ctx, sql)
				return err
			}))
		})
	}
}

// gray_app inserts only the columns a request may set. It may not choose a
// row's id, backdate it, or create it already deleted, and an event's time is
// the database's.
func TestAppRoleCannotInsertIdentityColumns(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	a := newAccount(t, db)
	var spare uuid.UUID // a label a.task does not carry
	require.NoError(t, db.AsUser(t, a.user, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `INSERT INTO gray.labels (project_id, name) VALUES ($1, 'spare')
			RETURNING id`, a.project).Scan(&spare)
	}))

	// An ordinary insert into each table gray_app may insert into, as column
	// names and their values.
	inserts := map[string]cols{
		"tasks": {"project_id": a.project, "title": "t", "overdue_mode": "stay",
			"created_by": a.user},
		"task_events": {"task_id": a.task, "project_id": a.project, "kind": "completed",
			"actor_id": a.user},
		"labels":      {"project_id": a.project, "name": "fresh"},
		"task_labels": {"task_id": a.task, "label_id": spare, "project_id": a.project},
		"comments": {"task_id": a.task, "project_id": a.project, "author_id": a.user,
			"body": "c"},
		"filters": {"user_id": a.user, "name": "fresh", "where_clause": "true"},
	}
	hourAgo := time.Now().Add(-time.Hour)
	forbidden := cols{"id": uuid.New(), "created_at": hourAgo, "updated_at": hourAgo,
		"deleted_at": time.Now()}

	for table, values := range inserts {
		t.Run(table, func(t *testing.T) {
			name := pgx.Identifier{"gray", table}.Sanitize()
			sql, args := insertSQL(name, values)
			n, err := execAs(t, db, a.user, sql, args...)
			require.NoError(t, err, "an ordinary insert")
			assert.Equal(t, int64(1), n, "rows inserted")

			columns := maps.Clone(forbidden)
			if table == "task_events" {
				columns["occurred_at"] = hourAgo
			}
			for column, value := range columns {
				t.Run(column, func(t *testing.T) {
					with := maps.Clone(values)
					with[column] = value
					sql, args := insertSQL(name, with)
					_, err := execAs(t, db, a.user, sql, args...)
					requirePermissionDenied(t, err)
				})
			}
		})
	}
}

// insertSQL returns an INSERT of values into the table named name, with one
// parameter per column, and the parameters' values.
func insertSQL(name string, values cols) (string, []any) {
	names := slices.Sorted(maps.Keys(values))
	params := make([]string, len(names))
	args := make([]any, len(names))
	for i, column := range names {
		params[i] = fmt.Sprintf("$%d", i+1)
		args[i] = values[column]
	}
	return fmt.Sprintf(`INSERT INTO %s (%s) VALUES (%s)`, name,
		strings.Join(names, ", "), strings.Join(params, ", ")), args
}

// users.username (migration 0010) is identity's username, which sign-in
// writes as gray_app on the signed-in user's own row. It is 1 to 100
// characters or NULL; a user can neither read nor write another's; and no
// SECURITY DEFINER function, nor anything gray_filter can read, has it.
func TestUsernameColumn(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	a, b := newAccount(t, db), newAccount(t, db)
	const set = `UPDATE gray.users SET username = $2 WHERE id = $1`

	for _, ch := range widths {
		n, err := execAs(t, db, a.user, set, a.user, strings.Repeat(ch, 100))
		require.NoError(t, err)
		assert.EqualValues(t, 1, n)
		_, err = execAs(t, db, a.user, set, a.user, strings.Repeat(ch, 101))
		requirePgError(t, err, checkViolation, "users_username_length")
	}
	_, err := execAs(t, db, a.user, set, a.user, "")
	requirePgError(t, err, checkViolation, "users_username_length")
	n, err := execAs(t, db, a.user, set, a.user, nil)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)

	// Another user's row: not found, to read or to write.
	require.NoError(t, db.AsUser(t, a.user, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, set, a.user, "alice")
		return err
	}))
	n, err = execAs(t, db, b.user, set, a.user, "mallory")
	require.NoError(t, err)
	assert.Zero(t, n)
	require.NoError(t, db.AsUser(t, b.user, func(tx pgx.Tx) error {
		var names []string
		rows, err := tx.Query(ctx, `SELECT coalesce(username, '') FROM gray.users`)
		if err != nil {
			return err
		}
		names, err = pgx.CollectRows(rows, pgx.RowTo[string])
		assert.NotContains(t, names, "alice")
		return err
	}))
	var stored string
	require.NoError(t, db.Owner.QueryRow(ctx, `SELECT username FROM gray.users WHERE id = $1`, a.user).Scan(&stored))
	assert.Equal(t, "alice", stored)

	// ensure_user keeps its signature, so the definer allowlist is
	// unchanged; neither view has the column.
	var columns []string
	rows, err := db.Owner.Query(ctx, `
		SELECT n.nspname || '.' || c.relname
		FROM pg_attribute a
		JOIN pg_class c ON c.oid = a.attrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE a.attname = 'username' AND NOT a.attisdropped AND n.nspname IN ('api', 'gray')`)
	require.NoError(t, err)
	columns, err = pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	assert.Equal(t, []string{"gray.users"}, columns)
	var signatures []string
	rows, err = db.Owner.Query(ctx, `
		SELECT pg_catalog.oidvectortypes(p.proargtypes) FROM pg_proc p
		WHERE p.pronamespace = 'gray'::regnamespace AND p.proname = 'ensure_user'`)
	require.NoError(t, err)
	signatures, err = pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	assert.Equal(t, []string{"text, text, text"}, signatures)
}

// The safety check the server runs at start-up passes on the migrated
// database.
func TestSafetyCheckStillPasses(t *testing.T) {
	db := testdb.Fresh(t)
	require.NoError(t, schemacheck.Check(context.Background(), db.App, migrate.LatestVersion()))
}
