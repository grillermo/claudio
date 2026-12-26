package runner

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

// Output captured from the real CLIs on the PC (agy 1.6.2, Claude Code 2.1.346), trimmed.
const agyModelsOutput = "Fetching available models...\n" +
	"gemini-4-neon-high\tGemini Neon (High)\n" +
	"gemini-4-neon-low\tGemini Neon (Low)\n" +
	"gemini-pro-orchestrator\tOrchestrator (Carbon)\n" +
	"claude-sonnet-5-5-medium\tClaude Sonnet 5.5 (Medium)\n"

const claudeHelpOutput = `Usage: claude [options] [command] [prompt]

Options:
  --effort <level>                      Effort level for the current session
                                        (low, medium, high, xhigh, max)
  --fallback-model <model>              Models to fall back to when the main
                                        model is busy or unavailable
                                        (comma-separated, in order). The main
  --model <model>                       Model for the current session. Use an
                                        alias for the latest model (e.g.
                                        'fable', 'opus', or 'sonnet') or a
                                        model's full name.
  -p, --print                           Print response and exit
`

const agyHelpOutput = `Usage of agy:
  --dangerously-skip-permissions  Auto-approve all tool permission requests without prompting
  --effort                        Reasoning effort for the current CLI session (none|low|medium|high|xhigh|max)
  --model                         Model for the current CLI session
`

const claudeRejection = `There's an issue with the selected model (claude-opus-4-1). It may not exist or you may not have access to it. Run --model to pick a different model.`
const agyRejection = `error: invalid model selection (--model "gemini-3-pro" --effort ""): model gemini-3-pro is not recognized as a known model or custom model in settings`

// Trimmed from ~/.claude/cache/model-catalog/*-cc.json written by Claude Code 2.1.357.
const claudeModelCatalogJSON = `{
  "version": 2,
  "fetchedAt": 1798232006837,
  "staleAt": 1798235879584,
  "catalog": {
    "surface": "cc",
    "config": {
      "id": "cc",
      "models": [
        {"id": "claude-opus-5-6", "name": "Opus 5.6", "section": "main"},
        {"id": "claude-sonnet-5-6", "name": "Sonnet 5.6", "section": "main"},
        {"id": "claude-fable-5-2", "name": "Fable 5.2", "section": "main"},
        {"id": "claude-haiku-5-5", "name": "Haiku 5.5", "section": "main"},
        {"id": "claude-opus-5-5", "name": "Opus 5.5", "section": "overflow"},
        {"id": "claude-sonnet-5-5", "name": "Sonnet 5.5", "section": "overflow"},
        {"id": "claude-fable-5-1", "name": "Fable 5.1", "section": "overflow"},
        {"id": "claude-haiku-4-5-20251001", "name": "Haiku 4.5", "section": "overflow"},
        {"id": "claude-sonnet-5", "name": "Sonnet 5", "section": "overflow"},
        {"id": "claude-opus-5", "name": "Opus 5", "section": "overflow"},
        {"id": "claude-fable-5", "name": "Fable 5", "section": "overflow"},
        {"id": "claude-opus-4-8", "name": "Opus 4.8", "section": "overflow"},
        {"id": "claude-opus-4-7", "name": "Opus 4.7", "section": "overflow"},
        {"id": "claude-opus-4-6", "name": "Opus 4.6", "section": "overflow"},
        {"id": "claude-sonnet-4-6", "name": "Sonnet 4.6", "section": "deprecated", "disabled": true}
      ]
    },
    "state": {
      "id": "cc",
      "model": "claude-sonnet-5-6",
      "selection_source": "global_default"
    }
  }
}`

