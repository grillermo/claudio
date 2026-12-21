package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"claudio/internal/model"
)

const orchestratorSystemPrompt = `You are Claudio's dependency orchestrator. Analyze the app's current task/question graph and any attached spec or implementation plan, then return structured JSON describing newly decomposed draft tasks, title improvements for untitled draft tasks, and minimal acyclic dependency edges.

Rules:
1. Primary responsibility — protect the context window (prevails when in doubt): Target <=50% of an implementing agent's context window per task. Split any oversized prompt, spec, or plan into smaller dependent draft tasks (set replace_task_id when subdividing an existing oversized draft task).
2. Secondary responsibility — deliver standalone, mergeable value: Each task should leave main green (compiles, tests pass) when auto-merged. When <=50% context conflicts with full end-to-end value, keeping the task small prevails; aim for the middle ground.
3. Natural seams: Split along subsystem/repo/layer boundaries (e.g. external repo, shared model contract, store core vs. flow, API CRUD vs. runner feed, proxy, CLI, SwiftUI UI) and project steps/milestones to maximize safe parallelism.
4. Minimal acyclic edges: Only add A -> B when B genuinely needs A's merged code, schema, contract, or question answer. Every edge must include a 1-line reason. Never introduce cycles.
5. Self-contained prompts: Name exact files/components owned, tests to pass, and the handoff summary to write.`

const orchestratorJSONSchema = `{
  "type": "object",
  "required": ["summary", "new_tasks", "edges"],
  "properties": {
    "summary": { "type": "string" },
    "project": {
      "type": "object",
      "required": ["title", "spec_path"],
      "properties": {
        "title": { "type": "string" },
        "spec_path": { "type": "string" }
      }
    },
    "replace_task_id": { "type": "integer" },
    "new_tasks": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["client_id", "title", "prompt", "kind", "placement"],
        "properties": {
          "client_id": { "type": "string" },
          "title": { "type": "string" },
          "kind": { "type": "string", "enum": ["task", "plan", "execute", "deploy"] },
          "plan_path": { "type": "string" },
          "plan_client_id": { "type": "string" },
          "placement": {
            "type": "object",
            "required": ["mode", "reason"],
            "properties": {
              "mode": { "type": "string", "enum": ["independent", "dependency", "follow_up"] },
              "project_id": { "type": "integer" },
              "new_project_title": { "type": "string" },
              "linked_project_id": { "type": "integer" },
              "reason": { "type": "string" }
            }
          },
          "repo": { "type": "string" },
          "seam": { "type": "string" },
          "estimated_context_pct": { "type": "integer" },
          "standalone_value": { "type": "string" },
          "prompt": { "type": "string" }
        }
      }
    },
    "edges": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["from_kind", "reason"],
        "properties": {
          "from_kind": { "type": "string", "enum": ["task", "question"] },
          "from_id": { "type": "integer" },
          "from_client_id": { "type": "string" },
          "to_id": { "type": "integer" },
          "to_client_id": { "type": "string" },
          "reason": { "type": "string" }
        }
      }
    },
    "titles": {
      "type": "object",
      "additionalProperties": { "type": "string" }
    }
  }
}`

type Orchestrator struct {
	ClautoBin string
	Model     string
}

func (o *Orchestrator) Run(ctx context.Context, repoDir string, graph model.AppGraph, job model.OrchestrateJob) (model.SuggestionsRequest, error) {
	bin := o.ClautoBin
	if bin == "" {
		bin = "clauto"
	}
	mdl := o.Model
	if mdl == "" {
		mdl = "sonnet"
	}
	prompt, err := buildOrchestratorPrompt(repoDir, graph, job)
	if err != nil {
		return model.SuggestionsRequest{}, err
	}
	cmd := exec.CommandContext(ctx, bin,
		"--unattended", "-p",
		"--model", mdl,
		"--output-format", "json",
		"--json-schema", orchestratorJSONSchema,
		"--tools", "",
	)
	if repoDir != "" {
		if _, statErr := os.Stat(repoDir); statErr == nil {
			cmd.Dir = repoDir
		}
	}
	cmd.Stdin = strings.NewReader(prompt)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return model.SuggestionsRequest{}, fmt.Errorf("clauto -p failed: %v (stderr: %s)", err, strings.TrimSpace(stderr.String()))
	}
	req, err := ParseOrchestratorOutput(stdout.String(), job.ID)
	if err != nil {
		return model.SuggestionsRequest{}, err
	}
	if err := CheckSuggestions(req, graph); err != nil {
		return model.SuggestionsRequest{}, fmt.Errorf("orchestrator output breaks the rules: %w", err)
	}
	return req, nil
}

