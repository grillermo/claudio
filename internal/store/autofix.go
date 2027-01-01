package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

// The merge-conflict solver: when the runner's merge of a task fails on a conflict
// (merge_failed into needs_review), the store queues a fix task in the same transaction, like
// the app's "Fix this problem" button does by hand. task_fixes links each fix task to the task
// it fixes, so the dedupe, the depth limit and the attempt cap below can be enforced. Fix tasks a
// client made with fixes_task_id are linked too, as FixKindManual.
const fixSchema = `
CREATE TABLE IF NOT EXISTS task_fixes (
	id          INTEGER PRIMARY KEY,
	task_id     INTEGER NOT NULL,        -- the task to fix; for FixKindManual not always a failed merge
	fix_task_id INTEGER NOT NULL UNIQUE, -- the task created to fix it
	kind        TEXT NOT NULL,           -- FixKindMergeConflict or FixKindManual
	depth       INTEGER NOT NULL,        -- 1 fixes an ordinary task, 2 a fix task; always 1 for FixKindManual
	created_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS task_fixes_task ON task_fixes(task_id);
`

const (
	// FixKindMergeConflict is the kind of a fix task created for a merge conflict.
	FixKindMergeConflict = "merge_conflict"
	// FixKindManual is the kind of a fix task a client asked for (fixes_task_id). It blocks a
	// second open fix, but does not count towards MaxFixAttempts.
	FixKindManual = "manual"
	// MaxFixAttempts caps the fix tasks created for one task.
	MaxFixAttempts = 3
	// MaxFixDepth is how deep fixes of fixes go: a fix task of a fix task is depth 2, and no
	// fix task is created for that one.
	MaxFixDepth = 2
	// fixMaxError and fixMaxSummary match FixProblemContext's maxErrorCharacters and
	// maxSummaryCharacters in the app.
	fixMaxError   = 3000
	fixMaxSummary = 1500
	// fixTrigger names the task_transitions row that records an auto-created fix task.
	fixTrigger = "auto_fix"
)

// mergeConflictError reports whether errText is one of the runner's merge-conflict errors
// (runner.MergeAndCleanup and gateBranch), as opposed to a failed or timed-out check.
func mergeConflictError(errText string) bool {
	t := strings.TrimSpace(errText)
	// A check's output could quote git; its error starts with the check's path.
	if strings.HasPrefix(t, ".claudio/check ") {
		return false
	}
	lower := strings.ToLower(t)
	for _, m := range []string{"merge conflict", "conflict (", "automatic merge failed", "failed to merge submodule"} {
		if strings.Contains(lower, m) {
			return true
		}
	}
	return false
}

// fixPromptMarker is the line every fix prompt for task id carries, the app's included.
func fixPromptMarker(id int64) string { return fmt.Sprintf("Fix a problem in task #%d ", id) }

// truncateRunes trims s and caps it at max characters, with the app's truncation marker.
func truncateRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "… [truncated]"
}