func TestParseClaudeModelCatalog(t *testing.T) {
	opts, fetchedAt, err := ParseClaudeModelCatalog([]byte(claudeModelCatalogJSON))
	if err != nil {
		t.Fatalf("ParseClaudeModelCatalog: %v", err)
	}
	if fetchedAt != 1798232006837 {
		t.Errorf("fetchedAt = %d, want 1798232006837", fetchedAt)
	}
	want := []ClaudePickerOption{
		{Value: "default", Label: "Default (recommended)"},
		{Value: "claude-opus-5-6", Label: "Opus 5.6"},
		{Value: "claude-sonnet-5-6", Label: "Sonnet 5.6"},
		{Value: "claude-fable-5-2", Label: "Fable 5.2"},
		{Value: "claude-haiku-5-5", Label: "Haiku 5.5"},
		{Value: "claude-opus-5-5", Label: "Opus 5.5"},
		{Value: "claude-sonnet-5-5", Label: "Sonnet 5.5"},
		{Value: "claude-fable-5-1", Label: "Fable 5.1"},
		{Value: "claude-haiku-4-5-20251001", Label: "Haiku 4.5"},
		{Value: "claude-sonnet-5", Label: "Sonnet 5"},
		{Value: "claude-opus-5", Label: "Opus 5"},
		{Value: "claude-fable-5", Label: "Fable 5"},
		{Value: "claude-opus-4-8", Label: "Opus 4.8"},
		{Value: "claude-opus-4-7", Label: "Opus 4.7"},
		{Value: "claude-opus-4-6", Label: "Opus 4.6"},
	}
	if !slices.Equal(opts, want) {
		t.Fatalf("opts =\n%#v\nwant\n%#v", opts, want)
	}
	for _, bad := range []string{"", "not json", `{"catalog":{"config":{"models":[]}}}`, `{"catalog":{"config":{"models":[{"id":"claude-old","section":"deprecated","disabled":true}]}}}`} {
		if got, _, err := ParseClaudeModelCatalog([]byte(bad)); err == nil || len(got) != 0 {
			t.Errorf("ParseClaudeModelCatalog(%q) = %v, %v; want error", bad, got, err)
		}
	}
}

func TestParseAgyModels(t *testing.T) {
	got := ParseAgyModels(agyModelsOutput + "\ngemini-4-neon-low\tdup\n  \nnot a model line\n")
	want := []string{"gemini-4-neon-high", "gemini-4-neon-low", "gemini-pro-orchestrator", "claude-sonnet-5-5-medium"}
	if !slices.Equal(got, want) {
		t.Fatalf("ParseAgyModels = %q, want %q", got, want)
	}
	if got := ParseAgyModels("error: not signed in\n"); len(got) != 0 {
		t.Fatalf("error output parsed as %q", got)
	}
}

func TestParseClaudeHelpModelsAndEfforts(t *testing.T) {
	if got, want := ParseClaudeHelpModels(claudeHelpOutput), []string{"fable", "opus", "sonnet"}; !slices.Equal(got, want) {
		t.Errorf("ParseClaudeHelpModels = %q, want %q", got, want)
	}
	if got, want := ParseEffortLevels(claudeHelpOutput), []string{"low", "medium", "high", "xhigh", "max"}; !slices.Equal(got, want) {
		t.Errorf("Claude efforts = %q, want %q", got, want)
	}
	if got, want := ParseEffortLevels(agyHelpOutput), []string{"none", "low", "medium", "high", "xhigh", "max"}; !slices.Equal(got, want) {
		t.Errorf("agy efforts = %q, want %q", got, want)
	}
	if got := ParseClaudeHelpModels("Usage: claude\n  -p, --print  Print\n"); got != nil {
		t.Errorf("help without --model = %q", got)
	}
	if got := ParseEffortLevels(""); got != nil {
		t.Errorf("empty help efforts = %q", got)
	}
}

