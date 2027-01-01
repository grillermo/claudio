package proxy

import (
	"context"
	"fmt"
	"strings"

	"claudio/internal/model"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// AddLoopTaskInput is the add_loop_task MCP tool argument.
type AddLoopTaskInput struct {
	App            string `json:"app" jsonschema:"app the task works in: the name of its repo folder in ~/c"`
	Title          string `json:"title" jsonschema:"short title for the task and its project"`
	Prompt         string `json:"prompt" jsonschema:"complete self-contained prompt for the task"`
	DeployPrompt   string `json:"deploy_prompt,omitempty" jsonschema:"optional prompt for the project's deploy task; omit when no deploy is needed"`
	Subject        string `json:"subject" jsonschema:"deduplication key that must not have two open tasks, such as readitsoon or readitsoon/major"`
	Fingerprint    string `json:"fingerprint" jsonschema:"exact change identifier, such as a sorted list of package@version"`
	NeedsApproval  bool   `json:"needs_approval,omitempty" jsonschema:"true when the task must wait for user approval instead of running automatically"`
	ApprovalReason string `json:"approval_reason,omitempty" jsonschema:"why the task needs approval (required when needs_approval is true); becomes the task's first line"`
}

// AddLoopTaskOutput is the add_loop_task MCP tool result.
type AddLoopTaskOutput struct {
	Result       string `json:"result"`
	TaskID       *int64 `json:"task_id,omitempty"`
	DeployTaskID *int64 `json:"deploy_task_id,omitempty"`
	ProjectID    *int64 `json:"project_id,omitempty"`
	Message      string `json:"message,omitempty"`
}

const addLoopTaskDescription = `Create or update a task on behalf of the currently running Claudio loop.
Only a loop run's own session may call this tool. Use a stable subject (for example "readitsoon" or "readitsoon/major") to prevent duplicate open tasks, and a fingerprint representing the exact target change (for example sorted "package@version" pairs).
Results: "created" (new project and task, plus optional deploy task), "updated" (replaced the prompt of an open unstarted task with a new fingerprint), "exists" (an open task already covers this subject and is started or has the same fingerprint), or "already_tried" (this exact subject and fingerprint was already tried before).`

func registerLoopTools(s *mcp.Server, c *Client) {
	mcp.AddTool(s, &mcp.Tool{Name: "add_loop_task", Description: addLoopTaskDescription},
		func(ctx context.Context, req *mcp.CallToolRequest, in AddLoopTaskInput) (*mcp.CallToolResult, AddLoopTaskOutput, error) {
			out, err := addLoopTask(ctx, c, in)
			return nil, out, err
		})
}

func addLoopTask(ctx context.Context, c *Client, in AddLoopTaskInput) (AddLoopTaskOutput, error) {
	if c.TaskID == nil || *c.TaskID <= 0 {
		return AddLoopTaskOutput{}, fmt.Errorf("add_loop_task may only be called from a loop run's own session (no CLAUDIO_TASK_ID set)")
	}
	res, err := c.AddLoopTask(ctx, model.AddLoopTaskRequest{
		CallerTaskID:   *c.TaskID,
		App:            strings.TrimSpace(in.App),
		Title:          strings.TrimSpace(in.Title),
		Prompt:         strings.TrimSpace(in.Prompt),
		DeployPrompt:   strings.TrimSpace(in.DeployPrompt),
		Subject:        strings.TrimSpace(in.Subject),
		Fingerprint:    strings.TrimSpace(in.Fingerprint),
		NeedsApproval:  in.NeedsApproval,
		ApprovalReason: strings.TrimSpace(in.ApprovalReason),
	})
	if err != nil {
		return AddLoopTaskOutput{}, err
	}
	return AddLoopTaskOutput{
		Result:       res.Result,
		TaskID:       res.TaskID,
		DeployTaskID: res.DeployTaskID,
		ProjectID:    res.ProjectID,
		Message:      res.Message,
	}, nil
}

// AddLoopTask posts a loop-generated task to POST /api/loops/tasks.
func (c *Client) AddLoopTask(ctx context.Context, req model.AddLoopTaskRequest) (model.AddLoopTaskResponse, error) {
	var out model.AddLoopTaskResponse
	_, err := c.do(ctx, "POST", "/api/loops/tasks", req, &out)
	return out, err
}
