package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
	"claudio/internal/review"
)

// A project revision (model.ProjectRevision) is a proposal, stored with the document review that
// shows it to the user. The review's status is the proposal's status: open while it waits for the
// user, revising while a pass works on the feedback, decided once it was applied or discarded.
//
// The information task stays a draft that nothing can approve while the proposal is open or a pass
// works on its feedback (revisionReviewOf). When that pass fails the task is an ordinary draft
// again, so a broken pass never locks it for good.
const projectRevisionSchema = `
CREATE TABLE IF NOT EXISTS project_revisions (
	review_id    INTEGER PRIMARY KEY REFERENCES reviews(id) ON DELETE CASCADE,
	info_task_id INTEGER NOT NULL,
	proposal     TEXT NOT NULL, -- JSON model.ProjectRevision
	texts        TEXT NOT NULL, -- JSON map of task id to taskText, as the user was shown them
	job_id       INTEGER        -- the orchestrator pass that carries the user's feedback
);
CREATE INDEX IF NOT EXISTS project_revisions_info ON project_revisions(info_task_id);
CREATE INDEX IF NOT EXISTS project_revisions_job ON project_revisions(job_id);
`

// revisionReviewOf is the SQL for the review that a task, whose id is the expression id, waits for
// as the information task of a revision; NULL when it waits for none.
func revisionReviewOf(id string) string {
	return `(SELECT r.id FROM project_revisions pr JOIN reviews r ON r.id=pr.review_id
		LEFT JOIN orchestrate_jobs j ON j.id=pr.job_id
		WHERE pr.info_task_id=` + id + ` AND (r.status='open' OR (r.status='revising' AND j.status IN ('queued','running')))
		ORDER BY r.id DESC LIMIT 1)`
}

// RevisionPending says why a task with a RevisionReviewID cannot be approved.
func RevisionPending(t model.Task) string {
	return fmt.Sprintf("task %d waits for the decision on review #%d, which proposes changes to its project", t.ID, *t.RevisionReviewID)
}

// taskText is a task's text when a revision was proposed.
type taskText struct {
	Title  string `json:"title"`
	Prompt string `json:"prompt"`
}

type storedRevision struct {
	model.ProjectRevision
	texts map[int64]taskText
	jobID int64
}

// proposedRevision returns the revision a review shows, or nil for any other review.
func (s *Store) proposedRevision(reviewID int64) (*storedRevision, error) {
	var proposal, texts string
	var job sql.NullInt64
	err := s.db.QueryRow(`SELECT proposal, texts, job_id FROM project_revisions WHERE review_id=?`, reviewID).Scan(&proposal, &texts, &job)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := storedRevision{jobID: job.Int64}
	if err := json.Unmarshal([]byte(proposal), &out.ProjectRevision); err != nil {
		return nil, fmt.Errorf("revision of review %d: %w", reviewID, err)
	}
	if err := json.Unmarshal([]byte(texts), &out.texts); err != nil {
		return nil, fmt.Errorf("revision of review %d: texts: %w", reviewID, err)
	}
	return &out, nil
}