func TestIsModelRejection(t *testing.T) {
	for _, s := range []string{claudeRejection, agyRejection, "Model not found: x"} {
		if !IsModelRejection(s) {
			t.Errorf("IsModelRejection(%q) = false", s)
		}
	}
	// Claude Code warns about an id it does not know but still runs it; that is not a rejection.
	for _, s := range []string{`Claude Code doesn't recognize the model "my-gateway-model", so it assumes a context window of 1m tokens.`, "rate limited", ""} {
		if IsModelRejection(s) {
			t.Errorf("IsModelRejection(%q) = true", s)
		}
	}
	if got := rejectedModel(claudeRejection); got != "claude-opus-4-1" {
		t.Errorf("rejectedModel(claude) = %q", got)
	}
	if got := rejectedModel(agyRejection); got != "gemini-3-pro" {
		t.Errorf("rejectedModel(agy) = %q", got)
	}
	envelope := `{"is_error":true,"result":"` + claudeRejection + `","type":"result"}`
	if got := firstRejectionLine("noise\n" + envelope); got != claudeRejection {
		t.Errorf("firstRejectionLine(envelope) = %q", got)
	}
}

// fakeModelCLIs writes a fake claude and agy that answer --help and `agy models` with the
// captured output, count their calls in <dir>/calls, and make claude -p reject any model
// named in reject (exit 1) and accept the rest.
func fakeModelCLIs(t *testing.T, reject string) (dir, claude, agy string) {
	dir = t.TempDir()
	os.WriteFile(filepath.Join(dir, "claude-help"), []byte(claudeHelpOutput), 0o644)
	os.WriteFile(filepath.Join(dir, "agy-help"), []byte(agyHelpOutput), 0o644)
	os.WriteFile(filepath.Join(dir, "agy-models"), []byte(agyModelsOutput), 0o644)
	claude = writeScript(t, filepath.Join(dir, "claude"), `dir=$(dirname "$0")
echo "claude $*" >> "$dir/calls"
case "$1" in
--help) cat "$dir/claude-help" ;;
-p) case " `+reject+` " in
    *" $3 "*) echo "There's an issue with the selected model ($3). It may not exist or you may not have access to it." >&2; exit 1 ;;
    esac
    echo '{"result":"OK"}' ;;
esac
`)
	agy = writeScript(t, filepath.Join(dir, "agy"), `dir=$(dirname "$0")
echo "agy $*" >> "$dir/calls"
case "$1" in
models) cat "$dir/agy-models" ;;
--help) cat "$dir/agy-help" ;;
esac
`)
	return dir, claude, agy
}

func countCalls(t *testing.T, dir, prefix string) int {
	raw, _ := os.ReadFile(filepath.Join(dir, "calls"))
	n := 0
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(l, prefix) {
			n++
		}
	}
	return n
}

func TestModelCatalogDiscoversAndCaches(t *testing.T) {
	dir, claude, agy := fakeModelCLIs(t, "")
	c := &ModelCatalog{ClaudeBin: claude, AgyBin: agy, TTL: time.Hour}
	got := c.Available(context.Background())
	if !slices.Equal(got.Agy, ParseAgyModels(agyModelsOutput)) {
		t.Errorf("agy = %q", got.Agy)
	}
	if got.Claude[0] != "fable" || got.Claude[1] != "opus" || got.Claude[2] != "sonnet" || !slices.Contains(got.Claude, "haiku") || !slices.Contains(got.Claude, "opusplan") {
		t.Errorf("claude = %q, want the help aliases first, then the fallback ones", got.Claude)
	}
	if strings.Count(strings.Join(got.Claude, " "), "opus ") != 1 {
		t.Errorf("claude has duplicates: %q", got.Claude)
	}
	if !slices.Equal(got.Efforts.Agy, AgyFallbackEfforts) || !slices.Equal(got.Efforts.Claude, ClaudeFallbackEfforts) {
		t.Errorf("efforts = %+v", got.Efforts)
	}
	if got.Sources["agy"] != sourceAgyModels || got.Sources["claude"] != sourceClaudeHelp || got.FetchedAt == nil {
		t.Errorf("sources/fetched_at = %v / %v", got.Sources, got.FetchedAt)
	}

	c.Available(context.Background())
	if n := countCalls(t, dir, "agy models"); n != 1 {
		t.Errorf("agy models ran %d times within the TTL, want 1", n)
	}
	c.TTL = time.Nanosecond
	c.Available(context.Background())
	if n := countCalls(t, dir, "agy models"); n != 2 {
		t.Errorf("agy models ran %d times after the TTL, want 2", n)
	}
}

