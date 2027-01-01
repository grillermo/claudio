package runner

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"claudio/internal/model"
)

// The agent commands the runner can drive (-agent-cmd / CLAUDIO_AGENT_CMD). See
// docs/agy-orchestrator-compat.md for why agy is called directly: ~/.local/bin/agent never
// picks agy for an unattended launch or one with flags, so the runner does its picking and
// owns agy's tmux session itself.
const (
	// AgentCmdAgent picks Claude or agy for each task by headroom, as the `agent` command
	// does (claude-menu --auto --with-agy). The orchestrator stays on Claude: agy's read-only
	// orchestrator has no grep or glob, so compare its quality before moving it.
	AgentCmdAgent = "agent"
	// AgentCmdAgy runs the orchestrator and every task on agy.
	AgentCmdAgy = "agy"
	// AgentCmdClauto runs the orchestrator on clauto and every task on clauton (Claude only).
	AgentCmdClauto = "clauto"
)

// ParseAgentCmd checks an -agent-cmd value. A path is accepted for its base name.
func ParseAgentCmd(s string) (string, error) {
	switch name := filepath.Base(strings.TrimSpace(s)); name {
	case AgentCmdAgent, AgentCmdAgy, AgentCmdClauto:
		return name, nil
	}
	return "", fmt.Errorf("unknown agent command %q: want agent, agy or clauto", s)
}

// DefaultAgyModel is the orchestrator's agy model. agy rejects Claude aliases such as
// "sonnet" (exit 1), so it takes an id from `agy models`.
const DefaultAgyModel = "claude-sonnet-5-5-medium"

// orchestratorAgentName is the custom agy agent the orchestrator runs as. agy has no --tools
// or --strict-mcp-config: the agent file's tools and inheritMcp do that job. finish must be
// in tools, or --json-schema returns no structured_output while still reporting SUCCESS.
const orchestratorAgentName = "claudio-orchestrator"

const orchestratorAgentFile = `---
name: claudio-orchestrator
description: Claudio orchestrator. Reads the app's code and returns graph suggestions; changes nothing.
mainAgent: true
subagent: false
inheritMcp: true
tools: [read_file, call_mcp_tool, finish]
---
# System Prompt
You are the Claudio orchestrator. Follow the instructions in the user message exactly and return
your answer through the structured output. Read the code and graph first, then call the claudio
MCP server's ask_question tool whenever there are two or more reasonable, competing options for
the user to choose between (2-4 options with the recommended one first, batching related
questions, with a 2-4 sentence summary for phone answers). Proceed without asking when one option
is clearly best or the choice is trivial or easily reversed, and never ask the same thing twice.
Always ask before you move a draft to another app (move_tasks), even when one app is clearly right.
An approved spec attached to the job is already the go-ahead: turn it into plans without asking
to confirm that step. So is an approved plan or plan index: create the tasks that implement it, one
per plan that has none yet, without writing the plans again and without asking whether to proceed.
For any other approved document decide what comes next: for an evaluation or a proposal, one task
that writes a spec from it; for one that needs no follow-up, or whose work already has a task,
nothing; and when the next step is unclear, ask.
Every task prompt you write tells the agent to hand off a nicely formatted Markdown summary in
complete_task: short headings or bold labels, bullet lists for the changes, code spans for file,
function and command names, fenced code blocks for commands, links as Markdown links, and a Tests
line with the results. A deploy task's summary lists the versions deployed, the check results and
the notification sent, as Markdown bullets.
An explainer task's prompt is the exception: leave the summary, complete_task and other finish steps
out of it, since the runner adds them.
When the user's draft names a skill as /skill-name, keep /skill-name in the prompts of the tasks
made from it and tell the agent to use that skill.
For an explainer task, drop /report and /overexplain: the runner delivers the page.
Use kind explainer for a task that only explains something to the user and changes nothing.
Never call any other MCP server or tool.
`

// agyMCPTimeoutSeconds is the per-call timeout the runner gives agy for Claudio's MCP server.
// ask_question blocks in claudio-proxy for up to its MaxBlock (20 h) before it answers
// "pending"; agy must not give up on the call first.
const agyMCPTimeoutSeconds = 21 * 60 * 60

