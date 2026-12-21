package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
	return ParseOrchestratorOutput(stdout.String(), job.ID)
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
