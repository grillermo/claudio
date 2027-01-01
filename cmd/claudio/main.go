// claudio is the small CLI for interacting with claudio-server from any terminal or tmux pane.
// Subcommands:
//
//	claudio done [--summary "..."] [task-id]
//	claudio add [--title "..."] <app> "<prompt>"
//	claudio review <file> [--title T] [--summary S] [--review-id N] [--change-summary C] [--json]
//	claudio review-apply <review-id>
//	claudio notify --title T [--link URL [--label L]]... [--failed] [--task N] <message>
//	claudio stop-hook
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"claudio/internal/model"
	"claudio/internal/reviewfile"
	"claudio/internal/serverurl"
)

// stdout and stderr are where review and notify print; tests swap them.
var (
	stdout io.Writer = os.Stdout
	stderr io.Writer = os.Stderr
	stdin  io.Reader = os.Stdin
)

// An image upload is retried for up to uploadTimeout, waiting at most uploadBackoff between
// attempts; tests shorten the backoff.
var uploadBackoff = 30 * time.Second

const uploadTimeout = 2 * time.Minute

func main() {
	baseURL := serverurl.Resolve(os.Getenv("CLAUDIO_URL"))
	if err := run(baseURL, &http.Client{Timeout: 15 * time.Second}, os.Args[1:], os.Getenv("CLAUDIO_TASK_ID")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(baseURL string, client *http.Client, args []string, envTaskID string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: claudio <done|add|review|review-apply|notify|stop-hook> [args...]")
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
		out, err := fireTransition(client, baseURL, id, "complete", model.TransitionRequest{Actor: "agent", Summary: *summary})
		if err != nil {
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
		source, _ := strconv.ParseInt(envTaskID, 10, 64) // 0 outside a task's session
		var out model.Task
		if err := postJSON(client, baseURL+"/api/tasks", model.CreateTaskRequest{App: app, Title: *title, Prompt: prompt, SourceTaskID: source}, &out); err != nil {
			return err
		}
		fmt.Printf("task #%d (%s) queued for orchestrator in %s\n", out.ID, out.Title, out.App)
		return nil

	case "review":
		return runReview(baseURL, client, args[1:], envTaskID)
	case "review-apply":
		return runReviewApply(baseURL, client, args[1:])
	case "notify":
		return runNotify(baseURL, client, args[1:], envTaskID)
	case "stop-hook":
		return runStopHook(baseURL, client, envTaskID)
	default:
		return fmt.Errorf("unknown subcommand %q", args[0])
	}
}

// fireTransition POSTs a trigger to the task. A 409 that permits retry_merge (the task is in
// needs_review) is retried once as retry_merge, so an agent's complete still re-queues a failed
// merge; any other refusal comes back as the server's message.
func fireTransition(c *http.Client, baseURL string, id int64, trigger string, req model.TransitionRequest) (model.Task, error) {
	var out model.Task
	url := fmt.Sprintf("%s/api/tasks/%d/transitions/%s", baseURL, id, trigger)
	err := postJSON(c, url, req, &out)
	if err == nil {
		return out, nil
	}
	const marker = "HTTP 409: "
	if trigger == "complete" && strings.Contains(err.Error(), marker) {
		raw := err.Error()[strings.Index(err.Error(), marker)+len(marker):]
		var conflict model.TransitionConflict
		if json.Unmarshal([]byte(raw), &conflict) == nil {
			if slices.Contains(conflict.Permitted, "retry_merge") {
				return fireTransition(c, baseURL, id, "retry_merge", req)
			}
			if conflict.Error != "" {
				return out, fmt.Errorf("claudio: %s", conflict.Error)
			}
		}
	}
	return out, err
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
	images, err := reviewfile.ReadImages(cwd, doc.Dir, home, doc.Content, nil)
	if err != nil {
		return fmt.Errorf("claudio review: %w", err)
	}
	machine := machineName()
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
	req.Images = images.Refs
	ctx, cancel := context.WithTimeout(context.Background(), uploadTimeout)
	defer cancel()
	uploader := *client
	uploader.Timeout = 0 // a 5 MiB file over a slow link needs more than the client's timeout; ctx bounds it
	if err := reviewfile.Upload(ctx, &uploader, baseURL, images.Files, uploadBackoff); err != nil {
		return fmt.Errorf("claudio review: %w", err)
	}
	for _, w := range images.Warnings {
		fmt.Fprintln(stderr, "warning: "+w)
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
	if out.UndeliveredFeedback != "" {
		fmt.Fprintf(stdout, "The user had already commented on, edited or answered questions in the previous version. This feedback reached nobody else, so handle it now and publish another version if it changes the document:\n\n%s\n", out.UndeliveredFeedback)
	}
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
