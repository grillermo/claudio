package store

import (
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"

	"claudio/internal/model"
	"claudio/internal/review"
	"claudio/internal/reviewfile"
)

const plansDir = "docs/superpowers/plans/"

// PlanDocuments reports whether an approved document is to be implemented: a written plan
// (docs/superpowers/plans/*.md) or an index, any other document that links to such plans. It
// returns the document's path relative to the repo root and the paths of its plans, in the
// order the document gives; both are empty for any other document.
//
// A README.md or index.md among the plans is an index. What a plan links to does not count:
// plans link to their siblings.
func PlanDocuments(docPath, content string) (doc string, plans []string) {
	docPath = strings.TrimSpace(docPath)
	if docPath == "" {
		return "", nil
	}
	docPath = outsideWorktree(path.Clean(docPath))
	if p, ok := planPath(docPath); ok {
		return p, []string{p}
	}
	for _, link := range review.Links(content) {
		u, err := url.Parse(link)
		if err != nil || u.Scheme != "" || u.Host != "" || u.Path == "" {
			continue
		}
		target := path.Join(path.Dir(docPath), u.Path)
		if strings.HasPrefix(strings.TrimPrefix(u.Path, "/"), plansDir) { // written from the repo root
			target = strings.TrimPrefix(u.Path, "/")
		}
		if p, ok := planPath(target); ok && !slices.Contains(plans, p) {
			plans = append(plans, p)
		}
	}
	if len(plans) == 0 {
		return "", nil
	}
	return docPath, plans
}

// planPath reports whether p is a written plan. An absolute path is returned from
// docs/superpowers/plans/ on; a relative one keeps the folder it may start with (bot/docs/...).
func planPath(p string) (string, bool) {
	i := strings.LastIndex("/"+p, "/"+plansDir)
	if i < 0 {
		return "", false
	}
	tail := p[i:]
	if ok, _ := path.Match(plansDir+"*.md", tail); !ok {
		return "", false
	}
	switch strings.ToLower(path.Base(tail)) {
	case "readme.md", "index.md":
		return "", false
	}
	if path.IsAbs(p) || strings.HasPrefix(p, "../") {
		return tail, true
	}
	return p, true
}

// outsideWorktree makes a path inside a task's worktree, which is deleted after the merge,
// relative to the repo root. Any other path is returned as it is.
func outsideWorktree(p string) string {
	const dir = "/.worktrees/"
	i := strings.LastIndex("/"+p, dir)
	if i < 0 {
		return p
	}
	if _, rest, ok := strings.Cut(("/" + p)[i+len(dir):], "/"); ok {
		return rest
	}
	return p
}

// queuePlanReview queues the orchestrator pass that creates the tasks implementing the approved
// plans, once per review. When every plan already has a live task it queues nothing, or, if the
// user edited the text, a pass that only writes the edits to the file. The approval note, if any,
// is guidance for the work and travels in the job's summary.
func (s *Store) queuePlanReview(r model.Review, docPath string, plans []string, note string) error {
	var todo []string
	for _, p := range plans {
		done, err := s.planImplemented(r, p)
		if err != nil {
			return err
		}
		if !done {
			todo = append(todo, p)
		}
	}
	if len(todo) == 0 {
		if len(reviewfile.Edits(r)) == 0 {
			return nil
		}
		file := reviewfile.DocumentPath(r) // the file to write, also when published from a subfolder
		return s.queueReviewJob(r, model.DocumentKindEdits, file,
			fmt.Sprintf("Plan review #%d (%s) approved with edits: write them to %s. Its tasks already exist", r.ID, r.Title, file))
	}
	summary := fmt.Sprintf("Plan review #%d (%s) approved: implement %s", r.ID, r.Title, strings.Join(todo, ", "))
	if note = strings.TrimSpace(note); note != "" {
		summary += ". The user's approval note, guidance for the implementation:\n" + note
	}
	return s.queueReviewJob(r, model.DocumentKindPlan, docPath, summary)
}

// planImplemented reports whether a task of the review's app that is not cancelled carries out
// the plan, by its plan_path. The review's own task wrote the plan, so it does not count. Tasks
// that only name the plan in their prompt may be anything (a merge fix, a revision): the
// orchestrator, which reads the prompts, decides about those.
func (s *Store) planImplemented(r model.Review, plan string) (bool, error) {
	var own int64
	if r.TaskID != nil {
		own = *r.TaskID
	}
	var found bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE app=? AND plan_path=? AND kind IN (?,?) AND status!=? AND id!=?)`,
		r.App, plan, model.TaskKindExecute, model.TaskKindTask, model.TaskStatusCancelled, own).Scan(&found)
	return found, err
}
