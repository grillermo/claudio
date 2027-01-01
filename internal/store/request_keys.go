package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"claudio/internal/model"
)

// A client that creates something sends a key of its own (client_key). When the reply is lost
// and the user taps Retry, the same key finds what the first request made instead of making it
// twice. The hash of the request is kept too: a key that comes back with other content is a
// mistake the user must hear about, not a second item.
const requestKeySchema = `
CREATE TABLE IF NOT EXISTS request_keys (
	key        TEXT PRIMARY KEY, -- "<kind>:<client_key>"
	item_id    INTEGER NOT NULL,
	hash       TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
`

// requestKeyTTL is how long a key is remembered: longer than anyone leaves a Retry on screen.
const requestKeyTTL = 30 * 24 * time.Hour

var (
	// ErrKeyReused is returned for a client_key that already created something from other content.
	ErrKeyReused = errors.New("already created from an earlier version of this request")
	// ErrFixExists is returned for a second fix task while the first is still open.
	ErrFixExists = errors.New("a fix task for this problem is already open")
	// ErrNothingToFix is returned for a fix task of a task that no longer has a problem.
	ErrNothingToFix = errors.New("this task no longer needs a fix")
	// ErrCreatedThenDeleted is returned for a repeat of a create whose task is gone: it is not
	// made again.
	ErrCreatedThenDeleted = errors.New("this task was created and then deleted")
)

func requestHash(req any) string {
	b, _ := json.Marshal(req) // plain structs: cannot fail
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// createdBy returns the id of what key created before, or 0. It must run inside inTx, with
// rememberKey after the insert.
func (s *Store) createdBy(key, hash string) (int64, error) {
	var id int64
	var stored string
	err := s.db.QueryRow(`SELECT item_id, hash FROM request_keys WHERE key=?`, key).Scan(&id, &stored)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if stored != hash {
		return id, ErrKeyReused
	}
	return id, nil
}

func (s *Store) rememberKey(key, hash string, id int64) error {
	now := s.Now()
	if _, err := s.db.Exec(`DELETE FROM request_keys WHERE created_at<?`, now.Add(-requestKeyTTL).UnixMilli()); err != nil {
		return err
	}
	_, err := s.db.Exec(`INSERT INTO request_keys(key, item_id, hash, created_at) VALUES(?,?,?,?)`, key, id, hash, now.UnixMilli())
	return err
}

// CreateTaskOnce is CreateTask for a client's request. A task that needs an orchestrator pass
// starts on hold for NewTaskHold, so the user can still open it; a repeat starts no new hold. With ClientKey, a repeat returns the task
// the first one made and created=false; the same key with other content is ErrKeyReused and that
// task. With FixesTaskID, a task that no longer has a problem is ErrNothingToFix, and one whose
// fix is still open is ErrFixExists with that fix, whether a person or the server made it.
func (s *Store) CreateTaskOnce(req model.CreateTaskRequest) (task model.Task, created bool, err error) {
	key, hash := "", ""
	if req.ClientKey != "" {
		key, hash = "task:"+req.ClientKey, requestHash(req)
	}
	// Read before the transaction (UseImage), judged in it: a repeat finds its task even when an
	// image file is gone by then.
	images, imagesErr := s.useTaskImages(req.Images)
	err = s.inTx(func(tx *Store) error {
		if key != "" {
			id, err := tx.createdBy(key, hash)
			if id != 0 {
				var gerr error
				if task, gerr = tx.GetTask(id); errors.Is(gerr, ErrNotFound) {
					return ErrCreatedThenDeleted
				} else if gerr != nil {
					return gerr
				}
				return err
			}
			if err != nil {
				return err
			}
		}
		if req.FixesTaskID != 0 {
			if task, err = tx.checkFixable(req.FixesTaskID); err != nil {
				return err
			}
		}
		if imagesErr != nil {
			return imagesErr
		}
		if task, err = tx.createTask(req, images, tx.NewTaskHold); err != nil {
			return err
		}
		created = true
		if req.FixesTaskID != 0 {
			// Depth 1, as fixDepth counts any fix made by hand.
			if _, err := tx.db.Exec(`INSERT INTO task_fixes(task_id, fix_task_id, kind, depth, created_at) VALUES(?,?,?,1,?)`,
				req.FixesTaskID, task.ID, FixKindManual, tx.Now().UnixMilli()); err != nil {
				return err
			}
		}
		if key != "" {
			return tx.rememberKey(key, hash, task.ID)
		}
		return nil
	})
	return task, created && err == nil, err
}

// checkFixable refuses a fix for task id when there is nothing to fix or a fix is still open,
// and returns the task that explains why.
func (s *Store) checkFixable(id int64) (model.Task, error) {
	orig, err := s.GetTask(id)
	if err != nil {
		return model.Task{}, err
	}
	if orig.Status != model.TaskStatusNeedsReview && orig.Error == "" {
		return orig, ErrNothingToFix
	}
	open, err := s.queryTasks(`WHERE t.id<>? AND t.status IN `+activeFixStatuses+`
		AND (instr(t.prompt, ?) > 0 OR t.id IN (SELECT fix_task_id FROM task_fixes WHERE task_id=?))
		ORDER BY t.id ASC LIMIT 1`, id, "\n"+fixPromptMarker(id), id)
	if err != nil {
		return model.Task{}, err
	}
	if len(open) > 0 {
		return open[0], ErrFixExists
	}
	return model.Task{}, nil
}
