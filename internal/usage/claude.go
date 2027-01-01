package usage

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"claudio/internal/model"
)

// Values of model.TaskRun.Source and .CostSource written for Claude runs.
const (
	SourceClaudeCostState  = "claude-cost-state"
	SourceClaudeTranscript = "claude-transcript"
	CostSourceClaudeCode   = "claude-code"
	CostSourcePriceTable   = "price-table"
)

// ErrNoUsage means a transcript holds no model call and no cost-state: nothing to report yet.
var ErrNoUsage = errors.New("usage: the session has no model calls and no cost-state")

type claudeUsage struct {
	InputTokens   int64 `json:"input_tokens"`
	OutputTokens  int64 `json:"output_tokens"`
	OutputDetails struct {
		Thinking int64 `json:"thinking_tokens"`
	} `json:"output_tokens_details"`
	CacheRead     int64 `json:"cache_read_input_tokens"`
	CacheCreation int64 `json:"cache_creation_input_tokens"`
	CacheSplit    struct {
		M5 int64 `json:"ephemeral_5m_input_tokens"`
		H1 int64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
}

// cacheWrites splits the cache writes by how long they live; unsplit writes are priced as
// 5 minute writes.
func (u claudeUsage) cacheWrites() (w5, w1 int64) {
	if u.CacheSplit.M5+u.CacheSplit.H1 == 0 {
		return u.CacheCreation, 0
	}
	return u.CacheSplit.M5, u.CacheSplit.H1
}

type claudeMessage struct {
	ID    string       `json:"id"`
	Model string       `json:"model"`
	Usage *claudeUsage `json:"usage"`
}

type costStateModel struct {
	InputTokens    int64   `json:"inputTokens"`
	OutputTokens   int64   `json:"outputTokens"`
	ThinkingTokens int64   `json:"thinkingTokens"`
	CacheRead      int64   `json:"cacheReadInputTokens"`
	CacheCreation  int64   `json:"cacheCreationInputTokens"`
	CostUSD        float64 `json:"costUSD"`
}

type costState struct {
	TotalCostUSD     float64                   `json:"totalCostUSD"`
	TotalAPIDuration int64                     `json:"totalAPIDuration"`
	ModelUsage       map[string]costStateModel `json:"modelUsage"`
}

// claudeLine is the part of a transcript line the parser reads. Message stays raw: only
// "assistant" lines carry an object there ("user" lines may carry a string).
type claudeLine struct {
	Type        string `json:"type"`
	Timestamp   string `json:"timestamp"`
	IsSidechain bool   `json:"isSidechain"`
	QuerySource string `json:"querySource"`
	Params      *struct {
		OutputConfig *struct {
			Effort string `json:"effort"`
		} `json:"output_config"`
	} `json:"params"`
	Message json.RawMessage `json:"message"`
	costState
}

type claudeCall struct {
	id    string    // message id, "" when the line has none
	at    time.Time // the earliest line of the call
	model string
	usage claudeUsage
	main  bool // counts in the run's headline (main thread of the main file)
}

func (c claudeCall) context() int64 {
	return c.usage.InputTokens + c.usage.CacheRead + c.usage.CacheCreation
}

type claudeFile struct {
	calls       []claudeCall // deduplicated by message id
	effort      string       // effort of the last main-thread api-request
	first, last time.Time
	costState   *costState // the last cost-state line
}

// mergeChunks joins two lines of one API call: the usage of the one that wrote the most
// output, at the earliest time of both.
func mergeChunks(a, b claudeCall) claudeCall {
	at := a.at
	if at.IsZero() || (!b.at.IsZero() && b.at.Before(at)) {
		at = b.at
	}
	if b.usage.OutputTokens > a.usage.OutputTokens {
		a = b
	}
	a.at = at
	return a
}

// readClaudeFile streams one JSONL transcript. A line that does not parse (a session still
// being written ends mid-line) is skipped.
func readClaudeFile(path string, main bool) (*claudeFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := &claudeFile{}
	byID := map[string]int{}
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			out.addLine(line, main, byID)
		}
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

func (f *claudeFile) addLine(line []byte, main bool, byID map[string]int) {
	var l claudeLine
	if json.Unmarshal(line, &l) != nil {
		return
	}
	t, err := time.Parse(time.RFC3339Nano, l.Timestamp)
	if err == nil {
		if f.first.IsZero() || t.Before(f.first) {
			f.first = t
		}
		if t.After(f.last) {
			f.last = t
		}
	}
	switch l.Type {
	case "assistant":
		var m claudeMessage
		if json.Unmarshal(l.Message, &m) != nil || m.Usage == nil || m.Model == "" || m.Model == "<synthetic>" {
			return
		}
		call := claudeCall{id: m.ID, at: t, model: m.Model, usage: *m.Usage, main: main && !l.IsSidechain}
		if m.ID == "" {
			f.calls = append(f.calls, call)
			return
		}
		if i, seen := byID[m.ID]; seen {
			f.calls[i] = mergeChunks(f.calls[i], call)
			return
		}
		byID[m.ID] = len(f.calls)
		f.calls = append(f.calls, call)
	case "api-request":
		if main && l.QuerySource == "repl_main_thread" && l.Params != nil && l.Params.OutputConfig != nil && l.Params.OutputConfig.Effort != "" {
			f.effort = l.Params.OutputConfig.Effort
		}
	case "cost-state":
		if main {
			cs := l.costState
			f.costState = &cs
		}
	}
}

type modelAcc struct {
	in, out, think, cacheRead, w5, w1, calls, peak int64
}

// ParseClaudeSession turns one Claude Code session transcript (and its subagents/ folder)
// into a model.TaskRun with its per-model usage rows. It reads numbers only: no message
// content is kept. The caller sets nothing else; the server numbers Attempt.
func ParseClaudeSession(path string) (model.TaskRun, error) {
	main, err := readClaudeFile(path, true)
	if err != nil {
		return model.TaskRun{}, err
	}
	calls := append([]claudeCall(nil), main.calls...)
	first, last := main.first, main.last
	subagents := 0
	for _, subPath := range subagentFiles(path) {
		sub, err := readClaudeFile(subPath, false)
		if err != nil {
			continue
		}
		subagents++
		calls = append(calls, sub.calls...)
		if !sub.first.IsZero() && (first.IsZero() || sub.first.Before(first)) {
			first = sub.first
		}
		if sub.last.After(last) {
			last = sub.last
		}
	}
	if len(calls) == 0 && main.costState == nil {
		return model.TaskRun{}, ErrNoUsage
	}
	if first.IsZero() {
		if fi, err := os.Stat(path); err == nil {
			first, last = fi.ModTime(), fi.ModTime()
		}
	}

	accs := map[string]*modelAcc{}
	mainCalls := map[string]int{}
	run := model.TaskRun{
		Agent:     model.AgentClaude,
		Source:    SourceClaudeTranscript,
		SourceRef: strings.TrimSuffix(filepath.Base(path), ".jsonl"),
		Effort:    main.effort,
		Subagents: subagents,
		StartedAt: first,
		EndedAt:   last,
	}
	for _, c := range calls {
		a := accs[c.model]
		if a == nil {
			a = &modelAcc{}
			accs[c.model] = a
		}
		w5, w1 := c.usage.cacheWrites()
		a.in += c.usage.InputTokens
		a.out += c.usage.OutputTokens
		a.think += c.usage.OutputDetails.Thinking
		a.cacheRead += c.usage.CacheRead
		a.w5 += w5
		a.w1 += w1
		a.calls++
		a.peak = max(a.peak, c.context())
		if c.main {
			mainCalls[c.model]++
			run.APICalls++
			run.PeakContextTokens = max(run.PeakContextTokens, c.context())
		}
	}
	for _, name := range sortedKeys(accs) {
		if run.Model == "" || mainCalls[name] > mainCalls[run.Model] {
			run.Model = name
		}
	}

	priced := true
	var total float64
	for _, name := range sortedKeys(accs) {
		a := accs[name]
		row := model.TaskRunUsage{
			Model: name, InputTokens: a.in, OutputTokens: a.out, CacheReadTokens: a.cacheRead,
			CacheWriteTokens: a.w5 + a.w1, APICalls: int(a.calls), PeakContextTokens: a.peak,
		}
		if usd, ok := Cost(name, Tokens{Input: a.in, Output: a.out, CacheRead: a.cacheRead, CacheWrite5m: a.w5, CacheWrite1h: a.w1}); ok {
			row.CostUSD = &usd
			total += usd
		} else {
			priced = false
		}
		run.Usage = append(run.Usage, row)
		run.ThinkingTokens += a.think
	}
	if priced && len(run.Usage) > 0 {
		run.CostUSD, run.CostSource = &total, CostSourcePriceTable
	}

	if cs := main.costState; cs != nil {
		applyCostState(&run, cs)
	}
	sumUsageRows(&run)
	run.ContextWindow = ContextWindow(run.Model)
	return run, nil
}

// applyCostState replaces the run's usage rows with Claude Code's own totals (they include
// subagents and background calls such as title generation), keeping each model's call count
// and peak context from the transcript.
func applyCostState(run *model.TaskRun, cs *costState) {
	prev := map[string]model.TaskRunUsage{}
	for _, u := range run.Usage {
		prev[u.Model] = u
	}
	run.Usage = nil
	run.ThinkingTokens = 0
	for _, name := range sortedKeys(cs.ModelUsage) {
		m := cs.ModelUsage[name]
		cost := m.CostUSD
		run.Usage = append(run.Usage, model.TaskRunUsage{
			Model: name, InputTokens: m.InputTokens, OutputTokens: m.OutputTokens,
			CacheReadTokens: m.CacheRead, CacheWriteTokens: m.CacheCreation,
			APICalls: prev[name].APICalls, PeakContextTokens: prev[name].PeakContextTokens, CostUSD: &cost,
		})
		run.ThinkingTokens += m.ThinkingTokens
	}
	total, dur := cs.TotalCostUSD, cs.TotalAPIDuration
	run.CostUSD, run.CostSource = &total, CostSourceClaudeCode
	run.APIDurationMS = &dur
	run.Source = SourceClaudeCostState
	run.Complete = true
	if run.Model == "" { // cost-state only: the model that wrote the most output
		var best int64 = -1
		for _, u := range run.Usage {
			if u.OutputTokens > best {
				run.Model, best = u.Model, u.OutputTokens
			}
		}
	}
}

// sumUsageRows sets the run's token columns to the sums of its usage rows (spec section 5).
func sumUsageRows(run *model.TaskRun) {
	run.InputTokens, run.OutputTokens, run.CacheReadTokens, run.CacheWriteTokens = 0, 0, 0, 0
	for _, u := range run.Usage {
		run.InputTokens += u.InputTokens
		run.OutputTokens += u.OutputTokens
		run.CacheReadTokens += u.CacheReadTokens
		run.CacheWriteTokens += u.CacheWriteTokens
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
