// Package mcpremote is claudio-mcp: a remote MCP server (streamable HTTP, bearer token) that
// the Claude apps reach as a custom connector to read, search, add and approve Claudio tasks.
// It holds no task logic of its own: every tool is a call to claudio-server's HTTP API.
package mcpremote

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"claudio/internal/model"
)

// Client calls claudio-server's API on the LAN. Unlike claudio-proxy's client it does not
// retry: a chat tool call should fail fast and say so.
type Client struct {
	BaseURL string
	HTTP    *http.Client
}

// apiError is a non-2xx answer from claudio-server.
type apiError struct {
	Code int
	Msg  string
}

func (e *apiError) Error() string { return fmt.Sprintf("claudio-server: %d %s", e.Code, e.Msg) }

func (c *Client) call(ctx context.Context, method, path string, body, out any) error {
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
		return fmt.Errorf("claudio-server unreachable: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		var e struct {
			Error string `json:"error"`
		}
		msg := strings.TrimSpace(string(data))
		if json.Unmarshal(data, &e) == nil && e.Error != "" {
			msg = e.Error
		}
		return &apiError{Code: resp.StatusCode, Msg: msg}
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("bad response from claudio-server: %w", err)
		}
	}
	return nil
}

// ListApps is GET /api/apps: every app with its task counts.
func (c *Client) ListApps(ctx context.Context) ([]model.AppSummary, error) {
	var out []model.AppSummary
	return out, c.call(ctx, "GET", "/api/apps", nil, &out)
}

// ListProjects is GET /api/apps/{app}/projects.
func (c *Client) ListProjects(ctx context.Context, app string) ([]model.Project, error) {
	var out []model.Project
	return out, c.call(ctx, "GET", "/api/apps/"+url.PathEscape(app)+"/projects", nil, &out)
}

// GetProject is GET /api/projects/{id}.
func (c *Client) GetProject(ctx context.Context, id int64) (model.Project, error) {
	var out model.Project
	return out, c.call(ctx, "GET", fmt.Sprintf("/api/projects/%d", id), nil, &out)
}

// ListTasks is GET /api/tasks?status=: the tasks of one status, oldest first (empty status:
// every task but cancelled ones).
func (c *Client) ListTasks(ctx context.Context, status string) ([]model.Task, error) {
	var out []model.Task
	path := "/api/tasks"
	if status != "" {
		path += "?status=" + url.QueryEscape(status)
	}
	return out, c.call(ctx, "GET", path, nil, &out)
}

// DoneTasksPage is GET /api/tasks?status=done&limit=N[&before=]: done tasks newest first.
func (c *Client) DoneTasksPage(ctx context.Context, limit int, before string) (model.TaskPage, error) {
	var out model.TaskPage
	path := "/api/tasks?status=done&limit=" + strconv.Itoa(limit)
	if before != "" {
		path += "&before=" + url.QueryEscape(before)
	}
	return out, c.call(ctx, "GET", path, nil, &out)
}

// SearchTasks is GET /api/tasks?status=<scope>&q=...: the Completed tab's fuzzy search
// (store.SearchTasks), over scope done, active or all.
func (c *Client) SearchTasks(ctx context.Context, query, scope string, limit int, before string) (model.TaskPage, error) {
	var out model.TaskPage
	v := url.Values{"status": {scope}, "q": {query}, "limit": {strconv.Itoa(limit)}}
	if before != "" {
		v.Set("before", before)
	}
	return out, c.call(ctx, "GET", "/api/tasks?"+v.Encode(), nil, &out)
}

// GetTask is GET /api/tasks/{id}.
func (c *Client) GetTask(ctx context.Context, id int64) (model.Task, error) {
	var out model.Task
	return out, c.call(ctx, "GET", fmt.Sprintf("/api/tasks/%d", id), nil, &out)
}

// CreateTask is POST /api/tasks: a draft the orchestrator's next pass places.
func (c *Client) CreateTask(ctx context.Context, req model.CreateTaskRequest) (model.Task, error) {
	var out model.Task
	return out, c.call(ctx, "POST", "/api/tasks", req, &out)
}

// QueueTask is PATCH /api/tasks/{id} status=queued: approving a draft, as the graph does.
func (c *Client) QueueTask(ctx context.Context, id int64) (model.Task, error) {
	var out model.Task
	queued := model.TaskStatusQueued
	return out, c.call(ctx, "PATCH", fmt.Sprintf("/api/tasks/%d", id), model.UpdateTaskRequest{Status: &queued}, &out)
}

// ApproveProject is POST /api/projects/{id}/approve.
func (c *Client) ApproveProject(ctx context.Context, id int64) (model.ApproveProjectResult, error) {
	var out model.ApproveProjectResult
	return out, c.call(ctx, "POST", fmt.Sprintf("/api/projects/%d/approve", id), nil, &out)
}

// AppFolders is GET /api/app-folders: the app folders on the server's machine, which may
// have no tasks yet.
func (c *Client) AppFolders(ctx context.Context) ([]string, error) {
	var out struct {
		Apps []string `json:"apps"`
	}
	return out.Apps, c.call(ctx, "GET", "/api/app-folders", nil, &out)
}

// AddDependency is POST /api/tasks/{id}/dependencies: task id waits on req's task or question.
func (c *Client) AddDependency(ctx context.Context, id int64, req model.AddDependencyRequest) (model.Dependency, error) {
	var out model.Dependency
	return out, c.call(ctx, "POST", fmt.Sprintf("/api/tasks/%d/dependencies", id), req, &out)
}