// conflictFixPrompt is the fix task's prompt, in the layout of FixProblemContext.compose.
func conflictFixPrompt(t model.Task) string {
	title := strings.TrimSpace(t.Title)
	if title == "" {
		title = fmt.Sprintf("Task #%d", t.ID)
	}
	branch, worktree := strings.TrimSpace(t.Branch), strings.TrimSpace(t.WorktreePath)
	meta := []string{"app " + t.App}
	if branch != "" {
		meta = append(meta, "branch "+branch)
	}
	if worktree != "" {
		meta = append(meta, "worktree "+worktree)
	}
	sections := []string{
		fmt.Sprintf("Fix the problem in task #%d.", t.ID),
		fmt.Sprintf("Fix a problem in task #%d \"%s\" (%s)", t.ID, title, strings.Join(meta, ", ")),
		"Status: " + t.Status,
	}
	if e := strings.TrimSpace(t.Error); e != "" {
		sections = append(sections, "Error:\n"+truncateRunes(e, fixMaxError))
	}
	if s := strings.TrimSpace(t.Summary); s != "" {
		sections = append(sections, "Task summary:\n"+truncateRunes(s, fixMaxSummary))
	}
	var place string
	switch {
	case branch != "" && worktree != "":
		place = fmt.Sprintf("the branch %s and its worktree %s", branch, worktree)
	case branch != "":
		place = "the branch " + branch
	case worktree != "":
		place = "the worktree " + worktree
	default:
		place = fmt.Sprintf("the task's work in the %s app", t.App)
	}
	where := ""
	if t.RunnerMachine != "" {
		where = fmt.Sprintf(" (on %s)", t.RunnerMachine)
	}
	sections = append(sections, fmt.Sprintf(`What to do:
- The runner could not merge task #%[1]d into main because of a merge conflict. Inspect %[2]s%[3]s; do this work there, not in this task's own worktree.
- Merge main into the branch and resolve the merge conflicts, keeping the intent of both sides.
- Run the app's checks and tests (./.claudio/check when the app has one), and commit the resolution on that branch.
- Finish task #%[1]d by running `+"`claudio done %[1]d`"+`, so the runner retries the merge.`, t.ID, place, where))
	return strings.Join(sections, "\n\n")
}

// fixDepth is how deep task is in a chain of fixes: its task_fixes depth, 1 for a fix task made
// by hand (the app's prompt marker), else 0.
func (s *Store) fixDepth(t model.Task) (int, error) {
	var d int
	err := s.db.QueryRow(`SELECT depth FROM task_fixes WHERE fix_task_id=?`, t.ID).Scan(&d)
	switch {
	case err == nil:
		return d, nil
	case !errors.Is(err, sql.ErrNoRows):
		return 0, err
	}
	if strings.Contains(t.Prompt, "\nFix a problem in task #") {
		return 1, nil
	}
	return 0, nil
}

// activeStatuses are the statuses of a fix task that is still going to run or is running.
const activeFixStatuses = `('draft','queued','on_hold','running','completing')`

