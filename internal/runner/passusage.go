package runner

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"claudio/internal/model"
	"claudio/internal/usage"
)

// The usage of an orchestrator pass. Claude prints it in the JSON it ends with, also when it ends
// with an error; a pass that was killed prints nothing, and then its transcript has it. agy names
// its conversation in its first event, so a killed pass is found too, and the numbers are in the
// conversation's database.

// claudeResult is the usage part of what claude -p --output-format json prints (checked with Claude
// Code 2.1.357).
type claudeResult struct {
	SessionID     string                      `json:"session_id"`
	TotalCostUSD  *float64                    `json:"total_cost_usd"`
	DurationAPIMS *int64                      `json:"duration_api_ms"`
	NumTurns      int                         `json:"num_turns"`
	ModelUsage    map[string]claudeModelUsage `json:"modelUsage"`
	SubagentStats struct {
		Spawned int `json:"spawned"`
	} `json:"subagent_stats"`
}

type claudeModelUsage struct {
	InputTokens              int64    `json:"inputTokens"`
	OutputTokens             int64    `json:"outputTokens"`
	ThinkingTokens           int64    `json:"thinkingTokens"`
	CacheReadInputTokens     int64    `json:"cacheReadInputTokens"`
	CacheCreationInputTokens int64    `json:"cacheCreationInputTokens"`
	ContextWindow            int64    `json:"contextWindow"`
	CostUSD                  *float64 `json:"costUSD"`
}

// claudePassRuns returns the sessions of a pass that ran in repoDir on prompt.
func (o *Orchestrator) claudePassRuns(stdout, repoDir, prompt, modelRequested string, started, ended time.Time) []model.TaskRun {
	if run, ok := claudeResultRun(stdout, started, ended); ok {
		run.ModelRequested = modelRequested
		return []model.TaskRun{run}
	}
	// claude files a transcript under its working directory with symlinks resolved.
	cwds := []string{repoDir}
	if real, err := filepath.EvalSymlinks(repoDir); err == nil && usage.ClaudeProjectKey(real) != usage.ClaudeProjectKey(repoDir) {
		cwds = append(cwds, real)
	}
	dirs := usage.ExpandDirs(o.ClaudeConfigDirs)
	var paths []string
	for _, cwd := range cwds {
		paths = append(paths, usage.FindClaudePrompt(dirs, cwd, prompt, started)...)
	}
	var runs []model.TaskRun
	for _, path := range paths {
		run, err := usage.ParseClaudeSession(path)
		if err != nil {
			if !errors.Is(err, usage.ErrNoUsage) {
				log.Printf("orchestrator usage: read %s: %v", path, err)
			}
			continue
		}
		run.ModelRequested = modelRequested
		runs = append(runs, run)
	}
	return runs
}

// claudeResultRun reads the run out of claude's JSON result; ok is false when stdout has none with
// usage, as for a killed pass.
func claudeResultRun(stdout string, started, ended time.Time) (run model.TaskRun, ok bool) {
	idx := strings.IndexByte(stdout, '{') // after the account picker's banner
	if idx < 0 {
		return run, false
	}
	var res claudeResult
	if json.Unmarshal([]byte(stdout[idx:]), &res) != nil || res.SessionID == "" || len(res.ModelUsage) == 0 {
		return run, false
	}
	run = model.TaskRun{
		Agent: model.AgentClaude, Source: model.RunSourceClaudeResult, SourceRef: res.SessionID,
		APICalls: res.NumTurns, Subagents: res.SubagentStats.Spawned, APIDurationMS: res.DurationAPIMS,
		StartedAt: started, EndedAt: ended, Complete: true,
	}
	if res.TotalCostUSD != nil {
		run.CostUSD, run.CostSource = res.TotalCostUSD, model.CostSourceClaudeCode
	}
	names := make([]string, 0, len(res.ModelUsage))
	for name := range res.ModelUsage {
		names = append(names, name)
	}
	slices.Sort(names)
	most := int64(-1)
	for _, name := range names {
		m := res.ModelUsage[name]
		run.Usage = append(run.Usage, model.TaskRunUsage{
			Model: name, InputTokens: m.InputTokens, OutputTokens: m.OutputTokens,
			CacheReadTokens: m.CacheReadInputTokens, CacheWriteTokens: m.CacheCreationInputTokens, CostUSD: m.CostUSD,
		})
		run.ThinkingTokens += m.ThinkingTokens
		if m.OutputTokens > most { // the pass's model is the one that wrote the most
			run.Model, run.ContextWindow, most = name, m.ContextWindow, m.OutputTokens
		}
	}
	return run, true
}

// agyPassRuns returns the session of an agy pass, read from the conversation that its output names.
func (o *Orchestrator) agyPassRuns(stdout, modelRequested string, started, ended time.Time) []model.TaskRun {
	id := agyConversationID(stdout)
	if o.AgyDir == "" || id == "" {
		return nil
	}
	run, err := usage.ParseAgyConversation(filepath.Join(o.AgyDir, "conversations", id+".db"))
	if err != nil {
		if !errors.Is(err, usage.ErrNoUsage) {
			log.Printf("orchestrator usage: read agy conversation %s: %v", id, err)
		}
		return nil
	}
	run.ModelRequested = modelRequested
	run.StartedAt, run.EndedAt, run.Complete = started, ended, true
	return []model.TaskRun{run}
}

// agyConversationID finds the conversation id in agy's stream-json output. The first event has it,
// so a pass that was stopped early has one too. An id with a path separator is no id.
func agyConversationID(stdout string) string {
	for line := range strings.Lines(stdout) {
		var ev struct {
			ConversationID string `json:"conversation_id"`
			Result         struct {
				ConversationID string `json:"conversation_id"`
			} `json:"result"`
		}
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		for _, id := range []string{ev.ConversationID, ev.Result.ConversationID} {
			if id != "" && filepath.Base(id) == id {
				return id
			}
		}
	}
	return ""
}

// passSaveTimeout bounds the whole save of a pass's usage, every try and wait: the job is not
// reported before it returns. A variable for the tests.
var passSaveTimeout = 20 * time.Second

// savePassRuns posts the usage of a pass, trying again when the server does not answer. Losing it
// only costs statistics, so it never fails the pass. It also posts for a pass that the runner's
// shutdown or its time limit ended.
func (r *Runner) savePassRuns(ctx context.Context, jobID int64, runs []model.TaskRun) {
	waits := r.ClaimRetry
	if waits == nil {
		waits = defaultClaimRetry
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), passSaveTimeout)
	defer cancel()
	for attempt := 0; ; attempt++ {
		actx, acancel := context.WithTimeout(sctx, claimTimeout)
		err := r.Client.PutOrchestratorRuns(actx, jobID, runs)
		acancel()
		if err == nil {
			return
		}
		// A server from before the route, or a job that is gone: another try gets the same answer.
		if errors.Is(err, ErrNotFound) || attempt >= len(waits) || sctx.Err() != nil {
			log.Printf("orchestrate: save the usage of job %d: %v", jobID, err)
			return
		}
		select {
		case <-time.After(waits[attempt]):
		case <-sctx.Done():
			log.Printf("orchestrate: save the usage of job %d: %v", jobID, err)
			return
		}
	}
}