// EnsureAgySetup prepares agy's global config in configDir (~/.gemini/config) for Claudio:
// it writes the orchestrator agent file when it is missing or different, and checks that
// agy's MCP config has the claudio server, raising its timeoutSeconds to at least
// agyMCPTimeoutSeconds. Without the claudio server an agy task could never call
// complete_task, so that is an error.
func EnsureAgySetup(configDir string) error {
	agentPath := filepath.Join(configDir, "agents", orchestratorAgentName, "agent.md")
	if cur, err := os.ReadFile(agentPath); err != nil || string(cur) != orchestratorAgentFile {
		if err := os.MkdirAll(filepath.Dir(agentPath), 0o755); err != nil {
			return fmt.Errorf("install the agy orchestrator agent: %w", err)
		}
		if err := os.WriteFile(agentPath, []byte(orchestratorAgentFile), 0o644); err != nil {
			return fmt.Errorf("install the agy orchestrator agent: %w", err)
		}
	}

	mcpPath := filepath.Join(configDir, "mcp_config.json")
	data, err := os.ReadFile(mcpPath)
	if err != nil {
		return fmt.Errorf("agy has no MCP config (%w): add Claudio's server with `agy mcp add claudio ~/.local/bin/claudio-proxy`", err)
	}
	var cfg map[string]json.RawMessage
	if err := json.Unmarshal(data, &cfg); err != nil {
		return fmt.Errorf("read %s: %w", mcpPath, err)
	}
	var servers map[string]map[string]json.RawMessage
	if raw, ok := cfg["mcpServers"]; ok {
		if err := json.Unmarshal(raw, &servers); err != nil {
			return fmt.Errorf("read mcpServers in %s: %w", mcpPath, err)
		}
	}
	claudio, ok := servers["claudio"]
	if !ok {
		return fmt.Errorf("%s has no claudio server, so agy tasks could not call complete_task: run `agy mcp add claudio ~/.local/bin/claudio-proxy`", mcpPath)
	}
	var timeout int
	if raw, ok := claudio["timeoutSeconds"]; ok {
		_ = json.Unmarshal(raw, &timeout)
	}
	if timeout >= agyMCPTimeoutSeconds {
		return nil
	}
	claudio["timeoutSeconds"] = json.RawMessage(fmt.Sprint(agyMCPTimeoutSeconds))
	rawServers, err := json.Marshal(servers)
	if err != nil {
		return err
	}
	cfg["mcpServers"] = rawServers
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(mcpPath, append(out, '\n'), 0o644); err != nil {
		return fmt.Errorf("set the claudio server's timeoutSeconds in %s: %w", mcpPath, err)
	}
	return nil
}

// pickTimeout bounds one headroom pick, so a stuck usage fetch never holds a launch.
const pickTimeout = 30 * time.Second

