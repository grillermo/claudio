// Package model holds the types shared by the server, the proxy and the app's JSON.
package model

import "time"

// Option is one choice of a multiple-choice question.
type Option struct {
	Label       string `json:"label" jsonschema:"short label shown on the button"`
	Description string `json:"description,omitempty" jsonschema:"one line explaining the option"`
}

// QuestionInput is one question as a session asks it.
type QuestionInput struct {
	Question    string   `json:"question" jsonschema:"the full question"`
	Header      string   `json:"header" jsonschema:"very short label, at most 12 characters"`
	Options     []Option `json:"options" jsonschema:"2 to 4 choices; may be empty for a free-text question"`
	MultiSelect bool     `json:"multiSelect" jsonschema:"true when several options may be chosen"`
}

// Answer is what the user decided. At least one of Selected or Text is set.
type Answer struct {
	Selected []string `json:"selected,omitempty"`
	Note     string   `json:"note,omitempty"`
	Text     string   `json:"text,omitempty"`
	Source   string   `json:"source"` // "app" or "terminal"
}

// Session identifies one running claudio-proxy (one Claude Code session).
type Session struct {
	ID      string `json:"id"`
	Machine string `json:"machine"`
	Cwd     string `json:"cwd"`
}

// Question is a stored card.
type Question struct {
	ID            int64      `json:"id"`
	SessionID     string     `json:"session_id"`
	TaskID        *int64     `json:"task_id,omitempty"`
	Machine       string     `json:"machine"`
	Cwd           string     `json:"cwd"`
	App           string     `json:"app"`
	LegacyProject string     `json:"project,omitempty"` // old name of App; see compat.go
	Question      string     `json:"question"`
	Header        string     `json:"header"`
	Options       []Option   `json:"options"`
	MultiSelect   bool       `json:"multi_select"`
	Summary       string     `json:"summary"`
	Attention     string     `json:"attention"`
	Status        string     `json:"status"` // "open" or "answered"
	Stale         bool       `json:"stale"`  // session sent no heartbeat for StaleAfter
	Answer        *Answer    `json:"answer,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	AnsweredAt    *time.Time `json:"answered_at,omitempty"`
}

// AskRequest is the body of POST /api/questions.
type AskRequest struct {
	Session   Session         `json:"session"`
	TaskID    *int64          `json:"task_id,omitempty"`
	Summary   string          `json:"summary"`
	Attention string          `json:"attention"`
	Questions []QuestionInput `json:"questions"`
}

// Event is pushed to app clients over the WebSocket.
type Event struct {
	Type       string      `json:"type"` // question.{created,updated}, task.{created,updated}, dependency.{created,deleted}
	Question   *Question   `json:"question,omitempty"`
	Task       *Task       `json:"task,omitempty"`
	Dependency *Dependency `json:"dependency,omitempty"`
}

const (
	StatusOpen     = "open"
	StatusAnswered = "answered"

	// StaleAfter is how long a session may go without a heartbeat before its cards show as stale.
	StaleAfter = 2 * time.Minute
	// ReattachWindow is how long an answered question can be picked up again by an identical ask.
	ReattachWindow = 24 * time.Hour
)

// Device is an APNs-registered client device.
type Device struct {
	Token       string `json:"token"`
	Environment string `json:"environment"` // "sandbox" or "production"
	Platform    string `json:"platform"`    // "ios" or "macos"
}

const (
	TaskStatusDraft       = "draft"
	TaskStatusQueued      = "queued"
	TaskStatusRunning     = "running"
	TaskStatusCompleting  = "completing"
	TaskStatusDone        = "done"
	TaskStatusNeedsReview = "needs_review"
	TaskStatusCancelled   = "cancelled"

	DepKindTask     = "task"
	DepKindQuestion = "question"

	DepSourceOrchestrator = "orchestrator"
	DepSourceUser         = "user"
)

// Task is a queued or running prompt for an app (a repo, ~/c/<app>).
type Task struct {
	ID                 int64      `json:"id"`
	App                string     `json:"app"`
	LegacyProject      string     `json:"project,omitempty"` // old name of App; see compat.go
	Title              string     `json:"title"`
	Prompt             string     `json:"prompt"`
	Status             string     `json:"status"`
	WaitingForAnswer   bool       `json:"waiting_for_answer"`
	OrchestratorNeeded bool       `json:"orchestrator_needed"`
	OrchestratorError  string     `json:"orchestrator_error,omitempty"`
	RunnerMachine      string     `json:"runner_machine,omitempty"`
	WorktreePath       string     `json:"worktree_path,omitempty"`
	Branch             string     `json:"branch,omitempty"`
	TmuxSession        string     `json:"tmux_session,omitempty"`
	Summary            string     `json:"summary,omitempty"`
	Error              string     `json:"error,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	StartedAt          *time.Time `json:"started_at,omitempty"`
	CompletedAt        *time.Time `json:"completed_at,omitempty"`
}

