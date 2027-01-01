package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

func TestTaskOwnModelWinsOverSettingsAndStaysOffAgy(t *testing.T) {
	for _, tc := range []struct {
		name      string
		agentCmd  string
		pickerOut string
		taskKind  string
	}{
		{"agent mode picker chooses agy", AgentCmdAgent, "agy", model.TaskKindTask},
		{"agy-only runner", AgentCmdAgy, "", model.TaskKindPlan},
		{"clauto mode with plan settings", AgentCmdClauto, "", model.TaskKindPlan},
		{"explainer kind with explicit model", AgentCmdAgent, "agy", model.TaskKindExplainer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			argsFile := filepath.Join(bin, "clauton-args")
			clauton := writeScript(t, filepath.Join(bin, "clauton"),
				"printf '%s\\0' \"$@\" > "+argsFile+"\necho claude-task-9\n")
			agyMarker := filepath.Join(bin, "agy-ran")
			agy := writeScript(t, filepath.Join(bin, "agy"), "touch "+agyMarker+"\n")
			var picker string
			if tc.pickerOut != "" {
				picker = writeScript(t, filepath.Join(bin, "claude-menu"), "echo "+tc.pickerOut+"\n")
			}

			r := &Runner{
				AgentCmd:   tc.agentCmd,
				ClautonBin: clauton,
				AgyBin:     agy,
				PickerBin:  picker,
				TmuxBin:    fakeAgyTmux(t, bin, "none"),
				TaskModels: TaskModels{Plan: "opus", PlanEffort: "high", Execute: "opus", ExecuteEffort: "max"},
			}
			r.init()

			got, err := r.launchTaskWithOverrides(context.Background(), t.TempDir(), "claudio/task-9", 9, tc.taskKind, "sonnet", "low", "do it")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(agyMarker); err == nil {
				t.Fatalf("agy was invoked for a task with explicit model")
			}
			// The fake tmux never runs the command it is given, so also check it saw no session.
			if _, err := os.Stat(filepath.Join(bin, "new-session")); err == nil {
				t.Fatalf("an agy tmux session was started for a task with explicit model")
			}
			if got.Agent != model.AgentClaude || got.Model != "sonnet" || got.Effort != "low" {
				t.Fatalf("launched = %+v, want claude/sonnet/low", got)
			}
			args := strings.Split(strings.TrimSuffix(string(mustReadFile(t, argsFile)), "\x00"), "\x00")
			if !hasFlagPair(args, "--model", "sonnet") || !hasFlagPair(args, "--effort", "low") {
				t.Fatalf("clauton args = %q, want --model sonnet --effort low", args)
			}
		})
	}
}

func TestTaskOwnModelWithoutEffortFallsBackToKindEffort(t *testing.T) {
	bin := t.TempDir()
	clauton := writeScript(t, filepath.Join(bin, "clauton"), "echo claude-task-10\n")
	r := &Runner{
		AgentCmd:   AgentCmdAgy,
		ClautonBin: clauton,
		TmuxBin:    fakeAgyTmux(t, bin, "none"),
		TaskModels: TaskModels{Plan: "opus", PlanEffort: "high"},
	}
	r.init()
	got, err := r.launchTaskWithOverrides(context.Background(), t.TempDir(), "claudio/task-10", 10, model.TaskKindPlan, "sonnet", "", "plan it")
	if err != nil {
		t.Fatal(err)
	}
	if got.Agent != model.AgentClaude || got.Model != "sonnet" || got.Effort != "high" {
		t.Fatalf("launched = %+v, want claude/sonnet/high", got)
	}
}