// pickAgent returns the agent command for one task launch: AgentCmdAgy or AgentCmdClauto.
// In agent mode it asks the claude-menu picker for the candidate with the most headroom,
// agy included, and falls back to Claude when the picker is missing or fails.
func (r *Runner) pickAgent(ctx context.Context) string {
	switch r.AgentCmd {
	case AgentCmdAgy, AgentCmdClauto:
		return r.AgentCmd
	case "":
		return AgentCmdClauto
	}
	if r.PickerBin == "" {
		return AgentCmdClauto
	}
	pctx, cancel := context.WithTimeout(ctx, pickTimeout)
	defer cancel()
	out, err := exec.CommandContext(pctx, r.PickerBin, "--auto", "--unattended", "--with-agy").Output()
	if err != nil {
		log.Printf("agent picker %s failed (%v): launching on Claude", r.PickerBin, err)
		return AgentCmdClauto
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if strings.TrimSpace(lines[len(lines)-1]) == "agy" {
		return AgentCmdAgy
	}
	return AgentCmdClauto
}

// agyTaskInstructions is appended to an agy task's prompt. agy loads none of the user's
// Claude rules or skills (auto-commit, the Claudio inbox, finishing-a-development-branch),
// so the prompt spells out how a Claudio task finishes.
func agyTaskInstructions(taskID int64) string {
	return fmt.Sprintf(`

## How to finish (you are running under agy)
You run unattended in this git worktree, and the user's usual rules and skills are not loaded, so:
- Commit your work yourself with git: one commit per logical change, with a message that says why. Never commit secrets or .env files. Leave a clean tree.
- Do not merge, push or deploy unless this prompt says to; the runner merges the branch.
- Ask the user a question only with the claudio MCP server's ask_question tool.
- When everything is committed, call the claudio MCP server's complete_task tool with a Markdown summary of what you did (bold labels or short headings, bullet lists, code spans for names, a Tests line) (or run `+"`claudio done --summary \"...\" %d`"+`).
`, taskID)
}

// agyKeepPane runs the agent and, when it exits non-zero, keeps the tmux pane open until a
// key is pressed, so a failed start (an unknown model, no auth) stays visible.
const agyKeepPane = `"$@"; s=$?; if (( s )); then print -u2 -- "\n[agy exited with status $s - press any key to close]"; read -k1; fi; exit $s`

var sessionNameUnsafe = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

// agySessionBase names an agy task's tmux session after its worktree folder and branch, as
// clauton does for Claude: agy-task-66-claudio-task-66.
func agySessionBase(worktreePath, branch string) string {
	name := "agy-" + filepath.Base(worktreePath)
	if branch != "" {
		name += "-" + branch
	}
	return strings.Trim(sessionNameUnsafe.ReplaceAllString(name, "-"), "-")
}

// AgyTaskModels configures per-task-kind agy --model and --effort overrides.
// An empty model falls back to Runner.AgyTaskModel (and then to agy's own default);
// an empty effort omits --effort.
type AgyTaskModels struct {
	PlanModel       string
	PlanEffort      string
	ExecuteModel    string
	ExecuteEffort   string
	ExplainerModel  string
	ExplainerEffort string
}

// mergeAgyConfig applies non-empty DB overrides on top of the runner's flag/env defaults.
func mergeAgyConfig(baseFallback string, base AgyTaskModels, overrides model.ModelSettings) (string, AgyTaskModels) {
	return cmp.Or(overrides.AgyTaskModel, baseFallback), AgyTaskModels{
		PlanModel:       cmp.Or(overrides.AgyPlanModel, base.PlanModel),
		PlanEffort:      cmp.Or(overrides.AgyPlanEffort, base.PlanEffort),
		ExecuteModel:    cmp.Or(overrides.AgyExecuteModel, base.ExecuteModel),
		ExecuteEffort:   cmp.Or(overrides.AgyExecuteEffort, base.ExecuteEffort),
		ExplainerModel:  cmp.Or(overrides.AgyExplainerModel, base.ExplainerModel),
		ExplainerEffort: cmp.Or(overrides.AgyExplainerEffort, base.ExplainerEffort),
	}
}

// agyConfigForKind returns the agy --model and --effort values for a task of the given kind.
// Plan, execute and explainer tasks use their configured model (falling back to fallbackModel when empty)
// and effort; other kinds (task, deploy) use fallbackModel and no effort override.
func agyConfigForKind(kind, fallbackModel string, cfg AgyTaskModels) (mdl, effort string) {
	switch kind {
	case model.TaskKindPlan:
		return cmp.Or(cfg.PlanModel, fallbackModel), cfg.PlanEffort
	case model.TaskKindExecute:
		return cmp.Or(cfg.ExecuteModel, fallbackModel), cfg.ExecuteEffort
	case model.TaskKindExplainer:
		return cmp.Or(cfg.ExplainerModel, fallbackModel), cfg.ExplainerEffort
	default:
		return fallbackModel, ""
	}
}

// launchAgy starts an agy task in a new detached tmux session that the runner names and
// owns, and returns the session name.
func (r *Runner) launchAgy(ctx context.Context, worktreePath, branch string, taskID int64, taskKind, prompt string) (string, error) {
	l, err := r.launchAgyWithSettings(ctx, worktreePath, branch, taskID, taskKind, prompt, model.ModelSettings{})
	return l.Session, err
}

func (r *Runner) launchAgyWithSettings(ctx context.Context, worktreePath, branch string, taskID int64, taskKind, prompt string, overrides model.ModelSettings) (launched, error) {
	return r.launchAgyWithOverrides(ctx, worktreePath, branch, taskID, taskKind, "", prompt, overrides)
}

// launchAgyWithOverrides is launchAgyWithSettings with the task's own effort. There is no model
// override: a task with its own model never runs on agy.
func (r *Runner) launchAgyWithOverrides(ctx context.Context, worktreePath, branch string, taskID int64, taskKind, taskEffort, prompt string, overrides model.ModelSettings) (launched, error) {
	bin, err := exec.LookPath(r.AgyBin)
	if err != nil {
		return launched{}, fmt.Errorf("agy not found (%s): %w", r.AgyBin, err)
	}
	arg, err := launchPrompt(ctx, worktreePath, taskID, prompt+agyTaskInstructions(taskID))
	if err != nil {
		return launched{}, err
	}
	absWT, err := filepath.Abs(worktreePath)
	if err != nil {
		return launched{}, err
	}
	trust, err := json.Marshal(map[string][]string{"trustedWorkspaces": {absWT}})
	if err != nil {
		return launched{}, err
	}

	base := agySessionBase(absWT, branch)
	session := base
	for n := 1; r.tmuxHasSession(ctx, session); n++ {
		session = fmt.Sprintf("%s-%d", base, n)
	}

	args := []string{
		"new-session", "-d", "-s", session, "-c", absWT,
		"zsh", "-c", agyKeepPane, "_agy_launch",
		"env", fmt.Sprintf("CLAUDIO_TASK_ID=%d", taskID),
		bin, "--no-server", "--dangerously-skip-permissions",
		"--settings", string(trust),
	}
	fallback, effective := mergeAgyConfig(r.AgyTaskModel, r.AgyTaskModels, overrides)
	mdl, effort := agyConfigForKind(taskKind, fallback, effective)
	effort = cmp.Or(taskEffort, effort)
	flagModel, _ := agyConfigForKind(taskKind, r.AgyTaskModel, r.AgyTaskModels)
	mdl = r.vetModel(ctx, model.AgentAgy, taskID, mdl, flagModel)
	if mdl != "" {
		args = append(args, "--model", mdl)
	}
	if effort != "" {
		args = append(args, "--effort", effort)
	}
	args = append(args, "-i", arg)
	cmd := exec.CommandContext(ctx, r.TmuxBin, args...)
	cmd.Dir = absWT
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return launched{}, fmt.Errorf("start agy in tmux: %v (stderr: %s)", err, strings.TrimSpace(stderr.String()))
	}
	return launched{Session: session, Agent: model.AgentAgy, Model: mdl, Effort: effort}, nil
}