// Dependency is a directed edge (dep_kind, dep_id) -> task_id.
type Dependency struct {
	ID        int64     `json:"id"`
	TaskID    int64     `json:"task_id"`
	DepKind   string    `json:"dep_kind"` // "task" or "question"
	DepID     int64     `json:"dep_id"`
	Source    string    `json:"source"` // "orchestrator" or "user"
	Reason    string    `json:"reason,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// GraphNode is a first-class node on an app's dependency graph (task or question).
type GraphNode struct {
	Kind     string    `json:"kind"` // "task" or "question"
	ID       int64     `json:"id"`
	Task     *Task     `json:"task,omitempty"`
	Question *Question `json:"question,omitempty"`
}

// GraphEdge is a directed edge on an app's dependency graph.
type GraphEdge struct {
	ID       int64  `json:"id,omitempty"` // 0 for derived asking_task -> question links
	FromKind string `json:"from_kind"`    // "task" or "question"
	FromID   int64  `json:"from_id"`
	ToKind   string `json:"to_kind"` // "task" or "question"
	ToID     int64  `json:"to_id"`
	Source   string `json:"source"` // "orchestrator", "user", or "asked_by"
	Reason   string `json:"reason,omitempty"`
}

// AppSummary lists counts for one app on the Apps tab.
type AppSummary struct {
	App              string `json:"app"`
	Draft            int    `json:"draft"`
	Queued           int    `json:"queued"`
	Running          int    `json:"running"`
	WaitingForAnswer int    `json:"waiting_for_answer"`
	NeedsReview      int    `json:"needs_review"`
	OpenQuestions    int    `json:"open_questions"`
}

// AppGraph is the response of GET /api/apps/{app}/graph.
type AppGraph struct {
	App           string      `json:"app"`
	LegacyProject string      `json:"project,omitempty"` // old name of App; see compat.go
	Nodes         []GraphNode `json:"nodes"`
	Edges         []GraphEdge `json:"edges"`
}

// CreateTaskRequest is the body of POST /api/tasks.
type CreateTaskRequest struct {
	App           string `json:"app"`
	LegacyProject string `json:"project,omitempty"` // old name of App; see compat.go
	Title         string `json:"title,omitempty"`
	Prompt        string `json:"prompt"`
}

// UpdateTaskRequest is the body of PATCH /api/tasks/{id}.
type UpdateTaskRequest struct {
	Title  *string `json:"title,omitempty"`
	Prompt *string `json:"prompt,omitempty"`
	Status *string `json:"status,omitempty"`
}

// AddDependencyRequest is the body of POST /api/tasks/{id}/dependencies.
type AddDependencyRequest struct {
	DepKind string `json:"dep_kind"` // "task" or "question"
	DepID   int64  `json:"dep_id"`
	Source  string `json:"source,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// OrchestrateRequest is the body of POST /api/apps/{app}/orchestrate.
type OrchestrateRequest struct {
	DocumentPath string `json:"document_path,omitempty"`
	Summary      string `json:"summary,omitempty"`
}

// OrchestrateJob is a queued orchestrator run for claudio-runner.
type OrchestrateJob struct {
	ID            int64     `json:"id"`
	App           string    `json:"app"`
	LegacyProject string    `json:"project,omitempty"` // old name of App; see compat.go
	DocumentPath  string    `json:"document_path,omitempty"`
	Summary       string    `json:"summary,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
}

// SuggestedTask is a new draft task created by the orchestrator when splitting a plan/prompt.
type SuggestedTask struct {
	ClientID string `json:"client_id"`
	Title    string `json:"title"`
	Prompt   string `json:"prompt"`
}

// SuggestedEdge connects either new client_ids or existing task/question IDs.
type SuggestedEdge struct {
	FromKind     string `json:"from_kind"` // "task" or "question"
	FromID       int64  `json:"from_id,omitempty"`
	FromClientID string `json:"from_client_id,omitempty"`
	ToID         int64  `json:"to_id,omitempty"`
	ToClientID   string `json:"to_client_id,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

// SuggestionsRequest is the body of POST /api/apps/{app}/suggestions.
type SuggestionsRequest struct {
	JobID         int64            `json:"job_id,omitempty"`
	ReplaceTaskID *int64           `json:"replace_task_id,omitempty"`
	NewTasks      []SuggestedTask  `json:"new_tasks,omitempty"`
	Edges         []SuggestedEdge  `json:"edges,omitempty"`
	Titles        map[int64]string `json:"titles,omitempty"`
	Error         string           `json:"error,omitempty"`
}

// ClaimRequest is the body of POST /api/tasks/{id}/claim.
type ClaimRequest struct {
	RunnerMachine string `json:"runner_machine"`
	WorktreePath  string `json:"worktree_path"`
	Branch        string `json:"branch"`
	TmuxSession   string `json:"tmux_session"`
}

// CompleteRequest is the body of POST /api/tasks/{id}/complete.
type CompleteRequest struct {
	Summary string `json:"summary,omitempty"`
}

// MergedRequest is the body of POST /api/tasks/{id}/merged.
type MergedRequest struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// RunnerWork is returned by GET /api/runner/next.
type RunnerWork struct {
	Kind           string          `json:"kind"` // "none", "orchestrate", "merge", "run"
	OrchestrateJob *OrchestrateJob `json:"orchestrate_job,omitempty"`
	Task           *Task           `json:"task,omitempty"`
	UpstreamTasks  []Task          `json:"upstream_tasks,omitempty"`
	UpstreamQs     []Question      `json:"upstream_questions,omitempty"`
}
