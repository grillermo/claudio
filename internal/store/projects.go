package store

import (
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"claudio/internal/lifecycle"
	"claudio/internal/model"
)

// ErrInvalidProject is returned when a project's fields fail validation.
var ErrInvalidProject = errors.New("invalid project")

// projects.status is what the project shows while it has no live tasks. With tasks, the
// status is derived from them on every read, so no task change has to update it.
const projectSchema = `
CREATE TABLE IF NOT EXISTS projects (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	app TEXT NOT NULL,
	title TEXT NOT NULL,
	spec_path TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'draft',
	linked_project_id INTEGER,
	approved INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS projects_app ON projects(app);
`

// CreateProject starts an empty project in an app, optionally as a follow-up to another
// project of the same app.
func (s *Store) CreateProject(req model.CreateProjectRequest) (model.Project, error) {
	req.App = strings.TrimSpace(req.App)
	req.Title = strings.TrimSpace(req.Title)
	req.SpecPath = strings.TrimSpace(req.SpecPath)
	if req.App == "" || req.Title == "" {
		return model.Project{}, fmt.Errorf("%w: app and title required", ErrInvalidProject)
	}
	if req.LinkedProjectID != nil {
		if err := s.checkProjectInApp(*req.LinkedProjectID, req.App); err != nil {
			return model.Project{}, fmt.Errorf("%w: linked_project_id: %v", ErrInvalidProject, err)
		}
	}
	res, err := s.db.Exec(`INSERT INTO projects(app, title, spec_path, status, linked_project_id, created_at) VALUES(?,?,?,?,?,?)`,
		req.App, req.Title, req.SpecPath, model.ProjectStatusDraft, req.LinkedProjectID, s.Now().UnixMilli())
	if err != nil {
		return model.Project{}, err
	}
	id, _ := res.LastInsertId()
	return s.GetProject(id)
}

// GetProject returns one project, or ErrNotFound.
func (s *Store) GetProject(id int64) (model.Project, error) {
	ps, err := s.queryProjects(`WHERE p.id=?`, id)
	if err != nil {
		return model.Project{}, err
	}
	if len(ps) == 0 {
		return model.Project{}, ErrNotFound
	}
	return ps[0], nil
}

// ListProjects returns an app's projects, oldest first.
func (s *Store) ListProjects(app string) ([]model.Project, error) {
	return s.queryProjects(`WHERE p.app=?`, app)
}

// ListAllProjects returns every project across all apps, newest first (id DESC), with each
// project's derived status and approved flag.
func (s *Store) ListAllProjects() ([]model.Project, error) {
	return s.queryProjectsOrdered("", "p.id DESC")
}

// UpdateProject changes the fields set in req.
func (s *Store) UpdateProject(id int64, req model.UpdateProjectRequest) (model.Project, error) {
	if _, err := s.GetProject(id); err != nil {
		return model.Project{}, err
	}
	var sets []string
	var args []any
	set := func(column, value string) {
		sets = append(sets, column+"=?")
		args = append(args, value)
	}
	if req.Title != nil {
		title := strings.TrimSpace(*req.Title)
		if title == "" {
			return model.Project{}, fmt.Errorf("%w: title required", ErrInvalidProject)
		}
		set("title", title)
	}
	if req.SpecPath != nil {
		set("spec_path", strings.TrimSpace(*req.SpecPath))
	}
	if req.Status != nil {
		switch *req.Status {
		case model.ProjectStatusDraft, model.ProjectStatusActive, model.ProjectStatusDone:
		default:
			return model.Project{}, fmt.Errorf("%w: status must be draft, active or done, got %q", ErrInvalidProject, *req.Status)
		}
		set("status", *req.Status)
	}
	if len(sets) > 0 {
		if _, err := s.db.Exec(`UPDATE projects SET `+strings.Join(sets, ", ")+` WHERE id=?`, append(args, id)...); err != nil {
			return model.Project{}, err
		}
	}
	return s.GetProject(id)
}

// ApproveProject approves every draft task of a project at once, as approving each one on
// the graph would (draft -> queued), and returns the tasks it queued. The project stays
// approved: tasks placed in it later start queued (see insertTask and settleDrafts).
func (s *Store) ApproveProject(id int64) (model.ApproveProjectResult, error) {
	return s.ApproveProjectTasks(id, nil)
}

// ApproveProjectTasks is ApproveProject for a client that names the drafts it had on screen in
// only (nil means every draft). A draft it does not name is left alone and counted in Left, and
// the project's own approval is then left as it was: setting it would queue the unseen drafts later.
func (s *Store) ApproveProjectTasks(id int64, only []int64) (model.ApproveProjectResult, error) {
	var out model.ApproveProjectResult
	err := s.inTx(func(tx *Store) error {
		if _, err := tx.GetProject(id); err != nil {
			return err
		}
		drafts, err := tx.queryTasks(`WHERE t.project_id=? AND (t.status='draft' OR (t.status='on_hold' AND t.prev_status='draft'))
			ORDER BY t.id ASC`, id)
		if err != nil {
			return err
		}
		// A draft whose news a proposed revision may absorb waits for that decision.
		drafts = slices.DeleteFunc(drafts, func(d model.Task) bool { return d.RevisionReviewID != nil })
		if only != nil {
			seen := drafts[:0]
			for _, d := range drafts {
				if slices.Contains(only, d.ID) {
					seen = append(seen, d)
				} else {
					out.Left++
				}
			}
			drafts = seen
		}
		if out.Left == 0 {
			if _, err := tx.db.Exec(`UPDATE projects SET approved=1 WHERE id=?`, id); err != nil {
				return err
			}
		}
		out.Tasks = []model.Task{}
		for _, d := range drafts {
			// A held draft is not queued while the user edits it; its release queues it.
			if d.Status == model.TaskStatusOnHold {
				if _, err := tx.db.Exec(`UPDATE tasks SET prev_status='queued', revision=revision+1 WHERE id=?`, d.ID); err != nil {
					return err
				}
				continue
			}
			t, err := tx.fire(d.ID, lifecycle.Approve, FireOpts{Actor: lifecycle.ActorUser})
			if err != nil {
				return err
			}
			out.Tasks = append(out.Tasks, t)
		}
		out.Project, err = tx.GetProject(id)
		return err
	})
	return out, err
}

