package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"claudio/internal/model"
	"claudio/internal/usage"
)

// How the runner learns which models each agent offers. docs/agent-model-lists.md has the
// commands and their output.
//
//   - agy: `agy models` prints one "<id>\t<label>" line per model. It is the full list
//     (custom models from agy's settings.json aside), and agy refuses any other --model with
//     exit 1 ("model X is not recognized"), so the runner checks agy models against it.
//   - Claude Code has no command that lists models, but it writes the exact catalog that
//     drives its interactive `/model` picker to `<claude-config-dir>/cache/model-catalog/*-cc.json`.
//     The runner reads the newest such cache file across ClaudeConfigDirs (no TUI, no prompt,
//     no tokens, no side effects) and maps each active option to its `--model` value and
//     display name, prepending `"default"` ("Default (recommended)"). When no catalog cache is
//     readable, it falls back to the aliases quoted in `claude --help` plus ClaudeFallbackModels.
//     A full model name not in the list is probed once with `claude -p` and cached; documented
//     aliases (ClaudeFallbackModels) are accepted without probing so saved values like
//     `opusplan` keep working.
//   - Effort levels come from the parenthesized list on each CLI's --effort help line, with
//     the documented levels as a fallback.

// ClaudeFallbackModels are the model aliases Claude Code documents
// (https://code.claude.com/docs/en/model-config). They are a fallback: Claude Code has no
// list command, so these are added to whatever `claude --help` names.
var ClaudeFallbackModels = []string{"default", "best", "fable", "opus", "sonnet", "haiku", "opusplan", "sonnet[1m]", "opus[1m]"}

// Fallback effort levels, from each CLI's --help, used when the help cannot be read or parsed.
var (
	ClaudeFallbackEfforts = []string{"low", "medium", "high", "xhigh", "max"}
	AgyFallbackEfforts    = []string{"none", "low", "medium", "high", "xhigh", "max"}
)

// Source labels published in AvailableModels.Sources.
const (
	sourceAgyModels     = "agy models"
	sourceClaudeCatalog = "claude model-catalog"
	sourceClaudeHelp    = "claude --help aliases + fallback aliases"
	sourceFallback      = "fallback"
	sourceUnavailable   = "unavailable"
	defaultModelsTTL    = 5 * time.Minute
	defaultProbeTTL     = 6 * time.Hour
	listCommandTimeout  = 45 * time.Second
	probeTimeout        = 90 * time.Second
)

// ClaudePickerOption is one selectable entry from Claude Code's `/model` picker.
type ClaudePickerOption struct {
	Value string // value accepted by `claude --model` (e.g. "default", "claude-opus-5-6")
	Label string // display name shown in `/model` (e.g. "Default (recommended)", "Opus 5.6")
}