func buildOrchestratorPrompt(repoDir string, graph model.AppGraph, job model.OrchestrateJob) (string, error) {
	var b strings.Builder
	b.WriteString(orchestratorSystemPrompt)
	b.WriteString("\n\n## App: ")
	b.WriteString(job.App)
	if job.Summary != "" {
		b.WriteString("\nTrigger summary: ")
		b.WriteString(job.Summary)
	}
	gJSON, err := json.MarshalIndent(graph, "", "  ")
	if err != nil {
		return "", err
	}
	b.WriteString("\n\n## Current App Graph (JSON)\n```json\n")
	b.Write(gJSON)
	b.WriteString("\n```\n")

	if job.DocumentPath != "" {
		docPath := job.DocumentPath
		if !filepath.IsAbs(docPath) && repoDir != "" {
			docPath = filepath.Join(repoDir, docPath)
		}
		docBytes, err := os.ReadFile(docPath)
		if err != nil {
			return "", fmt.Errorf("read document %s: %w", docPath, err)
		}
		b.WriteString("\n## Attached Document (")
		b.WriteString(job.DocumentPath)
		b.WriteString(")\n")
		b.Write(docBytes)
		b.WriteString("\n")
	}
	return b.String(), nil
}

type orchestratorPayload struct {
	Summary       string                  `json:"summary"`
	Project       *model.SuggestedProject `json:"project,omitempty"`
	ReplaceTaskID *int64                  `json:"replace_task_id,omitempty"`
	NewTasks      []model.SuggestedTask   `json:"new_tasks"`
	Edges         []model.SuggestedEdge   `json:"edges"`
	Titles        map[string]string       `json:"titles,omitempty"`
}

type claudeEnvelope struct {
	StructuredOutput json.RawMessage `json:"structured_output"`
	Result           string          `json:"result"`
}

// ParseOrchestratorOutput strips any leading stdout banner (e.g. cswap) before the first '{',
// unwraps Claude CLI's JSON envelope when present, and converts it into a SuggestionsRequest.
func ParseOrchestratorOutput(stdout string, jobID int64) (model.SuggestionsRequest, error) {
	idx := strings.IndexByte(stdout, '{')
	if idx < 0 {
		return model.SuggestionsRequest{}, fmt.Errorf("no JSON object found in orchestrator output: %q", strings.TrimSpace(stdout))
	}
	raw := []byte(stdout[idx:])

	var env claudeEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return model.SuggestionsRequest{}, fmt.Errorf("decode orchestrator JSON: %w", err)
	}
	payloadBytes := raw
	if len(env.StructuredOutput) > 0 && string(env.StructuredOutput) != "null" {
		payloadBytes = env.StructuredOutput
	} else if rIdx := strings.IndexByte(env.Result, '{'); rIdx >= 0 {
		payloadBytes = []byte(env.Result[rIdx:])
	}

	var p orchestratorPayload
	if err := json.Unmarshal(payloadBytes, &p); err != nil {
		return model.SuggestionsRequest{}, fmt.Errorf("decode orchestrator payload: %w", err)
	}
	req := model.SuggestionsRequest{
		JobID:         jobID,
		Project:       p.Project,
		ReplaceTaskID: p.ReplaceTaskID,
		NewTasks:      p.NewTasks,
		Edges:         p.Edges,
	}
	if len(p.Titles) > 0 {
		req.Titles = make(map[int64]string, len(p.Titles))
		for k, v := range p.Titles {
			if id, err := strconv.ParseInt(k, 10, 64); err == nil {
				req.Titles[id] = v
			}
		}
	}
	return req, nil
}