func TestModelCatalogFallsBackWhenTheCLIsFail(t *testing.T) {
	dir := t.TempDir()
	broken := writeScript(t, filepath.Join(dir, "broken"), "echo 'error: not signed in' >&2; exit 1\n")
	got := (&ModelCatalog{ClaudeBin: broken, AgyBin: broken}).Available(context.Background())
	if !slices.Equal(got.Claude, ClaudeFallbackModels) || got.Sources["claude"] != sourceFallback {
		t.Errorf("claude = %q (%s), want the fallback aliases", got.Claude, got.Sources["claude"])
	}
	if got.Agy == nil || len(got.Agy) != 0 || got.Sources["agy"] != sourceUnavailable {
		t.Errorf("agy = %#v (%s), want an empty list", got.Agy, got.Sources["agy"])
	}
	// An empty agy list means agy models are not checked.
	if ok, _ := (&ModelCatalog{AgyBin: broken}).Accepts(context.Background(), model.AgentAgy, "anything"); !ok {
		t.Error("an empty agy list rejected a model")
	}
	none := (&ModelCatalog{}).Available(context.Background())
	if none.Claude == nil || none.Agy == nil || none.Efforts.Claude == nil {
		t.Errorf("lists with no CLIs = %+v, want empty, not nil", none)
	}
}

func TestModelCatalogReadsNewestClaudeModelCatalog(t *testing.T) {
	dir, claude, agy := fakeModelCLIs(t, "claude-opus-4-1")
	olderCfg := filepath.Join(t.TempDir(), "older")
	newerCfg := filepath.Join(t.TempDir(), "newer")
	os.MkdirAll(filepath.Join(olderCfg, "cache", "model-catalog"), 0o755)
	os.MkdirAll(filepath.Join(newerCfg, "cache", "model-catalog"), 0o755)
	os.WriteFile(filepath.Join(olderCfg, "cache", "model-catalog", "aaa-cc.json"), []byte(`{"fetchedAt":100,"catalog":{"config":{"models":[{"id":"claude-old","name":"Old","section":"main"}]}}}`), 0o644)
	// badges and published files must be ignored even if they are newer.
	os.WriteFile(filepath.Join(newerCfg, "cache", "model-catalog", "bbb-cc.badges.json"), []byte(`{"fetchedAt":9999999999999,"catalog":{"config":{"models":[{"id":"claude-badge","section":"main"}]}}}`), 0o644)
	os.WriteFile(filepath.Join(newerCfg, "cache", "model-catalog", "published-123.json"), []byte(`{"fetchedAt":9999999999999}`), 0o644)
	os.WriteFile(filepath.Join(newerCfg, "cache", "model-catalog", "bbb-cc.json"), []byte(claudeModelCatalogJSON), 0o644)

	c := &ModelCatalog{
		ClaudeBin:        claude,
		AgyBin:           agy,
		ClaudeConfigDirs: []string{olderCfg, newerCfg},
		TTL:              time.Hour,
	}
	got := c.Available(context.Background())
	if got.Sources[model.AgentClaude] != sourceClaudeCatalog {
		t.Fatalf("sources.claude = %q, want %q", got.Sources[model.AgentClaude], sourceClaudeCatalog)
	}
	if len(got.Claude) != 15 || got.Claude[0] != "default" || got.Claude[1] != "claude-opus-5-6" || got.Claude[8] != "claude-haiku-4-5-20251001" {
		t.Fatalf("claude = %q", got.Claude)
	}
	if got.ClaudeLabels["default"] != "Default (recommended)" || got.ClaudeLabels["claude-opus-5-6"] != "Opus 5.6" || got.ClaudeLabels["claude-haiku-4-5-20251001"] != "Haiku 4.5" {
		t.Fatalf("claude_labels = %v", got.ClaudeLabels)
	}
	if !slices.Equal(got.Efforts.Claude, ClaudeFallbackEfforts) {
		t.Errorf("efforts.claude = %q", got.Efforts.Claude)
	}

	// Saved aliases not in the picker (e.g. opusplan, opus) and picker models are accepted without probing;
	// retired models outside both are probed and rejected.
	ctx := context.Background()
	for _, m := range []string{"default", "claude-opus-5-6", "opusplan", "opus", "sonnet[1m]"} {
		if ok, why := c.Accepts(ctx, model.AgentClaude, m); !ok {
			t.Errorf("Accepts(claude, %q) = false (%s), want true", m, why)
		}
	}
	if n := countCalls(t, dir, "claude -p"); n != 0 {
		t.Errorf("known alias or picker model was probed (%d calls)", n)
	}
	if ok, _ := c.Accepts(ctx, model.AgentClaude, "claude-opus-4-1"); ok {
		t.Errorf("Accepts(claude, claude-opus-4-1) = true, want false")
	}
	if n := countCalls(t, dir, "claude -p"); n != 1 {
		t.Errorf("retired model probe calls = %d, want 1", n)
	}
}

