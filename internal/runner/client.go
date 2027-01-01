// Package runner implements claudio-runner: slot-limited task execution,
// dependency orchestration via clauto -p, git worktrees, and auto-merge.
package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"claudio/internal/model"
	"claudio/internal/reviewfile"
)

var (
	ErrConflict = errors.New("conflict")
	ErrNotFound = errors.New("not found")
)

// ConflictError is a 409. It matches ErrConflict.
type ConflictError struct {
	Body string      // the server's reply
	Task *model.Task // the task as the refusing server saw it; nil when the reply has none
}

func (e *ConflictError) Error() string { return ErrConflict.Error() + ": " + e.Body }

func (e *ConflictError) Is(target error) bool { return target == ErrConflict }

// Client calls claudio-server's HTTP API.
type Client struct {
	BaseURL string
	HTTP    *http.Client
}

func NewClient(baseURL string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 65 * time.Second}
	}
	return &Client{BaseURL: strings.TrimRight(baseURL, "/"), HTTP: httpClient}
}

// NextWork long-polls /api/runner/next. runner names this runner when it claims an
// orchestrate job; canRun=false asks for no run work but forced tasks; started=true says the runner has just
// started, so the server queues again a job it claimed before.
func (c *Client) NextWork(ctx context.Context, runner string, canRun, started bool, timeoutSec int) (model.RunnerWork, error) {
	q := url.Values{}
	if runner != "" {
		q.Set("runner", runner)
		q.Set("kills", "1")            // this runner handles "kill" work
		q.Set("documents", "1")        // and jobs with a model.DocumentKindOther document
		q.Set("project_feedback", "1") // and jobs with model.OrchestrateJob.ProjectID
		q.Set("review_edits", "1")     // and jobs with model.OrchestrateJob.HasEdits
		if started {
			q.Set("started", "1") // a job it still holds died with its last process
		}
	}
	if !canRun {
		q.Set("can_run", "0")
	}
	if timeoutSec > 0 {
		q.Set("timeout", fmt.Sprintf("%d", timeoutSec))
	}
	var out model.RunnerWork
	err := c.doJSON(ctx, http.MethodGet, "/api/runner/next?"+q.Encode(), nil, &out)
	return out, err
}

func (c *Client) ListRunningTasks(ctx context.Context, runnerMachine string) ([]model.Task, error) {
	q := url.Values{}
	q.Set("status", model.TaskStatusRunning)
	if runnerMachine != "" {
		q.Set("runner_machine", runnerMachine)
	}
	var out []model.Task
	err := c.doJSON(ctx, http.MethodGet, "/api/tasks?"+q.Encode(), nil, &out)
	return out, err
}

// Task returns one task as it is now.
func (c *Client) Task(ctx context.Context, id int64) (model.Task, error) {
	var out model.Task
	err := c.doJSON(ctx, http.MethodGet, fmt.Sprintf("/api/tasks/%d", id), nil, &out)
	return out, err
}

func (c *Client) AppGraph(ctx context.Context, app string) (model.AppGraph, error) {
	var out model.AppGraph
	err := c.doJSON(ctx, http.MethodGet, "/api/apps/"+url.PathEscape(app)+"/graph", nil, &out)
	return out, err
}

// Review returns one review with its content, the text the user decided on.
func (c *Client) Review(ctx context.Context, id int64) (model.Review, error) {
	var out model.Review
	err := c.doJSON(ctx, http.MethodGet, fmt.Sprintf("/api/reviews/%d", id), nil, &out)
	for i := range out.Images { // relative when the server has no public URL
		out.Images[i].URL = reviewfile.AbsURL(c.BaseURL, out.Images[i].URL)
	}
	return out, err
}

func (c *Client) PostSuggestions(ctx context.Context, app string, req model.SuggestionsRequest) error {
	return c.doJSON(ctx, http.MethodPost, "/api/apps/"+url.PathEscape(app)+"/suggestions", req, nil)
}

// settingsFetchTimeout bounds the pre-launch GET /api/settings/models fetch so a slow
// or unreachable server never stalls a task launch.
const settingsFetchTimeout = 3 * time.Second

// ModelSettings fetches the server's configurable model/effort overrides with a short timeout.
func (c *Client) ModelSettings(ctx context.Context) (model.ModelSettings, error) {
	sctx, cancel := context.WithTimeout(ctx, settingsFetchTimeout)
	defer cancel()
	var out model.ModelSettings
	err := c.doJSON(sctx, http.MethodGet, "/api/settings/models", nil, &out)
	return out, err
}

// ExplainerSettings fetches the profile explainer tasks are tailored to.
func (c *Client) ExplainerSettings(ctx context.Context) (model.ExplainerSettings, error) {
	sctx, cancel := context.WithTimeout(ctx, settingsFetchTimeout)
	defer cancel()
	var out model.ExplainerSettings
	err := c.doJSON(sctx, http.MethodGet, "/api/settings/explainer", nil, &out)
	return out, err
}

// PostAvailableModels publishes the model lists the runner discovered on this machine.
func (c *Client) PostAvailableModels(ctx context.Context, lists model.AvailableModels) error {
	sctx, cancel := context.WithTimeout(ctx, settingsFetchTimeout)
	defer cancel()
	return c.doJSON(sctx, http.MethodPost, "/api/settings/models/available", lists, nil)
}

// PostModelWarning records a configured model an agent rejected.
func (c *Client) PostModelWarning(ctx context.Context, w model.ModelWarning) error {
	sctx, cancel := context.WithTimeout(ctx, settingsFetchTimeout)
	defer cancel()
	return c.doJSON(sctx, http.MethodPost, "/api/settings/models/warning", w, nil)
}

