package store

import (
	"claudio/internal/model"
	"claudio/internal/reviewfile"
)

// heldForEdits returns the tasks that may not start yet because a review's edits are not written:
// those linked to the review, and, when its job only writes the file, those that carry out its
// plans. Either would start from the text before the edits. They are released when the job is
// done, or when the edits are deleted with their review.
func (s *Store) heldForEdits() ([]int64, error) {
	jobs, err := s.queryJobs(`WHERE j.status != 'done' AND j.review_id IS NOT NULL AND ` + hasEdits)
	if err != nil {
		return nil, err
	}
	var held []int64
	for _, j := range jobs {
		r, err := s.GetReview(*j.ReviewID)
		if err != nil {
			return nil, err
		}
		if r.TaskID != nil {
			held = append(held, *r.TaskID)
		}
		if j.DocumentKind != model.DocumentKindEdits {
			continue // its pass creates the tasks of the plans, after writing the file
		}
		approved, err := reviewfile.EditedText(r)
		if err != nil {
			return nil, err
		}
		_, plans := PlanDocuments(r.Path, approved)
		for _, plan := range plans {
			tasks, err := s.queryTasks(`WHERE t.app=? AND t.plan_path=? AND t.kind IN (?,?)`,
				j.App, plan, model.TaskKindExecute, model.TaskKindTask)
			if err != nil {
				return nil, err
			}
			for _, t := range tasks {
				held = append(held, t.ID)
			}
		}
	}
	return held, nil
}
