// Package model holds the types shared by the server, the proxy and the app's JSON.
package model

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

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
	ProjectID     *int64     `json:"project_id,omitempty"`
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
	Status        string     `json:"status"`            // "open" or "answered"
	Stale         bool       `json:"stale"`             // session sent no heartbeat for StaleAfter
	Deleted       bool       `json:"deleted,omitempty"` // soft-deleted; only populated by GetAsked
	Answer        *Answer    `json:"answer,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	AnsweredAt    *time.Time `json:"answered_at,omitempty"`
}

// AskRequest is the body of POST /api/questions.
type AskRequest struct {
	Session   Session         `json:"session"`
	TaskID    *int64          `json:"task_id,omitempty"`
	ProjectID *int64          `json:"project_id,omitempty"`
	Summary   string          `json:"summary"`
	Attention string          `json:"attention"`
	Questions []QuestionInput `json:"questions"`
}

// Event is pushed to app clients over the WebSocket.
type Event struct {
	Type       string      `json:"type"` // question.{created,updated,deleted}, task.{created,updated}, dependency.{created,deleted}, orchestrate.{queued,updated}, settings.updated, review.{created,updated,deleted}, review.annotation.{created,updated,deleted}, task_views.updated, notification.{created,updated}, notifications.read_all, loop.{updated,deleted}, app.version
	Question   *Question   `json:"question,omitempty"`
	Task       *Task       `json:"task,omitempty"`
	Dependency *Dependency `json:"dependency,omitempty"`
	// Loop is set on loop.updated and loop.deleted.
	Loop *Loop `json:"loop,omitempty"`
	// OrchestrateJob is set on orchestrate.queued and orchestrate.updated.
	OrchestrateJob *OrchestrateJob `json:"orchestrate_job,omitempty"`
	// Settings is set on settings.updated after PUT /api/settings/models.
	Settings *ModelSettings `json:"settings,omitempty"`
	// AvailableModels is set on settings.updated when the runner publishes changed model
	// lists, or records a model warning.
	AvailableModels *AvailableModels `json:"available_models,omitempty"`
	// AgentSettings is set on settings.updated after PUT /api/settings/agents.
	AgentSettings *AgentSettings `json:"agent_settings,omitempty"`
	// Review is set on review.created, review.updated and review.deleted. It carries no
	// Content, Blocks or Annotations: clients refetch GET /api/reviews/{id} for those.
	Review *Review `json:"review,omitempty"`
	// ReviewAnnotation is set on review.annotation.created, .updated and .deleted.
	ReviewAnnotation *ReviewAnnotation `json:"review_annotation,omitempty"`
	// TaskViews is set on task_views.updated: the marks one device just added.
	TaskViews *TaskViews `json:"task_views,omitempty"`
	// Notification is set on notification.created and notification.updated.
	Notification *BellNotification `json:"notification,omitempty"`
	// UnreadCount is set on notification.created, notification.updated and notifications.read_all.
	UnreadCount *int `json:"unread_count,omitempty"`
	// IOSVersion is set on app.version: the latest published iOS version, e.g. "0.47.0".
	IOSVersion string `json:"ios_version,omitempty"`
}

// TaskViews are the done tasks the user has seen, on any device (GET and POST /api/task-views).
type TaskViews struct {
	Viewed []int64 `json:"viewed"` // the row was on screen
	Opened []int64 `json:"opened"` // the details were opened
	// Baseline is when the user began using these marks (unix seconds): older tasks count as viewed.
	Baseline int64 `json:"baseline,omitempty"`
	// ViewedBefore is a monotonic watermark set by "Mark all as read" (unix seconds): tasks
	// completed at or before it count as viewed even if evicted past the ID cap.
	ViewedBefore int64 `json:"viewed_before,omitempty"`
}

// Agent names used in AvailableModels and ModelWarning.
const (
	AgentClaude = "claude"
	AgentAgy    = "agy"
)

// AvailableModels is the body of POST /api/settings/models/available and the response of
// GET /api/settings/models/available: the model ids and effort levels each agent CLI
// reports on the runner machine (see docs/agent-model-lists.md). Lists are never null.
type AvailableModels struct {
	Claude []string `json:"claude"`
	// ClaudeLabels maps Claude model ids in Claude to their `/model` picker display names
	// (optional; omitted when using the fallback alias list or an older runner/server).
	ClaudeLabels map[string]string `json:"claude_labels,omitempty"`
	Agy          []string          `json:"agy"`
	Efforts      AgentEfforts      `json:"efforts"`
	// Sources says where each list came from, e.g. "claude model-catalog", "agy models" or "fallback".
	Sources   map[string]string `json:"sources,omitempty"`
	FetchedAt *time.Time        `json:"fetched_at"`
	// ModelWarning is the last configured model an agent rejected (GET only; ignored on POST).
	ModelWarning *ModelWarning `json:"model_warning"`
}

// claudeModelID matches a full Claude model name such as claude-opus-5-5 or
// claude-sonnet-4-6[1m]. Claude Code has no command that lists models, so its list holds
// only aliases, and a full name is accepted by shape (see docs/agent-model-lists.md).
var claudeModelID = regexp.MustCompile(`^claude-[a-z0-9]+(?:[-.][a-z0-9]+)*(?:\[1m\])?$`)

// IsClaudeModelID reports whether m looks like a full Claude model name.
func IsClaudeModelID(m string) bool { return claudeModelID.MatchString(m) }

// Allows reports whether model m may be configured for agent: always when m is empty or the
// agent's list is empty (nothing discovered yet), else when m is in the list. For Claude a
// full model name (IsClaudeModelID) is also allowed, since its list is aliases only.
func (a AvailableModels) Allows(agent, m string) bool {
	list := a.Agy
	if agent == AgentClaude {
		list = a.Claude
	}
	if m == "" || len(list) == 0 || slices.Contains(list, m) {
		return true
	}
	return agent == AgentClaude && IsClaudeModelID(m)
}

// AgentEfforts lists the --effort levels each agent accepts.
type AgentEfforts struct {
	Claude []string `json:"claude"`
	Agy    []string `json:"agy"`
}

// Normalize replaces nil lists with empty ones so they encode as [].
func (a *AvailableModels) Normalize() {
	for _, l := range []*[]string{&a.Claude, &a.Agy, &a.Efforts.Claude, &a.Efforts.Agy} {
		if *l == nil {
			*l = []string{}
		}
	}
}

// ModelWarning records a configured model that an agent rejected (discontinued, renamed or
// never valid) and the model the runner launched with instead. It is the body of
// POST /api/settings/models/warning and appears as model_warning on
// GET /api/settings/models/available until the model settings are next saved.
type ModelWarning struct {
	Agent    string    `json:"agent"` // claude or agy
	Model    string    `json:"model"`
	Fallback string    `json:"fallback"` // "" means the agent's own default
	TaskID   int64     `json:"task_id,omitempty"`
	Message  string    `json:"message"`
	At       time.Time `json:"at"`
}

// ModelSettings holds configurable per-kind model and effort overrides for task launches.
// Empty strings mean unset (the runner falls back to its CLI flags / env vars).
type ModelSettings struct {
	PlanModel        string `json:"plan_model"`
	PlanEffort       string `json:"plan_effort"`
	ExecuteModel     string `json:"execute_model"`
	ExecuteEffort    string `json:"execute_effort"`
	AgyPlanModel     string `json:"agy_plan_model"`
	AgyPlanEffort    string `json:"agy_plan_effort"`
	AgyExecuteModel  string `json:"agy_execute_model"`
	AgyExecuteEffort string `json:"agy_execute_effort"`
	AgyTaskModel     string `json:"agy_task_model"`
	// Explainer tasks run on agy only, so they have no Claude pair.
	AgyExplainerModel  string `json:"agy_explainer_model"`
	AgyExplainerEffort string `json:"agy_explainer_effort"`
}

// ExplainerSettings is GET/PUT /api/settings/explainer. Profile describes the person explainer
// tasks explain things to; the runner adds it to the launched prompt, never to Task.Prompt.
type ExplainerSettings struct {
	Profile string `json:"profile"`
}

// UpdateExplainerSettingsRequest is the body of PUT /api/settings/explainer; an empty Profile
// clears it.
type UpdateExplainerSettingsRequest struct {
	Profile *string `json:"profile"`
}

// Where the effective cap on running agents comes from, in resolution order.
const (
	AgentCapSetting = "setting" // the max_agents setting (PUT /api/settings/agents)
	AgentCapEnv     = "env"     // CLAUDIO_MAX_AGENTS on the server
	AgentCapDefault = "default" // api.DefaultMaxAgents
)

// AgentSettings is GET/PUT /api/settings/agents: the max_agents setting (0 when unset), the
// cap the server enforces now, and which of setting, env or default it came from.
type AgentSettings struct {
	MaxAgents int    `json:"max_agents"`
	Effective int    `json:"effective"`
	Source    string `json:"source"`
}

// UpdateAgentSettingsRequest is the body of PUT /api/settings/agents. MaxAgents 0 clears the
// setting, falling back to CLAUDIO_MAX_AGENTS or the default.
type UpdateAgentSettingsRequest struct {
	MaxAgents *int `json:"max_agents"`
}

// UpdateModelSettingsRequest is the body of PUT /api/settings/models.
// Nil fields are left unchanged; non-nil fields (including empty string) are saved.
type UpdateModelSettingsRequest struct {
	PlanModel        *string `json:"plan_model,omitempty"`
	PlanEffort       *string `json:"plan_effort,omitempty"`
	ExecuteModel     *string `json:"execute_model,omitempty"`
	ExecuteEffort    *string `json:"execute_effort,omitempty"`
	AgyPlanModel     *string `json:"agy_plan_model,omitempty"`
	AgyPlanEffort    *string `json:"agy_plan_effort,omitempty"`
	AgyExecuteModel  *string `json:"agy_execute_model,omitempty"`
	AgyExecuteEffort *string `json:"agy_execute_effort,omitempty"`
	AgyTaskModel     *string `json:"agy_task_model,omitempty"`

	AgyExplainerModel  *string `json:"agy_explainer_model,omitempty"`
	AgyExplainerEffort *string `json:"agy_explainer_effort,omitempty"`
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
	// TaskStatusOnHold is a draft or queued task the user is editing in the app, or one that was
	// just added (NewTaskHold): nothing runs,
	// approves, places or replaces it until it is released (POST /api/tasks/{id}/release) or
	// its lease (HoldUntil) runs out. PrevStatus is the status it goes back to.
	TaskStatusOnHold = "on_hold"

	// DefaultHoldLease is how long a hold lasts unless the app refreshes it.
	DefaultHoldLease = 10 * time.Minute
	// NewTaskHold is how long a task added through the API is on hold before the orchestrator may
	// pick it up: time to open it and fix what was forgotten.
	NewTaskHold = 10 * time.Second
	// NewTaskHolder is the holder of that lease. Clients may not use it, so no editor's release
	// ends the window early.
	NewTaskHolder = "server:new-task"
	// MaxHoldLease caps the lease a hold request may ask for.
	MaxHoldLease = time.Hour

	TaskKindTask    = "task"    // a plain prompt
	TaskKindPlan    = "plan"    // writes the plan at PlanPath
	TaskKindExecute = "execute" // carries out the plan at PlanPath
	TaskKindDeploy  = "deploy"  // the project's final task: integrate, deploy, notify
	// TaskKindExplainer explains something to the user and changes nothing. It runs on agy, or on
	// Claude when agy cannot run it.
	TaskKindExplainer = "explainer"

	ProjectStatusDraft  = "draft"  // nothing approved yet
	ProjectStatusActive = "active" // work left before the final task
	ProjectStatusDone   = "done"   // the final task can run, or has run

	PlacementIndependent = "independent" // starts a new project
	PlacementDependency  = "dependency"  // joins a project; some of its unstarted tasks wait on it
	PlacementFollowUp    = "follow_up"   // joins a project and waits on some of its tasks

	DepKindTask     = "task"
	DepKindQuestion = "question"

	DepSourceOrchestrator = "orchestrator"
	DepSourceUser         = "user"
)

// ActiveTaskStatuses are the statuses of tasks that are neither done nor cancelled: what a
// search with status=active covers (GET /api/tasks?status=active&q=...).
var ActiveTaskStatuses = []string{TaskStatusDraft, TaskStatusQueued, TaskStatusRunning,
	TaskStatusCompleting, TaskStatusNeedsReview, TaskStatusOnHold}

var taskModelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._\[\]-]{0,127}$`)

