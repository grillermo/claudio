// claudio is the small CLI for interacting with claudio-server from any terminal or tmux pane.
// Subcommands:
//
//	claudio done [--summary "..."] [task-id]
//	claudio add [--title "..."] <app> "<prompt>"
//	claudio review <file> [--title T] [--summary S] [--review-id N] [--change-summary C] [--json]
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
	"claudio/internal/reviewfile"
)

// stdout is where review prints; tests swap it.
var stdout io.Writer = os.Stdout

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
		return fmt.Errorf("usage: claudio <done|add|review> [args...]")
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
			return fmt.Errorf("usage: claudio add [--title ...] <app> <prompt>")
		}
		app := fs.Arg(0)
		prompt := strings.Join(fs.Args()[1:], " ")
		var out model.Task
		if err := postJSON(client, baseURL+"/api/tasks", model.CreateTaskRequest{App: app, Title: *title, Prompt: prompt}, &out); err != nil {
			return err
		}
		fmt.Printf("task #%d (%s) queued for orchestrator in %s\n", out.ID, out.Title, out.App)
		return nil

	case "review":
		return runReview(baseURL, client, args[1:], envTaskID)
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

// runReview posts one markdown file to POST /api/reviews and returns at once; it never waits
// for the user's decision.
func runReview(baseURL string, client *http.Client, args []string, envTaskID string) error {
	fs := flag.NewFlagSet("review", flag.ContinueOnError)
	title := fs.String("title", "", "short title; defaults to the first heading or the file name")
	summary := fs.String("summary", "", "2-4 sentences on what the document is and what to review")
	reviewID := fs.Int64("review-id", 0, "previous review id when publishing a revised version")
	changeSummary := fs.String("change-summary", "", "what changed in this revision")
	attention := fs.String("attention", "", "buzz (default), badge or silent")
	taskID := fs.Int64("task-id", 0, "originating task id; defaults to CLAUDIO_TASK_ID")
	asJSON := fs.Bool("json", false, "print the review as one JSON line")
	files, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(files) != 1 {
		return fmt.Errorf("usage: claudio review <file> [--title T] [--summary S] [--review-id N] [--change-summary C] [--attention A] [--task-id N] [--json]")
	}
	if *reviewID == 0 && strings.TrimSpace(*summary) == "" {
		return fmt.Errorf("claudio review: --summary is required for a first version")
	}
	switch *attention {
	case "", "buzz", "badge", "silent":
	default:
		return fmt.Errorf("claudio review: attention must be buzz, badge or silent, not %q", *attention)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("claudio review: %w", err)
	}
	home, _ := os.UserHomeDir()
	doc, err := reviewfile.Read(cwd, files[0], home)
	if err != nil {
		return fmt.Errorf("claudio review: %w", err)
	}
	app := reviewfile.AppFromCwd(cwd)
	if app == "" && *reviewID == 0 {
		return fmt.Errorf("claudio review: %q is not inside an app folder (~/c/<app>)", cwd)
	}
	machine := os.Getenv("CLAUDIO_MACHINE")
	if machine == "" {
		host, _ := os.Hostname()
		machine = strings.ToLower(strings.Split(host, ".")[0])
	}
	req := model.PostReviewRequest{
		ReviewID: *reviewID, Machine: machine, Cwd: cwd, App: app, Path: doc.Path, Summary: strings.TrimSpace(*summary),
		ChangeSummary: strings.TrimSpace(*changeSummary), Attention: *attention, Content: doc.Content, Title: strings.TrimSpace(*title),
	}
	if req.Title == "" && *reviewID == 0 {
		req.Title = doc.Title
	}
	if *taskID > 0 {
		req.TaskID = taskID
	} else if id, err := strconv.ParseInt(envTaskID, 10, 64); err == nil && id > 0 {
		req.TaskID = &id
	}
	var out model.Review
	if err := postJSON(client, baseURL+"/api/reviews", req, &out); err != nil {
		return err
	}
	out.URL = reviewfile.AbsURL(baseURL, out.URL)
	if *asJSON {
		return json.NewEncoder(stdout).Encode(out)
	}
	fmt.Fprintf(stdout, "review #%d v%d (%s)\n%s\n", out.ID, out.Version, out.Status, out.URL)
	return nil
}

// parseInterspersed parses flags that may come before or after the positional arguments,
// which flag.FlagSet does not (it stops at the first non-flag).
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return pos, nil
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
}
