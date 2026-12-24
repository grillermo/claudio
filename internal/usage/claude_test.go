package usage

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func fixture(parts ...string) string {
	return filepath.Join(append([]string{"testdata", "claude"}, parts...)...)
}

func ts(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// nocost.jsonl has no cost-state, a duplicated message id, a <synthetic> line, a sidechain
// line, a non-object message and a cut-off last line. Costs are priced from the table.
func TestParseClaudeSessionWithoutCostState(t *testing.T) {
	run, err := ParseClaudeSession(fixture("nocost.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if run.Agent != "claude" || run.Source != "claude-transcript" || run.SourceRef != "nocost" || run.Complete {
		t.Errorf("identity wrong: %+v", run)
	}
	if run.Model != "claude-opus-5-5" || run.Effort != "medium" || run.ContextWindow != 1_000_000 {
		t.Errorf("model/effort/window = %q %q %d (effort is the last main-thread api-request, not the title one)", run.Model, run.Effort, run.ContextWindow)
	}
	// Main thread: msg_A once (deduplicated) and msg_B. Peak = 6+70000+4000.
	if run.APICalls != 2 || run.PeakContextTokens != 74006 || run.Subagents != 0 {
		t.Errorf("calls/peak/subagents = %d %d %d, want 2 74006 0", run.APICalls, run.PeakContextTokens, run.Subagents)
	}
	// Totals are opus (16 / 3000 / 120000 / 14000) plus the sidechain sonnet line (5 / 300 / 1000 / 0).
	if run.InputTokens != 21 || run.OutputTokens != 3300 || run.ThinkingTokens != 200 ||
		run.CacheReadTokens != 121000 || run.CacheWriteTokens != 14000 {
		t.Errorf("totals wrong: %+v", run)
	}
	if len(run.Usage) != 2 {
		t.Fatalf("usage rows = %+v, want opus and sonnet (and no <synthetic>)", run.Usage)
	}
	opus, sonnet := run.Usage[0], run.Usage[1] // sorted by model id: opus < sonnet
	if opus.Model != "claude-opus-5-5" || opus.InputTokens != 16 || opus.OutputTokens != 3000 ||
		opus.CacheReadTokens != 120000 || opus.CacheWriteTokens != 14000 || opus.APICalls != 2 || opus.PeakContextTokens != 74006 {
		t.Errorf("opus row wrong: %+v", opus)
	}
	if sonnet.Model != "claude-sonnet-5-5" || sonnet.InputTokens != 5 || sonnet.APICalls != 1 || sonnet.PeakContextTokens != 1005 {
		t.Errorf("sonnet row wrong: %+v", sonnet)
	}
	// opus 0.196064 + sonnet 0.00311 (see spec 3.5 prices; every cache write is 1h = 2x input).
	if run.CostUSD == nil || !near(*run.CostUSD, 0.199174) || run.CostSource != "price-table" || run.APIDurationMS != nil {
		t.Errorf("cost = %v %q, want 0.199174 price-table", run.CostUSD, run.CostSource)
	}
	if !run.StartedAt.Equal(ts(t, "2026-12-22T10:00:00Z")) || !run.EndedAt.Equal(ts(t, "2026-12-22T10:01:40Z")) {
		t.Errorf("window = %v .. %v", run.StartedAt, run.EndedAt)
	}
}

// costed.jsonl is nocost.jsonl plus two cost-state lines; the last one wins and replaces the
// usage rows (it includes models that appear in no transcript, like haiku), keeping the
// transcript's call counts and peaks.
func TestParseClaudeSessionCostStateWins(t *testing.T) {
	run, err := ParseClaudeSession(fixture("costed.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if run.Source != "claude-cost-state" || !run.Complete || run.CostSource != "claude-code" {
		t.Errorf("source/complete/cost source = %q %v %q", run.Source, run.Complete, run.CostSource)
	}
	if run.CostUSD == nil || !near(*run.CostUSD, 0.75) || run.APIDurationMS == nil || *run.APIDurationMS != 41216 {
		t.Errorf("cost/api duration = %v %v, want 0.75 / 41216", run.CostUSD, run.APIDurationMS)
	}
	if run.InputTokens != 130 || run.OutputTokens != 3366 || run.ThinkingTokens != 809 ||
		run.CacheReadTokens != 578474 || run.CacheWriteTokens != 42055 {
		t.Errorf("totals wrong: %+v", run)
	}
	if len(run.Usage) != 2 || run.Usage[0].Model != "claude-haiku-5-5" || run.Usage[1].Model != "claude-opus-5-5" {
		t.Fatalf("usage rows = %+v, want haiku and opus only (cost-state is authoritative)", run.Usage)
	}
	haiku, opus := run.Usage[0], run.Usage[1]
	if haiku.APICalls != 0 || haiku.PeakContextTokens != 0 || haiku.CostUSD == nil || !near(*haiku.CostUSD, 0.25) {
		t.Errorf("haiku row wrong: %+v", haiku)
	}
	if opus.InputTokens != 30 || opus.APICalls != 2 || opus.PeakContextTokens != 74006 || opus.CostUSD == nil || !near(*opus.CostUSD, 0.5) {
		t.Errorf("opus row wrong: %+v", opus)
	}
	if run.APICalls != 2 || run.PeakContextTokens != 74006 || run.Model != "claude-opus-5-5" {
		t.Errorf("headline wrong: %+v", run)
	}
}

func TestParseClaudeSessionSubagents(t *testing.T) {
	run, err := ParseClaudeSession(fixture("withsub", "aaaaaaaa-0000-0000-0000-000000000001.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if run.Subagents != 2 {
		t.Errorf("subagents = %d, want 2 (the .meta.json is not one)", run.Subagents)
	}
	// Headline is the main thread only; subagent contexts are separate.
	if run.APICalls != 1 || run.PeakContextTokens != 1001 {
		t.Errorf("headline calls/peak = %d %d, want 1 1001", run.APICalls, run.PeakContextTokens)
	}
	if len(run.Usage) != 2 {
		t.Fatalf("usage = %+v", run.Usage)
	}
	sonnet := run.Usage[1]
	// msg_S1 once (deduplicated) + msg_S2: in 5, out 700, cache read 3000, cache write 100 (unsplit, so 5m).
	if sonnet.Model != "claude-sonnet-5-5" || sonnet.InputTokens != 5 || sonnet.OutputTokens != 700 ||
		sonnet.CacheReadTokens != 3000 || sonnet.CacheWriteTokens != 100 || sonnet.APICalls != 2 || sonnet.PeakContextTokens != 3002 {
		t.Errorf("sonnet row wrong: %+v", sonnet)
	}
	if !run.EndedAt.Equal(ts(t, "2026-12-22T11:00:20Z")) {
		t.Errorf("ended = %v, want the last subagent event", run.EndedAt)
	}
}

func TestParseClaudeSessionEmptyFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "e.jsonl")
	os.WriteFile(p, []byte(`{"type":"custom-title","customTitle":"x"}`+"\n"), 0o644)
	if _, err := ParseClaudeSession(p); !errors.Is(err, ErrNoUsage) {
		t.Fatalf("err = %v, want ErrNoUsage", err)
	}
	if _, err := ParseClaudeSession(filepath.Join(t.TempDir(), "missing.jsonl")); err == nil || errors.Is(err, ErrNoUsage) {
		t.Fatalf("a missing file must be a plain error, got %v", err)
	}
}