// ValidModelName reports whether m is empty or a valid CLI model identifier/alias
// (such as "sonnet", "claude-sonnet-4-6", or "claude-sonnet-4-6[1m]"), at most 128 characters.
func ValidModelName(m string) bool {
	return m == "" || taskModelPattern.MatchString(m)
}

// Task is a queued or running prompt for an app (a repo, ~/c/<app>).
type Task struct {
	ID            int64  `json:"id"`
	App           string `json:"app"`
	LegacyProject string `json:"project,omitempty"` // old name of App; see compat.go
	ProjectID     *int64 `json:"project_id,omitempty"`
	ProjectTitle  string `json:"project_title,omitempty"` // read only: the title of its project, the project's name
	Kind          string `json:"kind"`                    // TaskKind*
	PlanPath      string `json:"plan_path,omitempty"`     // the plan a plan task writes or an execute task reads
	Title         string `json:"title"`
	Prompt        string `json:"prompt"`
	// Images are what the user attached to the request, in paste order, without Ref. A task that
	// replaces a draft inherits them.
	Images             []ReviewImage `json:"images,omitempty"`
	Status             string        `json:"status"`
	PrevStatus         string        `json:"prev_status,omitempty"` // on_hold only: the status a release restores
	HoldUntil          *time.Time    `json:"hold_until,omitempty"`  // on_hold only: when the hold lapses by itself
	WaitingForAnswer   bool          `json:"waiting_for_answer"`
	OrchestratorNeeded bool          `json:"orchestrator_needed"`
	OrchestratorError  string        `json:"orchestrator_error,omitempty"`
	AppConfirmed       bool          `json:"app_confirmed,omitempty"` // the user settled its app: it was moved, or kept when a pass asked. No pass asks or moves it again
	RunnerMachine      string        `json:"runner_machine,omitempty"`
	WorktreePath       string        `json:"worktree_path,omitempty"`
	Branch             string        `json:"branch,omitempty"`
	TmuxSession        string        `json:"tmux_session,omitempty"`
	Summary            string        `json:"summary,omitempty"`
	// Commits are the hashes a successful merge added to main, oldest first; empty for a task
	// not merged that way (not done yet, or a needs_review resolved by hand). A follow-up task
	// can point an agent at exactly these, instead of a fuzzy summary of what changed.
	Commits        []string   `json:"commits,omitempty"`
	Error          string     `json:"error,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	CompletedAt    *time.Time `json:"completed_at,omitempty"`
	ApprovalStatus string     `json:"approval_status,omitempty"` // TaskApproval*; set by a review decision
	ApprovalNote   string     `json:"approval_note,omitempty"`
	ApprovedAt     *time.Time `json:"approved_at,omitempty"`
	// Model and Effort are optional per-task overrides configured when the task is created
	// (for example by a loop run or add_loop_task). A task with Model set always runs on
	// Claude with that model and never on agy. Distinct from ModelRequested, which is what
	// the runner passed at claim time.
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
	// LoopID and LoopSlug are read-only, set when this task IS a loop run's own task.
	LoopID   *int64 `json:"loop_id,omitempty"`
	LoopSlug string `json:"loop_slug,omitempty"`
	// LoopRunID is the loop run this task comes from, and LoopPart how (LoopPart*): nil and "" for
	// a normal task. Read only: the server sets both when it creates the task, whatever app it is in.
	// Unlike LoopID, they are also set on the tasks a run created and on follow-up work.
	LoopRunID *int64 `json:"loop_run_id,omitempty"`
	LoopPart  string `json:"loop_part,omitempty"`
	// Which agent and model work on the task, for the details of a running one (task #673; no
	// other run data belongs here, see decision D9 of the run statistics spec). ModelRequested
	// is the --model the runner passed at claim, often an alias and empty for the agent's
	// default. ModelObserved is what the session's latest call really used, as the runner last
	// reported it (PUT /api/tasks/{id}/model); a new claim clears it.
	Agent          string `json:"agent,omitempty"` // claude or agy
	ModelRequested string `json:"model_requested,omitempty"`
	ModelObserved  string `json:"model_observed,omitempty"`
	// Account is the email of the Claude account the session's latest call ran on, reported
	// with ModelObserved. It stays after the task finishes and a new claim clears it; empty
	// when not known and for agy.
	Account string `json:"account,omitempty"`
	// Priority orders the queued tasks that are ready to run: the highest first, the oldest
	// among equals. 0 is the default and a negative one runs last. It never overrides a
	// dependency. Set with PUT /api/tasks/{id}/priority, or for a whole list with
	// PUT /api/tasks/order.
	Priority int `json:"priority"`
	// Forced is true for a queued or running task the user forced past the agent cap (the
	// force_run trigger): it is handed out even when the cap is full, before the others, and does
	// not count against it while it runs. It still waits for its dependencies. Leaving the queue
	// for anything but running, and leaving running, clears it.
	Forced bool `json:"forced"`
	// PlacementOrder is where a draft that waits for the orchestrator to place it
	// (AwaitsPlacement) stands among those of every app: the lowest is placed first. It is absent
	// for any other task. A new draft goes to the end. Set for a whole list with
	// PUT /api/tasks/placement-order; it has nothing to do with Priority.
	PlacementOrder int64 `json:"placement_order,omitempty"`
	// BeingPlaced is true for such a draft while the running orchestrator pass works on it.
	BeingPlaced bool `json:"being_placed,omitempty"`
	// The fields below are read only: the server sets them every time it reads a task, from
	// the lifecycle table (internal/lifecycle), so a client renders them and keeps no status
	// rules of its own.
	//
	// DisplayStatus is the status a user sees: PrevStatus while on_hold, draft when that is empty.
	DisplayStatus string `json:"display_status"`
	// NeedsApproval is set from AwaitsApproval: the task won't run until the user approves it
	// (or its project). Always present.
	NeedsApproval bool `json:"needs_approval"`
	// RevisionReviewID is the review of a proposed project revision (ProjectRevision) that this
	// draft's information led to. Until it is settled the draft cannot be approved.
	RevisionReviewID *int64 `json:"revision_review_id,omitempty"`
	// Revision counts the changes to the title, prompt, shown status and incoming edges. A client
	// sends it back as base_revision or expected_revision, to act only on what it had on screen.
	Revision int64 `json:"revision"`
	// Holdable is true while the task may still be held for editing: draft, queued or on_hold.
	// It also means the title and prompt may be edited.
	Holdable bool `json:"holdable"`
	// Actions are the buttons the user may press now, in display order. Never null.
	Actions []TaskAction `json:"actions"`
}

// AwaitsApproval reports whether the task waits on the user's approval to run (approving the
// task on the graph, or its project): a draft, or a draft the user holds for editing, unless
// it waits for the decision on a project revision, or
// it only waits for an orchestrator pass that will queue it by itself. That is a draft the
// orchestrator has yet to place (no project) or one in a project the user already approved
// (store.settleDrafts queues it). projectApproved is whether the task's project is approved.
func (t Task) AwaitsApproval(projectApproved bool) bool {
	status := t.Status
	if status == TaskStatusOnHold {
		status = t.PrevStatus
	}
	if status != TaskStatusDraft || t.RevisionReviewID != nil {
		return false
	}
	if !t.OrchestratorNeeded {
		return true // placed (or its pass failed): only the user moves it on
	}
	return t.ProjectID != nil && !projectApproved
}

// TaskAction is one button of a task: a user-facing trigger the task permits now.
type TaskAction struct {
	Trigger string `json:"trigger"`           // the name to POST to /api/tasks/{id}/transitions/{trigger}
	Style   string `json:"style"`             // "default" or "destructive"
	Confirm string `json:"confirm,omitempty"` // when set, the client asks this before it posts the trigger
}

// TransitionRequest is the optional body of POST /api/tasks/{id}/transitions/{trigger}. A
// field the trigger does not use is ignored.
type TransitionRequest struct {
	Actor         string `json:"actor,omitempty"` // user (default), agent, runner, reaper, orchestrator or system; history only
	Summary       string `json:"summary,omitempty"`
	Error         string `json:"error,omitempty"`
	LeaseSeconds  int    `json:"lease_seconds,omitempty"`
	RunnerMachine string `json:"runner_machine,omitempty"`
	WorktreePath  string `json:"worktree_path,omitempty"`
	Branch        string `json:"branch,omitempty"`
	TmuxSession   string `json:"tmux_session,omitempty"`
	Agent         string `json:"agent,omitempty"`  // claim only; see ClaimRequest
	Model         string `json:"model,omitempty"`  // claim only
	Effort        string `json:"effort,omitempty"` // claim only
	// Commits are the hashes a merge added to main, oldest first; merged only.
	Commits []string `json:"commits,omitempty"`
	// ExpectedRevision is the revision the caller acted on; a task that has moved past it answers
	// 409 with code "stale". 0 (older clients) skips the check.
	ExpectedRevision int64 `json:"expected_revision,omitempty"`
	// Holder names the open editor behind a hold or a release, and behind an approve or
	// move_to_draft sent from that editor. The task stays on hold until every holder released it
	// or ran out. Older clients send none and share one holder.
	Holder string `json:"holder,omitempty"`
}

// ReportModelRequest is the body of PUT /api/tasks/{id}/model: the model a running task's
// session is using now. TmuxSession names the attempt, so a late report cannot land on the next.
// Account is the email of the Claude account it runs on; left out (as older runners do) it
// keeps the stored one.
type ReportModelRequest struct {
	Model       string `json:"model"`
	Account     string `json:"account,omitempty"`
	TmuxSession string `json:"tmux_session"`
}

// TransitionActors are the values TransitionRequest.Actor may take.
var TransitionActors = []string{"user", "agent", "runner", "reaper", "orchestrator", "system"}

// TransitionConflict is the 409 body of a refused transition. Permitted lists the user-facing
// triggers the task permits now (the same names as its Actions); Task lets a client re-render
// without another GET.
type TransitionConflict struct {
	Error     string   `json:"error"`
	Status    string   `json:"status"`
	Permitted []string `json:"permitted"`
	Task      *Task    `json:"task,omitempty"`
	Code      string   `json:"code,omitempty"`   // ConflictStale, ConflictAppLocked, or empty for a refused trigger
	Fields    []string `json:"fields,omitempty"` // stale edit: what changed, of "title", "prompt" and "app"
}

// ConflictStale is TransitionConflict.Code when the task changed after the client read it.
const ConflictStale = "stale"

// ConflictAppLocked is TransitionConflict.Code when a PATCH names another app for a task that is
// not a draft waiting for the orchestrator to place it.
const ConflictAppLocked = "app_locked"

// The other values of TransitionConflict.Code, from POST /api/tasks. Task is then the one that
// explains the refusal: the task already created, the open fix, or the task with no problem left.
const (
	ConflictKeyReused    = "key_reused"
	ConflictFixExists    = "fix_exists"
	ConflictNothingToFix = "nothing_to_fix"
)

// HoldRequest is the optional body of POST /api/tasks/{id}/hold.
type HoldRequest struct {
	// LeaseSeconds is how long the hold lasts; 0 means DefaultHoldLease. Capped at MaxHoldLease.
	LeaseSeconds int `json:"lease_seconds,omitempty"`
}

// TaskPage is one page of GET /api/tasks?status=done&limit=N[&before=cursor][&q=query]: done
// tasks newest first, or best match first with q. NextCursor, set when HasMore, is the before
// value of the next page: a TaskCursor without q, a SearchCursor with it.
type TaskPage struct {
	Tasks      []Task `json:"tasks"`
	NextCursor string `json:"next_cursor,omitempty"`
	HasMore    bool   `json:"has_more"`
}

// TaskCursor is a position in the done list: a task's completed_at in Unix ms (0 when it has
// none) and its id. On the wire it is "<completed_at ms>:<id>".
type TaskCursor struct {
	CompletedAt int64
	ID          int64
}

// CursorAfter is the cursor that continues the done list after t.
func CursorAfter(t Task) TaskCursor {
	c := TaskCursor{ID: t.ID}
	if t.CompletedAt != nil {
		c.CompletedAt = t.CompletedAt.UnixMilli()
	}
	return c
}

func (c TaskCursor) String() string {
	return strconv.FormatInt(c.CompletedAt, 10) + ":" + strconv.FormatInt(c.ID, 10)
}

// ParseTaskCursor reads a cursor written by TaskCursor.String.
func ParseTaskCursor(s string) (TaskCursor, error) {
	ms, id, ok := strings.Cut(s, ":")
	if !ok {
		return TaskCursor{}, fmt.Errorf("bad cursor %q", s)
	}
	c := TaskCursor{}
	var err error
	if c.CompletedAt, err = strconv.ParseInt(ms, 10, 64); err != nil {
		return TaskCursor{}, fmt.Errorf("bad cursor %q", s)
	}
	if c.ID, err = strconv.ParseInt(id, 10, 64); err != nil {
		return TaskCursor{}, fmt.Errorf("bad cursor %q", s)
	}
	return c, nil
}

// SearchCursor is a position in a ranked search of done tasks
// (GET /api/tasks?status=done&q=...): a task's integer relevance score, its completed_at in
// Unix ms (0 when it has none) and its id, sorted by each descending. On the wire it is
// "s<score>:<completed_at ms>:<id>", which never parses as a TaskCursor.
type SearchCursor struct {
	Score       int
	CompletedAt int64
	ID          int64
}

// Before reports whether c sorts ahead of o: higher score, then newer, then higher id.
func (c SearchCursor) Before(o SearchCursor) bool {
	if c.Score != o.Score {
		return c.Score > o.Score
	}
	if c.CompletedAt != o.CompletedAt {
		return c.CompletedAt > o.CompletedAt
	}
	return c.ID > o.ID
}

func (c SearchCursor) String() string {
	return "s" + strconv.Itoa(c.Score) + ":" + strconv.FormatInt(c.CompletedAt, 10) + ":" + strconv.FormatInt(c.ID, 10)
}

// ParseSearchCursor reads a cursor written by SearchCursor.String.
func ParseSearchCursor(s string) (SearchCursor, error) {
	bad := fmt.Errorf("bad search cursor %q", s)
	rest, ok := strings.CutPrefix(s, "s")
	if !ok {
		return SearchCursor{}, bad
	}
	parts := strings.Split(rest, ":")
	if len(parts) != 3 {
		return SearchCursor{}, bad
	}
	var c SearchCursor
	var err error
	if c.Score, err = strconv.Atoi(parts[0]); err != nil {
		return SearchCursor{}, bad
	}
	if c.CompletedAt, err = strconv.ParseInt(parts[1], 10, 64); err != nil {
		return SearchCursor{}, bad
	}
	if c.ID, err = strconv.ParseInt(parts[2], 10, 64); err != nil {
		return SearchCursor{}, bad
	}
	return c, nil
}

// Project is a group of interdependent tasks inside an app, such as one feature.
type Project struct {
	ID              int64  `json:"id"`
	App             string `json:"app"`
	Title           string `json:"title"`
	SpecPath        string `json:"spec_path,omitempty"`
	Status          string `json:"status"`                      // ProjectStatus*, derived from its tasks
	LinkedProjectID *int64 `json:"linked_project_id,omitempty"` // the finished project this one follows up
	// Approved is set once the user approves the project: tasks added to it later are
	// approved (queued) as soon as they are placed, instead of waiting as drafts.
	Approved  bool      `json:"approved"`
	CreatedAt time.Time `json:"created_at"`
	// LoopID is read-only, set when this project is a loop run's own project (excluded from Cards).
	LoopID *int64 `json:"loop_id,omitempty"`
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
	Projects      []Project   `json:"projects"`
	Nodes         []GraphNode `json:"nodes"`
	Edges         []GraphEdge `json:"edges"`
}

// MaxTaskImages is how many different images a create request may attach.
const MaxTaskImages = 10

// CreateTaskRequest is the body of POST /api/tasks.
type CreateTaskRequest struct {
	App           string `json:"app"`
	LegacyProject string `json:"project,omitempty"` // old name of App; see compat.go
	Title         string `json:"title,omitempty"`
	Prompt        string `json:"prompt"`
	ProjectID     *int64 `json:"project_id,omitempty"`
	Kind          string `json:"kind,omitempty"` // TaskKind*; empty means task
	PlanPath      string `json:"plan_path,omitempty"`
	Model         string `json:"model,omitempty"`  // see Task.Model
	Effort        string `json:"effort,omitempty"` // see Task.Effort
	// Images are the SHA-256 hashes of files uploaded before with PUT /api/review-images/{sha256},
	// in paste order. At most MaxTaskImages; a repeated hash counts once.
	Images []string `json:"images,omitempty"`
	// ClientKey is an id the client makes for this request and sends again when it retries, so a
	// lost reply does not create a second task. Optional.
	ClientKey string `json:"client_key,omitempty"`
	// FixesTaskID marks a "Fix this problem" task: refused (409) when that task has nothing left
	// to fix or a fix for it is still open. Optional.
	FixesTaskID int64 `json:"fixes_task_id,omitempty"`
	// SourceTaskID is the task the new work comes from: the one it follows up, or the one whose
	// session queued it. The new task joins that task's loop run, if it has one. Optional, and
	// ignored when there is no such task; without it FixesTaskID is the source.
	SourceTaskID int64 `json:"source_task_id,omitempty"`
	// LoopRunID and LoopPart are what the server itself decided about the new task's loop run.
	// They win over SourceTaskID and no client can send them.
	LoopRunID int64  `json:"-"`
	LoopPart  string `json:"-"`
}

// CreateProjectRequest is what the store needs to start a project.
type CreateProjectRequest struct {
	App             string `json:"app"`
	Title           string `json:"title"`
	SpecPath        string `json:"spec_path,omitempty"`
	LinkedProjectID *int64 `json:"linked_project_id,omitempty"`
}

// UpdateProjectRequest changes the fields that are set. Status only shows while the project
// has no live tasks; otherwise it is derived from them.
type UpdateProjectRequest struct {
	Title    *string `json:"title,omitempty"`
	SpecPath *string `json:"spec_path,omitempty"`
	Status   *string `json:"status,omitempty"`
}

// Unplaced reports whether the task is a draft, held or not, that still waits for an orchestrator
// pass to place it in a project. The app shows it as "Not placed yet"; only then can its app change.
func (t Task) Unplaced() bool {
	return t.OrchestratorNeeded && t.ProjectID == nil &&
		(t.Status == TaskStatusDraft || (t.Status == TaskStatusOnHold && t.PrevStatus == TaskStatusDraft))
}

// AwaitsPlacement reports whether the task is in the orchestrator's queue of drafts to place: it is
// Unplaced and not on hold. The Queued list shows these in PlacementOrder.
func (t Task) AwaitsPlacement() bool { return t.Status == TaskStatusDraft && t.Unplaced() }

// UpdateTaskRequest is the body of PATCH /api/tasks/{id}.
type UpdateTaskRequest struct {
	Title  *string `json:"title,omitempty"`
	Prompt *string `json:"prompt,omitempty"`
	Status *string `json:"status,omitempty"`
	// App moves a draft the orchestrator has not placed yet (Task.Unplaced) to another app. In
	// any other state a different app is refused (409, code "app_locked").
	App *string `json:"app,omitempty"`
	// BaseRevision is the task's revision the edit started from. With it, a text or app someone else
	// changed since is not overwritten (409, code "stale"). 0 (older clients): last write wins.
	BaseRevision int64 `json:"base_revision,omitempty"`
}

// SetPriorityRequest is the body of PUT /api/tasks/{id}/priority. Priority is required.
type SetPriorityRequest struct {
	Priority *int `json:"priority"`
}

// SetTaskOrderRequest is the body of PUT /api/tasks/order: the queued tasks as the user arranged
// them, the one to run first at the front. It is also the body of PUT /api/tasks/placement-order:
// the drafts that wait for the orchestrator, the one to place first at the front.
type SetTaskOrderRequest struct {
	TaskIDs []int64 `json:"task_ids"`
}

// AddDependencyRequest is the body of POST /api/tasks/{id}/dependencies.
type AddDependencyRequest struct {
	DepKind string `json:"dep_kind"` // "task" or "question"
	DepID   int64  `json:"dep_id"`
	Source  string `json:"source,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// RepointDependencyRequest is the body of PATCH /api/dependencies/{id}: the task that waits on
// the same upstream task or question from now on.
type RepointDependencyRequest struct {
	TaskID int64 `json:"task_id"`
}

// OrchestrateRequest is the body of POST /api/apps/{app}/orchestrate.
type OrchestrateRequest struct {
	DocumentPath string `json:"document_path,omitempty"`
	Summary      string `json:"summary,omitempty"`
	// SourceTaskID is the task whose session asks for the pass. The pass's work joins that task's
	// loop run, if it has one. Optional, and ignored when there is no such task or when the
	// request returns a job that is already queued.
	SourceTaskID int64 `json:"source_task_id,omitempty"`
}

// ProjectFeedbackRequest is the body of POST /api/projects/{id}/feedback.
type ProjectFeedbackRequest struct {
	Text string `json:"text"`
	// ClientKey is an id the client makes for this request and sends again when it retries, so a
	// lost reply does not queue a second pass. Optional.
	ClientKey string `json:"client_key,omitempty"`
}

// Orchestrate job statuses: queued, then running once a runner claims it (with a lease),
// then done or failed.
const (
	OrchestrateQueued  = "queued"
	OrchestrateRunning = "running"
	OrchestrateDone    = "done"
	OrchestrateFailed  = "failed"
)

// What the document of a job queued by an approved review is, which decides what the pass does with it.
const (
	DocumentKindSpec  = "spec"     // turn it into plans
	DocumentKindPlan  = "plan"     // a plan or plan index: implement it
	DocumentKindOther = "document" // anything else: decide what comes next, if anything
	DocumentKindEdits = "edits"    // a plan that has its tasks: only write the user's edits to its file
)

// PlaceTasksSummary is the summary of a job that the server queued only because drafts wait for
// the orchestrator. Any other summary is somebody's instructions for the pass.
const PlaceTasksSummary = "Place new tasks"

// AttachesDocument reports whether the job hands the pass a document. One published as content
// has no path, only its review.
func (j OrchestrateJob) AttachesDocument() bool { return j.DocumentPath != "" || j.ReviewID != nil }

// OnlyPlaces reports whether the pass has no work of its own and only places drafts, as in a job
// the server queued for them or a plain request for a pass.
func (j OrchestrateJob) OnlyPlaces() bool {
	return !j.AttachesDocument() && j.ProjectID == 0 && (j.Summary == "" || j.Summary == PlaceTasksSummary)
}

// OrchestrateJob is one orchestrator pass in the server's queue, shared by every app.
type OrchestrateJob struct {
	ID            int64         `json:"id"`
	App           string        `json:"app"`
	LegacyProject string        `json:"project,omitempty"`       // old name of App; see compat.go
	DocumentPath  string        `json:"document_path,omitempty"` // empty for a review published without a file
	DocumentKind  string        `json:"document_kind,omitempty"` // DocumentKind*; empty when nobody said (orchestrate_app)
	Summary       string        `json:"summary,omitempty"`
	Status        string        `json:"status"`
	ClaimedBy     string        `json:"claimed_by,omitempty"`
	ClaimedAt     *time.Time    `json:"claimed_at,omitempty"`
	LeaseUntil    *time.Time    `json:"lease_until,omitempty"`
	Error         string        `json:"error,omitempty"`
	FinishedAt    *time.Time    `json:"finished_at,omitempty"`
	SkippedEdges  []SkippedEdge `json:"skipped_edges,omitempty"` // suggested edges the server left out
	ReviewID      *int64        `json:"review_id,omitempty"`     // the approved review that queued it
	// HasEdits says that the user edited the review's text: before the pass, the runner writes the
	// edits to the document's file in the app's main checkout and commits it.
	HasEdits bool `json:"has_edits,omitempty"`
	// InfoTaskID is set on the job that carries the user's feedback on a project revision: the
	// information task of that revision. The feedback and the proposal are in Summary.
	InfoTaskID int64 `json:"info_task_id,omitempty"`
	// ProjectID is set on a job that carries the user's feedback on a whole project (from
	// POST /api/projects/{id}/feedback, or from "Send feedback" on the resulting revision review).
	ProjectID int64 `json:"project_id,omitempty"`
	// RevisionReviewID is set on a job that carries the user's "Send feedback" on an open
	// project-revision review (both follow-up and whole-project revisions).
	RevisionReviewID int64 `json:"revision_review_id,omitempty"`
	// PlaceTaskID is the draft the pass places: the first in the user's order (PlacementOrder) when
	// the job was claimed. 0 before that, and when none waited.
	PlaceTaskID int64 `json:"place_task_id,omitempty"`
	// LoopRunID is the loop run of what queued the job: the task that published its document, the
	// task whose session asked for it, or the follow-up or project its feedback is about. Nil when
	// that has none. The draft the pass places has its own (Task.LoopRunID).
	LoopRunID *int64    `json:"loop_run_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// AgentLoad is what counts against the server's cap on running agents: every task session
// that is running (waiting_for_answer included), except the forced ones, plus 1 while an
// orchestrate job is claimed.
type AgentLoad struct {
	Running       int  `json:"running"` // without the forced ones
	Forced        int  `json:"forced"`  // running tasks the user forced (Task.Forced); they take no slot
	Orchestrating bool `json:"orchestrating"`
	Max           int  `json:"max"`
}

// Used is the number of agents counted against Max.
func (l AgentLoad) Used() int {
	if l.Orchestrating {
		return l.Running + 1
	}
	return l.Running
}

// CanOrchestrate reports whether an orchestrate job may be handed out: none is claimed and
// a slot is free.
func (l AgentLoad) CanOrchestrate() bool { return !l.Orchestrating && l.Used() < l.Max }

// CanRun reports whether another task session may start. A forced task does not ask.
func (l AgentLoad) CanRun() bool { return l.Used() < l.Max }

// OrchestrateQueue is the body of GET /api/orchestrate/jobs.
type OrchestrateQueue struct {
	Jobs []OrchestrateJob `json:"jobs"`
	Load AgentLoad        `json:"load"`
}

// SuggestedTask is a new draft task created by the orchestrator when splitting a plan/prompt.
type SuggestedTask struct {
	ClientID     string     `json:"client_id"`
	Title        string     `json:"title"`
	Prompt       string     `json:"prompt"`
	Kind         string     `json:"kind,omitempty"` // TaskKind*; empty means task
	PlanPath     string     `json:"plan_path,omitempty"`
	PlanClientID string     `json:"plan_client_id,omitempty"` // on an execute task: client_id of the task that writes its plan
	Placement    *Placement `json:"placement,omitempty"`
	// FromDraft says that the task replaces the draft ReplaceTaskID names, in a pass that also
	// creates tasks of its own (OrchestrateJob.OnlyPlaces is false). Only the loop run depends on it.
	FromDraft bool `json:"from_draft,omitempty"`
}

// Placement says which project a new task belongs to, and why.
type Placement struct {
	Mode            string `json:"mode"`                        // Placement*
	ProjectID       *int64 `json:"project_id,omitempty"`        // the existing project it joins
	NewProjectTitle string `json:"new_project_title,omitempty"` // the project it starts
	LinkedProjectID *int64 `json:"linked_project_id,omitempty"` // the finished project a new one follows up
	Reason          string `json:"reason"`
}

// SuggestedProject is the project an approved spec turns into.
type SuggestedProject struct {
	Title    string `json:"title"`
	SpecPath string `json:"spec_path,omitempty"`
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
	JobID         int64             `json:"job_id,omitempty"`
	Project       *SuggestedProject `json:"project,omitempty"`
	ReplaceTaskID *int64            `json:"replace_task_id,omitempty"`
	NewTasks      []SuggestedTask   `json:"new_tasks,omitempty"`
	Edges         []SuggestedEdge   `json:"edges,omitempty"`
	Titles        map[int64]string  `json:"titles,omitempty"`
	// MoveTasks are unplaced drafts the user agreed belong to another app, and KeepAppTaskIDs the
	// ones the user chose to keep in this app when asked.
	MoveTasks      []SuggestedMove `json:"move_tasks,omitempty"`
	KeepAppTaskIDs []int64         `json:"keep_app_task_ids,omitempty"`
	// Revision proposes changes to a project's unstarted tasks, for the user to approve.
	Revision *ProjectRevision `json:"revision,omitempty"`
	// WaitingTaskIDs are drafts the pass was told to leave for a later one: they keep waiting for
	// the orchestrator. The runner fills it in. A pass always settles something else, so passes end.
	WaitingTaskIDs []int64 `json:"waiting_task_ids,omitempty"`
	Error          string  `json:"error,omitempty"`
}

// SuggestedMove moves an unplaced draft to another app, whose next pass places it.
type SuggestedMove struct {
	TaskID int64  `json:"task_id"`
	App    string `json:"app"`
	Reason string `json:"reason"`
	// Revision is the task's revision in the graph the pass read. The runner fills it in, and the
	// server leaves alone a task that changed since.
	Revision int64 `json:"revision,omitempty"`
}

// ApproveProjectResult is the response of POST /api/projects/{id}/approve: the project as it
// is now and the draft tasks that approving it queued.
type ApproveProjectResult struct {
	Project Project `json:"project"`
	Tasks   []Task  `json:"tasks"`
	// Left counts the drafts the request did not name: added since the client last looked.
	Left int `json:"left"`
}

// ApproveProjectRequest is the optional body of POST /api/projects/{id}/approve. TaskIDs are the
// drafts the client showed; only those are approved, so an empty list approves none. Without it
// (or null) every draft is.
type ApproveProjectRequest struct {
	TaskIDs []int64 `json:"task_ids"`
}

// SuggestionsResult is what one orchestrator pass added, and the response of
// POST /api/apps/{app}/suggestions.
type SuggestionsResult struct {
	Projects     []Project     `json:"projects"` // the projects the pass started
	Tasks        []Task        `json:"tasks"`
	Dependencies []Dependency  `json:"dependencies"`
	SkippedEdges []SkippedEdge `json:"skipped_edges"`
	// MovedTasks are the drafts now in another app, and RemovedDependencies the edges that would
	// have crossed apps.
	MovedTasks          []Task       `json:"moved_tasks,omitempty"`
	RemovedDependencies []Dependency `json:"removed_dependencies,omitempty"`
	// Review is the one that waits for the user's decision on the pass's revision, without its content.
	Review *Review `json:"review,omitempty"`
	// ReviewCreated is false when an earlier proposal for the same information task is still open:
	// that one stands.
	ReviewCreated bool `json:"-"`
	// ClosedReview is a revision the user asked to change, when the pass that got the feedback
	// proposed no new one.
	ClosedReview *Review `json:"-"`
}

// SkippedEdge is an edge the server did not add, and why. from_id and to_id are the resolved
// ids; an id is missing when its client_id matched no new task.
type SkippedEdge struct {
	SuggestedEdge
	Why string `json:"why"`
}

// ClaimRequest is the body of POST /api/tasks/{id}/claim.
type ClaimRequest struct {
	RunnerMachine string `json:"runner_machine"`
	WorktreePath  string `json:"worktree_path"`
	Branch        string `json:"branch"`
	TmuxSession   string `json:"tmux_session"`
	Agent         string `json:"agent,omitempty"`  // AgentClaude | AgentAgy; "" from a runner that predates run statistics
	Model         string `json:"model,omitempty"`  // what the runner passed as --model; "" = the agent's default
	Effort        string `json:"effort,omitempty"` // what the runner passed as effort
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

// TaskTransition is one row of a task's status history: what fired, from and to which status,
// who declared it, and the cause (the error text of merge_failed, session_lost, launch_failed).
type TaskTransition struct {
	ID         int64     `json:"id"`
	TaskID     int64     `json:"task_id"`
	Trigger    string    `json:"trigger"`
	FromStatus string    `json:"from_status"`
	ToStatus   string    `json:"to_status"`
	Actor      string    `json:"actor"`
	Detail     string    `json:"detail"`
	CreatedAt  time.Time `json:"created_at"`
}

// SessionKill is a tmux session a runner must kill: its task was deleted while its agent ran.
type SessionKill struct {
	ID            int64  `json:"id"`
	TaskID        int64  `json:"task_id"`
	RunnerMachine string `json:"runner_machine"`
	TmuxSession   string `json:"tmux_session"`
}

// RunnerWork is returned by GET /api/runner/next.
type RunnerWork struct {
	Kind           string          `json:"kind"` // "none", "kill", "orchestrate", "merge", "run"
	Kill           *SessionKill    `json:"kill,omitempty"`
	OrchestrateJob *OrchestrateJob `json:"orchestrate_job,omitempty"`
	Task           *Task           `json:"task,omitempty"`
	UpstreamTasks  []Task          `json:"upstream_tasks,omitempty"`
	UpstreamQs     []Question      `json:"upstream_questions,omitempty"`
}

// Events of Notifier.NotifyTask. A task push carries one as "event".
const (
	TaskEventNeedsReview = "needs_review" // a task could not start, or stopped without completing (its session is gone or idle)
	TaskEventMergeFailed = "merge_failed" // a completed task could not be merged: a conflict or a failed check
	TaskEventDone        = "task_done"    // a non-deploy task was merged; no longer pushed, kept for older clients
	TaskEventProjectDone = "project_done" // a deploy task was merged: the project is live
)