// CheckSuggestions rejects orchestrator output that breaks the prompt's hard rules, so a bad pass
// fails where the user can see it instead of wiring a broken graph. It checks what the runner
// can see: the output itself and the app graph the pass was given. It returns every problem at once.
func CheckSuggestions(req model.SuggestionsRequest, graph model.AppGraph) error {
	var errs []error
	fail := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }

	tasks := map[int64]model.Task{}
	liveDeploys := map[int64]int{} // project id -> deploy tasks that are not cancelled
	for _, n := range graph.Nodes {
		if n.Task == nil {
			continue
		}
		tasks[n.Task.ID] = *n.Task
		replaced := req.ReplaceTaskID != nil && *req.ReplaceTaskID == n.Task.ID // ApplySuggestions cancels it
		if n.Task.ProjectID != nil && n.Task.Kind == model.TaskKindDeploy && n.Task.Status != model.TaskStatusCancelled && !replaced {
			liveDeploys[*n.Task.ProjectID]++
		}
	}
	projects := map[int64]model.Project{}
	for _, p := range graph.Projects {
		projects[p.ID] = p
	}

	byClientID := map[string]model.SuggestedTask{}
	for _, t := range req.NewTasks {
		if _, dup := byClientID[t.ClientID]; dup {
			fail("client_id %q is used by two tasks", t.ClientID)
		}
		byClientID[t.ClientID] = t
	}

	newDeploys := map[string]int{} // project key -> deploy tasks in this output
	var newProjects []string       // titles of the projects this output starts, in order
	for _, t := range req.NewTasks {
		errs = append(errs, checkTask(t, byClientID, projects, req.Edges)...)
		if t.Placement == nil {
			continue
		}
		key := projectKey(t.Placement)
		if t.Placement.ProjectID == nil && strings.TrimSpace(t.Placement.NewProjectTitle) != "" && !slices.Contains(newProjects, t.Placement.NewProjectTitle) {
			newProjects = append(newProjects, t.Placement.NewProjectTitle)
		}
		if t.Kind == model.TaskKindDeploy {
			newDeploys[key]++
		}
	}
	for _, title := range newProjects {
		if n := newDeploys["new:"+title]; n != 1 {
			fail("new project %q has %d deploy tasks, want exactly 1", title, n)
		}
	}
	for _, p := range graph.Projects {
		added := newDeploys[fmt.Sprintf("id:%d", p.ID)]
		if added > 0 && liveDeploys[p.ID]+added > 1 {
			fail("project %d (%s) would have %d deploy tasks, want exactly 1", p.ID, p.Title, liveDeploys[p.ID]+added)
		}
	}
	if req.Project != nil && !slices.Contains(newProjects, req.Project.Title) {
		fail("project %q is not started by any new task (placement independent with that new_project_title)", req.Project.Title)
	}

	for _, e := range req.Edges {
		if strings.TrimSpace(e.Reason) == "" {
			fail("edge %s -> %s has no reason", edgeEnd(e.FromID, e.FromClientID), edgeEnd(e.ToID, e.ToClientID))
		}
		if e.FromKind != model.DepKindTask && e.FromKind != model.DepKindQuestion {
			fail("edge %s -> %s has unknown from_kind %q", edgeEnd(e.FromID, e.FromClientID), edgeEnd(e.ToID, e.ToClientID), e.FromKind)
		}
		for _, id := range []string{e.FromClientID, e.ToClientID} {
			if _, ok := byClientID[id]; id != "" && !ok {
				fail("edge %s -> %s: %q is not a new task (the edge would be dropped)", edgeEnd(e.FromID, e.FromClientID), edgeEnd(e.ToID, e.ToClientID), id)
			}
		}
		if e.ToID == 0 {
			continue
		}
		if to, ok := tasks[e.ToID]; ok && to.Status != model.TaskStatusDraft && to.Status != model.TaskStatusQueued {
			fail("edge into task %d, which is %s: only draft or queued tasks can gain a dependency", e.ToID, to.Status)
		}
	}
	return errors.Join(errs...)
}

