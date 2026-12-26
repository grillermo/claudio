package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"claudio/internal/model"
)

// stopHookMaxBlocks bounds how many times one session may be blocked from stopping, so a
// stuck task can never loop forever waiting for the user to answer in plain text.
const stopHookMaxBlocks = 3

// stopHookTimeout bounds how long the hook waits for the server before failing open: a Stop
// hook sits on the critical path of every turn, and the task must never hang because the
// server is slow or unreachable.
const stopHookTimeout = 5 * time.Second

// stopHookReason tells the agent how to end its turn instead of leaving a plain-text question
// nobody but a human watching the terminal could answer.
const stopHookReason = "This task is still running on the server, and this turn is ending without complete_task. " +
	"If you are asking or waiting for anything from the user, ask it now with the claudio MCP server's ask_question tool " +
	"(or publish a document with create_review) -- never in plain text, since nobody is watching this terminal. " +
	"If the work is finished, commit your changes and call complete_task. " +
	"If an ask_question call already returned pending=true, call it again with the same questions."

// defaultStopHookStateDir is stopHookStateDir's default. Tests point stopHookStateDir at a
// scratch directory instead.
func defaultStopHookStateDir() string { return os.TempDir() }

var stopHookStateDir = defaultStopHookStateDir

// stopHookBackgroundTask is one entry of the Stop hook input's background_tasks array: a
// background shell, subagent, monitor or MCP/workflow task still in flight or scheduled.
type stopHookBackgroundTask struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Status string `json:"status"`
}

// stopHookSessionCron is one entry of session_crons: a scheduled wake-up that will resume
// this session on its own.
type stopHookSessionCron struct {
	ID string `json:"id"`
}

// stopHookInput is the subset of Claude Code's Stop hook JSON stdin that this hook reads.
type stopHookInput struct {
	SessionID       string                   `json:"session_id"`
	BackgroundTasks []stopHookBackgroundTask `json:"background_tasks"`
	SessionCrons    []stopHookSessionCron    `json:"session_crons"`
}

// stopHookOutput is a Stop hook's JSON stdout. An empty Decision (the zero value) is omitted,
// which allows the stop.
type stopHookOutput struct {
	Decision string `json:"decision,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// runStopHook implements `claudio stop-hook`, a Claude Code Stop hook. It reads the hook's
// JSON from stdin and blocks the stop (prints a "block" decision) only while CLAUDIO_TASK_ID
// names a task that the server still shows as running -- i.e. the agent is ending its turn
// without having called complete_task. It allows the stop (prints nothing) whenever blocking
// could not help: no task id set, the session has its own background work that will wake it
// again, the task is no longer running, the server cannot be reached, or this session has
// already been blocked the bounded number of times.
func runStopHook(baseURL string, client *http.Client, envTaskID string) error {
	data, err := io.ReadAll(stdin)
	if err != nil {
		return nil
	}
	var in stopHookInput
	if json.Unmarshal(data, &in) != nil {
		return nil
	}

	if len(in.BackgroundTasks) > 0 || len(in.SessionCrons) > 0 {
		return nil
	}

	id, err := strconv.ParseInt(envTaskID, 10, 64)
	if err != nil || id <= 0 {
		return nil
	}

	task, err := getTaskForStopHook(client, baseURL, id)
	if err != nil || task.Status != model.TaskStatusRunning {
		return nil
	}

	if !stopHookMayBlock(in.SessionID, id) {
		return nil
	}

	return json.NewEncoder(stdout).Encode(stopHookOutput{Decision: "block", Reason: stopHookReason})
}

// getTaskForStopHook fetches the task's current status with a short timeout, so an unreachable
// or slow server fails open rather than holding up the agent's turn.
func getTaskForStopHook(client *http.Client, baseURL string, id int64) (model.Task, error) {
	var out model.Task
	c := *client
	c.Timeout = stopHookTimeout
	resp, err := c.Get(fmt.Sprintf("%s/api/tasks/%d", baseURL, id))
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return out, err
	}
	if resp.StatusCode/100 != 2 {
		return out, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return out, json.Unmarshal(data, &out)
}

// stopHookMayBlock reports whether this session may still be blocked, and records the attempt
// when it may: a per-session counter file under stopHookStateDir, so a fresh hook process each
// turn still remembers how many times it has already blocked this session.
func stopHookMayBlock(sessionID string, taskID int64) bool {
	key := sessionID
	if key == "" {
		key = fmt.Sprintf("task-%d", taskID)
	}
	path := filepath.Join(stopHookStateDir(), "claudio-stop-hook-"+sanitizeStopHookKey(key)+".count")

	n := 0
	if b, err := os.ReadFile(path); err == nil {
		n, _ = strconv.Atoi(strings.TrimSpace(string(b)))
	}
	if n >= stopHookMaxBlocks {
		return false
	}
	_ = os.WriteFile(path, []byte(strconv.Itoa(n+1)), 0o600)
	return true
}

func sanitizeStopHookKey(key string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		default:
			return '_'
		}
	}, key)
}