// createConflictFix queues the fix task for orig, which has just entered needs_review through
// merge_failed with a merge-conflict error. It must run inside inTx. It returns nil and the
// reason when a safety rule skips it: a fix for orig is still active (linked, or one made by
// hand with the app's marker), orig is a fix task MaxFixDepth deep, or orig already had
// MaxFixAttempts automatic fix tasks. strict also skips when orig ever had a fix (the startup backfill).
func (s *Store) createConflictFix(orig model.Task, strict bool) (*model.Task, string, error) {
	var linked, active int
	if err := s.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(t.status IN `+activeFixStatuses+`), 0)
		FROM task_fixes f JOIN tasks t ON t.id=f.fix_task_id WHERE f.task_id=? AND f.kind<>?`,
		orig.ID, FixKindManual).Scan(&linked, &active); err != nil {
		return nil, "", err
	}
	if active > 0 {
		return nil, "a fix task for it is still open", nil
	}
	if strict && linked > 0 {
		return nil, "it already had a fix task", nil
	}
	if linked >= MaxFixAttempts {
		return nil, fmt.Sprintf("it already had %d fix tasks", linked), nil
	}
	var manual int
	marker := fixPromptMarker(orig.ID)
	// Made by hand: linked by fixes_task_id, or carrying the app's marker line (older tasks and
	// clients).
	q := `SELECT COUNT(*) FROM tasks WHERE id<>?
		AND (instr(prompt, ?) > 0 OR id IN (SELECT fix_task_id FROM task_fixes WHERE task_id=? AND kind=?)) AND `
	if strict {
		q += `status<>'cancelled'`
	} else {
		q += `status IN ` + activeFixStatuses
	}
	if err := s.db.QueryRow(q, orig.ID, "\n"+marker, orig.ID, FixKindManual).Scan(&manual); err != nil {
		return nil, "", err
	}
	if manual > 0 {
		return nil, "a fix task made by hand already covers it", nil
	}
	depth, err := s.fixDepth(orig)
	if err != nil {
		return nil, "", err
	}
	if depth+1 > MaxFixDepth {
		return nil, fmt.Sprintf("it is a fix task %d levels deep", depth), nil
	}
	fix, err := s.insertTaskWithStatus(model.CreateTaskRequest{
		App:    orig.App,
		Title:  fmt.Sprintf("Fix merge conflict blocking task #%d", orig.ID),
		Prompt: conflictFixPrompt(orig),

		SourceTaskID: orig.ID,
	}, false, model.TaskStatusQueued)
	if err != nil {
		return nil, "", err
	}
	now := s.Now().UnixMilli()
	if _, err := s.db.Exec(`INSERT INTO task_fixes(task_id, fix_task_id, kind, depth, created_at) VALUES(?,?,?,?,?)`,
		orig.ID, fix.ID, FixKindMergeConflict, depth+1, now); err != nil {
		return nil, "", err
	}
	detail := fmt.Sprintf("created to fix the merge conflict of task #%d (attempt %d of %d)", orig.ID, linked+1, MaxFixAttempts)
	if _, err := s.db.Exec(`INSERT INTO task_transitions(task_id, "trigger", from_status, to_status, actor, detail, created_at)
		VALUES(?,?,?,?,?,?,?)`, fix.ID, fixTrigger, "", fix.Status, lifecycle.ActorSystem, detail, now); err != nil {
		return nil, "", err
	}
	return &fix, "", nil
}

// TaskFix links a fix task to the task it fixes.
type TaskFix struct {
	TaskID    int64
	FixTaskID int64
	Kind      string
	Depth     int
	CreatedAt time.Time
}

// ListTaskFixes returns the fix tasks created for taskID, oldest first.
func (s *Store) ListTaskFixes(taskID int64) ([]TaskFix, error) {
	rows, err := s.db.Query(`SELECT task_id, fix_task_id, kind, depth, created_at FROM task_fixes WHERE task_id=? ORDER BY id`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TaskFix
	for rows.Next() {
		var f TaskFix
		var created int64
		if err := rows.Scan(&f.TaskID, &f.FixTaskID, &f.Kind, &f.Depth, &created); err != nil {
			return nil, err
		}
		f.CreatedAt = time.UnixMilli(created)
		out = append(out, f)
	}
	return out, rows.Err()
}

// BackfilledFix is one result of BackfillConflictFixes: the fix task created for TaskID, or
// why none was.
type BackfilledFix struct {
	TaskID  int64
	Fix     *model.Task
	Skipped string
}

// BackfillConflictFixes creates the fix task for every task already in needs_review because
// of a merge conflict that never had one (tasks stuck before the solver existed). It is
// idempotent: a task that had a fix, linked or made by hand, is skipped.
func (s *Store) BackfillConflictFixes() ([]BackfilledFix, error) {
	tasks, err := s.queryTasks(`WHERE t.status=? ORDER BY t.id`, model.TaskStatusNeedsReview)
	if err != nil {
		return nil, err
	}
	var out []BackfilledFix
	for _, t := range tasks {
		if !mergeConflictError(t.Error) {
			continue
		}
		err := s.inTx(func(tx *Store) error {
			// Only merge_failed creates a fix. A task with no history (from before it) is
			// judged by its error alone.
			var trig string
			err := tx.db.QueryRow(`SELECT "trigger" FROM task_transitions WHERE task_id=? AND to_status=? ORDER BY id DESC LIMIT 1`,
				t.ID, model.TaskStatusNeedsReview).Scan(&trig)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err == nil && trig != string(lifecycle.MergeFailed) {
				return nil
			}
			fix, why, err := tx.createConflictFix(t, true)
			if err != nil {
				return err
			}
			out = append(out, BackfilledFix{TaskID: t.ID, Fix: fix, Skipped: why})
			return nil
		})
		if err != nil {
			return out, fmt.Errorf("backfill fix for task %d: %w", t.ID, err)
		}
	}
	return out, nil
}
