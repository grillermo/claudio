package store

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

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
		`UPDATE projects SET linked_project_id=NULL WHERE linked_project_id=?`,
		`DELETE FROM projects WHERE id=?`,
	} {
		if _, err := tx.Exec(q, id); err != nil {
			return model.Project{}, err
		}
	}
	return p, tx.Commit()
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
	rows, err := s.db.Query(`SELECT p.id, p.app, p.title, p.spec_path, p.status, p.linked_project_id, p.created_at,
		COUNT(t.id),
		COUNT(CASE WHEN t.status='draft' THEN 1 END),
		COUNT(CASE WHEN t.kind!='deploy' THEN 1 END),
		COUNT(CASE WHEN t.kind!='deploy' AND t.status='done' THEN 1 END),
		COUNT(CASE WHEN t.kind='deploy' AND t.status='done' THEN 1 END)
		FROM projects p LEFT JOIN tasks t ON t.project_id=p.id AND t.status!='cancelled'
		`+where+` GROUP BY p.id ORDER BY p.id ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Project{}
	for rows.Next() {
		var p model.Project
		var linked sql.NullInt64
		var created int64
		var n projectTaskCounts
		if err := rows.Scan(&p.ID, &p.App, &p.Title, &p.SpecPath, &p.Status, &linked, &created,
			&n.live, &n.draft, &n.work, &n.workDone, &n.deployDone); err != nil {
			return nil, err
		}
		if linked.Valid {
			p.LinkedProjectID = &linked.Int64
		}
		p.CreatedAt = time.UnixMilli(created)
		if status, ok := projectStatus(n); ok {
			p.Status = status
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// pass is one orchestrator pass being applied. Its Store is bound to the pass's transaction.
type pass struct {
	s       *Store
	app     string
	taskIDs map[string]int64 // client_id of a suggested task -> its id
	res     model.SuggestionsResult
}

func newPass(s *Store, app string) *pass {
	return &pass{s: s, app: app, taskIDs: map[string]int64{},
		res: model.SuggestionsResult{Tasks: []model.Task{}, Dependencies: []model.Dependency{}, SkippedEdges: []model.SkippedEdge{}}}
}

// addTask creates one suggested task.
func (p *pass) addTask(st model.SuggestedTask) error {
	t, err := p.s.insertTask(model.CreateTaskRequest{
		App: p.app, Title: st.Title, Prompt: st.Prompt, Kind: st.Kind, PlanPath: st.PlanPath,
	}, false)
	if err != nil {
		return fmt.Errorf("new task %q: %w", st.ClientID, err)
	}
	if st.ClientID != "" {
		p.taskIDs[st.ClientID] = t.ID
	}
	p.res.Tasks = append(p.res.Tasks, t)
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

// edgeProblem says why a suggested edge must not be added, or "". Cycles and missing
// questions are left to AddDependency.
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
	return "", nil
}

// canStillWait reports whether a task can be given something new to wait for: it must not
// have started.
func canStillWait(t model.Task) bool {
	return t.Status == model.TaskStatusDraft || t.Status == model.TaskStatusQueued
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
