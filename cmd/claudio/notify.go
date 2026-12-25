package main

import (
	"bytes"
	"encoding/json"
	"errors"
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

const notifyUsage = "usage: claudio notify --title T [--link URL [--label L]]... [--failed] [--task N] <message>"

// notifyTimeout outlasts the server, which sends the push before it answers.
const notifyTimeout = 30 * time.Second

// linkFlag collects --link; labelFlag names the link before it.
type linkFlag struct{ links *[]model.NotificationLink }

func (f linkFlag) String() string { return "" }

func (f linkFlag) Set(v string) error {
	if len(*f.links) == model.MaxNotificationLinks {
		return fmt.Errorf("at most %d links", model.MaxNotificationLinks)
	}
	*f.links = append(*f.links, model.NotificationLink{URL: v})
	return nil
}

type labelFlag struct{ links *[]model.NotificationLink }

func (f labelFlag) String() string { return "" }

func (f labelFlag) Set(v string) error {
	n := len(*f.links)
	if n == 0 || (*f.links)[n-1].Label != "" {
		return errors.New("--label names the --link before it, once")
	}
	(*f.links)[n-1].Label = v
	return nil
}

// runNotify posts one notification and prints what became of it. A send that reaches nobody
// is an error: there is no retry and no other channel.
func runNotify(baseURL string, client *http.Client, args []string, envTaskID string) error {
	var links []model.NotificationLink
	fs := flag.NewFlagSet("notify", flag.ContinueOnError)
	title := fs.String("title", "", "notification title")
	fs.Var(linkFlag{&links}, "link", "http, https or itms-services URL; up to 3, tapping opens the first")
	fs.Var(labelFlag{&links}, "label", "name of the --link before it")
	failed := fs.Bool("failed", false, "something failed: push it even from a deploy task")
	task := fs.String("task", "", "task id; defaults to CLAUDIO_TASK_ID, 0 for none")
	fs.SetOutput(io.Discard) // main prints the one error line
	words, err := parseInterspersed(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		return errors.New(notifyUsage)
	}
	if err != nil {
		return fmt.Errorf("claudio notify: %w", err)
	}
	message := strings.TrimSpace(strings.Join(words, " "))
	if strings.TrimSpace(*title) == "" || message == "" {
		return errors.New(notifyUsage)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("claudio notify: %w", err)
	}
	req := model.PostNotificationRequest{Title: *title, Body: message, Links: links, Failed: *failed,
		App: reviewfile.AppFromCwd(cwd), Machine: machineName()}
	if *task != "" {
		id, err := strconv.ParseInt(*task, 10, 64)
		if err != nil || id < 0 {
			return fmt.Errorf("claudio notify: --task takes a task id, not %q", *task)
		}
		if id > 0 {
			req.TaskID = &id
		}
	} else if id, err := strconv.ParseInt(envTaskID, 10, 64); err == nil && id > 0 {
		req.TaskID = &id
	}

	out, err := sendNotification(client, baseURL, req)
	if err != nil {
		return err
	}
	if out.Warning != "" {
		fmt.Fprintln(stderr, "warning: "+out.Warning)
	}
	id := out.Notification.ID
	switch out.Result {
	case model.NotificationAttached:
		fmt.Fprintf(stdout, "notification #%d attached to this task's deploy push\n", id)
	case model.NotificationRepeat:
		fmt.Fprintf(stdout, "not sent again: same as notification #%d from the last 10 minutes\n", id)
	case model.NotificationReviewLink:
		fmt.Fprintln(stdout, "not sent: the link is a Claudio review page, which notifies by itself")
	default:
		plural := "s"
		if out.Devices == 1 {
			plural = ""
		}
		fmt.Fprintf(stdout, "notification #%d sent to %d device%s\n", id, out.Devices, plural)
	}
	return nil
}

func sendNotification(client *http.Client, baseURL string, req model.PostNotificationRequest) (model.PostNotificationResponse, error) {
	var out model.PostNotificationResponse
	b, err := json.Marshal(req)
	if err != nil {
		return out, fmt.Errorf("claudio notify: %w", err)
	}
	c := *client
	c.Timeout = notifyTimeout
	resp, err := c.Post(baseURL+"/api/notifications", "application/json", bytes.NewReader(b))
	if err != nil {
		return out, fmt.Errorf("claudio notify: no answer from %s: %w", baseURL, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return out, fmt.Errorf("claudio notify: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		var refusal struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &refusal) == nil && refusal.Error != "" {
			return out, fmt.Errorf("claudio notify: %s", refusal.Error)
		}
		return out, fmt.Errorf("claudio notify: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return out, fmt.Errorf("claudio notify: %w", err)
	}
	return out, nil
}

// machineName is CLAUDIO_MACHINE, else the short hostname.
func machineName() string {
	if m := os.Getenv("CLAUDIO_MACHINE"); m != "" {
		return m
	}
	host, _ := os.Hostname()
	return strings.ToLower(strings.Split(host, ".")[0])
}
