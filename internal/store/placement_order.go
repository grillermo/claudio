package store

import (
	"cmp"
	"database/sql"
	"slices"

	"claudio/internal/model"
)

// The drafts that wait for the orchestrator to place them stand in one order across every app,
// which the user sets by dragging them in the Queued list. tasks.placement_order is NULL until a drag
// touches the draft, and then its place is its id. A drag only hands the places of the listed drafts
// around among them, so every place stays unique and a new draft, whose id is above all, goes last.

// placementOrder is the SQL for the place of a task t.
const placementOrder = `COALESCE(t.placement_order, t.id)`

// awaitsPlacement is model.Task.AwaitsPlacement in SQL, for a task t.
const awaitsPlacement = `t.status='draft' AND t.orchestrator_needed=1 AND t.project_id IS NULL`

// beingPlaced is true for a task t that the running pass places.
const beingPlaced = `EXISTS(SELECT 1 FROM orchestrate_jobs pj WHERE pj.status='running' AND pj.place_task_id=t.id AND pj.app=t.app)`

// onlyPlaces is true for an orchestrate_jobs row j whose pass has nothing to do but place drafts. It
// takes placeTasksSummary as its one argument. An empty summary is a plain request for a pass.
const onlyPlaces = `(j.document_path='' AND j.review_id IS NULL AND j.project_id IS NULL AND j.summary IN ('', ?))`

// jobTurn is the SQL for the place of a job j in the queue.
const jobTurn = `COALESCE(j.turn, j.id)`

// SetPlacementOrder makes the orchestrator place the drafts in ids in that order. It returns them in
// that order, and the ones whose place changed. Ids that no longer wait to be placed are left out.
// Drafts that wait but are not in ids keep their place. It is not an edit: no revision changes, and
// a pass that is running keeps the draft it took.
func (s *Store) SetPlacementOrder(ids []int64) (ordered, changed []model.Task, err error) {
	err = s.inTx(func(tx *Store) error {
		waiting, err := tx.queryTasks(`WHERE ` + awaitsPlacement)
		if err != nil {
			return err
		}
		byID := make(map[int64]model.Task, len(waiting))
		for _, t := range waiting {
			byID[t.ID] = t
		}
		ordered = make([]model.Task, 0, len(ids))
		var places []int64
		for _, id := range ids {
			if t, ok := byID[id]; ok {
				ordered = append(ordered, t)
				places = append(places, t.PlacementOrder)
			}
		}
		slices.Sort(places)
		for i := range ordered {
			t := &ordered[i]
			if t.PlacementOrder == places[i] {
				continue
			}
			t.PlacementOrder = places[i]
			if _, err := tx.db.Exec(`UPDATE tasks SET placement_order=? WHERE id=?`, places[i], t.ID); err != nil {
				return err
			}
			changed = append(changed, *t)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return ordered, changed, nil
}

// queuedJob is a queued orchestrate job as queueOrder sorts it.
type queuedJob struct {
	id, turn int64
	hasWork  bool
	// draft is the place of the first draft that waits in the job's app; it is not valid for a job
	// that does more than place drafts, or whose app has none waiting.
	draft sql.NullInt64
}

// queueOrder returns the queued jobs in the order they are claimed. Each job has a turn. The jobs that
// only place drafts share theirs: the one for the app of the user's top draft takes the first of
// those turns, and so on. Every other job (an approved document, feedback, somebody's
// instructions) keeps its own. The jobs that need something supports does not have are left out.
func queueOrder(db interface {
	Query(string, ...any) (*sql.Rows, error)
}, supports JobSupport) ([]queuedJob, error) {
	rows, err := db.Query(`SELECT j.id, `+jobTurn+`, `+hasWork+`,
		CASE WHEN `+onlyPlaces+` THEN (SELECT MIN(`+placementOrder+`) FROM tasks t WHERE t.app=j.app AND `+awaitsPlacement+`) END
		FROM orchestrate_jobs j WHERE j.status='queued' AND (? OR j.document_kind!=?) AND (? OR j.project_id IS NULL)
		AND (? OR (j.document_kind!=? AND NOT `+hasEdits+`)) ORDER BY `+jobTurn+` ASC`,
		placeTasksSummary, placeTasksSummary, supports.Documents, model.DocumentKindOther, supports.ProjectFeedback,
		supports.ReviewEdits, model.DocumentKindEdits)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var queue, placing []queuedJob
	for rows.Next() {
		var q queuedJob
		if err := rows.Scan(&q.id, &q.turn, &q.hasWork, &q.draft); err != nil {
			return nil, err
		}
		queue = append(queue, q)
		if q.draft.Valid {
			placing = append(placing, q)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortStableFunc(placing, func(a, b queuedJob) int { return cmp.Compare(a.draft.Int64, b.draft.Int64) })
	for i := range queue {
		if queue[i].draft.Valid {
			queue[i], placing = placing[0], placing[1:]
		}
	}
	return queue, nil
}

// takeTurn is called when the first job of queue is claimed. If it took the turn of another job, that
// one gets its turn in exchange. Otherwise the other job would stay ahead of the documents queued
// after it for as long as the user's top drafts belong to another app.
func takeTurn(db interface {
	Exec(string, ...any) (sql.Result, error)
}, queue []queuedJob) error {
	head := queue[0] // the job with the lowest turn
	for _, q := range queue {
		if q.turn < head.turn {
			head = q
		}
	}
	if head.id == queue[0].id {
		return nil
	}
	for id, turn := range map[int64]int64{queue[0].id: head.turn, head.id: queue[0].turn} {
		if _, err := db.Exec(`UPDATE orchestrate_jobs SET turn=? WHERE id=?`, turn, id); err != nil {
			return err
		}
	}
	return nil
}