// DeleteProject removes a project and returns it. Its tasks and follow-up projects stay,
// no longer pointing at it.
func (s *Store) DeleteProject(id int64) (model.Project, error) {
	p, err := s.GetProject(id)
	if err != nil {
		return model.Project{}, err
	}
	tx, err := s.begin()
	if err != nil {
		return model.Project{}, err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`UPDATE tasks SET project_id=NULL WHERE project_id=?`,
		`UPDATE questions SET project_id=NULL WHERE project_id=?`,
		`UPDATE projects SET linked_project_id=NULL WHERE linked_project_id=?`,
		`DELETE FROM projects WHERE id=?`,
	} {
		if _, err := tx.Exec(q, id); err != nil {
			return model.Project{}, err
		}
	}
	return p, tx.Commit()
}

// projectApproved reports whether the user approved a project.
func (s *Store) projectApproved(id int64) (bool, error) {
	var approved bool
	err := s.db.QueryRow(`SELECT approved FROM projects WHERE id=?`, id).Scan(&approved)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return approved, err
}

// checkProjectInApp fails unless the project exists and belongs to app.
func (s *Store) checkProjectInApp(id int64, app string) error {
	p, err := s.GetProject(id)
	if errors.Is(err, ErrNotFound) {
		return fmt.Errorf("no project %d", id)
	}
	if err != nil {
		return err
	}
	if p.App != app {
		return fmt.Errorf("project %d belongs to %s, not %s", id, p.App, app)
	}
	return nil
}

// projectTaskCounts counts a project's live (not cancelled) tasks.
type projectTaskCounts struct {
	live, draft int
	work        int // everything but the final deploy task
	workDone    int
	deployDone  int
}

// projectStatus derives a project's status from its live tasks; ok is false when it has none.
// Done means its final task can run or has run: all other work is merged. A project without
// a final task is done when all its tasks are.
func projectStatus(n projectTaskCounts) (status string, ok bool) {
	switch {
	case n.live == 0:
		return "", false
	case n.deployDone > 0:
		return model.ProjectStatusDone, true
	case n.draft == n.live:
		return model.ProjectStatusDraft, true
	case n.workDone == n.work:
		return model.ProjectStatusDone, true
	}
	return model.ProjectStatusActive, true
}

func (s *Store) queryProjects(where string, args ...any) ([]model.Project, error) {
	return s.queryProjectsOrdered(where, "p.id ASC", args...)
}

