package proxy

import (
	"context"
	"fmt"
	"strings"
	"time"

	"claudio/internal/model"
	"claudio/internal/reviewfile"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Options tune the ask_question wait loop.
type Options struct {
	// PollEvery is how long each long-poll lasts; a progress ping follows each one.
	PollEvery time.Duration
	// MaxBlock is how long one ask_question call may block before it returns
	// pending=true. It must stay under Claude Code's MCP_TOOL_TIMEOUT (about 28 h by default).
	MaxBlock time.Duration
}

// AskInput is the ask_question argument.
type AskInput struct {
	Questions []model.QuestionInput `json:"questions" jsonschema:"1 to 4 questions; each becomes its own inbox card"`
	Summary   string                `json:"summary" jsonschema:"2-4 sentences on the current step only, so the user can answer without the terminal"`
	Attention string                `json:"attention,omitempty" jsonschema:"silent (default), badge or buzz"`
}

// AnswerOut is one answered question as Claude sees it.
type AnswerOut struct {
	ID       int64    `json:"id"`
	Question string   `json:"question"`
	Selected []string `json:"selected,omitempty"`
	Note     string   `json:"note,omitempty"`
	Text     string   `json:"text,omitempty"`
	Source   string   `json:"source"`
}

// AskOutput is the ask_question result.
type AskOutput struct {
	Answers []AnswerOut `json:"answers"`
	Pending bool        `json:"pending"`
	Deleted bool        `json:"deleted,omitempty"`
	Message string      `json:"message,omitempty"`
}

// RecordInput is the record_answer argument.
type RecordInput struct {
	QuestionID int64    `json:"question_id" jsonschema:"the inbox card id shown when the question was asked"`
	Selected   []string `json:"selected,omitempty" jsonschema:"option labels the user chose"`
	Note       string   `json:"note,omitempty" jsonschema:"comment added to the chosen option"`
	Text       string   `json:"text,omitempty" jsonschema:"free-text answer when no option fits"`
}

// RecordOutput is the record_answer result.
type RecordOutput struct {
	Recorded bool      `json:"recorded"`
	Conflict bool      `json:"conflict"`
	Answer   AnswerOut `json:"answer"`
	Message  string    `json:"message,omitempty"`
}

// OpenOutput is the open_questions result.
type OpenOutput struct {
	Questions []model.Question `json:"questions"`
}

// CompleteTaskInput is the complete_task argument.
type CompleteTaskInput struct {
	TaskID  int64  `json:"task_id,omitempty" jsonschema:"task id to complete; defaults to CLAUDIO_TASK_ID when omitted"`
	Summary string `json:"summary,omitempty" jsonschema:"brief summary of what was completed"`
}

// CompleteTaskOutput is the complete_task result.
type CompleteTaskOutput struct {
	Task model.Task `json:"task"`
}

// OrchestrateInput is the orchestrate_app argument.
type OrchestrateInput struct {
	App          string `json:"app" jsonschema:"app to orchestrate: the name of its repo folder in ~/c"`
	DocumentPath string `json:"document_path,omitempty" jsonschema:"optional path to a plan or design document to split into draft tasks"`
	Summary      string `json:"summary,omitempty" jsonschema:"optional summary or context for the orchestrator"`
}

// OrchestrateProjectInput is the argument of orchestrate_project, the old name of orchestrate_app.
type OrchestrateProjectInput struct {
	Project      string `json:"project" jsonschema:"app to orchestrate: the name of its repo folder in ~/c"`
	DocumentPath string `json:"document_path,omitempty" jsonschema:"optional path to a plan or design document to split into draft tasks"`
	Summary      string `json:"summary,omitempty" jsonschema:"optional summary or context for the orchestrator"`
}

// OrchestrateOutput is the orchestrate_app result.
type OrchestrateOutput struct {
	Job model.OrchestrateJob `json:"job"`
}

// AddToQueueInput is the add_to_queue argument.
type AddToQueueInput struct {
	Prompt string `json:"prompt" jsonschema:"the task's prompt: the user's request, self-contained, since a fresh unattended session reads it with no other context"`
	Title  string `json:"title,omitempty" jsonschema:"optional short title; the orchestrator writes one when omitted"`
	App    string `json:"app,omitempty" jsonschema:"app the task belongs to: the name of its repo folder in ~/c; defaults to the app this session runs in"`
}

// AddToQueueOutput is the add_to_queue result.
type AddToQueueOutput struct {
	Task    model.Task `json:"task"`
	Message string     `json:"message"`
}

const addToQueueDescription = `Add a prompt to an app's Claudio task queue, to be done later by a queued Claudio task, not now.
Rule: after calling this, do not implement the task, start it, plan it, or change any code or files for it in this session. The queue runs it in its own session; doing it here would do the work twice. Report the task id and stop.
Define the task before calling: the queued session runs unattended and cannot ask the user anything, so settle every open point first. Ask the user through this server's ask_question tool, never in plain text or with another question tool: one card per open point, with options when you can name them. Wait for its answers, then put them in the prompt with the context the task needs. Skip ask_question only when the request leaves nothing to guess.
The prompt becomes a draft task with no project. It is on hold for a few seconds, so the user can still change it, and then the orchestrator's next pass places it: as a dependency of an existing project's unstarted tasks, as a follow-up to one, or as a new project. A small project (a new project of one or two tasks that waits on nothing unfinished outside it and that nothing outside it waits on, follow-ups of finished work included) is approved and queued at once; a task that waits on unfinished work outside its project, or has dependents outside it, waits for the user's approval, unless it lands in an approved project. A project ends with a deploy task that ships it, except a very simple one: a single task that ships no code (a research question, a docs-only change) runs alone, with no deploy task.`

const askDescription = `Ask the user one or more questions through their Claudio inbox (phone and Mac app) and wait for the answers. Use this instead of AskUserQuestion for every question to the user.
Before calling, print each question with its options in the terminal and say you are waiting on the inbox. The call blocks until the user answers every question, from the app or the terminal. Do not continue the task until it returns.
If the user types an answer in the terminal while you wait, call record_answer with that card's id.
Each answer has selected option labels, an optional note, or free text instead of an option; follow it exactly. Never answer for the user.
If the result has pending=true, call ask_question again with exactly the same questions: it reattaches to the same cards.
After a restart or resume, if an earlier ask_question has no result, call it again with the same questions: answered cards come back at once.`

// Register adds the Claudio tools to s.
func Register(s *mcp.Server, c *Client, opt Options) {
	mcp.AddTool(s, &mcp.Tool{Name: "ask_question", Description: askDescription}, func(ctx context.Context, req *mcp.CallToolRequest, in AskInput) (*mcp.CallToolResult, AskOutput, error) {
		out, err := ask(ctx, req, c, opt, in)
		return nil, out, err
	})
	mcp.AddTool(s, &mcp.Tool{Name: "record_answer", Description: "Record an answer the user typed in the terminal for an open inbox card. The first answer wins: if the app answered first, the result has conflict=true and the app's answer, which is the one to follow."},
		func(ctx context.Context, req *mcp.CallToolRequest, in RecordInput) (*mcp.CallToolResult, RecordOutput, error) {
			q, conflict, err := c.Answer(ctx, in.QuestionID, model.Answer{Selected: in.Selected, Note: in.Note, Text: in.Text, Source: "terminal"})
			if err != nil {
				return nil, RecordOutput{}, err
			}
			out := RecordOutput{Recorded: !conflict, Conflict: conflict, Answer: answerOut(q)}
			if conflict {
				out.Message = "The user already answered this card in the app; use that answer."
			}
			return nil, out, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "open_questions", Description: "List this app's open inbox cards and those answered in the last 24 hours, for this machine. Use after a resume to find questions you were waiting on."},
		func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, OpenOutput, error) {
			qs, err := c.Mine(ctx)
			if qs == nil {
				qs = []model.Question{}
			}
			return nil, OpenOutput{Questions: qs}, err
		})
	mcp.AddTool(s, &mcp.Tool{Name: "complete_task", Description: "Mark a Claudio task as completing and hand it back to the runner to merge. Defaults to the current CLAUDIO_TASK_ID when task_id is omitted."},
		func(ctx context.Context, req *mcp.CallToolRequest, in CompleteTaskInput) (*mcp.CallToolResult, CompleteTaskOutput, error) {
			id := in.TaskID
			if id == 0 && c.TaskID != nil {
				id = *c.TaskID
			}
			if id <= 0 {
				return nil, CompleteTaskOutput{}, fmt.Errorf("task_id is required (no CLAUDIO_TASK_ID set)")
			}
			task, err := c.CompleteTask(ctx, id, in.Summary)
			if err != nil {
				return nil, CompleteTaskOutput{}, err
			}
			return nil, CompleteTaskOutput{Task: task}, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "orchestrate_app", Description: "Queue an orchestrator pass for a Claudio app (optionally pointing at a plan/document path) so claudio-runner generates draft tasks and dependencies."},
		func(ctx context.Context, req *mcp.CallToolRequest, in OrchestrateInput) (*mcp.CallToolResult, OrchestrateOutput, error) {
			out, err := orchestrate(ctx, c, in)
			return nil, out, err
		})
	mcp.AddTool(s, &mcp.Tool{Name: "add_to_queue", Description: addToQueueDescription},
		func(ctx context.Context, req *mcp.CallToolRequest, in AddToQueueInput) (*mcp.CallToolResult, AddToQueueOutput, error) {
			out, err := addToQueue(ctx, c, in)
			return nil, out, err
		})
	mcp.AddTool(s, &mcp.Tool{Name: "orchestrate_project", Description: "Deprecated: old name of orchestrate_app. Use orchestrate_app."},
		func(ctx context.Context, req *mcp.CallToolRequest, in OrchestrateProjectInput) (*mcp.CallToolResult, OrchestrateOutput, error) {
			out, err := orchestrate(ctx, c, OrchestrateInput{App: in.Project, DocumentPath: in.DocumentPath, Summary: in.Summary})
			return nil, out, err
		})
	registerReviewTools(s, c)
	registerLoopTools(s, c)
}

