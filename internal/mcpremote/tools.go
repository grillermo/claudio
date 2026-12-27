package mcpremote

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"claudio/internal/apppicker"
	"claudio/internal/model"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	defaultListLimit   = 20
	defaultSearchLimit = 10
	maxLimit           = 100
	// summaryChars is how much of a task's summary the list results carry.
	summaryChars = 280
	// maxSummaryChars caps the summary get_task returns; past it the summary is cut with a
	// note saying how much was left out. Real summaries are a few KB of Markdown.
	maxSummaryChars = 60000
	// donePageSize and maxDonePages bound how far a filtered list or search reads to fill its
	// limit: at most maxDonePages pages of donePageSize tasks from claudio-server.
	donePageSize = 100
	maxDonePages = 20
)

// TaskBrief is one task in a list: what a chat needs to say where it stands.
type TaskBrief struct {
	ID               int64      `json:"id"`
	Title            string     `json:"title"`
	Status           string     `json:"status"`
	App              string     `json:"app"`
	ProjectID        *int64     `json:"project_id,omitempty"`
	Project          string     `json:"project,omitempty"`
	Kind             string     `json:"kind,omitempty"` // omitted for a plain task
	NeedsApproval    bool       `json:"needs_approval,omitempty"`
	DisplayStatus    string     `json:"display_status,omitempty"`
	Holdable         bool       `json:"holdable,omitempty"`
	Actions          []string   `json:"actions,omitempty"` // the triggers the user may fire now, e.g. approve, cancel
	WaitingForAnswer bool       `json:"waiting_for_answer,omitempty"`
	Summary          string     `json:"summary,omitempty"` // cut to summaryChars
	CreatedAt        time.Time  `json:"created_at"`
	CompletedAt      *time.Time `json:"completed_at,omitempty"`
}