func TestModelCatalogAccepts(t *testing.T) {
	dir, claude, agy := fakeModelCLIs(t, "claude-opus-4-1")
	c := &ModelCatalog{ClaudeBin: claude, AgyBin: agy, TTL: time.Hour}
	ctx := context.Background()
	for _, tc := range []struct {
		agent, m string
		want     bool
	}{
		{model.AgentAgy, "", true},
		{model.AgentAgy, "gemini-4-neon-high", true},
		{model.AgentAgy, "gemini-3-pro", false},
		{model.AgentClaude, "opus", true},
		{model.AgentClaude, "claude-opus-5-5", true},
		{model.AgentClaude, "claude-opus-4-1", false},
	} {
		ok, why := c.Accepts(ctx, tc.agent, tc.m)
		if ok != tc.want {
			t.Errorf("Accepts(%s, %q) = %v (%s), want %v", tc.agent, tc.m, ok, why, tc.want)
		}
		if !ok && !strings.Contains(why, tc.m) {
			t.Errorf("reason %q does not name %q", why, tc.m)
		}
	}
	// Aliases are never probed; each full name is probed once and cached.
	c.Accepts(ctx, model.AgentClaude, "claude-opus-4-1")
	c.Accepts(ctx, model.AgentClaude, "claude-opus-5-5")
	if n := countCalls(t, dir, "claude -p"); n != 2 {
		t.Errorf("claude -p ran %d times, want 2 (one probe per full model name)", n)
	}
	if n := countCalls(t, dir, "claude -p --model opus"); n != 0 {
		t.Errorf("an alias was probed")
	}
}

func TestModelCatalogProbeFailureForAnotherReasonAccepts(t *testing.T) {
	dir := t.TempDir()
	claude := writeScript(t, filepath.Join(dir, "claude"), `echo "$*" >> "$(dirname "$0")/calls"
[ "$1" = --help ] && exit 0
echo 'API Error: Connection refused' >&2; exit 1
`)
	c := &ModelCatalog{ClaudeBin: claude}
	for range 2 {
		if ok, why := c.Accepts(context.Background(), model.AgentClaude, "claude-opus-5-5"); !ok {
			t.Fatalf("a network failure rejected the model: %s", why)
		}
	}
	if n := countCalls(t, dir, "-p"); n != 2 {
		t.Errorf("probe ran %d times, want 2: a failed probe is not cached", n)
	}
}

