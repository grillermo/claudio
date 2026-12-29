package store

import "claudio/internal/model"

// Which done tasks the user has seen, for every device: a row that was on screen (viewed) and
// details that were opened. Marks are only ever added, so merging two devices needs no order.
const taskViewSchema = `
CREATE TABLE IF NOT EXISTS task_views (
	task_id INTEGER PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
	opened  INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS task_view_baseline (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	at INTEGER NOT NULL -- unix seconds
);
CREATE TABLE IF NOT EXISTS task_view_watermark (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	at INTEGER NOT NULL -- unix seconds
);
`

// taskViewLimit is how many of the newest marks are returned; the app keeps as many.
const taskViewLimit = 2000

// AddTaskViews records v on top of what is known. Tasks that no longer exist are skipped, the
// earliest baseline wins, and the latest viewed_before watermark wins.
func (s *Store) AddTaskViews(v model.TaskViews) error {
	return s.inTx(func(tx *Store) error {
		for opened, ids := range map[int][]int64{0: v.Viewed, 1: v.Opened} {
			for _, id := range ids {
				if _, err := tx.db.Exec(`INSERT INTO task_views (task_id, opened) SELECT id, ? FROM tasks WHERE id=?
					ON CONFLICT(task_id) DO UPDATE SET opened=MAX(opened, excluded.opened)`, opened, id); err != nil {
					return err
				}
			}
		}
		if v.Baseline > 0 {
			if _, err := tx.db.Exec(`INSERT INTO task_view_baseline (id, at) VALUES (1, ?)
				ON CONFLICT(id) DO UPDATE SET at=MIN(at, excluded.at)`, v.Baseline); err != nil {
				return err
			}
		}
		if v.ViewedBefore > 0 {
			if _, err := tx.db.Exec(`INSERT INTO task_view_watermark (id, at) VALUES (1, ?)
				ON CONFLICT(id) DO UPDATE SET at=MAX(at, excluded.at)`, v.ViewedBefore); err != nil {
				return err
			}
		}
		return nil
	})
}

// TaskViews returns the newest marks, oldest task first. An opened task counts as viewed too.
func (s *Store) TaskViews() (model.TaskViews, error) {
	v := model.TaskViews{Viewed: []int64{}, Opened: []int64{}}
	if err := s.db.QueryRow(`SELECT COALESCE(MIN(at), 0) FROM task_view_baseline`).Scan(&v.Baseline); err != nil {
		return v, err
	}
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(at), 0) FROM task_view_watermark`).Scan(&v.ViewedBefore); err != nil {
		return v, err
	}
	rows, err := s.db.Query(`SELECT task_id, opened FROM
		(SELECT task_id, opened FROM task_views ORDER BY task_id DESC LIMIT ?) ORDER BY task_id`, taskViewLimit)
	if err != nil {
		return v, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var opened bool
		if err := rows.Scan(&id, &opened); err != nil {
			return v, err
		}
		v.Viewed = append(v.Viewed, id)
		if opened {
			v.Opened = append(v.Opened, id)
		}
	}
	return v, rows.Err()
}