// TaskDetail is get_task's result: the brief plus what a list leaves out.
type TaskDetail struct {
	TaskBrief
	Summary        string     `json:"summary,omitempty"` // in full
	Error          string     `json:"error,omitempty"`
	HeldFrom       string     `json:"held_from,omitempty"` // on_hold: the status a release restores
	HoldUntil      *time.Time `json:"hold_until,omitempty"`
	RunnerMachine  string     `json:"runner_machine,omitempty"`
	Branch         string     `json:"branch,omitempty"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	ApprovalStatus string     `json:"approval_status,omitempty"`
	ApprovalNote   string     `json:"approval_note,omitempty"`
	PlanPath       string     `json:"plan_path,omitempty"`
	Prompt         string     `json:"prompt,omitempty"` // only with include_prompt
}

func brief(t model.Task) TaskBrief {
	b := TaskBrief{ID: t.ID, Title: t.Title, Status: t.Status, App: t.App, ProjectID: t.ProjectID,
		Project: t.ProjectTitle, NeedsApproval: t.NeedsApproval, WaitingForAnswer: t.WaitingForAnswer,
		Summary: cut(t.Summary, summaryChars), CreatedAt: t.CreatedAt, CompletedAt: t.CompletedAt}
	if t.Kind != model.TaskKindTask {
		b.Kind = t.Kind
	}
	b.DisplayStatus, b.Holdable = t.DisplayStatus, t.Holdable
	for _, a := range t.Actions {
		b.Actions = append(b.Actions, a.Trigger)
	}
	return b
}

func detail(t model.Task, includePrompt bool) TaskDetail {
	d := TaskDetail{TaskBrief: brief(t), Summary: capSummary(t.Summary), Error: t.Error, HoldUntil: t.HoldUntil,
		RunnerMachine: t.RunnerMachine, Branch: t.Branch, StartedAt: t.StartedAt,
		ApprovalStatus: t.ApprovalStatus, ApprovalNote: t.ApprovalNote, PlanPath: t.PlanPath}
	d.TaskBrief.Summary = ""
	if t.Status == model.TaskStatusOnHold {
		d.HeldFrom = t.PrevStatus
	}
	if includePrompt {
		d.Prompt = t.Prompt
	}
	return d
}

func briefs(ts []model.Task) []TaskBrief {
	out := make([]TaskBrief, len(ts))
	for i, t := range ts {
		out[i] = brief(t)
	}
	return out
}

// cut shortens s to at most n runes, marking the cut.
func cut(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

// capSummary returns s in full up to maxSummaryChars runes, else its first maxSummaryChars
// runes and a note saying how many more there were.
func capSummary(s string) string {
	r := []rune(s)
	if len(r) <= maxSummaryChars {
		return s
	}
	return string(r[:maxSummaryChars]) + fmt.Sprintf("\n\n[truncated, %d more characters]", len(r)-maxSummaryChars)
}

// summaryMessage says why get_task returns no summary: the task has not finished, or it
// finished without one. It is empty when there is a summary.
func summaryMessage(t model.Task) string {
	if strings.TrimSpace(t.Summary) != "" {
		return ""
	}
	switch t.Status {
	case model.TaskStatusDone, model.TaskStatusNeedsReview, model.TaskStatusCompleting:
		return fmt.Sprintf("Task %d is %s but has no summary.", t.ID, t.Status)
	case model.TaskStatusCancelled:
		return fmt.Sprintf("Task %d was cancelled; it has no summary.", t.ID)
	}
	return fmt.Sprintf("Task %d has no summary yet: it is %s. Its summary appears once it finishes.", t.ID, t.Status)
}

func clampLimit(limit, def int) int {
	if limit <= 0 {
		return def
	}
	return min(limit, maxLimit)
}

// filter keeps a task by app and project. App matches its name without case. Project is a
// project id, or part of its title without case.
type filter struct{ app, project string }

func (f filter) empty() bool { return f.app == "" && f.project == "" }

func (f filter) keep(t model.Task) bool {
	if f.app != "" && !strings.EqualFold(t.App, f.app) {
		return false
	}
	if f.project == "" {
		return true
	}
	if id, err := strconv.ParseInt(strings.TrimPrefix(f.project, "#"), 10, 64); err == nil {
		return t.ProjectID != nil && *t.ProjectID == id
	}
	return t.ProjectTitle != "" && strings.Contains(strings.ToLower(t.ProjectTitle), strings.ToLower(f.project))
}

func newFilter(app, project string) filter {
	return filter{app: strings.TrimSpace(app), project: strings.TrimSpace(project)}
}

// ListTasksInput is the list_tasks argument.
type ListTasksInput struct {
	App     string `json:"app,omitempty" jsonschema:"only this app (its folder name, e.g. claudio)"`
	Project string `json:"project,omitempty" jsonschema:"only this project: its id, or part of its title"`
	Status  string `json:"status,omitempty" jsonschema:"active (default: every unfinished task), all, draft, queued, running, completing, needs_review, on_hold, done or cancelled"`
	Limit   int    `json:"limit,omitempty" jsonschema:"most tasks to return, default 20, max 100"`
}

// TasksOutput is the result of list_tasks and search_tasks.
type TasksOutput struct {
	Count   int         `json:"count"`
	HasMore bool        `json:"has_more"`
	Tasks   []TaskBrief `json:"tasks"`
}

// GetTaskInput is the get_task argument.
type GetTaskInput struct {
	ID            int64 `json:"id" jsonschema:"the task id"`
	IncludePrompt bool  `json:"include_prompt,omitempty" jsonschema:"also return the task's full prompt (long)"`
}

// SearchTasksInput is the search_tasks argument.
type SearchTasksInput struct {
	Query   string `json:"query" jsonschema:"words to look for; typos and partial words match, and a number such as 203 or #203 finds that task id"`
	Scope   string `json:"scope,omitempty" jsonschema:"all (default), done (the iOS Completed tab) or active (unfinished tasks)"`
	App     string `json:"app,omitempty" jsonschema:"only this app"`
	Project string `json:"project,omitempty" jsonschema:"only this project: its id, or part of its title"`
	Limit   int    `json:"limit,omitempty" jsonschema:"most tasks to return, default 10, max 100"`
}

// AddTaskInput is the add_task argument.
type AddTaskInput struct {
	App     string `json:"app" jsonschema:"the app the task belongs to: its folder name (list_apps shows them), or \"New App\" to create a new app folder and private GitHub repo (name it in the prompt: \"App name: <kebab-case>\")"`
	Prompt  string `json:"prompt" jsonschema:"what to do, self-contained: an unattended session reads it with no other context"`
	Title   string `json:"title,omitempty" jsonschema:"short title; derived from the prompt when omitted"`
	Project string `json:"project,omitempty" jsonschema:"put it in this project of the app: its id or its title; omit to let the orchestrator place it"`
}

// TaskOutput is the result of get_task, add_task and approve_task.
type TaskOutput struct {
	Task    TaskDetail `json:"task"`
	Message string     `json:"message,omitempty"`
}

// ApproveTaskInput is the approve_task argument.
type ApproveTaskInput struct {
	ID int64 `json:"id" jsonschema:"the draft task's id"`
}

// ApproveProjectInput is the approve_project argument.
type ApproveProjectInput struct {
	ID int64 `json:"id" jsonschema:"the project's id"`
}

// ProjectBrief is one project.
type ProjectBrief struct {
	ID        int64     `json:"id"`
	App       string    `json:"app"`
	Title     string    `json:"title"`
	Status    string    `json:"status"`
	Approved  bool      `json:"approved"`
	CreatedAt time.Time `json:"created_at"`
}

func projectBrief(p model.Project) ProjectBrief {
	return ProjectBrief{ID: p.ID, App: p.App, Title: p.Title, Status: p.Status, Approved: p.Approved, CreatedAt: p.CreatedAt}
}

// ApproveProjectOutput is the approve_project result.
type ApproveProjectOutput struct {
	Project ProjectBrief `json:"project"`
	Queued  []TaskBrief  `json:"queued"`
	Message string       `json:"message"`
}

// ListAppsOutput is the list_apps result.
type ListAppsOutput struct {
	Apps []model.AppSummary `json:"apps"`
}

// ListProjectsInput is the list_projects argument.
type ListProjectsInput struct {
	App string `json:"app" jsonschema:"the app's folder name"`
}

// ListProjectsOutput is the list_projects result.
type ListProjectsOutput struct {
	Projects []ProjectBrief `json:"projects"`
}

// Register adds the connector's tools to s.
func Register(s *mcp.Server, c *Client) {
	ro := &mcp.ToolAnnotations{ReadOnlyHint: true}
	mcp.AddTool(s, &mcp.Tool{Name: "list_apps", Annotations: ro,
		Description: "List the Claudio apps that have tasks, with how many are draft, queued, running, waiting for an answer and needing review."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, ListAppsOutput, error) {
			apps, err := c.ListApps(ctx)
			if apps == nil {
				apps = []model.AppSummary{}
			}
			return nil, ListAppsOutput{Apps: apps}, err
		})
	mcp.AddTool(s, &mcp.Tool{Name: "list_projects", Annotations: ro,
		Description: "List an app's projects (groups of tasks), with their status and whether the user approved them."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in ListProjectsInput) (*mcp.CallToolResult, ListProjectsOutput, error) {
			out, err := listProjects(ctx, c, in)
			return nil, out, err
		})
	mcp.AddTool(s, &mcp.Tool{Name: "list_tasks", Annotations: ro,
		Description: "List Claudio tasks by status, newest first, optionally for one app or project. The default status, active, is every unfinished task (draft, queued, running, completing, needs_review, on_hold). needs_approval marks drafts waiting for the user to approve them. Each task's summary here is only a short preview (280 characters); to read a task's results, call get_task with its id."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in ListTasksInput) (*mcp.CallToolResult, TasksOutput, error) {
			out, err := listTasks(ctx, c, in)
			return nil, out, err
		})
	mcp.AddTool(s, &mcp.Tool{Name: "get_task", Annotations: ro,
		Description: "Get one task by its numeric id, with its results: the full summary (Markdown) the task wrote when it finished, plus status, project, error, runner and timestamps. Use it whenever the user asks what a task did, its results, outcome or summary (e.g. \"what are the results of task 39?\", \"#39\", \"task thirty nine\" → id 39). A task with no summary yet says so in message. Set include_prompt to also get its prompt."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in GetTaskInput) (*mcp.CallToolResult, TaskOutput, error) {
			out, err := getTask(ctx, c, in)
			return nil, out, err
		})
	mcp.AddTool(s, &mcp.Tool{Name: "search_tasks", Annotations: ro,
		Description: "Find tasks by words, the way the Claudio app's Completed tab search does: fuzzy (typos, partial words, accents) over title, project, app, branch, session, summary and prompt, best match first. A number such as 203 or #203 finds that task. Searches done and unfinished tasks unless scope says otherwise."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in SearchTasksInput) (*mcp.CallToolResult, TasksOutput, error) {
			out, err := searchTasks(ctx, c, in)
			return nil, out, err
		})
	mcp.AddTool(s, &mcp.Tool{Name: "add_task", Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
		Description: "Add a task to an app's Claudio queue. It starts as a draft, on hold for a few seconds so the user can still change it; then the orchestrator places it (in the given project, or as a dependency, follow-up or new project) and queues it or leaves it for approval. The prompt must stand alone: an unattended session runs it."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in AddTaskInput) (*mcp.CallToolResult, TaskOutput, error) {
			out, err := addTask(ctx, c, in)
			return nil, out, err
		})
	mcp.AddTool(s, &mcp.Tool{Name: "add_follow_up_task", Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
		Description: "Add a follow-up to an existing task, as the app's \"Add follow-up task\" button does (e.g. \"add a follow-up to task 39: ...\"). The new task goes to the same app; its prompt is the given text followed by the original's title, branch, summary and prompt. The follow-up is always linked to the original by a dependency edge, so the graph connects them; it waits on an original that is not done yet. Refuses cancelled or unknown tasks."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in AddFollowUpTaskInput) (*mcp.CallToolResult, FollowUpOutput, error) {
			out, err := addFollowUpTask(ctx, c, in)
			return nil, out, err
		})
	mcp.AddTool(s, &mcp.Tool{Name: "approve_task", Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
		Description: "Approve a draft task so it runs (draft -> queued), as approving it on the app's graph does. Refuses tasks that are not drafts, that are on_hold (just added, or the user is editing them), or that the orchestrator has not placed yet."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in ApproveTaskInput) (*mcp.CallToolResult, TaskOutput, error) {
			out, err := approveTask(ctx, c, in.ID)
			return nil, out, err
		})
	mcp.AddTool(s, &mcp.Tool{Name: "approve_project", Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false)},
		Description: "Approve a project: every draft task in it is queued, and tasks placed in it later are queued at once. Same as the app's Approve project button."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in ApproveProjectInput) (*mcp.CallToolResult, ApproveProjectOutput, error) {
			out, err := approveProject(ctx, c, in.ID)
			return nil, out, err
		})
}

// notFound turns a 404 from claudio-server into a plain sentence.
func notFound(err error, what string, id int64) error {
	var ae *apiError
	if errors.As(err, &ae) && ae.Code == 404 {
		return fmt.Errorf("no %s with id %d (it does not exist or was deleted)", what, id)
	}
	return err
}

func getTask(ctx context.Context, c *Client, in GetTaskInput) (TaskOutput, error) {
	if in.ID <= 0 {
		return TaskOutput{}, errors.New("id is required: the task's number, e.g. 39")
	}
	t, err := c.GetTask(ctx, in.ID)
	if err != nil {
		return TaskOutput{}, notFound(err, "task", in.ID)
	}
	return TaskOutput{Task: detail(t, in.IncludePrompt), Message: summaryMessage(t)}, nil
}

func listProjects(ctx context.Context, c *Client, in ListProjectsInput) (ListProjectsOutput, error) {
	app := strings.TrimSpace(in.App)
	if app == "" {
		return ListProjectsOutput{}, errors.New("app is required")
	}
	ps, err := c.ListProjects(ctx, app)
	if err != nil {
		return ListProjectsOutput{}, err
	}
	out := ListProjectsOutput{Projects: make([]ProjectBrief, len(ps))}
	for i, p := range ps {
		out.Projects[i] = projectBrief(p)
	}
	return out, nil
}

func listTasks(ctx context.Context, c *Client, in ListTasksInput) (TasksOutput, error) {
	limit := clampLimit(in.Limit, defaultListLimit)
	f := newFilter(in.App, in.Project)
	status := strings.ToLower(strings.TrimSpace(in.Status))
	var statuses []string
	switch status {
	case "", "active":
		statuses = model.ActiveTaskStatuses
	case "all":
		statuses = append(slices.Clone(model.ActiveTaskStatuses), model.TaskStatusDone)
	case model.TaskStatusDone, model.TaskStatusCancelled:
		statuses = []string{status}
	default:
		if !slices.Contains(model.ActiveTaskStatuses, status) {
			return TasksOutput{}, fmt.Errorf("unknown status %q: use active, all, %s, done or cancelled", in.Status, strings.Join(model.ActiveTaskStatuses, ", "))
		}
		statuses = []string{status}
	}
	var kept []model.Task
	for _, st := range statuses {
		if st == model.TaskStatusDone {
			continue // read below, newest first, only as far as needed
		}
		ts, err := c.ListTasks(ctx, st)
		if err != nil {
			return TasksOutput{}, err
		}
		for _, t := range ts {
			if f.keep(t) {
				kept = append(kept, t)
			}
		}
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].ID > kept[j].ID })
	if slices.Contains(statuses, model.TaskStatusDone) && len(kept) <= limit {
		done, more, err := doneTasks(ctx, c, f, limit+1-len(kept))
		if err != nil {
			return TasksOutput{}, err
		}
		kept = append(kept, done...)
		if more && len(kept) <= limit {
			// Ran out of pages before the limit filled: say there may be more.
			return TasksOutput{Count: len(kept), HasMore: true, Tasks: briefs(kept)}, nil
		}
	}
	out := TasksOutput{HasMore: len(kept) > limit}
	if out.HasMore {
		kept = kept[:limit]
	}
	out.Count, out.Tasks = len(kept), briefs(kept)
	return out, nil
}

// doneTasks reads done tasks newest first until want of them pass f, or maxDonePages pages.
// more is true when done tasks were left unread.
func doneTasks(ctx context.Context, c *Client, f filter, want int) (out []model.Task, more bool, err error) {
	before := ""
	for range maxDonePages {
		page, err := c.DoneTasksPage(ctx, donePageSize, before)
		if err != nil {
			return nil, false, err
		}
		for _, t := range page.Tasks {
			if f.keep(t) {
				out = append(out, t)
			}
		}
		if !page.HasMore {
			return out, false, nil
		}
		if len(out) >= want {
			return out, true, nil
		}
		before = page.NextCursor
	}
	return out, true, nil
}

func searchTasks(ctx context.Context, c *Client, in SearchTasksInput) (TasksOutput, error) {
	query := strings.TrimSpace(in.Query)
	if query == "" {
		return TasksOutput{}, errors.New("query is required")
	}
	scope := strings.ToLower(strings.TrimSpace(in.Scope))
	switch scope {
	case "":
		scope = "all"
	case "all", "done", "active":
	default:
		return TasksOutput{}, fmt.Errorf("unknown scope %q: use all, done or active", in.Scope)
	}
	limit := clampLimit(in.Limit, defaultSearchLimit)
	f := newFilter(in.App, in.Project)
	pageSize := limit + 1
	if !f.empty() {
		pageSize = donePageSize
	}
	var kept []model.Task
	before := ""
	for range maxDonePages {
		page, err := c.SearchTasks(ctx, query, scope, pageSize, before)
		if err != nil {
			return TasksOutput{}, err
		}
		for _, t := range page.Tasks {
			if f.keep(t) {
				kept = append(kept, t)
			}
		}
		if len(kept) > limit {
			break
		}
		if !page.HasMore {
			break
		}
		before = page.NextCursor
	}
	out := TasksOutput{HasMore: len(kept) > limit}
	if out.HasMore {
		kept = kept[:limit]
	}
	out.Count, out.Tasks = len(kept), briefs(kept)
	return out, nil
}

// resolveApp returns the app's canonical name among the apps with tasks and the app folders.
// With neither list available it takes the name as given.
func resolveApp(ctx context.Context, c *Client, app string) (string, error) {
	if apppicker.IsNewApp(app) {
		return apppicker.NewAppName, nil // the runner creates its folder and repo at launch
	}
	apps, err := c.ListApps(ctx)
	if err != nil {
		return "", err
	}
	folders, err := c.AppFolders(ctx)
	if err != nil {
		return "", err
	}
	known := make([]string, 0, len(apps)+len(folders))
	for _, a := range apps {
		known = append(known, a.App)
	}
	known = append(known, folders...)
	if len(known) == 0 {
		return app, nil
	}
	for _, k := range known {
		if strings.EqualFold(k, app) {
			return k, nil
		}
	}
	slices.Sort(known)
	return "", fmt.Errorf("unknown app %q; known apps: %s", app, strings.Join(slices.Compact(known), ", "))
}

// resolveProject finds one of the app's projects by id or title: an exact title first
// (without case), else the only title that contains it.
func resolveProject(ctx context.Context, c *Client, app, project string) (int64, error) {
	ps, err := c.ListProjects(ctx, app)
	if err != nil {
		return 0, err
	}
	if id, err := strconv.ParseInt(strings.TrimPrefix(project, "#"), 10, 64); err == nil {
		for _, p := range ps {
			if p.ID == id {
				return id, nil
			}
		}
		return 0, fmt.Errorf("app %s has no project %d", app, id)
	}
	var partial []model.Project
	for _, p := range ps {
		if strings.EqualFold(p.Title, project) {
			return p.ID, nil
		}
		if strings.Contains(strings.ToLower(p.Title), strings.ToLower(project)) {
			partial = append(partial, p)
		}
	}
	switch len(partial) {
	case 1:
		return partial[0].ID, nil
	case 0:
		return 0, fmt.Errorf("app %s has no project matching %q (list_projects shows them)", app, project)
	}
	names := make([]string, len(partial))
	for i, p := range partial {
		names[i] = fmt.Sprintf("%d %q", p.ID, p.Title)
	}
	return 0, fmt.Errorf("%q matches several projects of %s: %s; give the id", project, app, strings.Join(names, ", "))
}

func addTask(ctx context.Context, c *Client, in AddTaskInput) (TaskOutput, error) {
	app, prompt := strings.TrimSpace(in.App), strings.TrimSpace(in.Prompt)
	if app == "" || prompt == "" {
		return TaskOutput{}, errors.New("app and prompt are required")
	}
	app, err := resolveApp(ctx, c, app)
	if err != nil {
		return TaskOutput{}, err
	}
	req := model.CreateTaskRequest{App: app, Title: strings.TrimSpace(in.Title), Prompt: prompt}
	if p := strings.TrimSpace(in.Project); p != "" {
		id, err := resolveProject(ctx, c, app, p)
		if err != nil {
			return TaskOutput{}, err
		}
		req.ProjectID = &id
	}
	t, err := c.CreateTask(ctx, req)
	if err != nil {
		return TaskOutput{}, err
	}
	as := addedAs(t)
	msg := fmt.Sprintf("Added task %d to %s %s; the orchestrator will place it and queue it or leave it for approval.", t.ID, t.App, as)
	if req.ProjectID != nil {
		msg = fmt.Sprintf("Added task %d to project %d of %s %s; the orchestrator will wire it in, and it runs once the project is approved.", t.ID, *req.ProjectID, t.App, as)
	}
	return TaskOutput{Task: detail(t, false), Message: msg}, nil
}

// addedAs says how a task just created starts. It may be on hold first (model.NewTaskHold).
func addedAs(t model.Task) string {
	if t.Status == model.TaskStatusOnHold {
		return fmt.Sprintf("as a draft, on hold for about %d seconds so the user can still open and change it", int(model.NewTaskHold.Seconds()))
	}
	return "as a " + t.Status
}

func approveTask(ctx context.Context, c *Client, id int64) (TaskOutput, error) {
	t, err := c.GetTask(ctx, id)
	if err != nil {
		return TaskOutput{}, notFound(err, "task", id)
	}
	switch {
	case t.RevisionReviewID != nil:
		return TaskOutput{}, fmt.Errorf("task %d waits for the user's decision on review #%d, which proposes changes to its project because of it; decide that review in the app", id, *t.RevisionReviewID)
	case t.Status == model.TaskStatusOnHold && t.OrchestratorNeeded:
		return TaskOutput{}, fmt.Errorf("task %d is on hold: it was just added, or the user has it open in the app. The orchestrator places it once the hold ends; then it is queued or asks for approval", id)
	case t.Status == model.TaskStatusOnHold:
		return TaskOutput{}, fmt.Errorf("task %d is on hold: the user is editing it in the app; approve it there once they are done", id)
	case t.Status != model.TaskStatusDraft:
		return TaskOutput{}, fmt.Errorf("task %d is %s, not a draft: only drafts can be approved", id, t.Status)
	case t.OrchestratorNeeded && t.ProjectID == nil:
		return TaskOutput{}, fmt.Errorf("task %d is waiting for the orchestrator to place it; it is queued or asks for approval once placed", id)
	case !slices.ContainsFunc(t.Actions, func(a model.TaskAction) bool { return a.Trigger == "approve" }):
		return TaskOutput{}, fmt.Errorf("task %d is %s, not a draft: only drafts can be approved", id, t.Status)
	}
	t, err = c.ApproveTask(ctx, id)
	if err != nil {
		return TaskOutput{}, err
	}
	msg := fmt.Sprintf("Approved task %d: it is queued and runs once its dependencies are done.", id)
	if t.Status == model.TaskStatusOnHold { // opened in an editor since the check above
		msg = fmt.Sprintf("Approved task %d: it is open in the app, so it is queued once the editor closes and runs once its dependencies are done.", id)
	}
	return TaskOutput{Task: detail(t, false), Message: msg}, nil
}

func approveProject(ctx context.Context, c *Client, id int64) (ApproveProjectOutput, error) {
	res, err := c.ApproveProject(ctx, id)
	if err != nil {
		return ApproveProjectOutput{}, notFound(err, "project", id)
	}
	out := ApproveProjectOutput{Project: projectBrief(res.Project), Queued: briefs(res.Tasks)}
	if len(res.Tasks) == 0 {
		out.Message = fmt.Sprintf("Approved project %d; it had no drafts to queue. Tasks placed in it later are queued at once.", id)
	} else {
		out.Message = fmt.Sprintf("Approved project %d and queued %d draft task(s).", id, len(res.Tasks))
	}
	return out, nil
}