func (s *Store) queryProjectsOrdered(where, order string, args ...any) ([]model.Project, error) {
	rows, err := s.db.Query(`SELECT p.id, p.app, p.title, p.spec_path, p.status, p.linked_project_id, p.approved, p.created_at,
		COUNT(t.id),
		COUNT(CASE WHEN t.status='draft' OR (t.status='on_hold' AND t.prev_status='draft') THEN 1 END),
		COUNT(CASE WHEN t.kind!='deploy' THEN 1 END),
		COUNT(CASE WHEN t.kind!='deploy' AND t.status='done' THEN 1 END),
		COUNT(CASE WHEN t.kind='deploy' AND t.status='done' THEN 1 END),
		(SELECT lr.loop_id FROM loop_runs lr JOIN tasks lt ON lt.id=lr.task_id WHERE lt.project_id=p.id LIMIT 1)
		FROM projects p LEFT JOIN tasks t ON t.project_id=p.id AND t.status!='cancelled'
		`+where+` GROUP BY p.id ORDER BY `+order, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Project{}
	for rows.Next() {
		var p model.Project
		var linked, loopID sql.NullInt64
		var created int64
		var n projectTaskCounts
		if err := rows.Scan(&p.ID, &p.App, &p.Title, &p.SpecPath, &p.Status, &linked, &p.Approved, &created,
			&n.live, &n.draft, &n.work, &n.workDone, &n.deployDone, &loopID); err != nil {
			return nil, err
		}
		if linked.Valid {
			p.LinkedProjectID = &linked.Int64
		}
		p.LoopID = nullPtr(loopID)
		p.CreatedAt = time.UnixMilli(created)
		if status, ok := projectStatus(n); ok {
			p.Status = status
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// finalTask returns a project's final (deploy) task, or nil when it has none that is live.
// The oldest live deploy task wins, since a project may not have a second one.
func (s *Store) finalTask(projectID int64) (*model.Task, error) {
	ts, err := s.queryTasks(`WHERE t.project_id=? AND t.kind='deploy' AND t.status!='cancelled' ORDER BY t.id ASC LIMIT 1`, projectID)
	if err != nil || len(ts) == 0 {
		return nil, err
	}
	return &ts[0], nil
}

const finalTaskTitle = "Integrate, deploy and notify"

// finalTaskPrompt is the prompt of a final task the orchestrator left out.
func finalTaskPrompt(p model.Project) string {
	spec := ""
	if p.SpecPath != "" {
		spec = " Its spec is " + p.SpecPath + "."
	}
	return fmt.Sprintf(`Final task of the project %q in the app %s.%s Every other task of the project is merged into main, and this branch starts from it.

1. Run the app's tests and checks. Fix trivial integration breaks and commit them; for anything bigger, use ask_question.
2. Deploy the app the way it ships: read its README, CLAUDE.md and scripts (for example the deploy-ios skill or ./deploy for an iOS app, ./activate and ./serve for a server, git-sync for the macmini). Start or restart its servers and check that they answer.
3. Send one notification with ~/.local/bin/claudio notify (never ntfy) that says what is new and how to try it: ~/.local/bin/claudio notify --title "<app name>" --link "<install page or URL to open>" --label "<Install or Open>" "<what is new and how to try it>". Leave out both --link and --label when there is nothing to open. If the deploy or a check failed, add --failed so it is pushed at once. Output saying it is attached to this task's deploy push is success: it goes out when the task is done, so do not send it again. If the command fails, say so in your summary and use no other channel.

You run unattended in your own worktree and the runner merges it: commit and leave a clean tree, do not merge, do not run finishing-a-development-branch, and do not call orchestrate_app or orchestrate_project. When you are done, call complete_task with a summary of what is new and how to try it.`,
		p.Title, p.App, spec)
}

// wireFinalTask makes a project's final task wait for every other task of the project that is
// not cancelled, and for no cancelled one. It does nothing when there is no final task, or
// once it has started. reasons, by task id, explains the new edges. An edge that would close
// a cycle is returned in cyclic.
func (s *Store) wireFinalTask(projectID int64, reasons map[int64]string) (added []model.Dependency, cyclic []model.SkippedEdge, err error) {
	final, err := s.finalTask(projectID)
	if err != nil || final == nil || !canStillWait(*final) {
		return nil, nil, err
	}
	if _, err := s.db.Exec(`DELETE FROM task_dependencies WHERE task_id=? AND dep_kind='task'
		AND dep_id IN (SELECT id FROM tasks WHERE project_id=? AND status='cancelled')`, final.ID, projectID); err != nil {
		return nil, nil, err
	}
	missing, err := s.queryTasks(`WHERE t.project_id=? AND t.id!=? AND t.status!='cancelled'
		AND NOT EXISTS (SELECT 1 FROM task_dependencies d WHERE d.task_id=? AND d.dep_kind='task' AND d.dep_id=t.id)
		ORDER BY t.id ASC`, projectID, final.ID, final.ID)
	if err != nil {
		return nil, nil, err
	}
	for _, t := range missing {
		reason := reasons[t.ID]
		if reason == "" {
			reason = "The final task waits for the rest of the project"
		}
		dep, err := s.AddDependency(final.ID, model.AddDependencyRequest{
			DepKind: model.DepKindTask, DepID: t.ID, Source: model.DepSourceOrchestrator, Reason: reason,
		})
		if errors.Is(err, ErrCycle) {
			cyclic = append(cyclic, model.SkippedEdge{Why: err.Error(), SuggestedEdge: model.SuggestedEdge{
				FromKind: model.DepKindTask, FromID: t.ID, ToID: final.ID, Reason: reason}})
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		added = append(added, dep)
	}
	return added, cyclic, nil
}

// isLoopRunProject reports whether a loop run's own task is in the project. Such a project is
// approved and left out of Cards, so it takes no other work: a task added there would run without
// approval and out of sight.
func (s *Store) isLoopRunProject(id int64) (bool, error) {
	var run bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM loop_runs r JOIN tasks t ON t.id=r.task_id WHERE t.project_id=?)`, id).Scan(&run)
	return run, err
}

// canStillJoin reports whether a task can be added to a project: it is not a loop run's, it is
// not done, and its final task has not started, so that task can still be made to wait for the
// new one.
func (s *Store) canStillJoin(projectID int64) (bool, error) {
	proj, err := s.GetProject(projectID)
	if err != nil || proj.Status == model.ProjectStatusDone {
		return false, err
	}
	if run, err := s.isLoopRunProject(projectID); err != nil || run {
		return false, err
	}
	final, err := s.finalTask(projectID)
	if err != nil {
		return false, err
	}
	return final == nil || canStillWait(*final), nil
}

// JoinOrStartFollowUp returns a project of p's app that a task following up p may join: one
// already linked to p that can still take a task, oldest first, else a new project titled
// "Follow-up to <p.Title>" and linked to it. Outside a pass, callers (a review's revision task)
// that keep sending p follow-up work this way land in the same project instead of a fresh one
// each time.
func (s *Store) JoinOrStartFollowUp(p model.Project) (int64, error) {
	linked, err := s.queryProjects(`WHERE p.app=? AND p.linked_project_id=?`, p.App, p.ID)
	if err != nil {
		return 0, err
	}
	for _, cand := range linked {
		if ok, err := s.canStillJoin(cand.ID); err != nil {
			return 0, err
		} else if ok {
			return cand.ID, nil
		}
	}
	np, err := s.CreateProject(model.CreateProjectRequest{App: p.App, Title: "Follow-up to " + p.Title, LinkedProjectID: &p.ID})
	if err != nil {
		return 0, err
	}
	return np.ID, nil
}

// pass is one orchestrator pass being applied. Its Store is bound to the pass's transaction.
type pass struct {
	s            *Store
	app          string
	taskIDs      map[string]int64     // client_id of a suggested task -> its id
	started      map[string]int64     // title of a project this pass started -> its id
	links        map[int64]int64      // project this pass started -> linked_project_id, 0 when none
	specProject  *int64               // the project the request's spec turned into, if it has one
	replacedOpen bool                 // whether the replaced draft's project could still be joined before the draft was cancelled
	replaced     *model.Task          // the draft that the new tasks replace, if any
	orphans      []model.Dependency   // edges of tasks that waited for a replaced deploy draft
	joined       []int64              // projects that got a task, in order
	job          model.OrchestrateJob // the pass's job; empty for a revision and for an old runner without job_id
	loopRuns     map[int64]int64      // project -> loop run of the first task this pass gave it that has one, for its deploy task
	fromDraft    []model.Task         // the tasks of res.Tasks that say they replace the draft
	rewire       []int64              // projects that lost a replaced draft: re-wired, but given no deploy task
	reasons      map[int64]string     // new task -> why it was placed where it is
	res          model.SuggestionsResult
}

func newPass(s *Store, app string) *pass {
	return &pass{s: s, app: app, taskIDs: map[string]int64{}, started: map[string]int64{}, links: map[int64]int64{}, reasons: map[int64]string{}, loopRuns: map[int64]int64{},
		res: model.SuggestionsResult{Projects: []model.Project{}, Tasks: []model.Task{}, Dependencies: []model.Dependency{}, SkippedEdges: []model.SkippedEdge{}}}
}

// startSpecProject starts the project that an approved spec turns into.
func (p *pass) startSpecProject(sp model.SuggestedProject) error {
	id, err := p.startProject(model.CreateProjectRequest{Title: sp.Title, SpecPath: sp.SpecPath})
	p.specProject = id
	return err
}

// startProject starts a project, or returns the one this pass already started under that title.
// A project shared by title is linked to at most one finished project: a task that names no link
// joins it as it is, and the first task that names one links it (a follow-up split into several
// tasks often links only its first task, and a spec's project may follow up a finished one).
// Only two different links conflict.
func (p *pass) startProject(req model.CreateProjectRequest) (*int64, error) {
	req.App = p.app
	title := strings.TrimSpace(req.Title)
	if id, ok := p.started[title]; ok {
		var link int64
		if req.LinkedProjectID != nil {
			link = *req.LinkedProjectID
		}
		if link != 0 && p.links[id] != 0 && p.links[id] != link {
			return nil, fmt.Errorf("%w: project %q is linked to project %d by one task and to project %d by another", ErrInvalidTask, title, p.links[id], link)
		}
		if link != 0 && p.links[id] == 0 {
			p.links[id] = link
			if _, err := p.s.db.Exec(`UPDATE projects SET linked_project_id=? WHERE id=? AND linked_project_id IS NULL`,
				*req.LinkedProjectID, id); err != nil {
				return nil, err
			}
		}
		return &id, nil
	}
	proj, err := p.s.CreateProject(req)
	if err != nil {
		return nil, err
	}
	p.started[title] = proj.ID
	if req.LinkedProjectID != nil {
		p.links[proj.ID] = *req.LinkedProjectID
	}
	return &proj.ID, nil
}

// place returns the project a suggested task belongs to, starting it when needed. It is nil
// for a task without a placement (an old runner's suggestion) in a pass without a spec, unless
// it replaces a draft that has a project.
func (p *pass) place(st model.SuggestedTask) (*int64, error) {
	pl := st.Placement
	if pl == nil {
		if p.specProject == nil && p.replaced != nil && p.replaced.ProjectID != nil {
			return p.joinOrFollowUp(*p.replaced.ProjectID, "")
		}
		return p.specProject, nil
	}
	title := strings.TrimSpace(pl.NewProjectTitle)
	switch pl.Mode {
	case model.PlacementIndependent:
		if title == "" && p.specProject != nil {
			return p.specProject, nil
		}
		if title == "" {
			title = strings.TrimSpace(st.Title)
		}
		if title == "" {
			title = defaultTitle(st.Prompt)
		}
		return p.startProject(model.CreateProjectRequest{Title: title})
	case model.PlacementDependency, model.PlacementFollowUp:
		target := pl.ProjectID
		if target == nil {
			target = pl.LinkedProjectID
		}
		if target == nil {
			return nil, fmt.Errorf("%w: a %s placement needs project_id or linked_project_id", ErrInvalidTask, pl.Mode)
		}
		proj, err := p.s.GetProject(*target)
		if errors.Is(err, ErrNotFound) {
			return nil, fmt.Errorf("%w: placement: no project %d", ErrInvalidTask, *target)
		}
		if err != nil {
			return nil, err
		}
		if proj.App != p.app {
			return nil, fmt.Errorf("%w: placement: project %d belongs to %s, not %s", ErrInvalidTask, *target, proj.App, p.app)
		}
		return p.joinOrFollowUp(*target, title)
	}
	return nil, fmt.Errorf("%w: placement mode must be independent, dependency or follow_up, got %q", ErrInvalidTask, pl.Mode)
}

// joinOrFollowUp returns the project when it can still take a task, else a new project linked
// to it, titled title or "Follow-up to <its title>".
func (p *pass) joinOrFollowUp(target int64, title string) (*int64, error) {
	var open bool
	if p.replaced != nil && sameProject(p.replaced.ProjectID, &target) {
		open = p.replacedOpen // asked before the draft was cancelled
	} else {
		var err error
		if open, err = p.s.canStillJoin(target); err != nil {
			return nil, err
		}
	}
	if open {
		return &target, nil
	}
	if title == "" {
		old, err := p.s.GetProject(target)
		if err != nil {
			return nil, err
		}
		title = "Follow-up to " + old.Title
	}
	return p.startProject(model.CreateProjectRequest{Title: title, LinkedProjectID: &target})
}

// loadProjects fills in the projects the pass started, as they are now that it is applied.
func (p *pass) loadProjects() error {
	ids := slices.Sorted(maps.Values(p.started))
	for _, id := range ids {
		proj, err := p.s.GetProject(id)
		if err != nil {
			return err
		}
		p.res.Projects = append(p.res.Projects, proj)
	}
	return nil
}

// loopRunFor returns the loop run a suggested task joins: that of the draft it replaces, or of
// the document or request the pass carries. 0 means none.
func (p *pass) loopRunFor(st model.SuggestedTask) int64 {
	from := p.job.LoopRunID
	if p.replaced != nil && (st.FromDraft || p.job.OnlyPlaces()) {
		from = p.replaced.LoopRunID
	}
	if from == nil {
		return 0
	}
	return *from
}

// addTask creates one suggested task in its project.
func (p *pass) addTask(st model.SuggestedTask) error {
	if strings.TrimSpace(st.Prompt) == "" {
		return fmt.Errorf("%w: new task %q needs a prompt", ErrInvalidTask, st.ClientID)
	}
	projectID, err := p.place(st)
	if err != nil {
		return fmt.Errorf("new task %q: %w", st.ClientID, err)
	}
	if projectID != nil && !slices.Contains(p.joined, *projectID) {
		p.joined = append(p.joined, *projectID)
	}
	if projectID != nil && st.Kind == model.TaskKindDeploy {
		final, err := p.s.finalTask(*projectID)
		if err != nil {
			return err
		}
		if final != nil { // a project has one final task: this one is folded into it
			if st.ClientID != "" {
				p.taskIDs[st.ClientID] = final.ID
			}
			return nil
		}
	}
	loopRun := p.loopRunFor(st)
	if projectID != nil && p.loopRuns[*projectID] == 0 {
		p.loopRuns[*projectID] = loopRun
	}
	req := model.CreateTaskRequest{
		App: p.app, ProjectID: projectID, Title: st.Title, Prompt: st.Prompt, Kind: st.Kind, PlanPath: st.PlanPath,
		LoopRunID: loopRun, LoopPart: model.LoopPartFollowUp,
	}
	if p.replaced != nil { // its replacements launch the way the user set it up
		req.Model, req.Effort = p.replaced.Model, p.replaced.Effort
	}
	t, err := p.s.insertTask(req, false)
	if err != nil {
		return fmt.Errorf("new task %q: %w", st.ClientID, err)
	}
	if st.ClientID != "" {
		p.taskIDs[st.ClientID] = t.ID
	}
	if st.Placement != nil && strings.TrimSpace(st.Placement.Reason) != "" {
		p.reasons[t.ID] = "Joined as " + st.Placement.Mode + ": " + strings.TrimSpace(st.Placement.Reason)
	}
	p.res.Tasks = append(p.res.Tasks, t)
	if st.FromDraft {
		p.fromDraft = append(p.fromDraft, t)
	}
	return nil
}

// replacements returns the tasks that stand in for the replaced draft. A pass with work of its own
// says which they are (from_draft); when it says nothing, any task of the pass may be one.
func (p *pass) replacements() []model.Task {
	if !p.job.OnlyPlaces() && len(p.fromDraft) > 0 {
		return p.fromDraft
	}
	return p.res.Tasks
}

// loadReplaced checks that the draft to replace is still one: the user may have approved or
// deleted it while the pass ran.
func (p *pass) loadReplaced(id int64) error {
	t, err := p.s.GetTask(id)
	if errors.Is(err, ErrNotFound) {
		return fmt.Errorf("%w: replace_task_id: there is no task %d", ErrInvalidTask, id)
	}
	if err != nil {
		return err
	}
	if t.App != p.app || t.Status != model.TaskStatusDraft {
		return fmt.Errorf("%w: replace_task_id: task %d of %s is %s, not a draft of %s", ErrInvalidTask, id, t.App, t.Status, p.app)
	}
	if t.ProjectID != nil {
		// Asked before the draft is cancelled: without it, a project whose other tasks are done
		// looks finished, and its replacement would be moved to a follow-up project.
		if p.replacedOpen, err = p.s.canStillJoin(*t.ProjectID); err != nil {
			return err
		}
	}
	p.replaced = &t
	return nil
}

// cancelReplaced cancels the replaced draft. The pass re-wires the draft's project at its end.
func (p *pass) cancelReplaced() error {
	if p.replaced.ProjectID != nil {
		p.rewire = append(p.rewire, *p.replaced.ProjectID)
	}
	_, err := p.s.fire(p.replaced.ID, lifecycle.Cancel, FireOpts{Actor: lifecycle.ActorOrchestrator, NoWire: true})
	return err
}

// handOverEdges moves the edges of the cancelled replaced draft to the new tasks. Left alone,
// whatever waited for the draft would wait for a cancelled task forever. An inherited edge goes
// through the same guard rails as a suggested one.
func (p *pass) handOverEdges() error {
	edges, err := p.s.edgesOf(p.replaced.ID)
	if err != nil {
		return err
	}
	if _, err := p.s.db.Exec(`DELETE FROM task_dependencies WHERE task_id=? OR (dep_kind='task' AND dep_id=?)`,
		p.replaced.ID, p.replaced.ID); err != nil {
		return err
	}
	// A deploy task's edges move to the project's live deploy task once the pass has wired it,
	// except its edges from its own project's tasks, which the wiring re-adds.
	if p.replaced.Kind == model.TaskKindDeploy {
		for _, d := range edges {
			if d.TaskID != p.replaced.ID {
				p.orphans = append(p.orphans, d)
				continue
			}
			inProject, err := p.inReplacedProject(d)
			if err != nil {
				return err
			}
			if !inProject {
				p.orphans = append(p.orphans, d)
			}
		}
		return nil
	}
	targets := p.handoverTargets()
	for _, d := range edges {
		if d.TaskID != p.replaced.ID {
			// Nothing here makes the project's deploy task wait for a task: wiring does.
			dependent, err := p.s.GetTask(d.TaskID)
			if err != nil {
				return err
			}
			if dependent.Kind == model.TaskKindDeploy && sameProject(dependent.ProjectID, p.replaced.ProjectID) {
				continue
			}
		}
		for _, target := range targets {
			e := model.SuggestedEdge{FromKind: d.DepKind, FromID: d.DepID, ToID: d.TaskID, Reason: d.Reason}
			if d.TaskID == p.replaced.ID {
				e.ToID = target
			} else {
				e.FromID = target
			}
			why, err := p.edgeProblem(e)
			if err != nil {
				return err
			}
			if why != "" {
				p.skip(e, why)
				continue
			}
			if err := p.addEdge(e, d.Source); err != nil {
				return err
			}
		}
	}
	return nil
}

func sameProject(a, b *int64) bool { return a != nil && b != nil && *a == *b }

// inReplacedProject reports whether the task that an incoming edge of the replaced draft comes
// from belongs to the draft's project. A question never does.
func (p *pass) inReplacedProject(d model.Dependency) (bool, error) {
	if d.DepKind != model.DepKindTask {
		return false, nil
	}
	from, err := p.s.GetTask(d.DepID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil && sameProject(from.ProjectID, p.replaced.ProjectID), err
}

// handoverTargets returns the tasks that inherit the replaced draft's edges: the pass's new
// tasks, and the tasks they were folded into (an existing deploy task, which the pass did not
// create). A deploy task that the pass did create is left out: it waits for the others, and
// nothing waits for it.
func (p *pass) handoverTargets() []int64 {
	created := map[int64]bool{}
	var targets []int64
	for _, t := range p.res.Tasks {
		created[t.ID] = true
		if t.Kind != model.TaskKindDeploy {
			targets = append(targets, t.ID)
		}
	}
	for _, id := range slices.Sorted(maps.Values(p.taskIDs)) {
		if !created[id] {
			targets = append(targets, id)
			created[id] = true
		}
	}
	return targets
}

// moveOrphanedEdges gives the project's live deploy task the edges of the replaced deploy
// draft: the tasks that waited for it, and what it waited for outside its project, questions
// included. It runs after the project is wired.
func (p *pass) moveOrphanedEdges() error {
	for _, d := range p.orphans {
		e := model.SuggestedEdge{FromKind: d.DepKind, FromID: d.DepID, ToID: d.TaskID, Reason: d.Reason}
		var final *model.Task
		if p.replaced.ProjectID != nil {
			var err error
			if final, err = p.s.finalTask(*p.replaced.ProjectID); err != nil {
				return err
			}
		}
		if final == nil {
			p.skip(e, "the project has no live deploy task to take this edge")
			continue
		}
		if d.TaskID == p.replaced.ID {
			e.ToID = final.ID
		} else {
			e.FromID = final.ID
		}
		why, err := p.edgeProblem(e)
		if err != nil {
			return err
		}
		if why != "" {
			p.skip(e, why)
			continue
		}
		if err := p.addEdge(e, d.Source); err != nil {
			return err
		}
	}
	return nil
}

// edgesOf returns the edges into and out of a task.
func (s *Store) edgesOf(taskID int64) ([]model.Dependency, error) {
	rows, err := s.db.Query(`SELECT id, task_id, dep_kind, dep_id, source, reason, created_at FROM task_dependencies
		WHERE task_id=? OR (dep_kind='task' AND dep_id=?) ORDER BY id ASC`, taskID, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Dependency
	for rows.Next() {
		var d model.Dependency
		var created int64
		if err := rows.Scan(&d.ID, &d.TaskID, &d.DepKind, &d.DepID, &d.Source, &d.Reason, &created); err != nil {
			return nil, err
		}
		d.CreatedAt = time.UnixMilli(created)
		out = append(out, d)
	}
	return out, rows.Err()
}

// maxSmallProjectTasks is the most live non-deploy tasks a new project may hold and still be
// approved at once: one task, or two steps that usually depend on each other.
const maxSmallProjectTasks = 2

// approveSmallProjects approves each project this pass started that is small: at most
// maxSmallProjectTasks pieces of work (plus its deploy task) that wait on nothing unfinished
// outside the project, and that nothing outside it waits on. Edges between its own tasks, from
// done tasks and from answered questions are fine, so a follow-up of finished work counts. Such a
// project has no open ordering beyond itself for the user to review, so it is queued at once. A
// spec's project still waits for approval.
func (p *pass) approveSmallProjects() error {
	for _, id := range slices.Sorted(maps.Values(p.started)) {
		if p.specProject != nil && *p.specProject == id {
			continue
		}
		small, err := p.s.isSmallProject(id)
		if err != nil {
			return err
		}
		if !small {
			continue
		}
		approved, err := p.s.ApproveProject(id)
		if err != nil {
			return err
		}
		for _, t := range approved.Tasks {
			for i := range p.res.Tasks {
				if p.res.Tasks[i].ID == t.ID {
					p.res.Tasks[i] = t
				}
			}
		}
	}
	return nil
}

// isSmallProject reports whether a project holds one to maxSmallProjectTasks live tasks besides
// its deploy task (a very simple project has none), waits on no unfinished task or open question
// outside it, and has no task that one outside it waits on. "Finished" is what NextReadyTask
// requires of a dependency: a done task or an answered question.
func (s *Store) isSmallProject(projectID int64) (bool, error) {
	var work int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM tasks WHERE project_id=? AND kind!='deploy' AND status!='cancelled'`, projectID).Scan(&work); err != nil {
		return false, err
	}
	if work < 1 || work > maxSmallProjectTasks {
		return false, nil
	}
	var crosses bool
	err := s.db.QueryRow(`WITH mine AS (SELECT id FROM tasks WHERE project_id=? AND status!='cancelled')
		SELECT EXISTS(SELECT 1 FROM task_dependencies d WHERE
			(d.task_id IN mine AND NOT (
				(d.dep_kind='task' AND (d.dep_id IN mine OR d.dep_id IN (SELECT id FROM tasks WHERE status='done'))) OR
				(d.dep_kind='question' AND d.dep_id IN (SELECT id FROM questions WHERE status='answered')))) OR
			(d.dep_kind='task' AND d.dep_id IN mine AND d.task_id NOT IN mine))`, projectID).Scan(&crosses)
	return !crosses, err
}

// needsFinalTask reports whether a project that has no live deploy task should get one. A very
// simple project, a single live task that is not a deploy task and no spec, ships no code and
// gets none; once a second task joins it, it does.
func (s *Store) needsFinalTask(projectID int64) (bool, error) {
	var work int
	var spec string
	err := s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM tasks WHERE project_id=p.id AND kind!='deploy' AND status!='cancelled'), p.spec_path
		FROM projects p WHERE p.id=?`, projectID).Scan(&work, &spec)
	if err != nil {
		return false, err
	}
	return work > 1 || spec != "", nil
}

// ensureFinalTask gives a project its final (deploy) task when it has none and needs one
// (needsFinalTask). The new task joins loopRun, the loop run of the work that made it necessary; 0
// is none. It returns the task it created, or nil.
func (s *Store) ensureFinalTask(projectID, loopRun int64) (*model.Task, error) {
	final, err := s.finalTask(projectID)
	if err != nil || final != nil {
		return nil, err
	}
	need, err := s.needsFinalTask(projectID)
	if err != nil || !need {
		return nil, err
	}
	proj, err := s.GetProject(projectID)
	if err != nil {
		return nil, err
	}
	t, err := s.insertTask(model.CreateTaskRequest{
		App: proj.App, ProjectID: &projectID, Kind: model.TaskKindDeploy, Title: finalTaskTitle, Prompt: finalTaskPrompt(proj),
		LoopRunID: loopRun, LoopPart: model.LoopPartFollowUp,
	}, false)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// wireFinalTasks gives every project that got a task its final task (unless it is a very simple
// project, see needsFinalTask), and makes that task wait
// for all the others.
func (p *pass) wireFinalTasks() error {
	for _, id := range p.joined {
		t, err := p.s.ensureFinalTask(id, p.loopRuns[id])
		if err != nil {
			return err
		}
		if t != nil {
			p.res.Tasks = append(p.res.Tasks, *t)
		}
		added, cyclic, err := p.s.wireFinalTask(id, p.reasons)
		if err != nil {
			return err
		}
		p.res.Dependencies = append(p.res.Dependencies, added...)
		p.res.SkippedEdges = append(p.res.SkippedEdges, cyclic...)
	}
	for _, id := range p.rewire {
		if slices.Contains(p.joined, id) {
			continue
		}
		added, cyclic, err := p.s.wireFinalTask(id, p.reasons)
		if err != nil {
			return err
		}
		p.res.Dependencies = append(p.res.Dependencies, added...)
		p.res.SkippedEdges = append(p.res.SkippedEdges, cyclic...)
	}
	return nil
}

// reloadTasks reads the pass's tasks again, in the same order: edges added and approvals made
// after a task was read changed it, its revision included. A task that is gone is left out.
func (p *pass) reloadTasks() error {
	tasks := []model.Task{}
	for _, old := range p.res.Tasks {
		t, err := p.s.GetTask(old.ID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		tasks = append(tasks, t)
	}
	p.res.Tasks = tasks
	return nil
}

// addSuggestedEdge resolves the edge's client_ids and adds it, or records why it can't.
func (p *pass) addSuggestedEdge(e model.SuggestedEdge) error {
	if e.FromKind == "" {
		e.FromKind = model.DepKindTask
	}
	if e.FromClientID != "" {
		e.FromID = p.taskIDs[e.FromClientID]
	}
	if e.ToClientID != "" {
		e.ToID = p.taskIDs[e.ToClientID]
	}
	why, err := p.edgeProblem(e)
	if err != nil {
		return err
	}
	if why != "" {
		p.skip(e, why)
		return nil
	}
	return p.addEdge(e, model.DepSourceOrchestrator)
}

// addPlanEdge makes an execute task wait for the task that writes its plan, if the
// orchestrator's own edges don't already.
func (p *pass) addPlanEdge(st model.SuggestedTask) error {
	if st.PlanClientID == "" {
		return nil
	}
	from, to := p.taskIDs[st.PlanClientID], p.taskIDs[st.ClientID]
	if from == 0 {
		p.skip(model.SuggestedEdge{FromKind: model.DepKindTask, FromClientID: st.PlanClientID, ToClientID: st.ClientID, ToID: to,
			Reason: "Executes the plan this task writes"},
			fmt.Sprintf("plan_client_id %q is not a task of this pass", st.PlanClientID))
		return nil
	}
	// The orchestrator's edge may already be there, possibly under another reason; don't repeat it.
	for _, d := range p.res.Dependencies {
		if d.DepKind == model.DepKindTask && d.DepID == from && d.TaskID == to {
			return nil
		}
	}
	return p.addSuggestedEdge(model.SuggestedEdge{
		FromKind: model.DepKindTask, FromClientID: st.PlanClientID, ToClientID: st.ClientID,
		Reason: "Executes the plan this task writes",
	})
}

// edgeProblem says why a suggested edge must not be added, or "". It checks missing tasks
// and questions itself; only cycles are left to AddDependency.
func (p *pass) edgeProblem(e model.SuggestedEdge) (string, error) {
	if e.FromKind != model.DepKindTask && e.FromKind != model.DepKindQuestion {
		return fmt.Sprintf("unknown from_kind %q: it must be task or question", e.FromKind), nil
	}
	if e.FromID == 0 || e.ToID == 0 {
		return "an end of the edge is not a task of this pass or an existing id", nil
	}
	to, err := p.s.GetTask(e.ToID)
	if errors.Is(err, ErrNotFound) {
		return fmt.Sprintf("there is no task %d", e.ToID), nil
	}
	if err != nil {
		return "", err
	}
	if to.App != p.app {
		return fmt.Sprintf("task %d belongs to %s", to.ID, to.App), nil
	}
	if !canStillWait(to) {
		return fmt.Sprintf("task %d is %s: only a draft or queued task can be made to wait", to.ID, to.Status), nil
	}
	if e.FromKind == model.DepKindQuestion {
		qs, err := p.s.Get([]int64{e.FromID})
		if err != nil {
			return "", err
		}
		if len(qs) == 0 {
			return fmt.Sprintf("there is no question %d", e.FromID), nil
		}
		return "", nil
	}
	from, err := p.s.GetTask(e.FromID)
	if errors.Is(err, ErrNotFound) {
		return fmt.Sprintf("there is no task %d", e.FromID), nil
	}
	if err != nil {
		return "", err
	}
	if from.App != p.app {
		return fmt.Sprintf("task %d belongs to %s", from.ID, from.App), nil
	}
	if from.Status == model.TaskStatusCancelled {
		return fmt.Sprintf("task %d is cancelled: nothing can wait for it", from.ID), nil
	}
	if from.Kind == model.TaskKindDeploy && from.ProjectID != nil && to.ProjectID != nil && *from.ProjectID == *to.ProjectID {
		return fmt.Sprintf("task %d is the project's final task: the project's other tasks come before it", from.ID), nil
	}
	return "", nil
}

// canStillWait reports whether a task can be given something new to wait for: it must not
// have started.
func canStillWait(t model.Task) bool {
	return t.Status == model.TaskStatusDraft || t.Status == model.TaskStatusQueued || t.Status == model.TaskStatusOnHold
}

// addEdge adds an edge whose ids are resolved. One that can't be added is recorded, not an error.
func (p *pass) addEdge(e model.SuggestedEdge, source string) error {
	dep, err := p.s.AddDependency(e.ToID, model.AddDependencyRequest{
		DepKind: e.FromKind, DepID: e.FromID, Source: source, Reason: e.Reason,
	})
	switch {
	case errors.Is(err, ErrCycle), errors.Is(err, ErrNotFound), errors.Is(err, ErrInvalidTask):
		p.skip(e, err.Error())
		return nil
	case err != nil:
		return err
	}
	if !slices.ContainsFunc(p.res.Dependencies, func(d model.Dependency) bool { return d.ID == dep.ID }) {
		p.res.Dependencies = append(p.res.Dependencies, dep)
	}
	return nil
}

func (p *pass) skip(e model.SuggestedEdge, why string) {
	p.res.SkippedEdges = append(p.res.SkippedEdges, model.SkippedEdge{SuggestedEdge: e, Why: why})
}

// adoptEdgeProject puts a task that has no project into the project of the tasks it is wired
// to, so that it shows that project's name. It does so only when exactly one project is
// involved, that project can still take a task, and the task does not wait on that project's
// deploy task (it then follows up the project instead of being part of it). It returns the
// project the task joined, or nil when it joined none. A draft that no pass waits for joins an
// approved project approved, as insertTask would have queued it; actor is who that approve is
// recorded for (the user who drew the edge, or the orchestrator pass).
func (s *Store) adoptEdgeProject(taskID int64, actor string) (*int64, error) {
	t, err := s.GetTask(taskID)
	if err != nil {
		return nil, err
	}
	if t.ProjectID != nil || t.Kind == model.TaskKindDeploy || t.Status == model.TaskStatusCancelled {
		return nil, nil
	}
	rows, err := s.db.Query(`SELECT DISTINCT o.project_id, MAX(d.task_id=? AND o.kind='deploy')
		FROM task_dependencies d
		JOIN tasks o ON o.id = CASE WHEN d.task_id=? THEN d.dep_id ELSE d.task_id END
		WHERE d.dep_kind='task' AND (d.task_id=? OR d.dep_id=?) AND o.id!=?
			AND o.status!='cancelled' AND o.project_id IS NOT NULL
		GROUP BY o.project_id`, taskID, taskID, taskID, taskID, taskID)
	if err != nil {
		return nil, err
	}
	var ids []int64
	var waitsOnDeploy bool
	for rows.Next() {
		var id int64
		var deploy bool
		if err := rows.Scan(&id, &deploy); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
		waitsOnDeploy = waitsOnDeploy || deploy
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) != 1 || waitsOnDeploy {
		return nil, nil
	}
	projectID := ids[0]
	if proj, err := s.GetProject(projectID); err != nil || proj.App != t.App {
		return nil, err
	}
	if open, err := s.canStillJoin(projectID); err != nil || !open {
		return nil, err
	}
	if _, err := s.db.Exec(`UPDATE tasks SET project_id=? WHERE id=? AND project_id IS NULL`, projectID, taskID); err != nil {
		return nil, err
	}
	if t.Status == model.TaskStatusDraft && !t.OrchestratorNeeded {
		approved, err := s.projectApproved(projectID)
		if err != nil {
			return nil, err
		}
		if approved {
			if _, err := s.fire(taskID, lifecycle.Approve, FireOpts{Actor: actor}); err != nil {
				return nil, err
			}
		}
	}
	return &projectID, nil
}

// AddUserDependency adds an edge that the user drew. A task at either end that has no project
// joins the project of the tasks it is wired to when exactly one is involved (adoptEdgeProject),
// and that project's deploy task is made to wait for it. It returns the edge and the tasks that
// joined a project.
func (s *Store) AddUserDependency(taskID int64, req model.AddDependencyRequest) (model.Dependency, []model.Task, error) {
	var dep model.Dependency
	var joined []model.Task
	err := s.inTx(func(tx *Store) error {
		var err error
		if dep, err = tx.AddDependency(taskID, req); err != nil {
			return err
		}
		if dep.DepKind != model.DepKindTask {
			return nil
		}
		for _, id := range []int64{dep.DepID, dep.TaskID} {
			projectID, err := tx.adoptEdgeProject(id, lifecycle.ActorUser)
			if err != nil {
				return err
			}
			if projectID == nil {
				continue
			}
			if _, _, err := tx.wireFinalTask(*projectID, nil); err != nil {
				return err
			}
			t, err := tx.GetTask(id)
			if err != nil {
				return err
			}
			joined = append(joined, t)
		}
		return nil
	})
	if err != nil {
		return model.Dependency{}, nil, err
	}
	return dep, joined, nil
}

// RepointUserDependency makes taskID wait on what edge id waits on, instead of the task that did:
// it replaces the edge in one transaction, so a refusal leaves the old one in place. The old edge
// does not count for the cycle check. The new one is the user's, without the old reason, and
// joins loose tasks to a project like AddUserDependency. It refuses a task that has started or
// already waits on that upstream. Naming the same waiting task changes nothing: dep is then old.
func (s *Store) RepointUserDependency(id, taskID int64) (old, dep model.Dependency, joined []model.Task, err error) {
	err = s.inTx(func(tx *Store) error {
		var err error
		if old, err = tx.getDependency(id); err != nil {
			return err
		}
		if old.TaskID == taskID {
			dep = old
			return nil
		}
		t, err := tx.GetTask(taskID)
		if err != nil {
			return err
		}
		if !canStillWait(t) {
			return fmt.Errorf("%w: task #%d has already started", ErrInvalidTask, taskID)
		}
		edges, err := tx.edgesOf(taskID)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(edges, func(d model.Dependency) bool {
			return d.TaskID == taskID && d.DepKind == old.DepKind && d.DepID == old.DepID
		}) {
			return fmt.Errorf("%w: task #%d already waits on %s #%d", ErrInvalidTask, taskID, old.DepKind, old.DepID)
		}
		if _, err := tx.DeleteDependency(id); err != nil {
			return err
		}
		dep, joined, err = tx.AddUserDependency(taskID, model.AddDependencyRequest{DepKind: old.DepKind, DepID: old.DepID})
		return err
	})
	if err != nil {
		return model.Dependency{}, model.Dependency{}, nil, err
	}
	return old, dep, joined, nil
}

// adoptEdgeProjects gives each task of the pass that ended up with no project the project of
// the tasks it is wired to, when exactly one is involved. It runs after the pass's edges are
// added and before the projects it joined are wired.
func (p *pass) adoptEdgeProjects() error {
	for i, t := range p.res.Tasks {
		if t.ProjectID != nil {
			continue
		}
		projectID, err := p.s.adoptEdgeProject(t.ID, lifecycle.ActorOrchestrator)
		if err != nil {
			return err
		}
		if projectID == nil {
			continue
		}
		if !slices.Contains(p.joined, *projectID) {
			p.joined = append(p.joined, *projectID)
		}
		if p.loopRuns[*projectID] == 0 && t.LoopRunID != nil {
			p.loopRuns[*projectID] = *t.LoopRunID
		}
		if p.res.Tasks[i], err = p.s.GetTask(t.ID); err != nil {
			return err
		}
	}
	return nil
}

// BackfillOrphanProjects gives every done task with no project the project of the tasks it is
// wired to (adoptEdgeProject), the same rule a pass applies right after placing a task. It
// catches orphans adoptEdgeProjects never saw: tasks that finished before that rule existed, or
// a dependency edge added by hand after the task was already placed without a project.
// Idempotent: returns only the tasks it actually moved, keyed by the project they joined.
func (s *Store) BackfillOrphanProjects() (map[int64]int64, error) {
	tasks, err := s.queryTasks(`WHERE t.status=? AND t.project_id IS NULL ORDER BY t.id`, model.TaskStatusDone)
	if err != nil {
		return nil, err
	}
	moved := map[int64]int64{}
	for _, t := range tasks {
		err := s.inTx(func(tx *Store) error {
			projectID, err := tx.adoptEdgeProject(t.ID, lifecycle.ActorOrchestrator)
			if err != nil || projectID == nil {
				return err
			}
			moved[t.ID] = *projectID
			return nil
		})
		if err != nil {
			return moved, fmt.Errorf("backfill project for task %d: %w", t.ID, err)
		}
	}
	return moved, nil
}
