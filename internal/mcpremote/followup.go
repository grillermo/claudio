package mcpremote

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"claudio/internal/model"
)

// The follow-up context block, ported from the iOS app's FollowUpContext so a follow-up added
// through the connector reads the same as one added with the "Follow-up task" button.
const (
	followUpSummaryChars = 3000
	followUpPromptChars  = 1500
	followUpTruncated    = "… [truncated]"
	followUpNoSummary    = "summary not available yet"
)

// AddFollowUpTaskInput is the add_follow_up_task argument.
type AddFollowUpTaskInput struct {
	TaskID int64  `json:"task_id" jsonschema:"the id of the task to follow up, e.g. 39"`
	Prompt string `json:"prompt" jsonschema:"what the follow-up should do; the original task's title, summary and prompt are appended for context"`
	Title  string `json:"title,omitempty" jsonschema:"short title; derived from the prompt when omitted"`
}

// FollowUpOutput is the add_follow_up_task result.
type FollowUpOutput struct {
	ID               int64  `json:"id"`
	Title            string `json:"title"`
	App              string `json:"app"`
	Status           string `json:"status"`
	FollowsUp        int64  `json:"follows_up"`
	LinkedToOriginal bool   `json:"linked_to_original"` // the edge from the original was added
	WaitsOnOriginal  bool   `json:"waits_on_original"`  // linked, and the original is not done yet
	Message          string `json:"message"`
}

// offersFollowUp says whether a task in status can get a follow-up: every status but cancelled.
func offersFollowUp(status string) bool { return status != model.TaskStatusCancelled }

// followUpEdge is the dependency a follow-up to original gets, for every status that offers a
// follow-up, so the graph always connects the two. From a task that is not done the follow-up
// waits for it; from a done task the edge is already satisfied. It is nil for a cancelled task.
func followUpEdge(original model.Task) *model.AddDependencyRequest {
	if !offersFollowUp(original.Status) {
		return nil
	}
	return &model.AddDependencyRequest{DepKind: model.DepKindTask, DepID: original.ID,
		Source: model.DepSourceUser, Reason: fmt.Sprintf("Follow-up to task #%d", original.ID)}
}

// truncateFollowUp trims s and caps it at n runes, marking the cut.
func truncateFollowUp(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if n <= 0 || len(r) <= n {
		return s
	}
	return string(r[:n]) + followUpTruncated
}

// followUpContextBlock describes original for the follow-up's runner: its id, title, app,
// branch and (when not done) status, then its summary and its prompt, each trimmed.
func followUpContextBlock(original model.Task) string {
	done := original.Status == model.TaskStatusDone
	title := strings.TrimSpace(original.Title)
	if title == "" {
		title = fmt.Sprintf("Task #%d", original.ID)
	}
	meta := "app " + original.App
	if b := strings.TrimSpace(original.Branch); b != "" {
		meta += ", branch " + b
	}
	if !done {
		meta += ", status " + original.Status
	}
	sections := []string{fmt.Sprintf("Follow-up to task #%d \"%s\" (%s)", original.ID, title, meta)}
	if s := strings.TrimSpace(original.Summary); s != "" {
		sections = append(sections, "Previous task summary:\n"+truncateFollowUp(s, followUpSummaryChars))
	} else if !done {
		sections = append(sections, "Previous task summary:\n"+followUpNoSummary)
	}
	if len(original.Commits) > 0 {
		sections = append(sections, fmt.Sprintf("Commits task #%d merged to main (oldest first; git show <hash> for each):\n%s",
			original.ID, strings.Join(original.Commits, "\n")))
	}
	if p := strings.TrimSpace(original.Prompt); p != "" {
		sections = append(sections, "Original task prompt:\n"+truncateFollowUp(p, followUpPromptChars))
	}
	return strings.Join(sections, "\n\n")
}

// composeFollowUp is the follow-up's prompt: the user's text first, so a title derived from
// it stays meaningful, then the context block. Empty text becomes "Follow-up to task #N.".
func composeFollowUp(userText string, original model.Task) string {
	text := strings.TrimSpace(userText)
	if text == "" {
		text = fmt.Sprintf("Follow-up to task #%d.", original.ID)
	}
	return text + "\n\n" + followUpContextBlock(original)
}

// addFollowUpTask does what the app's "Follow-up task" button does: it creates a task in
// the original's app with the composed prompt and links it to the original with an edge, so it
// waits on an original that is not done yet. A failed edge keeps the created task and says so.
func addFollowUpTask(ctx context.Context, c *Client, in AddFollowUpTaskInput) (FollowUpOutput, error) {
	if in.TaskID <= 0 {
		return FollowUpOutput{}, errors.New("task_id is required: the number of the task to follow up, e.g. 39")
	}
	original, err := c.GetTask(ctx, in.TaskID)
	if err != nil {
		return FollowUpOutput{}, notFound(err, "task", in.TaskID)
	}
	if !offersFollowUp(original.Status) {
		return FollowUpOutput{}, fmt.Errorf("task %d was cancelled; a cancelled task cannot get a follow-up (use add_task for new work)", in.TaskID)
	}
	t, err := c.CreateTask(ctx, model.CreateTaskRequest{App: original.App, Title: strings.TrimSpace(in.Title),
		Prompt: composeFollowUp(in.Prompt, original), SourceTaskID: original.ID})
	if err != nil {
		return FollowUpOutput{}, err
	}
	out := FollowUpOutput{FollowsUp: original.ID}
	var edgeErr error
	if edge := followUpEdge(original); edge != nil {
		if _, edgeErr = c.AddDependency(ctx, t.ID, *edge); edgeErr == nil {
			out.LinkedToOriginal = true
			out.WaitsOnOriginal = original.Status != model.TaskStatusDone
			if fresh, err := c.GetTask(ctx, t.ID); err == nil {
				t = fresh // the edge may have placed it in the original's project
			}
		}
	}
	out.ID, out.Title, out.App, out.Status = t.ID, t.Title, t.App, t.Status
	out.Message = followUpMessage(t, original, edgeErr)
	return out, nil
}

// followUpMessage says what add_follow_up_task did, including a failed edge.
func followUpMessage(t, original model.Task, edgeErr error) string {
	msg := fmt.Sprintf("Added follow-up task %d to %s %s.", t.ID, t.App, addedAs(t))
	done := original.Status == model.TaskStatusDone
	switch {
	case edgeErr != nil && done:
		msg += fmt.Sprintf(" The follow-up was created, but it could not be linked to task %d (%v), so the graph does not connect them.", original.ID, edgeErr)
	case edgeErr != nil:
		msg += fmt.Sprintf(" The follow-up was created, but it could not be linked to task %d (%v); it may run before task %d finishes.", original.ID, edgeErr, original.ID)
	case done:
		msg += fmt.Sprintf(" It is linked to task %d on the graph; task %d is done, so it does not wait on it.", original.ID, original.ID)
	default:
		msg += fmt.Sprintf(" It waits on task %d (%s) and runs after it is done.", original.ID, original.Status)
	}
	return msg
}
