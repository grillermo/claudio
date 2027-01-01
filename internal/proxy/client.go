// Package proxy is the per-session MCP server that sessions use to reach claudio-server.
package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"claudio/internal/model"
)

// Client talks to claudio-server. Every call retries network errors and 5xx answers
// with backoff until ctx ends, so a server restart only delays the session.
type Client struct {
	BaseURL   string
	HTTP      *http.Client
	Session   model.Session
	TaskID    *int64
	ProjectID *int64
	// MaxBackoff caps the delay between retries.
	MaxBackoff time.Duration
	// Home overrides the user's home directory, whose "c" folder is an allowed review root.
	// Tests set it; empty means os.UserHomeDir.
	Home string
}

// errPermanent marks a failure that retrying cannot fix (a 4xx answer).
type errPermanent struct{ msg string }

func (e errPermanent) Error() string { return e.msg }

func (c *Client) maxBackoff() time.Duration {
	if c.MaxBackoff > 0 {
		return c.MaxBackoff
	}
	return 30 * time.Second
}

func (c *Client) do(ctx context.Context, method, path string, body, out any, okCodes ...int) (int, error) {
	var payload []byte
	if body != nil {
		payload, _ = json.Marshal(body)
	}
	maxBackoff := c.maxBackoff()
	backoff := min(time.Second, maxBackoff)
	for {
		code, err := c.once(ctx, method, path, payload, out, okCodes)
		if err == nil || errors.As(err, new(errPermanent)) {
			return code, err
		}
		select {
		case <-ctx.Done():
			return 0, fmt.Errorf("%w (last error: %v)", ctx.Err(), err)
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

func (c *Client) once(ctx context.Context, method, path string, payload []byte, out any, okCodes []int) (int, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, bytes.NewReader(payload))
	if err != nil {
		return 0, errPermanent{err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, err
	}
	ok := resp.StatusCode/100 == 2
	for _, code := range okCodes {
		ok = ok || resp.StatusCode == code
	}
	switch {
	case ok:
		if out != nil && len(data) > 0 {
			if err := json.Unmarshal(data, out); err != nil {
				return resp.StatusCode, errPermanent{"bad response: " + err.Error()}
			}
		}
		return resp.StatusCode, nil
	case resp.StatusCode >= 500:
		return resp.StatusCode, fmt.Errorf("server: %d %s", resp.StatusCode, strings.TrimSpace(string(data)))
	default:
		return resp.StatusCode, errPermanent{fmt.Sprintf("%d %s", resp.StatusCode, strings.TrimSpace(string(data)))}
	}
}

// Heartbeat tells the server this session is alive. It does not retry.
func (c *Client) Heartbeat(ctx context.Context) error {
	b, _ := json.Marshal(c.Session)
	_, err := c.once(ctx, "POST", "/api/sessions/heartbeat", b, nil, nil)
	return err
}

// Ask creates (or reattaches) one card per question.
func (c *Client) Ask(ctx context.Context, summary, attention string, qs []model.QuestionInput) ([]model.Question, error) {
	var out []model.Question
	_, err := c.do(ctx, "POST", "/api/questions", model.AskRequest{Session: c.Session, TaskID: c.TaskID, ProjectID: c.ProjectID, Summary: summary, Attention: attention, Questions: qs}, &out)
	return out, err
}

// Wait long-polls until every id is answered, an open question is deleted, or the server's poll ends.
func (c *Client) Wait(ctx context.Context, ids []int64, timeout time.Duration) (done, deleted bool, qs []model.Question, err error) {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	var out struct {
		Done      bool             `json:"done"`
		Deleted   bool             `json:"deleted"`
		Questions []model.Question `json:"questions"`
	}
	path := fmt.Sprintf("/api/wait?ids=%s&timeout=%d", strings.Join(parts, ","), max(1, int(timeout.Seconds())))
	_, err = c.do(ctx, "GET", path, nil, &out)
	return out.Done, out.Deleted, out.Questions, err
}

// Answer records a terminal answer. conflict is true when the question was already
// answered; q then holds the earlier answer.
func (c *Client) Answer(ctx context.Context, id int64, a model.Answer) (q model.Question, conflict bool, err error) {
	code, err := c.do(ctx, "POST", fmt.Sprintf("/api/questions/%d/answer", id), a, &q, http.StatusConflict)
	return q, code == http.StatusConflict, err
}

// Mine lists this machine and cwd's open and recently answered cards.
func (c *Client) Mine(ctx context.Context) ([]model.Question, error) {
	var out []model.Question
	path := "/api/questions?machine=" + url.QueryEscape(c.Session.Machine) + "&cwd=" + url.QueryEscape(c.Session.Cwd)
	_, err := c.do(ctx, "GET", path, nil, &out)
	return out, err
}

// CompleteTask fires complete on a running task, with an optional summary. When the task is in
// needs_review the server refuses with 409 and lists retry_merge among the permitted triggers;
// then the agent's call fires retry_merge instead.
func (c *Client) CompleteTask(ctx context.Context, id int64, summary string) (model.Task, error) {
	req := model.TransitionRequest{Actor: "agent", Summary: summary}
	for _, trigger := range []string{"complete", "retry_merge"} {
		var raw json.RawMessage
		path := fmt.Sprintf("/api/tasks/%d/transitions/%s", id, trigger)
		code, err := c.do(ctx, "POST", path, req, &raw, http.StatusConflict)
		if err != nil {
			return model.Task{}, err
		}
		if code != http.StatusConflict {
			var out model.Task
			return out, json.Unmarshal(raw, &out)
		}
		var conflict model.TransitionConflict
		if err := json.Unmarshal(raw, &conflict); err != nil {
			return model.Task{}, err
		}
		if trigger == "complete" && slices.Contains(conflict.Permitted, "retry_merge") {
			continue
		}
		return model.Task{}, errors.New(conflict.Error)
	}
	return model.Task{}, errors.New("complete refused")
}

// CreateTask adds a draft task; the server queues an orchestrator pass to place it.
func (c *Client) CreateTask(ctx context.Context, req model.CreateTaskRequest) (model.Task, error) {
	var out model.Task
	_, err := c.do(ctx, "POST", "/api/tasks", req, &out)
	return out, err
}

// OrchestrateApp queues an orchestrator job for an app.
func (c *Client) OrchestrateApp(ctx context.Context, app, documentPath, summary string) (model.OrchestrateJob, error) {
	var out model.OrchestrateJob
	path := "/api/apps/" + url.PathEscape(app) + "/orchestrate"
	_, err := c.do(ctx, "POST", path, model.OrchestrateRequest{DocumentPath: documentPath, Summary: summary, SourceTaskID: c.sourceTask()}, &out)
	return out, err
}

// sourceTask is the task this session runs, which the work it queues comes from; 0 outside a task.
func (c *Client) sourceTask() int64 {
	if c.TaskID == nil {
		return 0
	}
	return *c.TaskID
}

// home is the directory whose "c" folder holds every app; empty Home means the user's home.
func (c *Client) home() string {
	if c.Home != "" {
		return c.Home
	}
	h, _ := os.UserHomeDir()
	return h
}

// CreateReview posts a document as version 1, or as the next version of req.ReviewID. It
// returns as soon as the server has stored it; nothing waits for a decision.
func (c *Client) CreateReview(ctx context.Context, req model.PostReviewRequest) (model.Review, error) {
	var out model.Review
	_, err := c.do(ctx, "POST", "/api/reviews", req, &out)
	return out, err
}

// GetReview fetches one review with its annotations.
func (c *Client) GetReview(ctx context.Context, id int64) (model.Review, error) {
	var out model.Review
	_, err := c.do(ctx, "GET", fmt.Sprintf("/api/reviews/%d", id), nil, &out)
	return out, err
}