func TestLaunchFallsBackFromADiscontinuedModelAndWarns(t *testing.T) {
	st, ts := newTestAPI(t)
	strPtr := func(s string) *string { return &s }
	if _, err := st.SetSettings(model.UpdateModelSettingsRequest{
		PlanModel:    strPtr("claude-opus-4-1"), // discontinued: the fake claude rejects it
		AgyPlanModel: strPtr("gemini-3-pro"),    // no longer in `agy models`
	}); err != nil {
		t.Fatal(err)
	}
	_, claude, agy := fakeModelCLIs(t, "claude-opus-4-1")
	bin := t.TempDir()
	clauton := writeScript(t, filepath.Join(bin, "clauton"), `dir=$(dirname "$0")
printf '%s\0' "$@" > "$dir/args"
echo claude-task-7
`)
	r := &Runner{
		Client:        NewClient(ts.URL, ts.Client()),
		AgentCmd:      AgentCmdClauto,
		ClautonBin:    clauton,
		AgyBin:        agy,
		TmuxBin:       fakeAgyTmux(t, bin, "none"),
		TaskModels:    TaskModels{Plan: DefaultPlanModel, Execute: DefaultExecuteModel},
		AgyTaskModels: AgyTaskModels{PlanModel: "gemini-4-neon-low"},
		Models:        &ModelCatalog{ClaudeBin: claude, AgyBin: agy, TTL: time.Hour},
	}
	r.init()
	ctx := context.Background()

	// Claude: the rejected DB model falls back to the -plan-model flag (opus).
	if _, err := r.launchTask(ctx, t.TempDir(), "claudio/task-7", 7, model.TaskKindPlan, "plan it"); err != nil {
		t.Fatalf("launchTask: %v", err)
	}
	got := readNUL(t, filepath.Join(bin, "args"))
	if i := slices.Index(got, "--model"); i < 0 || got[i+1] != "opus" {
		t.Fatalf("clauton args = %q, want --model opus", got)
	}
	av, err := st.GetAvailableModels()
	if err != nil {
		t.Fatal(err)
	}
	if w := av.ModelWarning; w == nil || w.Agent != "claude" || w.Model != "claude-opus-4-1" || w.Fallback != "opus" || w.TaskID != 7 || !strings.Contains(w.Message, "task #7") && !strings.Contains(w.Message, "Task #7") {
		t.Fatalf("model warning = %+v", av.ModelWarning)
	}

	// agy: the model missing from `agy models` falls back to -agy-plan-model.
	r.AgentCmd = AgentCmdAgy
	wt := filepath.Join(t.TempDir(), "task-8")
	os.MkdirAll(wt, 0o755)
	if _, err := r.launchTask(ctx, wt, "claudio/task-8", 8, model.TaskKindPlan, "plan it"); err != nil {
		t.Fatalf("launchTask agy: %v", err)
	}
	args := readNUL(t, filepath.Join(bin, "new-session"))
	if i := slices.Index(args, "--model"); i < 0 || args[i+1] != "gemini-4-neon-low" {
		t.Fatalf("agy args = %q, want --model gemini-4-neon-low", args)
	}
	av, _ = st.GetAvailableModels()
	if w := av.ModelWarning; w == nil || w.Agent != "agy" || w.Model != "gemini-3-pro" || w.Fallback != "gemini-4-neon-low" {
		t.Fatalf("agy model warning = %+v", av.ModelWarning)
	}

	// When the flag model is gone too, --model is left out so agy uses its own default.
	r.AgyTaskModels.PlanModel = "gemini-2-old"
	if _, err := r.launchTask(ctx, wt, "claudio/task-9", 9, model.TaskKindPlan, "plan it"); err != nil {
		t.Fatalf("launchTask agy default: %v", err)
	}
	if args := readNUL(t, filepath.Join(bin, "new-session")); slices.Contains(args, "--model") {
		t.Fatalf("agy args = %q, want no --model", args)
	}
	av, _ = st.GetAvailableModels()
	if w := av.ModelWarning; w == nil || w.Fallback != "" || !strings.Contains(w.Message, "agy's default model") {
		t.Fatalf("agy default warning = %+v", av.ModelWarning)
	}
}