// checkTask checks one new task's kind, plan fields and placement.
func checkTask(t model.SuggestedTask, byClientID map[string]model.SuggestedTask, projects map[int64]model.Project, edges []model.SuggestedEdge) []error {
	var errs []error
	fail := func(format string, a ...any) {
		errs = append(errs, fmt.Errorf("task %q: "+format, append([]any{t.ClientID}, a...)...))
	}

	switch t.Kind {
	case "", model.TaskKindTask, model.TaskKindDeploy:
	case model.TaskKindPlan:
		if t.PlanPath == "" {
			fail("a plan task needs a plan_path")
		}
	case model.TaskKindExecute:
		plan, ok := byClientID[t.PlanClientID]
		switch {
		case !ok:
			fail("plan_client_id %q is not a new task", t.PlanClientID)
		case plan.Kind != model.TaskKindPlan:
			fail("plan_client_id %q is a %q task, not a plan task", t.PlanClientID, plan.Kind)
		case plan.PlanPath != t.PlanPath:
			fail("plan_path %q is not its plan task's %q", t.PlanPath, plan.PlanPath)
		case !slices.ContainsFunc(edges, func(e model.SuggestedEdge) bool {
			return e.FromKind == model.DepKindTask && e.FromClientID == t.PlanClientID && e.ToClientID == t.ClientID
		}):
			fail("no edge from its plan task %q", t.PlanClientID)
		}
	default:
		fail("unknown kind %q", t.Kind)
	}

	p := t.Placement
	if p == nil {
		fail("no placement")
		return errs
	}
	if strings.TrimSpace(p.Reason) == "" {
		fail("placement has no reason")
	}
	joins := p.ProjectID != nil && strings.TrimSpace(p.NewProjectTitle) == "" && p.LinkedProjectID == nil
	starts := p.ProjectID == nil && strings.TrimSpace(p.NewProjectTitle) != ""
	switch p.Mode {
	case model.PlacementIndependent:
		if !starts || p.LinkedProjectID != nil {
			fail("independent needs new_project_title and nothing else")
		}
	case model.PlacementDependency:
		if !joins {
			fail("dependency needs project_id and nothing else")
		}
	case model.PlacementFollowUp:
		if !joins && !(starts && p.LinkedProjectID != nil) {
			fail("follow_up needs project_id, or new_project_title with linked_project_id")
		}
	default:
		fail("unknown placement mode %q", p.Mode)
	}
	if p.ProjectID != nil {
		switch pr, ok := projects[*p.ProjectID]; {
		case !ok:
			fail("project %d is not one of this app's projects", *p.ProjectID)
		case pr.Status == model.ProjectStatusDone:
			fail("project %d is done: start a new project linked to it instead", *p.ProjectID)
		}
	}
	if p.LinkedProjectID != nil {
		switch pr, ok := projects[*p.LinkedProjectID]; {
		case !ok:
			fail("linked project %d is not one of this app's projects", *p.LinkedProjectID)
		case pr.Status != model.ProjectStatusDone:
			fail("linked project %d is %s, not done: join it with project_id instead", *p.LinkedProjectID, pr.Status)
		}
	}
	return errs
}

// projectKey names the project a placement puts its task in: an existing one by id, a new one by title.
func projectKey(p *model.Placement) string {
	if p.ProjectID != nil {
		return fmt.Sprintf("id:%d", *p.ProjectID)
	}
	return "new:" + p.NewProjectTitle
}

func edgeEnd(id int64, clientID string) string {
	if clientID != "" {
		return clientID
	}
	return fmt.Sprintf("#%d", id)
}
