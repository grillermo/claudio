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
)

var ErrConflict = errors.New("conflict")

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

func (c *Client) NextWork(ctx context.Context, canRun bool, timeoutSec int) (model.RunnerWork, error) {
	q := url.Values{}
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

func (c *Client) ProjectGraph(ctx context.Context, project string) (model.ProjectGraph, error) {
	var out model.ProjectGraph
	err := c.doJSON(ctx, http.MethodGet, "/api/projects/"+url.PathEscape(project)+"/graph", nil, &out)
	return out, err
}

func (c *Client) PostSuggestions(ctx context.Context, project string, req model.SuggestionsRequest) error {
	return c.doJSON(ctx, http.MethodPost, "/api/projects/"+url.PathEscape(project)+"/suggestions", req, nil)
}

func (c *Client) ClaimTask(ctx context.Context, id int64, req model.ClaimRequest) (model.Task, error) {
	var out model.Task
	err := c.doJSON(ctx, http.MethodPost, fmt.Sprintf("/api/tasks/%d/claim", id), req, &out)
	return out, err
}

func (c *Client) MarkMerged(ctx context.Context, id int64, req model.MergedRequest) (model.Task, error) {
	var out model.Task
	err := c.doJSON(ctx, http.MethodPost, fmt.Sprintf("/api/tasks/%d/merged", id), req, &out)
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
		return fmt.Errorf("%w: %s", ErrConflict, strings.TrimSpace(string(data)))
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("HTTP %d %s: %s", resp.StatusCode, path, strings.TrimSpace(string(data)))
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}
