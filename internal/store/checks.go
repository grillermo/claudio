package store

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"claudio/internal/model"
)

// ErrInvalidCheck is returned by ReplaceTaskChecks for a check that fails validation.
var ErrInvalidCheck = errors.New("invalid check")

// checkSchema holds the summary of the tests, type checks, linters and builds a task's agent
// ran, one row per distinct check. last_run_at is Unix milliseconds; DeleteTask removes the rows.
const checkSchema = `
CREATE TABLE IF NOT EXISTS task_checks (
	task_id     INTEGER NOT NULL REFERENCES tasks(id),
	kind        TEXT NOT NULL,
	command     TEXT NOT NULL,
	runs        INTEGER NOT NULL,
	last_result TEXT NOT NULL,
	last_run_at INTEGER NOT NULL,
	PRIMARY KEY (task_id, kind, command)
);
`

func validateCheck(c model.TaskCheck) error {
	bad := func(format string, a ...any) error {
		return fmt.Errorf("%w: %s", ErrInvalidCheck, fmt.Sprintf(format, a...))
	}
	switch {
	case !slices.Contains(model.CheckKinds, c.Kind):
		return bad("kind must be one of %v, got %q", model.CheckKinds, c.Kind)
	case !slices.Contains(model.CheckResults, c.LastResult):
		return bad("last_result must be one of %v, got %q", model.CheckResults, c.LastResult)
	case strings.TrimSpace(c.Command) == "":
		return bad("command required")
	case utf8.RuneCountInString(c.Command) > model.MaxCheckCommand:
		return bad("command is longer than %d characters", model.MaxCheckCommand)
	case c.Runs < 1:
		return bad("runs must be positive")
	case c.LastRunAt.IsZero():
		return bad("last_run_at required")
	}
	return nil
}

// ReplaceTaskChecks stores checks as all the checks of a task and returns them as ListTaskChecks
// does. ErrNotFound for an unknown task, ErrInvalidCheck for a check that fails validation or
// comes twice (nothing changes then).
func (s *Store) ReplaceTaskChecks(taskID int64, checks []model.TaskCheck) ([]model.TaskCheck, error) {
	seen := map[[2]string]bool{}
	for _, c := range checks {
		if err := validateCheck(c); err != nil {
			return nil, err
		}
		k := [2]string{c.Kind, c.Command}
		if seen[k] {
			return nil, fmt.Errorf("%w: duplicate %s check %q", ErrInvalidCheck, c.Kind, c.Command)
		}
		seen[k] = true
	}
	err := s.inTx(func(tx *Store) error {
		if _, err := tx.GetTask(taskID); err != nil {
			return err
		}
		if _, err := tx.db.Exec(`DELETE FROM task_checks WHERE task_id=?`, taskID); err != nil {
			return err
		}
		for _, c := range checks {
			if _, err := tx.db.Exec(`INSERT INTO task_checks(task_id, kind, command, runs, last_result, last_run_at)
				VALUES(?,?,?,?,?,?)`, taskID, c.Kind, c.Command, c.Runs, c.LastResult, c.LastRunAt.UnixMilli()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.ListTaskChecks(taskID)
}

// ListTaskChecks returns a task's checks in the order of model.CheckKinds, then by command;
// [] when none were recorded. ErrNotFound for an unknown task.
func (s *Store) ListTaskChecks(taskID int64) ([]model.TaskCheck, error) {
	if _, err := s.GetTask(taskID); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT kind, command, runs, last_result, last_run_at FROM task_checks
		WHERE task_id=? ORDER BY command`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.TaskCheck{}
	for rows.Next() {
		var c model.TaskCheck
		var at int64
		if err := rows.Scan(&c.Kind, &c.Command, &c.Runs, &c.LastResult, &at); err != nil {
			return nil, err
		}
		c.LastRunAt = time.UnixMilli(at).UTC()
		out = append(out, c)
	}
	slices.SortStableFunc(out, func(a, b model.TaskCheck) int {
		return slices.Index(model.CheckKinds, a.Kind) - slices.Index(model.CheckKinds, b.Kind)
	})
	return out, rows.Err()
}
