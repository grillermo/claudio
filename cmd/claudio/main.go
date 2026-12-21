// claudio is the small CLI for interacting with claudio-server from any terminal or tmux pane.
// Subcommands:
//
//	claudio done [--summary "..."] [task-id]
//	claudio add [--title "..."] <project> "<prompt>"
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"claudio/internal/model"
)

func main() {
	baseURL := strings.TrimRight(os.Getenv("CLAUDIO_URL"), "/")
	if baseURL == "" {
		baseURL = "http://192.168.1.1:4610"
	}
	if err := run(baseURL, &http.Client{Timeout: 15 * time.Second}, os.Args[1:], os.Getenv("CLAUDIO_TASK_ID")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(baseURL string, client *http.Client, args []string, envTaskID string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: claudio <done|add> [args...]")
	}
	switch args[0] {
	case "done":
		fs := flag.NewFlagSet("done", flag.ContinueOnError)
		summary := fs.String("summary", "", "handoff summary for downstream tasks")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		rawID := envTaskID
		if fs.NArg() > 0 {
			rawID = fs.Arg(0)
		}
		id, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil || id <= 0 {
			return fmt.Errorf("claudio done: pass a task id or set CLAUDIO_TASK_ID")
		}
		var out model.Task
		if err := postJSON(client, fmt.Sprintf("%s/api/tasks/%d/complete", baseURL, id), model.CompleteRequest{Summary: *summary}, &out); err != nil {
			return err
		}
		fmt.Printf("task #%d (%s) -> %s\n", out.ID, out.Title, out.Status)
		return nil

	case "add":
		fs := flag.NewFlagSet("add", flag.ContinueOnError)
		title := fs.String("title", "", "optional short title")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return fmt.Errorf("usage: claudio add [--title ...] <project> <prompt>")
		}
		project := fs.Arg(0)
		prompt := strings.Join(fs.Args()[1:], " ")
		var out model.Task
		if err := postJSON(client, baseURL+"/api/tasks", model.CreateTaskRequest{Project: project, Title: *title, Prompt: prompt}, &out); err != nil {
			return err
		}
		fmt.Printf("task #%d (%s) queued for orchestrator in %s\n", out.ID, out.Title, out.Project)
		return nil

	default:
		return fmt.Errorf("unknown subcommand %q", args[0])
	}
}

func postJSON(c *http.Client, url string, body, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("claudio: %w", err)
	}
	resp, err := c.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		return fmt.Errorf("claudio: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("claudio: %w", err)
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("claudio: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}
