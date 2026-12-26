package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"claudio/internal/model"
)

func writeScript(t *testing.T, path, body string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestParseAgentCmd(t *testing.T) {
	for in, want := range map[string]string{"agent": "agent", "agy": "agy", "clauto": "clauto", "/usr/local/bin/agy": "agy", " clauto ": "clauto"} {
		if got, err := ParseAgentCmd(in); err != nil || got != want {
			t.Errorf("ParseAgentCmd(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "claude", "clauton"} {
		if _, err := ParseAgentCmd(in); err == nil {
			t.Errorf("ParseAgentCmd(%q) accepted it", in)
		}
	}
}

func TestEnsureAgySetupInstallsTheAgentAndRaisesTheMCPTimeout(t *testing.T) {
	dir := t.TempDir()
	mcp := filepath.Join(dir, "mcp_config.json")
	if err := os.WriteFile(mcp, []byte(`{"mcpServers":{"claudio":{"command":"/bin/claudio-proxy","timeoutSeconds":60},"email":{"command":"ruby","args":["x.rb"]}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second run finds everything in place
		if err := EnsureAgySetup(dir); err != nil {
			t.Fatalf("EnsureAgySetup: %v", err)
		}
	}
	agent, err := os.ReadFile(filepath.Join(dir, "agents", "claudio-orchestrator", "agent.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"name: claudio-orchestrator",
		"inheritMcp: true",
		"tools: [read_file, call_mcp_tool, finish]",
		"ask_question",
		"two or more reasonable, competing options",
		"hand off a nicely formatted Markdown summary in\ncomplete_task",
		"line with the results. A deploy task's summary lists the versions deployed, the check results and\nthe notification sent, as Markdown bullets.",
		"Never call any other MCP server or tool.",
	} {
		if !strings.Contains(string(agent), want) {
			t.Errorf("agent file lacks %q:\n%s", want, agent)
		}
	}
	var cfg struct {
		MCPServers map[string]map[string]any `json:"mcpServers"`
	}
	data, _ := os.ReadFile(mcp)
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	if got := cfg.MCPServers["claudio"]["timeoutSeconds"]; got != float64(agyMCPTimeoutSeconds) {
		t.Errorf("claudio timeoutSeconds = %v, want %d", got, agyMCPTimeoutSeconds)
	}
	if cfg.MCPServers["claudio"]["command"] != "/bin/claudio-proxy" || cfg.MCPServers["email"]["command"] != "ruby" {
		t.Errorf("other MCP settings changed: %s", data)
	}
}

func TestEnsureAgySetupFailsWithoutTheClaudioServer(t *testing.T) {
	dir := t.TempDir()
	if err := EnsureAgySetup(dir); err == nil || !strings.Contains(err.Error(), "agy mcp add claudio") {
		t.Fatalf("no MCP config: err = %v", err)
	}
	os.WriteFile(filepath.Join(dir, "mcp_config.json"), []byte(`{"mcpServers":{"email":{"command":"ruby"}}}`), 0o644)
	if err := EnsureAgySetup(dir); err == nil || !strings.Contains(err.Error(), "no claudio server") {
		t.Fatalf("no claudio server: err = %v", err)
	}
}

func TestAgyOrchestratorArgsStdinAndResult(t *testing.T) {
	bin, repo := t.TempDir(), t.TempDir()
	// Records its arguments (NUL-separated), working directory and stdin, then prints a
	// stream-json run: an init event, a message, and the final result.
	fake := writeScript(t, filepath.Join(bin, "agy"), `dir=$(dirname "$0")
printf '%s\0' "$@" > "$dir/args"
pwd -P > "$dir/pwd"
cat > "$dir/stdin"
echo '{"event":"init","tools":["run_command"]}'
echo '{"event":"message","text":"thinking"}'
echo '{"event":"result","result":{"status":"SUCCESS","structured_output":{"summary":"from agy","new_tasks":[],"edges":[]}}}'
`)
	o := &Orchestrator{AgentCmd: AgentCmdAgy, AgyBin: fake}
	req, err := o.Run(context.Background(), repo, model.AppGraph{App: "claudio"}, model.OrchestrateJob{ID: 9, App: "claudio"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if req.JobID != 9 {
		t.Errorf("job id = %d", req.JobID)
	}

	raw, _ := os.ReadFile(filepath.Join(bin, "args"))
	args := strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
	want := []string{"--no-server", "--agent", "claudio-orchestrator", "--model", DefaultAgyModel,
		"--input-format", "stream-json", "--output-format", "stream-json", "--json-schema", orchestratorJSONSchema, "-p", ""}
	if !slices.Equal(args, want) {
		t.Errorf("agy args:\n%q\nwant\n%q", args, want)
	}
	for _, claudeOnly := range []string{"--unattended", "--tools", "--strict-mcp-config", "sonnet"} {
		if slices.Contains(args, claudeOnly) {
			t.Errorf("agy got the Claude-only argument %q", claudeOnly)
		}
	}

	pwd, _ := os.ReadFile(filepath.Join(bin, "pwd"))
	wantDir, _ := filepath.EvalSymlinks(repo)
	if got := strings.TrimSpace(string(pwd)); got != wantDir {
		t.Errorf("agy ran in %s, want %s", got, wantDir)
	}

	stdin, _ := os.ReadFile(filepath.Join(bin, "stdin"))
	if !strings.HasSuffix(string(stdin), "\n") || strings.Count(string(stdin), "\n") != 1 {
		t.Errorf("stdin is not one NDJSON line: %q", stdin)
	}
	var ev struct {
		Event   string `json:"event"`
		Message struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(stdin, &ev); err != nil {
		t.Fatalf("stdin: %v", err)
	}
	if ev.Event != "user" || ev.Message.Role != "user" || !strings.Contains(ev.Message.Content, "## Job\nApp: claudio") {
		t.Errorf("stdin event = %+v", ev)
	}
	if !strings.Contains(ev.Message.Content, orchestratorToolsAgy) || strings.Contains(ev.Message.Content, orchestratorToolsClaude) {
		t.Error("the agy prompt should name read_file, not Read, Grep and Glob")
	}
}

func TestAgentModeOrchestratorStaysOnClauto(t *testing.T) {
	bin, repo := t.TempDir(), t.TempDir()
	clauto := writeScript(t, filepath.Join(bin, "clauto"), `echo '{"structured_output":{"summary":"ok","new_tasks":[],"edges":[]}}'`)
	agy := writeScript(t, filepath.Join(bin, "agy"), `touch "$(dirname "$0")/agy-ran"; exit 1`)
	o := &Orchestrator{AgentCmd: AgentCmdAgent, ClautoBin: clauto, AgyBin: agy}
	if _, err := o.Run(context.Background(), repo, model.AppGraph{App: "x"}, model.OrchestrateJob{ID: 1, App: "x"}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if _, err := os.Stat(filepath.Join(bin, "agy-ran")); err == nil {
		t.Error("agent mode ran the orchestrator on agy")
	}
}

func TestAgyOrchestratorFailures(t *testing.T) {
	repo := t.TempDir()
	cases := map[string]struct{ script, want string }{
		"status error": {
			`echo '{"event":"result","result":{"status":"ERROR","error":"quota exhausted"}}'`,
			`status "ERROR": quota exhausted`,
		},
		"no structured output": {
			`echo '{"event":"result","result":{"status":"SUCCESS","response":"done"}}'`,
			"no structured_output",
		},
		"non-zero exit": {
			`echo 'error: model sonnet is not recognized' >&2; exit 1`,
			"model sonnet is not recognized",
		},
		"no result event": {
			`echo '{"event":"init"}'`,
			"no result event",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			fake := writeScript(t, filepath.Join(t.TempDir(), "agy"), "cat >/dev/null\n"+c.script+"\n")
			_, err := (&Orchestrator{AgentCmd: AgentCmdAgy, AgyBin: fake}).Run(context.Background(), repo, model.AppGraph{App: "x"}, model.OrchestrateJob{ID: 1, App: "x"})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want it to mention %q", err, c.want)
			}
		})
	}
}

// fakeAgyTmux is a tmux that says the session named taken exists, and records the arguments
// of new-session, NUL-separated, in <dir>/new-session.
func fakeAgyTmux(t *testing.T, dir, taken string) string {
	return writeScript(t, filepath.Join(dir, "tmux"), `dir=$(dirname "$0")
case "$1" in
has-session) [ "$3" = "=`+taken+`" ] ;;
new-session) printf '%s\0' "$@" > "$dir/new-session" ;;
esac
`)
}

func readNUL(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
}

func TestLaunchAgyOwnsTheTmuxSession(t *testing.T) {
	bin := t.TempDir()
	wt := filepath.Join(t.TempDir(), "task-7")
	os.MkdirAll(wt, 0o755)
	agy := writeScript(t, filepath.Join(bin, "agy"), "exit 0\n")
	r := &Runner{AgentCmd: AgentCmdAgy, AgyBin: agy, AgyTaskModel: "gemini-4-neon-low", TmuxBin: fakeAgyTmux(t, bin, "agy-task-7-claudio-task-7")}
	r.init()

	session, err := r.launchTask(context.Background(), wt, "claudio/task-7", 7, model.TaskKindTask, "do the work")
	if err != nil {
		t.Fatalf("launchTask: %v", err)
	}
	if session != "agy-task-7-claudio-task-7-1" {
		t.Errorf("session = %q, want the -1 suffix because the base name is taken", session)
	}
	args := readNUL(t, filepath.Join(bin, "new-session"))
	trust, _ := json.Marshal(map[string][]string{"trustedWorkspaces": {wt}})
	wantHead := []string{
		"new-session", "-d", "-s", session, "-c", wt,
		"zsh", "-c", agyKeepPane, "_agy_launch",
		"env", "CLAUDIO_TASK_ID=7",
		agy, "--no-server", "--dangerously-skip-permissions",
		"--settings", string(trust),
		"--model", "gemini-4-neon-low",
		"-i",
	}
	if len(args) != len(wantHead)+1 || !slices.Equal(args[:len(wantHead)], wantHead) {
		t.Fatalf("tmux args:\n%q\nwant\n%q + prompt", args, wantHead)
	}
	prompt := args[len(args)-1]
	if !strings.HasPrefix(prompt, "do the work") || !strings.Contains(prompt, "complete_task") || !strings.Contains(prompt, "claudio done --summary \"...\" 7") || !strings.Contains(prompt, "Commit your work yourself") || !strings.Contains(prompt, "complete_task tool with a Markdown summary") {
		t.Errorf("agy prompt does not spell out how to finish:\n%s", prompt)
	}
}

func TestLaunchAgyWithoutModelAndMissingBinary(t *testing.T) {
	bin := t.TempDir()
	wt := t.TempDir()
	agy := writeScript(t, filepath.Join(bin, "agy"), "exit 0\n")
	r := &Runner{AgyBin: agy, TmuxBin: fakeAgyTmux(t, bin, "")}
	r.init()
	if _, err := r.launchAgy(context.Background(), wt, "b", 1, model.TaskKindTask, "p"); err != nil {
		t.Fatal(err)
	}
	if args := readNUL(t, filepath.Join(bin, "new-session")); slices.Contains(args, "--model") || slices.Contains(args, "--effort") {
		t.Errorf("--model or --effort passed with no AgyTaskModel/AgyTaskModels: %q", args)
	}

	r.AgyBin = filepath.Join(bin, "no-such-agy")
	if _, err := r.launchAgy(context.Background(), wt, "b", 1, model.TaskKindTask, "p"); err == nil || !strings.Contains(err.Error(), "agy not found") {
		t.Fatalf("missing agy: err = %v", err)
	}
}

func TestAgyConfigForKind(t *testing.T) {
	cfg := AgyTaskModels{
		PlanModel:     "claude-opus-4-6",
		PlanEffort:    "high",
		ExecuteModel:  "claude-sonnet-5-5",
		ExecuteEffort: "medium",

		ExplainerModel:  "gemini-4-neon-high",
		ExplainerEffort: "xhigh",
	}
	cases := []struct {
		name       string
		kind       string
		fallback   string
		cfg        AgyTaskModels
		wantModel  string
		wantEffort string
	}{
		{"plan uses plan overrides", model.TaskKindPlan, "gemini-4-neon-low", cfg, "claude-opus-4-6", "high"},
		{"execute uses execute overrides", model.TaskKindExecute, "gemini-4-neon-low", cfg, "claude-sonnet-5-5", "medium"},
		{"explainer uses explainer overrides", model.TaskKindExplainer, "gemini-4-neon-low", cfg, "gemini-4-neon-high", "xhigh"},
		{"empty explainer model falls back", model.TaskKindExplainer, "gemini-4-neon-low", AgyTaskModels{}, "gemini-4-neon-low", ""},
		{"task uses fallback model only", model.TaskKindTask, "gemini-4-neon-low", cfg, "gemini-4-neon-low", ""},
		{"deploy uses fallback model only", model.TaskKindDeploy, "gemini-4-neon-low", cfg, "gemini-4-neon-low", ""},
		{"unknown kind uses fallback model only", "", "gemini-4-neon-low", cfg, "gemini-4-neon-low", ""},
		{"empty plan model falls back to fallback with effort", model.TaskKindPlan, "gemini-4-neon-low", AgyTaskModels{PlanEffort: "high"}, "gemini-4-neon-low", "high"},
		{"empty execute model falls back to fallback without effort", model.TaskKindExecute, "gemini-4-neon-low", AgyTaskModels{}, "gemini-4-neon-low", ""},
		{"empty everything", model.TaskKindPlan, "", AgyTaskModels{}, "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gotModel, gotEffort := agyConfigForKind(c.kind, c.fallback, c.cfg)
			if gotModel != c.wantModel || gotEffort != c.wantEffort {
				t.Errorf("agyConfigForKind(%q, %q, %+v) = (%q, %q), want (%q, %q)",
					c.kind, c.fallback, c.cfg, gotModel, gotEffort, c.wantModel, c.wantEffort)
			}
		})
	}
}

func TestLaunchAgyModelAndEffortByKind(t *testing.T) {
	cases := []struct {
		name      string
		kind      string
		wantExtra []string
	}{
		{"plan", model.TaskKindPlan, []string{"--model", "claude-opus-4-6", "--effort", "high"}},
		{"execute", model.TaskKindExecute, []string{"--model", "claude-sonnet-5-5", "--effort", "medium"}},
		{"task", model.TaskKindTask, []string{"--model", "gemini-4-neon-low"}},
		{"deploy", model.TaskKindDeploy, []string{"--model", "gemini-4-neon-low"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bin := t.TempDir()
			wt := filepath.Join(t.TempDir(), "task-12")
			if err := os.MkdirAll(wt, 0o755); err != nil {
				t.Fatal(err)
			}
			agy := writeScript(t, filepath.Join(bin, "agy"), "exit 0\n")
			r := &Runner{
				AgentCmd:     AgentCmdAgy,
				AgyBin:       agy,
				AgyTaskModel: "gemini-4-neon-low",
				AgyTaskModels: AgyTaskModels{
					PlanModel:     "claude-opus-4-6",
					PlanEffort:    "high",
					ExecuteModel:  "claude-sonnet-5-5",
					ExecuteEffort: "medium",
				},
				TmuxBin: fakeAgyTmux(t, bin, ""),
			}
			r.init()

			session, err := r.launchTask(context.Background(), wt, "claudio/task-12", 12, c.kind, "do work")
			if err != nil {
				t.Fatalf("launchTask: %v", err)
			}
			args := readNUL(t, filepath.Join(bin, "new-session"))
			trust, _ := json.Marshal(map[string][]string{"trustedWorkspaces": {wt}})
			wantHead := []string{
				"new-session", "-d", "-s", session, "-c", wt,
				"zsh", "-c", agyKeepPane, "_agy_launch",
				"env", "CLAUDIO_TASK_ID=12",
				agy, "--no-server", "--dangerously-skip-permissions",
				"--settings", string(trust),
			}
			wantHead = append(wantHead, c.wantExtra...)
			wantHead = append(wantHead, "-i")
			if len(args) != len(wantHead)+1 || !slices.Equal(args[:len(wantHead)], wantHead) {
				t.Fatalf("tmux args:\n%q\nwant\n%q + prompt", args, wantHead)
			}
		})
	}
}

func TestPickAgent(t *testing.T) {
	bin := t.TempDir()
	picker := func(name, body string) string { return writeScript(t, filepath.Join(bin, name), body) }
	called := filepath.Join(bin, "called")
	cases := []struct {
		name, mode, picker, want string
	}{
		{"agy has headroom", AgentCmdAgent, picker("agy-pick", `[ "$*" = "--auto --unattended --with-agy" ] || exit 9
echo 'Launching as agy (10% 5h, 20% 7d)' >&2; echo agy`), AgentCmdAgy},
		{"a Claude account has headroom", AgentCmdAgent, picker("claude-pick", "echo someone@example.com\n"), AgentCmdClauto},
		{"picker fails", AgentCmdAgent, picker("fail-pick", "exit 1\n"), AgentCmdClauto},
		{"picker missing", AgentCmdAgent, filepath.Join(bin, "missing"), AgentCmdClauto},
		{"clauto never asks", AgentCmdClauto, picker("touch-pick", "touch '"+called+"'; echo agy\n"), AgentCmdClauto},
		{"agy never asks", AgentCmdAgy, picker("touch-pick2", "touch '"+called+"'\n"), AgentCmdAgy},
		{"empty means clauto", "", picker("touch-pick3", "touch '"+called+"'; echo agy\n"), AgentCmdClauto},
	}
	for _, c := range cases {
		r := &Runner{AgentCmd: c.mode, PickerBin: c.picker}
		if got := r.pickAgent(context.Background()); got != c.want {
			t.Errorf("%s: pickAgent = %q, want %q", c.name, got, c.want)
		}
	}
	if _, err := os.Stat(called); err == nil {
		t.Error("the picker ran outside agent mode")
	}
}

func TestAgentModeLaunchesOnClautonWhenClaudeWins(t *testing.T) {
	bin := t.TempDir()
	clauton := writeScript(t, filepath.Join(bin, "clauton"), "echo claude-x-y\n")
	picker := writeScript(t, filepath.Join(bin, "claude-menu"), "echo someone@example.com\n")
	r := &Runner{AgentCmd: AgentCmdAgent, PickerBin: picker, ClautonBin: clauton, TmuxBin: fakeAgyTmux(t, bin, "")}
	r.init()
	session, err := r.launchTask(context.Background(), t.TempDir(), "b", 3, model.TaskKindTask, "p")
	if err != nil || session != "claude-x-y" {
		t.Fatalf("launchTask = %q, %v", session, err)
	}
	if _, err := os.Stat(filepath.Join(bin, "new-session")); err == nil {
		t.Error("the runner started an agy session although the picker chose Claude")
	}
}

func TestMergeAgyConfig(t *testing.T) {
	base := AgyTaskModels{
		PlanModel:     "flag-plan",
		PlanEffort:    "low",
		ExecuteModel:  "flag-exec",
		ExecuteEffort: "medium",

		ExplainerModel:  "flag-explainer",
		ExplainerEffort: "low",
	}
	fb, got := mergeAgyConfig("flag-fallback", base, model.ModelSettings{
		AgyPlanModel:     "db-plan",
		AgyExecuteEffort: "high",
		AgyTaskModel:     "db-fallback",

		AgyExplainerModel:  "db-explainer",
		AgyExplainerEffort: "high",
	})
	if fb != "db-fallback" {
		t.Fatalf("fallback = %q, want db-fallback", fb)
	}
	want := AgyTaskModels{
		PlanModel:     "db-plan",
		PlanEffort:    "low",
		ExecuteModel:  "flag-exec",
		ExecuteEffort: "high",

		ExplainerModel:  "db-explainer",
		ExplainerEffort: "high",
	}
	if got != want {
		t.Fatalf("mergeAgyConfig = %+v, want %+v", got, want)
	}
	fb2, got2 := mergeAgyConfig("flag-fallback", base, model.ModelSettings{})
	if fb2 != "flag-fallback" || got2 != base {
		t.Fatalf("empty overrides changed base: %q %+v", fb2, got2)
	}
}

func TestLaunchAgyUsesDBOverridesAndFallsBackOnError(t *testing.T) {
	st, ts := newTestAPI(t)
	strPtr := func(s string) *string { return &s }
	if _, err := st.SetSettings(model.UpdateModelSettingsRequest{
		AgyPlanModel:  strPtr("db-plan-model"),
		AgyPlanEffort: strPtr("xhigh"),
		AgyTaskModel:  strPtr("db-task-model"),
	}); err != nil {
		t.Fatal(err)
	}

	bin := t.TempDir()
	wt := filepath.Join(t.TempDir(), "task-15")
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	agy := writeScript(t, filepath.Join(bin, "agy"), "exit 0\n")
	r := &Runner{
		Client:       NewClient(ts.URL, ts.Client()),
		AgentCmd:     AgentCmdAgy,
		AgyBin:       agy,
		AgyTaskModel: "flag-task-model",
		AgyTaskModels: AgyTaskModels{
			PlanModel:     "flag-plan-model",
			PlanEffort:    "low",
			ExecuteModel:  "flag-exec-model",
			ExecuteEffort: "medium",
		},
		TmuxBin: fakeAgyTmux(t, bin, ""),
	}
	r.init()

	// Plan uses DB agy_plan_model and agy_plan_effort.
	if _, err := r.launchTask(context.Background(), wt, "claudio/task-15", 15, model.TaskKindPlan, "plan"); err != nil {
		t.Fatalf("launchTask plan: %v", err)
	}
	args := readNUL(t, filepath.Join(bin, "new-session"))
	if !slices.Contains(args, "db-plan-model") || !slices.Contains(args, "xhigh") {
		t.Fatalf("expected DB plan overrides in args: %q", args)
	}

	// Task uses DB agy_task_model.
	if _, err := r.launchTask(context.Background(), wt, "claudio/task-16", 16, model.TaskKindTask, "task"); err != nil {
		t.Fatalf("launchTask task: %v", err)
	}
	args = readNUL(t, filepath.Join(bin, "new-session"))
	if !slices.Contains(args, "db-task-model") || slices.Contains(args, "--effort") {
		t.Fatalf("expected DB agy_task_model and no effort in args: %q", args)
	}

	// Server down -> falls back to runner flags.
	ts.Close()
	if _, err := r.launchTask(context.Background(), wt, "claudio/task-17", 17, model.TaskKindPlan, "plan offline"); err != nil {
		t.Fatalf("launchTask offline: %v", err)
	}
	args = readNUL(t, filepath.Join(bin, "new-session"))
	if !slices.Contains(args, "flag-plan-model") || !slices.Contains(args, "low") {
		t.Fatalf("expected flag fallback in args: %q", args)
	}
}