// IsRevisionReview reports whether a review shows a project revision.
func (s *Store) IsRevisionReview(id int64) (bool, error) {
	var is bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM project_revisions WHERE review_id=?)`, id).Scan(&is)
	return is, err
}

// revisionTargets are the existing tasks a revision changes: the ones it edits or cancels, and the
// ones whose dependencies it changes.
func revisionTargets(rev model.ProjectRevision) []int64 {
	var ids []int64
	add := func(id int64) {
		if id != 0 && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	for _, e := range rev.Edits {
		add(e.TaskID)
	}
	for _, c := range rev.Cancels {
		add(c.TaskID)
	}
	for _, e := range rev.AddEdges {
		add(e.ToID)
	}
	for _, e := range rev.RemoveEdges {
		add(e.ToID)
	}
	return ids
}

// revisionEdited reports whether the user changed the information task or a task the revision
// changes after the pass read them.
func (s *Store) revisionEdited(rev model.ProjectRevision, job model.OrchestrateJob) (bool, error) {
	ids := revisionTargets(rev)
	if rev.InfoTaskID != 0 {
		ids = append([]int64{rev.InfoTaskID}, ids...)
	}
	for _, id := range ids {
		if edited, err := s.editedDuring(id, job); err != nil || edited {
			return edited, err
		}
	}
	return false, nil
}

// checkNotInRevision refuses to replace a draft that waits for the decision on a revision, except
// in the pass that got the user's feedback on it.
func (s *Store) checkNotInRevision(taskID int64, job model.OrchestrateJob) error {
	t, err := s.GetTask(taskID)
	if errors.Is(err, ErrNotFound) {
		return nil // loadReplaced says so
	}
	if err != nil || t.RevisionReviewID == nil {
		return err
	}
	rev, err := s.proposedRevision(*t.RevisionReviewID)
	if err != nil || (job.ID != 0 && rev != nil && rev.jobID == job.ID) {
		return err
	}
	return fmt.Errorf("%w: replace_task_id: %s", ErrInvalidTask, RevisionPending(t))
}

// proposeRevision checks the pass's revision, stores it and publishes it as a document review. The
// project itself does not change; only the information task (when set) joins it when it had no
// project, which also keeps the project's deploy task waiting for the decision.
func (p *pass) proposeRevision(rev model.ProjectRevision, job model.OrchestrateJob) error {
	bad := func(format string, a ...any) error {
		return fmt.Errorf("%w: revision: "+format, append([]any{ErrInvalidTask}, a...)...)
	}
	if errs := rev.Check(); len(errs) > 0 {
		return fmt.Errorf("%w: %w", ErrInvalidTask, errors.Join(errs...))
	}
	var live *model.Review
	var err error
	if rev.InfoTaskID != 0 {
		live, err = p.s.liveRevisionReview(rev.InfoTaskID)
	} else if job.ID != 0 {
		live, err = p.s.liveRevisionReviewForJob(job.ID)
	}
	if err != nil {
		return err
	}
	if live != nil && live.Status == model.ReviewStatusOpen { // the user may be commenting on it
		p.res.Review = live
		return nil
	}

	proj, err := p.s.GetProject(rev.ProjectID)
	if errors.Is(err, ErrNotFound) {
		return bad("there is no project %d", rev.ProjectID)
	}
	if err != nil {
		return err
	}
	if proj.App != p.app {
		return bad("project %d belongs to %s, not %s", proj.ID, proj.App, p.app)
	}
	if rev.InfoTaskID == 0 && job.ID != 0 && job.ProjectID != rev.ProjectID {
		return bad("revision without info_task_id must belong to project %d, not %d", job.ProjectID, rev.ProjectID)
	}

	if rev.InfoTaskID != 0 || len(rev.NewTasks) > 0 {
		if run, err := p.s.isLoopRunProject(proj.ID); err != nil {
			return err
		} else if run {
			return bad("project %d is a loop run's: it takes no new tasks", proj.ID)
		}
	}

	var infoPtr *model.Task
	texts := map[int64]taskText{}
	if rev.InfoTaskID != 0 {
		info, err := p.s.GetTask(rev.InfoTaskID)
		if errors.Is(err, ErrNotFound) {
			return bad("there is no task %d", rev.InfoTaskID)
		}
		if err != nil {
			return err
		}
		switch {
		case info.App != p.app:
			return bad("information task %d belongs to %s, not %s", info.ID, info.App, p.app)
		case info.DisplayStatus != model.TaskStatusDraft:
			return bad("information task %d is %s, not a draft", info.ID, info.DisplayStatus)
		case info.Kind == model.TaskKindDeploy:
			return bad("information task %d is a deploy task", info.ID)
		case info.ProjectID != nil && *info.ProjectID != proj.ID:
			return bad("information task %d is in project %d, not %d", info.ID, *info.ProjectID, proj.ID)
		}
		infoPtr = &info
		texts[info.ID] = taskText{info.Title, info.Prompt}
	}
	if proj.Status == model.ProjectStatusDone {
		return bad("project %d is done: the project can no longer change", proj.ID)
	}
	if final, err := p.s.finalTask(proj.ID); err != nil {
		return err
	} else if final != nil && !canStillWait(*final) {
		return bad("the deploy task of project %d is %s: the project can no longer change", proj.ID, final.Status)
	}
	if infoPtr != nil {
		// Seen by the orchestrator: without this every pass would propose it again.
		if _, err := p.s.db.Exec(`UPDATE tasks SET project_id=?, orchestrator_needed=0, orchestrator_error='' WHERE id=?`, proj.ID, infoPtr.ID); err != nil {
			return err
		}
		if _, _, err := p.s.wireFinalTask(proj.ID, nil); err != nil {
			return err
		}
	}

	for _, id := range revisionTargets(rev) {
		t, err := p.s.GetTask(id)
		if errors.Is(err, ErrNotFound) {
			return bad("there is no task %d", id)
		}
		if err != nil {
			return err
		}
		texts[id] = taskText{t.Title, t.Prompt}
	}
	content, err := p.s.previewRevision(proj, infoPtr, rev, texts)
	if err != nil {
		return err
	}

	req := model.CreateReviewRequest{App: p.app, Title: revisionTitle(proj), Summary: strings.TrimSpace(rev.Summary), Content: content}
	if infoPtr != nil {
		req.TaskID = &infoPtr.ID
	}
	if live != nil {
		old, err := p.s.GetReview(live.ID)
		if err != nil {
			return err
		}
		req.PreviousReviewID = &old.ID
		req.ChangeSummary = "Proposed again after your feedback."
		req.DiffSummary = review.Summarize(old.Content, content).String()
	}
	r, _, err := p.s.createReview(req)
	if errors.Is(err, ErrInvalidReview) {
		return bad("%v", err)
	}
	if err != nil {
		return err
	}
	proposal, err := json.Marshal(rev)
	if err != nil {
		return err
	}
	shown, err := json.Marshal(texts)
	if err != nil {
		return err
	}
	if _, err := p.s.db.Exec(`INSERT INTO project_revisions(review_id, info_task_id, proposal, texts) VALUES(?,?,?,?)`,
		r.ID, rev.InfoTaskID, string(proposal), string(shown)); err != nil {
		return err
	}
	r.Content = ""
	p.res.Review, p.res.ReviewCreated = &r, true
	return nil
}

func revisionTitle(p model.Project) string {
	title := []rune("Changes to " + p.Title)
	return string(title[:min(len(title), model.MaxReviewTitle)])
}

// liveRevisionReview returns the newest open or revising review of a revision that the task's
// information led to, or nil.
func (s *Store) liveRevisionReview(infoTaskID int64) (*model.Review, error) {
	rs, err := s.queryReviews(`WHERE r.id IN (SELECT review_id FROM project_revisions WHERE info_task_id=?)
		AND r.status IN ('open','revising') ORDER BY r.id DESC LIMIT 1`, infoTaskID)
	if err != nil || len(rs) == 0 {
		return nil, err
	}
	return &rs[0], nil
}

// liveRevisionReviewForJob returns the revising review whose feedback jobID carries, or nil.
func (s *Store) liveRevisionReviewForJob(jobID int64) (*model.Review, error) {
	rs, err := s.queryReviews(`WHERE r.id IN (SELECT review_id FROM project_revisions WHERE job_id=?)
		AND r.status='revising' ORDER BY r.id DESC LIMIT 1`, jobID)
	if err != nil || len(rs) == 0 {
		return nil, err
	}
	return &rs[0], nil
}

// previewRevision applies the revision, writes the document that shows what it did, and undoes it.
// Validating with the code that will apply it means that what the user approves can be applied,
// cycles and deploy wiring included. It must run inside inTx.
func (s *Store) previewRevision(proj model.Project, info *model.Task, rev model.ProjectRevision, texts map[int64]taskText) (string, error) {
	if _, err := s.db.Exec(`SAVEPOINT revision_preview`); err != nil {
		return "", err
	}
	run, err := s.applyRevision(rev, texts, "", true)
	if err != nil {
		return "", err // the caller's transaction rolls back
	}
	if len(run.skipped) > 0 {
		return "", fmt.Errorf("%w: revision: %s", ErrInvalidTask, strings.Join(run.skipped, "; "))
	}
	content, err := s.revisionDocument(proj, info, rev, texts, run)
	if err != nil {
		return "", err
	}
	if _, err := s.db.Exec(`ROLLBACK TO revision_preview; RELEASE revision_preview`); err != nil {
		return "", err
	}
	return content, nil
}

// revisionRun is one application of a revision.
type revisionRun struct {
	tasks          []model.Task
	added, removed []model.Dependency
	skipped        []string
	applied        int
}

func (r *revisionRun) skip(format string, a ...any) {
	r.skipped = append(r.skipped, fmt.Sprintf(format, a...))
}

// applyRevision makes the changes that are still possible and lists the others in skipped. A task
// that started, that the user has open, or whose text is not the one in texts any more is left
// alone. The information task is cancelled as absorbed, unless nothing was applied or the user
// changed it too. Its images go to every task that is added or edited. In a preview a task on hold counts as the draft or queued task it is. It must
// run inside inTx.
func (s *Store) applyRevision(rev model.ProjectRevision, texts map[int64]taskText, because string, preview bool) (*revisionRun, error) {
	run := &revisionRun{}
	proj, err := s.GetProject(rev.ProjectID)
	if errors.Is(err, ErrNotFound) {
		run.skip("Nothing was changed: the project was deleted")
		return run, nil
	}
	if err != nil {
		return nil, err
	}
	p := newPass(s, proj.App)
	// Read first: the tasks added below would count in the project's loop run.
	loopRun, err := s.revisionLoopRun(rev)
	if err != nil {
		return nil, err
	}
	// Cycles that edges drawn by hand already close through the deploy task are not the revision's.
	_, oldCycles, err := s.wireFinalTask(proj.ID, nil)
	if err != nil {
		return nil, err
	}
	before, err := s.appEdges(proj.App)
	if err != nil {
		return nil, err
	}

	// All read first: an edit below changes the text that this compares.
	blocked := map[int64]string{}
	for _, id := range revisionTargets(rev) {
		if blocked[id], err = s.revisionBlocked(id, proj.ID, texts[id], preview); err != nil {
			return nil, err
		}
	}

	for _, e := range rev.RemoveEdges {
		kind := e.FromKind
		if kind == "" {
			kind = model.DepKindTask
		}
		if why := blocked[e.ToID]; why != "" {
			run.skip("Task #%d still waits for %s #%d: task #%d %s", e.ToID, kind, e.FromID, e.ToID, why)
			continue
		}
		res, err := s.db.Exec(`DELETE FROM task_dependencies WHERE task_id=? AND dep_kind=? AND dep_id=?`, e.ToID, kind, e.FromID)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			run.applied++
		} else if preview {
			run.skip("remove_edges: task #%d does not wait for %s #%d", e.ToID, kind, e.FromID)
		}
	}
	for _, e := range rev.Edits {
		if why := blocked[e.TaskID]; why != "" {
			run.skip("Task #%d was not rewritten: it %s", e.TaskID, why)
			continue
		}
		var req model.UpdateTaskRequest
		if title := strings.TrimSpace(e.Title); title != "" && title != texts[e.TaskID].Title {
			req.Title = &title
		}
		if prompt := strings.TrimSpace(e.Prompt); prompt != "" && prompt != texts[e.TaskID].Prompt {
			req.Prompt = &prompt
		}
		if req.Title == nil && req.Prompt == nil {
			run.skip("The edit of task #%d changes nothing", e.TaskID)
			continue
		}
		// The user approved this text, so a pass that read the old one must not overwrite it.
		if _, err := s.db.Exec(`UPDATE tasks SET edited_at=? WHERE id=?`, s.Now().UnixMilli(), e.TaskID); err != nil {
			return nil, err
		}
		if _, err := s.updateTask(e.TaskID, req); err != nil {
			return nil, err
		}
		if err := s.copyTaskImages(rev.InfoTaskID, e.TaskID); err != nil {
			return nil, err
		}
		run.applied++
	}
	for _, c := range rev.Cancels {
		if why := blocked[c.TaskID]; why != "" {
			run.skip("Task #%d was not cancelled: it %s", c.TaskID, why)
			continue
		}
		if err := s.cancelAndRelease(c.TaskID, because+c.Reason); err != nil {
			return nil, err
		}
		run.applied++
	}
	if err := p.addRevisionTasks(rev, loopRun, run); err != nil {
		return nil, err
	}
	for _, c := range rev.Cancels { // a cancel that comes with new tasks replaces the old one
		if blocked[c.TaskID] == "" {
			if err := s.repointLoopTask(c.TaskID, p.res.Tasks); err != nil {
				return nil, err
			}
		}
	}
	for _, e := range rev.AddEdges {
		if why := blocked[e.ToID]; e.ToID != 0 && why != "" {
			run.skip("Task #%d does not wait for anything new: it %s", e.ToID, why)
			continue
		}
		if p.lostEnd(e) {
			continue // its new task was skipped, which is reported already
		}
		if err := p.addSuggestedEdge(e); err != nil {
			return nil, err
		}
	}
	for _, t := range rev.NewTasks {
		if p.taskIDs[t.ClientID] == 0 {
			continue
		}
		if err := p.addPlanEdge(model.SuggestedTask{ClientID: t.ClientID, PlanClientID: t.PlanClientID}); err != nil {
			return nil, err
		}
	}
	run.applied += len(p.res.Dependencies)

	if err := s.absorbInfoTask(rev, texts, because, run, preview); err != nil {
		return nil, err
	}
	if len(p.res.Tasks) > 0 {
		final, err := s.ensureFinalTask(proj.ID, loopRun)
		if err != nil {
			return nil, err
		}
		if final != nil {
			p.res.Tasks = append(p.res.Tasks, *final)
		}
	}
	_, cyclic, err := s.wireFinalTask(proj.ID, p.reasons)
	if err != nil {
		return nil, err
	}
	for _, c := range cyclic {
		if !slices.ContainsFunc(oldCycles, func(o model.SkippedEdge) bool { return o.FromID == c.FromID }) {
			p.res.SkippedEdges = append(p.res.SkippedEdges, c)
		}
	}
	for _, e := range p.res.SkippedEdges {
		run.skip("Task #%d does not wait for %s #%d: %s", e.ToID, e.FromKind, e.FromID, e.Why)
	}

	after, err := s.appEdges(proj.App)
	if err != nil {
		return nil, err
	}
	run.added, run.removed = edgesNotIn(after, before), edgesNotIn(before, after)
	if preview {
		for _, e := range rev.RemoveEdges { // wiring the deploy task put it back
			if slices.ContainsFunc(run.added, func(d model.Dependency) bool {
				return d.TaskID == e.ToID && d.DepID == e.FromID && d.DepKind == cmpOr(e.FromKind, model.DepKindTask)
			}) {
				run.skip("remove_edges: the project's deploy task #%d waits for all its other tasks, #%d included", e.ToID, e.FromID)
			}
		}
	}
	if err := p.reloadTasks(); err != nil {
		return nil, err
	}
	run.tasks = p.res.Tasks
	return run, nil
}

// revisionBlocked says why a task may not be changed by a revision, or "".
func (s *Store) revisionBlocked(id, projectID int64, shown taskText, preview bool) (string, error) {
	t, err := s.GetTask(id)
	if errors.Is(err, ErrNotFound) {
		return "was deleted", nil
	}
	if err != nil {
		return "", err
	}
	switch {
	case !sameProject(t.ProjectID, &projectID):
		return fmt.Sprintf("is not in project %d", projectID), nil
	case t.Status == model.TaskStatusCancelled:
		return "is cancelled", nil
	case !canStillWait(t):
		return fmt.Sprintf("has started (%s)", t.Status), nil
	case preview:
		return "", nil
	case t.Status == model.TaskStatusOnHold:
		return "is open for editing", nil
	case t.Title != shown.Title || t.Prompt != shown.Prompt:
		return "was edited after this was proposed", nil
	}
	return "", nil
}

// cancelAndRelease cancels a task that a revision made unnecessary. Its dependents stop waiting for
// it: left alone they would wait for a cancelled task forever. The caller re-wires the project.
func (s *Store) cancelAndRelease(id int64, why string) error {
	if _, err := s.db.Exec(`DELETE FROM task_dependencies WHERE dep_kind='task' AND dep_id=?`, id); err != nil {
		return err
	}
	_, err := s.fire(id, lifecycle.Cancel, FireOpts{Actor: lifecycle.ActorUser, NoWire: true, Args: lifecycle.Args{Error: why}})
	return err
}

// addRevisionTasks creates the revision's new tasks in its project.
func (p *pass) addRevisionTasks(rev model.ProjectRevision, loopRun int64, run *revisionRun) error {
	for _, t := range rev.NewTasks {
		title := strings.TrimSpace(t.Title)
		final, err := p.s.finalTask(rev.ProjectID)
		if err != nil {
			return err
		}
		if final != nil && !canStillWait(*final) {
			run.skip("The new task %q was not added: the project's deploy task #%d has started", title, final.ID)
			continue
		}
		if final != nil && t.Kind == model.TaskKindDeploy {
			run.skip("The new task %q was not added: the project already has the deploy task #%d", title, final.ID)
			continue
		}
		created, err := p.s.insertTask(model.CreateTaskRequest{App: p.app, ProjectID: &rev.ProjectID,
			Title: title, Prompt: t.Prompt, Kind: t.Kind, PlanPath: t.PlanPath,
			LoopRunID: loopRun, LoopPart: model.LoopPartFollowUp}, false)
		if err != nil {
			return fmt.Errorf("new task %q: %w", t.ClientID, err)
		}
		if err := p.s.copyTaskImages(rev.InfoTaskID, created.ID); err != nil {
			return err
		}
		p.taskIDs[t.ClientID] = created.ID
		p.reasons[created.ID] = "Added by a project revision: " + strings.TrimSpace(t.Reason)
		p.res.Tasks = append(p.res.Tasks, created)
		run.applied++
	}
	return nil
}

// lostEnd reports whether an end of the edge is a new task that was not added.
func (p *pass) lostEnd(e model.SuggestedEdge) bool {
	return (e.FromClientID != "" && p.taskIDs[e.FromClientID] == 0) || (e.ToClientID != "" && p.taskIDs[e.ToClientID] == 0)
}

// absorbInfoTask cancels the information task, whose news is now in the project's tasks.
func (s *Store) absorbInfoTask(rev model.ProjectRevision, texts map[int64]taskText, because string, run *revisionRun, preview bool) error {
	if rev.InfoTaskID == 0 {
		return nil
	}
	info, err := s.GetTask(rev.InfoTaskID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil || info.DisplayStatus != model.TaskStatusDraft { // the user cancelled it
		return err
	}
	switch {
	case run.applied == 0:
		run.skip("The information task #%d stays a draft: nothing was applied", info.ID)
		return nil
	case !preview && info.Status == model.TaskStatusOnHold:
		run.skip("The information task #%d stays a draft: it is open for editing", info.ID)
		return nil
	case info.Prompt != texts[info.ID].Prompt: // a pass may retitle it, which is no news
		run.skip("The information task #%d stays a draft: it was edited after this was proposed", info.ID)
		return nil
	}
	return s.cancelAndRelease(info.ID, because+"its information was absorbed")
}

// appEdges returns the edges into an app's tasks, by id.
func (s *Store) appEdges(app string) (map[int64]model.Dependency, error) {
	rows, err := s.db.Query(`SELECT d.id, d.task_id, d.dep_kind, d.dep_id, d.source, d.reason, d.created_at
		FROM task_dependencies d JOIN tasks t ON t.id=d.task_id WHERE t.app=?`, app)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]model.Dependency{}
	for rows.Next() {
		var d model.Dependency
		var created sql.NullInt64
		if err := rows.Scan(&d.ID, &d.TaskID, &d.DepKind, &d.DepID, &d.Source, &d.Reason, &created); err != nil {
			return nil, err
		}
		if at := millis(created); at != nil {
			d.CreatedAt = *at
		}
		out[d.ID] = d
	}
	return out, rows.Err()
}

// edgesNotIn returns the edges of a that b lacks, oldest first.
func edgesNotIn(a, b map[int64]model.Dependency) []model.Dependency {
	var out []model.Dependency
	for id, d := range a {
		if _, ok := b[id]; !ok {
			out = append(out, d)
		}
	}
	slices.SortFunc(out, func(x, y model.Dependency) int { return int(x.ID - y.ID) })
	return out
}

// decideRevision does what the user decided about the revision of review r. note is the user's
// feedback as an agent reads it. It must run inside inTx.
func (s *Store) decideRevision(r model.Review, rev storedRevision, decision, note string) (*model.RevisionOutcome, error) {
	if decision == model.ReviewDecisionChangesRequested {
		id, err := s.queueRevisionFeedback(r, rev.ProjectRevision, note)
		return &model.RevisionOutcome{JobID: id}, err
	}
	out := &model.RevisionOutcome{}
	if decision != model.ReviewDecisionRejected {
		run, err := s.applyRevision(rev.ProjectRevision, rev.texts, fmt.Sprintf("Project revision, review #%d: ", r.ID), false)
		if err != nil {
			return nil, err
		}
		out.Tasks, out.Dependencies, out.RemovedDependencies, out.Skipped = run.tasks, run.added, run.removed, run.skipped
		if len(run.skipped) > 0 {
			// At the end, so the blocks the user's comments point at keep their numbers.
			if _, err := s.db.Exec(`UPDATE reviews SET content=content||? WHERE id=?`, skippedSection(run.skipped), r.ID); err != nil {
				return nil, err
			}
		}
	}
	return out, s.unlinkInfoTask(rev.InfoTaskID)
}

// unlinkInfoTask clears the "pending" that publishing the review gave the information task: the
// decision was about the project, not about the task.
func (s *Store) unlinkInfoTask(id int64) error {
	if id == 0 {
		return nil
	}
	_, err := s.db.Exec(`UPDATE tasks SET approval_status='' WHERE id=? AND approval_status=?`, id, model.TaskApprovalPending)
	return err
}

// queueRevisionFeedback queues the pass that proposes the revision again. The job names no document
// and no review: a runner takes those for something approved that it must implement. Everything the
// pass needs is in the summary, which every runner puts in the prompt. For a whole-project feedback
// revision (InfoTaskID == 0), project_id is set on the job so the runner sends project context and
// allows a revision without info_task_id.
func (s *Store) queueRevisionFeedback(r model.Review, rev model.ProjectRevision, note string) (int64, error) {
	previous, err := json.Marshal(map[string]any{"revision": rev})
	if err != nil {
		return 0, err
	}
	var summary string
	var projectID any
	if rev.InfoTaskID != 0 {
		summary = fmt.Sprintf(`The user asked for changes to the revision of project %d that you proposed in review #%d (%s). Nothing of it was applied. Propose a new revision that follows the feedback, for the same project_id %d and info_task_id %d; task %d holds the information it came from.