func TestLaunchClautonRetriesWhenItRejectsTheModel(t *testing.T) {
	st, ts := newTestAPI(t)
	bin := t.TempDir()
	// clauton itself refuses the model on the first try.
	clauton := writeScript(t, filepath.Join(bin, "clauton"), `dir=$(dirname "$0")
printf '%s\0' "$@" > "$dir/args"
for a in "$@"; do [ "$a" = claude-opus-4-1 ] && { echo "There's an issue with the selected model (claude-opus-4-1)." >&2; exit 1; }; done
echo claude-task-7
`)
	r := &Runner{
		Client:     NewClient(ts.URL, ts.Client()),
		AgentCmd:   AgentCmdClauto,
		ClautonBin: clauton,
		TaskModels: TaskModels{Plan: "claude-opus-4-1", Execute: DefaultExecuteModel},
	}
	r.init()
	session, err := r.launchTask(context.Background(), t.TempDir(), "claudio/task-7", 7, model.TaskKindPlan, "plan it")
	if err != nil || session != "claude-task-7" {
		t.Fatalf("launchTask = %q, %v", session, err)
	}
	if got := readNUL(t, filepath.Join(bin, "args")); slices.Contains(got, "--model") {
		t.Fatalf("retry args = %q, want Claude's default (no --model)", got)
	}
	if av, _ := st.GetAvailableModels(); av.ModelWarning == nil || av.ModelWarning.Model != "claude-opus-4-1" {
		t.Fatalf("model warning = %+v", av.ModelWarning)
	}
}

func TestPublishModelsPostsTheLists(t *testing.T) {
	st, ts := newTestAPI(t)
	_, claude, agy := fakeModelCLIs(t, "")
	r := &Runner{Client: NewClient(ts.URL, ts.Client()), Models: &ModelCatalog{ClaudeBin: claude, AgyBin: agy}}
	r.publishModels(context.Background())
	av, err := st.GetAvailableModels()
	if err != nil {
		t.Fatal(err)
	}
	if len(av.Agy) != 4 || !slices.Contains(av.Claude, "opus") || av.FetchedAt == nil {
		t.Fatalf("published = %+v", av)
	}
}

func TestReaperNamesAModelRejectionInThePane(t *testing.T) {
	st, ts := newTestAPI(t)
	task := runningTask(t, st, "agy-task-5-claudio-task-5")
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "pane"), []byte(agyRejection+"\n[agy exited with status 1 - press any key to close]\n"), 0o644)
	tmux := writeScript(t, filepath.Join(bin, "tmux"), `case "$1" in
list-windows) echo "1000 1000" ;;
capture-pane) # like tmux, an 80-column pane splits long lines unless -J joins them
  if [ "$3" = -J ]; then [ "$5" = "=agy-task-5-claudio-task-5:" ] && cat "$(dirname "$0")/pane"
  else [ "$4" = "=agy-task-5-claudio-task-5:" ] && fold -w 80 "$(dirname "$0")/pane"; fi ;;
*) exit 1 ;;
esac
`)
	r := &Runner{Client: NewClient(ts.URL, ts.Client()), Machine: "pc", TmuxBin: tmux, IdleTimeout: time.Minute}
	if err := r.Reap(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != model.TaskStatusNeedsReview || !strings.Contains(got.Error, "rejected its model") {
		t.Fatalf("task = %s / %q", got.Status, got.Error)
	}
	av, _ := st.GetAvailableModels()
	if w := av.ModelWarning; w == nil || w.Agent != "agy" || w.Model != "gemini-3-pro" || w.TaskID != task.ID {
		t.Fatalf("model warning = %+v", av.ModelWarning)
	}
}