func orchestrate(ctx context.Context, c *Client, in OrchestrateInput) (OrchestrateOutput, error) {
	if in.App == "" {
		return OrchestrateOutput{}, fmt.Errorf("app is required")
	}
	job, err := c.OrchestrateApp(ctx, in.App, in.DocumentPath, in.Summary)
	return OrchestrateOutput{Job: job}, err
}

func addToQueue(ctx context.Context, c *Client, in AddToQueueInput) (AddToQueueOutput, error) {
	in.Prompt = strings.TrimSpace(in.Prompt)
	if in.Prompt == "" {
		return AddToQueueOutput{}, fmt.Errorf("prompt is required")
	}
	app := strings.TrimSpace(in.App)
	if app == "" {
		app = appFromCwd(c.Session.Cwd)
	}
	if app == "" {
		return AddToQueueOutput{}, fmt.Errorf("app is required: this session's directory %q is not inside an app folder (~/c/<app>)", c.Session.Cwd)
	}
	task, err := c.CreateTask(ctx, model.CreateTaskRequest{App: app, Title: strings.TrimSpace(in.Title), Prompt: in.Prompt,
		SourceTaskID: c.sourceTask()})
	if err != nil {
		return AddToQueueOutput{}, err
	}
	hold := ""
	if task.Status == model.TaskStatusOnHold {
		hold = fmt.Sprintf(" It is on hold for about %d seconds, so the user can still open and change it.", int(model.NewTaskHold.Seconds()))
	}
	return AddToQueueOutput{Task: task, Message: fmt.Sprintf(
		"Added task %d to %s.%s The orchestrator's next pass places it: in a small new project (one or two tasks, nothing unfinished to wait on and nothing waiting on it, follow-ups of finished work included) it is queued at once; as a dependency or follow-up of unfinished tasks it waits for approval. Do not implement it in this session: the queue runs it. Report the task id and stop.", task.ID, app, hold)}, nil
}