// Fire fires one lifecycle trigger on a task (POST /api/tasks/{id}/transitions/{trigger}). A 409
// (the trigger is not permitted from the task's current status, or another actor won the race)
// comes back as a *ConflictError, which matches ErrConflict.
func (c *Client) Fire(ctx context.Context, id int64, trigger string, req model.TransitionRequest) (model.Task, error) {
	var out model.Task
	path := fmt.Sprintf("/api/tasks/%d/transitions/%s", id, url.PathEscape(trigger))
	err := c.doJSON(ctx, http.MethodPost, path, req, &out)
	return out, err
}

// RenameTaskApp moves a New App task (and its project) to the app folder the runner created
// for it: POST /api/tasks/{id}/app.
func (c *Client) RenameTaskApp(ctx context.Context, id int64, app string) (model.Task, error) {
	var out model.Task
	err := c.doJSON(ctx, http.MethodPost, fmt.Sprintf("/api/tasks/%d/app", id), map[string]string{"app": app}, &out)
	return out, err
}

func (c *Client) doJSON(ctx context.Context, method, path string, body, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, r)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusConflict {
		var reply model.TransitionConflict
		_ = json.Unmarshal(data, &reply) // a reply that is not JSON has no task
		return &ConflictError{Body: strings.TrimSpace(string(data)), Task: reply.Task}
	}
	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("%w: HTTP 404 %s: %s", ErrNotFound, path, strings.TrimSpace(string(data)))
	}
	if resp.StatusCode/100 != 2 {
		return &statusError{resp.StatusCode, fmt.Sprintf("HTTP %d %s: %s", resp.StatusCode, path, strings.TrimSpace(string(data)))}
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

// statusError is a refused request whose status the caller may want to know.
type statusError struct {
	code int
	msg  string
}

func (e *statusError) Error() string { return e.msg }

// WeeklyLimitStatus fetches the server's weekly limit status (GET /api/runner/weekly-limits).
func (c *Client) WeeklyLimitStatus(ctx context.Context) (model.WeeklyLimitStatus, error) {
	sctx, cancel := context.WithTimeout(ctx, settingsFetchTimeout)
	defer cancel()
	var out model.WeeklyLimitStatus
	err := c.doJSON(sctx, http.MethodGet, "/api/runner/weekly-limits", nil, &out)
	return out, err
}

// PutWeeklyLimitReadings posts weekly limit readings (PUT /api/runner/weekly-limits).
func (c *Client) PutWeeklyLimitReadings(ctx context.Context, readings []model.WeeklyLimitReading) error {
	return c.doJSON(ctx, http.MethodPut, "/api/runner/weekly-limits", model.PutWeeklyLimitsRequest{Readings: readings}, nil)
}

// PutTaskRuns upserts a task's agent runs (PUT /api/tasks/{id}/runs). The server keys them by
// (task, source_ref), so posting the same session again replaces it.
func (c *Client) PutTaskRuns(ctx context.Context, taskID int64, runs []model.TaskRun) error {
	body := struct {
		Runs []model.TaskRun `json:"runs"`
	}{Runs: runs}
	return c.doJSON(ctx, http.MethodPut, fmt.Sprintf("/api/tasks/%d/runs", taskID), body, nil)
}

// PutOrchestratorRuns upserts the agent sessions of a job's pass (PUT /api/orchestrate/jobs/{id}/runs),
// keyed by (job, source_ref). ErrNotFound means the job is gone or the server is older.
func (c *Client) PutOrchestratorRuns(ctx context.Context, jobID int64, runs []model.TaskRun) error {
	return c.doJSON(ctx, http.MethodPut, fmt.Sprintf("/api/orchestrate/jobs/%d/runs", jobID), model.PutRunsRequest{Runs: runs}, nil)
}

// PutTaskChecks replaces the checks recorded for a task (PUT /api/tasks/{id}/checks).
func (c *Client) PutTaskChecks(ctx context.Context, taskID int64, checks []model.TaskCheck) error {
	return c.doJSON(ctx, http.MethodPut, fmt.Sprintf("/api/tasks/%d/checks", taskID), model.PutChecksRequest{Checks: checks}, nil)
}

// ReportTaskModel tells the server which model a running task's session is using now
// and on which account, "" when that is not known (PUT /api/tasks/{id}/model). ErrConflict means the task is no longer running that session.
func (c *Client) ReportTaskModel(ctx context.Context, taskID int64, tmuxSession, mdl, account string) error {
	sctx, cancel := context.WithTimeout(ctx, settingsFetchTimeout)
	defer cancel()
	return c.doJSON(sctx, http.MethodPut, fmt.Sprintf("/api/tasks/%d/model", taskID),
		model.ReportModelRequest{Model: mdl, Account: account, TmuxSession: tmuxSession}, nil)
}

// StatsPending lists up to limit finished tasks run on machine whose statistics have not been
// collected yet (GET /api/runner/stats-pending). The server decides which; an empty list means
// the sweep is done.
func (c *Client) StatsPending(ctx context.Context, machine string, limit int) ([]model.Task, error) {
	q := url.Values{}
	q.Set("machine", machine)
	q.Set("limit", fmt.Sprintf("%d", limit))
	var out []model.Task
	err := c.doJSON(ctx, http.MethodGet, "/api/runner/stats-pending?"+q.Encode(), nil, &out)
	return out, err
}

// MarkNoRuns tells the server the agent left nothing to read for a task, so it stops being
// pending. The server stores it as a run with source 'none'.
func (c *Client) MarkNoRuns(ctx context.Context, taskID int64) error {
	body := struct {
		None bool `json:"none"`
	}{None: true}
	return c.doJSON(ctx, http.MethodPut, fmt.Sprintf("/api/tasks/%d/runs", taskID), body, nil)
}