func TestTaskOwnEffortWithoutModelStillAllowsAgy(t *testing.T) {
	bin := t.TempDir()
	wt := filepath.Join(t.TempDir(), "task-11")
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	agy := writeScript(t, filepath.Join(bin, "agy"), "exit 0\n")
	r := &Runner{
		AgentCmd:      AgentCmdAgy,
		AgyBin:        agy,
		AgyTaskModel:  "gemini-4-neon-low",
		AgyTaskModels: AgyTaskModels{PlanModel: "gemini-4-neon", PlanEffort: "low"},
		TmuxBin:       fakeAgyTmux(t, bin, "none"),
	}
	r.init()
	got, err := r.launchTaskWithOverrides(context.Background(), wt, "claudio/task-11", 11, model.TaskKindPlan, "", "xhigh", "plan it")
	if err != nil {
		t.Fatal(err)
	}
	if got.Agent != model.AgentAgy || got.Model != "gemini-4-neon" || got.Effort != "xhigh" {
		t.Fatalf("launched = %+v, want agy/gemini-4-neon/xhigh", got)
	}
}

// An explainer goes to agy past the picker, and falls back to Claude; both keep the task's effort.
func TestTaskOwnEffortAppliesToExplainer(t *testing.T) {
	for _, tc := range []struct {
		name  string
		agy   bool
		agent string
	}{
		{"on agy", true, model.AgentAgy},
		{"Claude fallback", false, model.AgentClaude},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			agy := filepath.Join(bin, "agy")
			if tc.agy {
				writeScript(t, agy, "exit 0\n")
			}
			r := &Runner{
				AgentCmd:     AgentCmdClauto,
				AgyBin:       agy,
				ClautonBin:   writeScript(t, filepath.Join(bin, "clauton"), "echo claude-task-12\n"),
				TmuxBin:      fakeAgyTmux(t, bin, "none"),
				AgyStartWait: time.Millisecond,
			}
			r.init()
			got, err := r.launchTaskWithOverrides(context.Background(), t.TempDir(), "claudio/task-12", 12, model.TaskKindExplainer, "", "xhigh", "explain it")
			if err != nil {
				t.Fatal(err)
			}
			if got.Agent != tc.agent || got.Effort != "xhigh" {
				t.Fatalf("launched = %+v, want %s with effort xhigh", got, tc.agent)
			}
		})
	}
}

func mustReadFile(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func hasFlagPair(args []string, flag, val string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == val {
			return true
		}
	}
	return false
}

// handleRun launches, and claims, with the task's own model and effort, not the settings' ones.
func TestHandleRunPassesTheTaskModelToTheLaunch(t *testing.T) {
	bin, repo := t.TempDir(), initTestRepo(t)
	srv := newStubServer(t, nil, nil)
	r := &Runner{
		Client:   NewClient(srv.URL, srv.Client()),
		Machine:  "pc",
		AppsDir:  filepath.Dir(repo),
		AgentCmd: AgentCmdClauto,
		ClautonBin: writeScript(t, filepath.Join(bin, "clauton"), `printf '%s\0' "$@" > "$(dirname "$0")/args"
echo claude-task-13
`),
		TmuxBin:    fakeAgyTmux(t, bin, "none"),
		TaskModels: TaskModels{Execute: "opus", ExecuteEffort: "max"},
	}
	r.init()
	task := model.Task{ID: 13, App: filepath.Base(repo), Kind: model.TaskKindExecute, Prompt: "do it", Model: "sonnet", Effort: "low"}
	if err := r.handleRun(context.Background(), task, nil, nil); err != nil {
		t.Fatal(err)
	}
	args := readNUL(t, filepath.Join(bin, "args"))
	if !hasFlagPair(args, "--model", "sonnet") || !hasFlagPair(args, "--effort", "low") {
		t.Fatalf("clauton args = %q, want --model sonnet --effort low", args)
	}
	reqs := srv.requests()
	claim := reqs[len(reqs)-1]
	if claim.Path != "/api/tasks/13/transitions/claim" || claim.Body.Model != "sonnet" || claim.Body.Effort != "low" {
		t.Fatalf("claim = %+v, want model sonnet, effort low", claim)
	}
}
