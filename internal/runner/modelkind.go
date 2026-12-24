package runner

import (
	"regexp"
	"strings"

	"claudio/internal/model"
)

// planWorkOpening matches a prompt that opens by telling the agent to carry out a plan file:
// "Implement `docs/superpowers/plans/x.md` ...", "Execute tasks 1-3 of docs/...", "Use
// subagent-driven-development to execute docs/...", with or without headings above it. Only
// the listed words may stand between the verb and the path, so a prompt that names a plan for
// another reason ("Implement the review comments on docs/...") does not match.
var planWorkOpening = regexp.MustCompile(`(?i)^\s*(?:#[^\n]*\n\s*)*` +
	`(?:use (?:the )?(?:superpowers:)?(?:subagent-driven-development|executing-plans)(?: skill)? to )?` +
	`(?:implement|execute|carry out)\s+` +
	`(?:(?:the|this|approved|written|implementation|plan|file|tasks?|and|to|at|in|from|of|t?\d+[a-z]?(?:-t?\d+[a-z]?)?)[\s:,]+)*` +
	"[`\"'(]*" + `(?:[^\s` + "`" + `]*/)?docs/superpowers/plans/[^\s` + "`" + `]+\.md`)

// modelKind returns the kind whose model and effort a task launches with. That is its own kind,
// except that work carrying out a plan already written is kind task (kind execute is only for a
// plan/execute pair) and runs on the execute model: a kind task with a plan_path, or one
// whose prompt opens by saying to implement a plan. The stored kind does not change.
func modelKind(t model.Task) string {
	if t.Kind != "" && t.Kind != model.TaskKindTask {
		return t.Kind
	}
	if strings.TrimSpace(t.PlanPath) != "" || planWorkOpening.MatchString(t.Prompt) {
		return model.TaskKindExecute
	}
	return t.Kind
}