// appFromCwd names the app a session runs in; see reviewfile.AppFromCwd.
func appFromCwd(cwd string) string { return reviewfile.AppFromCwd(cwd) }

func ask(ctx context.Context, req *mcp.CallToolRequest, c *Client, opt Options, in AskInput) (AskOutput, error) {
	if len(in.Questions) == 0 {
		return AskOutput{}, fmt.Errorf("at least one question is required")
	}
	qs, err := c.Ask(ctx, in.Summary, in.Attention, in.Questions)
	if err != nil {
		return AskOutput{}, err
	}
	ids := make([]int64, len(qs))
	for i, q := range qs {
		ids[i] = q.ID
	}
	token := req.Params.GetProgressToken()
	deadline := time.Now().Add(opt.MaxBlock)
	for n := 1; ; n++ {
		done, deleted, answered, err := c.Wait(ctx, ids, opt.PollEvery)
		if err != nil {
			return AskOutput{}, err
		}
		if deleted {
			out := AskOutput{
				Deleted: true,
				Message: "One or more questions were deleted while waiting (their task was deleted); do not re-ask and stop work.",
			}
			for _, q := range answered {
				if q.Answer != nil {
					out.Answers = append(out.Answers, answerOut(q))
				}
			}
			return out, nil
		}
		if done {
			out := AskOutput{}
			for _, q := range answered {
				out.Answers = append(out.Answers, answerOut(q))
			}
			return out, nil
		}
		if time.Now().After(deadline) {
			return AskOutput{Pending: true, Message: fmt.Sprintf("Still waiting on inbox cards %v. Call ask_question again with the same questions to keep waiting.", ids)}, nil
		}
		if token != nil {
			req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{
				ProgressToken: token, Progress: float64(n), Message: fmt.Sprintf("waiting on inbox cards %v", ids),
			})
		}
	}
}

func answerOut(q model.Question) AnswerOut {
	out := AnswerOut{ID: q.ID, Question: q.Question}
	if q.Answer != nil {
		out.Selected, out.Note, out.Text, out.Source = q.Answer.Selected, q.Answer.Note, q.Answer.Text, q.Answer.Source
	}
	return out
}