The user's feedback:
%s

The proposal it is about:
%s`, rev.ProjectID, r.ID, r.Title, rev.ProjectID, rev.InfoTaskID, rev.InfoTaskID, strings.TrimSpace(note), previous)
	} else {
		projectID = rev.ProjectID
		summary = fmt.Sprintf(`The user asked for changes to the revision of project %d that you proposed in review #%d (%s). Nothing of it was applied. Propose a new revision that follows the feedback, for the same project_id %d (without info_task_id).

The user's feedback:
%s

The proposal it is about:
%s`, rev.ProjectID, r.ID, r.Title, rev.ProjectID, strings.TrimSpace(note), previous)
	}
	loopRun, err := s.revisionLoopRun(rev)
	if err != nil {
		return 0, err
	}
	res, err := s.db.Exec(`INSERT INTO orchestrate_jobs(app, summary, status, created_at, project_id, loop_run_id) VALUES(?,?,'queued',?,?,?)`,
		r.App, summary, s.Now().UnixMilli(), projectID, nullID(loopRun))
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	_, err = s.db.Exec(`UPDATE project_revisions SET job_id=? WHERE review_id=?`, id, r.ID)
	return id, err
}

// closeRevised ends the review whose feedback the finished job carried, when the pass proposed no
// new version of it: the user's changes_requested stands and the information task is an ordinary
// draft. It returns the review, or nil when there was none to close.
func (s *Store) closeRevised(jobID int64) (*model.Review, error) {
	if jobID == 0 {
		return nil, nil
	}
	rs, err := s.queryReviews(`WHERE r.status='revising' AND r.id IN (SELECT review_id FROM project_revisions WHERE job_id=?)`, jobID)
	if err != nil || len(rs) == 0 {
		return nil, err
	}
	r := rs[0]
	r.Status = model.ReviewStatusDecided
	if _, err := s.db.Exec(`UPDATE reviews SET status=? WHERE id=?`, r.Status, r.ID); err != nil {
		return nil, err
	}
	if r.TaskID == nil {
		return &r, nil
	}
	return &r, s.unlinkInfoTask(*r.TaskID)
}