// runAgyOrchestrator runs one orchestrator pass with agy and returns the JSON of its final
// result, which carries structured_output like Claude's envelope. The prompt goes on stdin
// as one stream-json event, because the whole graph and spec may be longer than one argv
// string may be.
func (o *Orchestrator) runAgyOrchestrator(ctx context.Context, repoDir, prompt string, extraEnv map[string]string) (string, []model.TaskRun, error) {
	bin := o.AgyBin
	if bin == "" {
		bin = "agy"
	}
	mdl := o.AgyModel
	if mdl == "" {
		mdl = DefaultAgyModel
	}
	event, err := json.Marshal(map[string]any{
		"event":   "user",
		"message": map[string]string{"role": "user", "content": prompt},
	})
	if err != nil {
		return "", nil, err
	}
	cmd := exec.CommandContext(ctx, bin,
		"--no-server",
		// The agent's tools ([read_file, call_mcp_tool, finish]) and inheritMcp: true stand in for
		// --tools Read,Grep,Glob and --strict-mcp-config with claudio-proxy's ask_question.
		"--agent", orchestratorAgentName,
		"--model", mdl,
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--json-schema", orchestratorJSONSchema,
		"-p", "",
	)
	cmd.Dir = repoDir
	if len(extraEnv) > 0 {
		cmd.Env = withExtraEnv(extraEnv)
	}
	cmd.Stdin = bytes.NewReader(append(event, '\n'))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	started := time.Now()
	runErr := cmd.Run()
	runs := o.agyPassRuns(stdout.String(), mdl, started, time.Now())
	result, perr := agyResult(stdout.String())
	if runErr != nil {
		msg := strings.TrimSpace(stderr.String())
		if perr == nil && result.errText() != "" {
			msg = result.errText()
		}
		return "", runs, fmt.Errorf("agy -p failed: %v (%s)", runErr, msg)
	}
	if perr != nil {
		return "", runs, fmt.Errorf("%w (stderr: %s)", perr, strings.TrimSpace(stderr.String()))
	}
	if result.Status != "SUCCESS" {
		return "", runs, fmt.Errorf("agy run ended with status %q: %s", result.Status, cmp.Or(result.errText(), strings.TrimSpace(stderr.String())))
	}
	if len(result.StructuredOutput) == 0 || string(result.StructuredOutput) == "null" {
		return "", runs, errors.New("agy returned no structured_output: is finish in the claudio-orchestrator agent's tools?")
	}
	return string(result.raw), runs, nil
}

type agyRunResult struct {
	Status           string          `json:"status"`
	Error            json.RawMessage `json:"error"`
	StructuredOutput json.RawMessage `json:"structured_output"`
	raw              json.RawMessage
}

func (r agyRunResult) errText() string {
	if len(r.Error) == 0 || string(r.Error) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(r.Error, &s) == nil {
		return s
	}
	return string(r.Error)
}

// agyResult finds the last {"event":"result"} line of agy's stream-json output and returns
// its result object.
func agyResult(stdout string) (agyRunResult, error) {
	lines := strings.Split(stdout, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var ev struct {
			Event  string          `json:"event"`
			Result json.RawMessage `json:"result"`
		}
		if json.Unmarshal([]byte(line), &ev) != nil || ev.Event != "result" {
			continue
		}
		var res agyRunResult
		if err := json.Unmarshal(ev.Result, &res); err != nil {
			return agyRunResult{}, fmt.Errorf("decode agy result: %w", err)
		}
		res.raw = ev.Result
		return res, nil
	}
	return agyRunResult{}, fmt.Errorf("no result event in agy output: %q", tail([]byte(stdout), 500))
}