// ParseClaudeModelCatalog parses a Claude Code `<config-dir>/cache/model-catalog/*-cc.json`
// cache file into the ordered options shown by Claude Code's interactive `/model` picker
// ("Default (recommended)" followed by every non-disabled, non-deprecated model in order)
// and returns the catalog's fetchedAt timestamp in milliseconds.
func ParseClaudeModelCatalog(data []byte) ([]ClaudePickerOption, int64, error) {
	var doc struct {
		FetchedAt int64 `json:"fetchedAt"`
		Catalog   struct {
			Config struct {
				Models []struct {
					ID       string `json:"id"`
					Name     string `json:"name"`
					Section  string `json:"section"`
					Disabled bool   `json:"disabled"`
				} `json:"models"`
			} `json:"config"`
		} `json:"catalog"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, 0, err
	}
	opts := make([]ClaudePickerOption, 0, len(doc.Catalog.Config.Models)+1)
	seen := map[string]bool{"default": true}
	for _, m := range doc.Catalog.Config.Models {
		id := strings.TrimSpace(m.ID)
		if id == "" || m.Disabled || strings.EqualFold(m.Section, "deprecated") {
			continue
		}
		if !modelIDPattern.MatchString(id) || seen[id] {
			continue
		}
		seen[id] = true
		label := strings.TrimSpace(m.Name)
		if label == "" {
			label = id
		}
		opts = append(opts, ClaudePickerOption{Value: id, Label: label})
	}
	if len(opts) == 0 {
		return nil, 0, errors.New("claude model-catalog has no active models")
	}
	opts = append([]ClaudePickerOption{{Value: "default", Label: "Default (recommended)"}}, opts...)
	return opts, doc.FetchedAt, nil
}

// discoverClaudeCatalog finds the freshest `cache/model-catalog/*-cc.json` across dirs
// (globs allowed, expanded with usage.ExpandDirs) and returns its `/model` picker options.
func discoverClaudeCatalog(dirs []string) ([]ClaudePickerOption, bool) {
	if len(dirs) == 0 {
		return nil, false
	}
	var best []ClaudePickerOption
	var bestFetched int64
	var bestMod time.Time
	var bestPath string
	for _, dir := range usage.ExpandDirs(dirs) {
		catDir := filepath.Join(dir, "cache", "model-catalog")
		entries, err := os.ReadDir(catDir)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), "-cc.json") {
				continue
			}
			path := filepath.Join(catDir, ent.Name())
			raw, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			opts, fetchedAt, err := ParseClaudeModelCatalog(raw)
			if err != nil {
				continue
			}
			var mod time.Time
			if info, err := ent.Info(); err == nil {
				mod = info.ModTime()
			}
			if best == nil ||
				fetchedAt > bestFetched ||
				(fetchedAt == bestFetched && mod.After(bestMod)) ||
				(fetchedAt == bestFetched && mod.Equal(bestMod) && path < bestPath) {
				best = opts
				bestFetched = fetchedAt
				bestMod = mod
				bestPath = path
			}
		}
	}
	return best, len(best) > 0
}

var modelIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._\[\]-]*$`)

// ParseAgyModels returns the model ids in `agy models` output: the first tab-separated field
// of each line. Lines without a tab (such as "Fetching available models...") are skipped.
func ParseAgyModels(out string) []string {
	var ids []string
	for _, line := range strings.Split(out, "\n") {
		id, _, ok := strings.Cut(strings.TrimSpace(line), "\t")
		id = strings.TrimSpace(id)
		if !ok || !modelIDPattern.MatchString(id) || slices.Contains(ids, id) {
			continue
		}
		ids = append(ids, id)
	}
	return ids
}

var (
	quotedWord   = regexp.MustCompile(`'([A-Za-z0-9._\[\]-]+)'`)
	parenthetic  = regexp.MustCompile(`\(([^)]*)\)`)
	helpFlagLine = regexp.MustCompile(`^\s*(-[A-Za-z0-9],\s*)?--[A-Za-z0-9-]+`)
)

// helpEntry returns the text of flag's entry in a --help listing: its line and the indented
// continuation lines up to the next flag. "" when the flag is not listed.
func helpEntry(help, flag string) string {
	lines := strings.Split(help, "\n")
	for i, line := range lines {
		m := helpFlagLine.FindString(line)
		if m == "" || !strings.HasSuffix(m, flag) {
			continue
		}
		entry := []string{line}
		for _, next := range lines[i+1:] {
			if helpFlagLine.MatchString(next) || strings.TrimSpace(next) == "" {
				break
			}
			entry = append(entry, next)
		}
		return strings.Join(entry, " ")
	}
	return ""
}

// ParseClaudeHelpModels returns the model aliases quoted in the --model entry of
// `claude --help` ("Use an alias for the latest model (e.g. 'fable', 'opus', or 'sonnet')").
func ParseClaudeHelpModels(help string) []string {
	var out []string
	for _, m := range quotedWord.FindAllStringSubmatch(helpEntry(help, "--model"), -1) {
		if !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}
	return out
}

// ParseEffortLevels returns the levels in the parentheses of the --effort entry of a --help
// listing: "(low, medium, high, xhigh, max)" for Claude, "(none|low|medium|high|xhigh|max)"
// for agy.
func ParseEffortLevels(help string) []string {
	m := parenthetic.FindStringSubmatch(helpEntry(help, "--effort"))
	if m == nil {
		return nil
	}
	var out []string
	for _, f := range strings.FieldsFunc(m[1], func(r rune) bool { return r == ',' || r == '|' }) {
		f = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(f), "or "))
		if modelIDPattern.MatchString(f) && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

// IsModelRejection reports whether an agent's output says it rejected the model it was
// given: Claude Code's "There's an issue with the selected model (X). It may not exist or you
// may not have access to it." or agy's "invalid model selection … model X is not recognized".
func IsModelRejection(out string) bool {
	s := strings.ToLower(out)
	for _, sig := range []string{
		"issue with the selected model",
		"invalid model selection",
		"is not recognized as a known model",
		"not a recognized model id",
		"model not found",
	} {
		if strings.Contains(s, sig) {
			return true
		}
	}
	return false
}

// ModelCatalog discovers and caches the models each agent CLI offers on this machine.
type ModelCatalog struct {
	ClaudeBin        string        // claude, for --help and model probes; "" skips Claude discovery
	ClaudeConfigDirs []string      // Claude config dirs (globs allowed) searched for cache/model-catalog/*-cc.json
	AgyBin           string        // agy, for `agy models` and --help; "" skips agy discovery
	TTL              time.Duration // how long a discovered list is reused; <= 0 means 5 minutes
	ProbeTTL         time.Duration // how long a Claude model probe is reused; <= 0 means 6 hours

	mu      sync.Mutex
	cur     model.AvailableModels
	fetched time.Time
	probes  map[string]probeResult
}

type probeResult struct {
	rejected bool
	detail   string
	at       time.Time
}

// Available returns the cached lists, discovering them again when older than TTL.
func (c *ModelCatalog) Available(ctx context.Context) model.AvailableModels {
	c.mu.Lock()
	defer c.mu.Unlock()
	ttl := c.TTL
	if ttl <= 0 {
		ttl = defaultModelsTTL
	}
	if c.fetched.IsZero() || time.Since(c.fetched) >= ttl {
		c.cur = c.discover(ctx)
		c.fetched = time.Now()
	}
	return c.cur
}

func (c *ModelCatalog) discover(ctx context.Context) model.AvailableModels {
	out := model.AvailableModels{Sources: map[string]string{}}
	now := time.Now().UTC()
	out.FetchedAt = &now

	if c.ClaudeBin != "" {
		help, err := runListCommand(ctx, c.ClaudeBin, "--help")
		if err != nil {
			log.Printf("models: %s --help failed: %v", c.ClaudeBin, err)
		}
		if opts, ok := discoverClaudeCatalog(c.ClaudeConfigDirs); ok {
			out.Claude = make([]string, 0, len(opts))
			out.ClaudeLabels = make(map[string]string, len(opts))
			for _, opt := range opts {
				out.Claude = append(out.Claude, opt.Value)
				out.ClaudeLabels[opt.Value] = opt.Label
			}
			out.Sources[model.AgentClaude] = sourceClaudeCatalog
		} else {
			out.Claude = ParseClaudeHelpModels(help)
			out.Sources[model.AgentClaude] = sourceClaudeHelp
			if len(out.Claude) == 0 {
				out.Sources[model.AgentClaude] = sourceFallback
			}
			for _, m := range ClaudeFallbackModels {
				if !slices.Contains(out.Claude, m) {
					out.Claude = append(out.Claude, m)
				}
			}
		}
		out.Efforts.Claude = ParseEffortLevels(help)
		if len(out.Efforts.Claude) == 0 {
			out.Efforts.Claude = slices.Clone(ClaudeFallbackEfforts)
		}
	}

	if c.AgyBin != "" {
		models, err := runListCommand(ctx, c.AgyBin, "models")
		out.Agy = ParseAgyModels(models)
		out.Sources[model.AgentAgy] = sourceAgyModels
		if err != nil || len(out.Agy) == 0 {
			// An empty list makes the server and the runner accept any agy model.
			log.Printf("models: %s models gave no models (%v): agy models are not checked", c.AgyBin, err)
			out.Agy = nil
			out.Sources[model.AgentAgy] = sourceUnavailable
		}
		help, _ := runListCommand(ctx, c.AgyBin, "--help")
		out.Efforts.Agy = ParseEffortLevels(help)
		if len(out.Efforts.Agy) == 0 {
			out.Efforts.Agy = slices.Clone(AgyFallbackEfforts)
		}
	}
	out.Normalize()
	return out
}

// runListCommand runs a short CLI query and returns its combined output. agy prints
// `--help` and exits 0; a non-zero exit with output is still returned for parsing.
func runListCommand(ctx context.Context, bin string, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, listCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, args...)
	cmd.Dir = os.TempDir()
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return buf.String(), err
}

// Accepts reports whether agent takes model m, and why not when it does not. "" (the
// agent's default) is always accepted. agy models are checked against `agy models` (any is
// accepted when that list is empty). A Claude alias in the list is accepted; any other
// Claude model is probed once per ProbeTTL, and only an explicit rejection counts: a probe
// that fails for another reason (network, auth) accepts the model.
func (c *ModelCatalog) Accepts(ctx context.Context, agent, m string) (bool, string) {
	if m == "" {
		return true, ""
	}
	lists := c.Available(ctx)
	if agent == model.AgentAgy {
		if len(lists.Agy) == 0 || slices.Contains(lists.Agy, m) {
			return true, ""
		}
		return false, fmt.Sprintf("agy does not offer model %q (not in `agy models`)", m)
	}
	if slices.Contains(lists.Claude, m) || slices.Contains(ClaudeFallbackModels, m) || c.ClaudeBin == "" {
		return true, ""
	}
	res := c.probe(ctx, m)
	return !res.rejected, res.detail
}

func (c *ModelCatalog) probe(ctx context.Context, m string) probeResult {
	ttl := c.ProbeTTL
	if ttl <= 0 {
		ttl = defaultProbeTTL
	}
	c.mu.Lock()
	if r, ok := c.probes[m]; ok && time.Since(r.at) < ttl {
		c.mu.Unlock()
		return r
	}
	c.mu.Unlock()

	pctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	// No tools, no MCP servers and no saved session: the cheapest real request Claude Code
	// can make. An unknown model fails before any tokens are spent.
	cmd := exec.CommandContext(pctx, c.ClaudeBin, "-p", "--model", m, "--output-format", "json",
		"--tools", "", "--strict-mcp-config", "--no-session-persistence", "Reply with the single word OK.")
	cmd.Dir = os.TempDir()
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	res := probeResult{at: time.Now()}
	if err != nil && IsModelRejection(buf.String()) {
		res.rejected = true
		res.detail = fmt.Sprintf("Claude Code rejected model %q: %s", m, firstRejectionLine(buf.String()))
	} else if err != nil {
		log.Printf("models: probing Claude model %q failed for another reason, launching with it: %v", m, err)
		return res // not cached: try again next launch
	}
	c.mu.Lock()
	if c.probes == nil {
		c.probes = map[string]probeResult{}
	}
	c.probes[m] = res
	c.mu.Unlock()
	return res
}

// firstRejectionLine returns the line of out that carries the rejection, for the warning.
func firstRejectionLine(out string) string {
	for _, line := range strings.Split(out, "\n") {
		if IsModelRejection(line) {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "{") {
				// Claude's JSON envelope: the message is in "result".
				if i := strings.Index(line, `"result":"`); i >= 0 {
					rest := line[i+len(`"result":"`):]
					if j := strings.Index(rest, `"`); j >= 0 {
						return rest[:j]
					}
				}
			}
			return tailString(line, 300)
		}
	}
	return tailString(strings.TrimSpace(out), 300)
}

func tailString(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

// modelsLoop publishes the model lists at start and again every TTL until ctx ends.
func (r *Runner) modelsLoop(ctx context.Context) {
	ttl := r.Models.TTL
	if ttl <= 0 {
		ttl = defaultModelsTTL
	}
	for {
		r.publishModels(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(ttl):
		}
	}
}

func (r *Runner) publishModels(ctx context.Context) {
	if r.Models == nil || r.Client == nil {
		return
	}
	lists := r.Models.Available(ctx)
	if err := r.Client.PostAvailableModels(ctx, lists); err != nil {
		log.Printf("models: publish the model lists: %v", err)
	}
}

// chooseModel is vetModel's choice with no record of it: the model to use, and why configured
// was rejected, or "" when it was not.
func (r *Runner) chooseModel(ctx context.Context, agent, configured, fallback string) (use, why string) {
	if r.Models == nil || configured == "" {
		return configured, ""
	}
	ok, why := r.Models.Accepts(ctx, agent, configured)
	if ok {
		return configured, ""
	}
	if fallback != "" && fallback != configured {
		if fok, _ := r.Models.Accepts(ctx, agent, fallback); fok {
			use = fallback
		}
	}
	return use, why
}

// vetModel returns the model a launch should use: configured when the agent accepts it,
// otherwise fallback (the runner's flag/env model for that kind), otherwise "" (the agent's
// own default). A rejected configured model is logged and posted to the server as a model
// warning, so the launch goes ahead instead of failing in its tmux session.
func (r *Runner) vetModel(ctx context.Context, agent string, taskID int64, configured, fallback string) string {
	use, why := r.chooseModel(ctx, agent, configured, fallback)
	if why == "" {
		return use
	}
	shown := use
	if shown == "" {
		shown = agent + "'s default model"
	}
	msg := fmt.Sprintf("%s. Task #%d launched with %s instead; pick another model in Settings.", why, taskID, shown)
	log.Printf("task #%d: %s", taskID, msg)
	r.recordModelWarning(ctx, model.ModelWarning{Agent: agent, Model: configured, Fallback: use, TaskID: taskID, Message: msg})
	return use
}

func (r *Runner) recordModelWarning(ctx context.Context, w model.ModelWarning) {
	if r.Client == nil {
		return
	}
	if err := r.Client.PostModelWarning(ctx, w); err != nil {
		log.Printf("models: record the model warning: %v", err)
	}
}
