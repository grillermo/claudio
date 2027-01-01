// claudio-runner polls claudio-server for orchestrator, task-launch, and auto-merge jobs.
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"claudio/internal/devlog"
	"claudio/internal/runner"
	"claudio/internal/serverurl"
	"claudio/internal/usage"
)

func main() {
	defaultSlots := 0 // the server caps running agents (CLAUDIO_MAX_AGENTS)
	if s := os.Getenv("CLAUDIO_SLOTS"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 {
			defaultSlots = n
		}
	}
	home, _ := os.UserHomeDir()
	host, _ := os.Hostname()

	serverURL := flag.String("url", os.Getenv("CLAUDIO_URL"), "claudio-server base URL (empty = "+serverurl.Default+"); env CLAUDIO_URL")
	slots := flag.Int("slots", defaultSlots, "soft cap on this runner's running tasks, forced ones aside (0 = only the server's CLAUDIO_MAX_AGENTS)")
	appsDir := appsDirFlag(flag.CommandLine, os.Getenv, home)
	machine := flag.String("machine", host, "runner machine name")
	agentCmd := flag.String("agent-cmd", cmp.Or(os.Getenv("CLAUDIO_AGENT_CMD"), runner.AgentCmdAgent),
		"agent to run: agent (each task on Claude or agy by headroom, orchestrator on Claude), agy (everything on agy) or clauto (everything on Claude); explainer tasks always try agy first; env CLAUDIO_AGENT_CMD")
	clautoBin := flag.String("clauto", "clauto", "path to clauto executable")
	clautonBin := flag.String("clauton", "clauton", "path to clauton executable")
	claudeBin := flag.String("claude", "claude", "path to claude, asked for its model aliases and effort levels (`claude --help`) and to probe full model names; empty disables")
	modelsTTL := flag.Duration("models-ttl", 5*time.Minute, "how long the discovered agent model lists are cached before they are fetched and published again")
	planModel := flag.String("plan-model", envDefault("CLAUDIO_PLAN_MODEL", runner.DefaultPlanModel), "Claude --model for plan tasks (empty disables override); env CLAUDIO_PLAN_MODEL")
	planEffort := flag.String("plan-effort", envDefault("CLAUDIO_PLAN_EFFORT", ""), "Claude --effort for plan tasks (low|medium|high|xhigh|max; empty omits --effort); env CLAUDIO_PLAN_EFFORT")
	executeModel := flag.String("execute-model", envDefault("CLAUDIO_EXECUTE_MODEL", runner.DefaultExecuteModel), "Claude --model for execute tasks and tasks that carry out a plan (empty disables override); env CLAUDIO_EXECUTE_MODEL")
	executeEffort := flag.String("execute-effort", envDefault("CLAUDIO_EXECUTE_EFFORT", ""), "Claude --effort for execute tasks and tasks that carry out a plan (low|medium|high|xhigh|max; empty omits --effort); env CLAUDIO_EXECUTE_EFFORT")
	agyBin := flag.String("agy", "agy", "path to the agy binary (the real one, not the zsh wrapper)")
	claudeConfigDirs := flag.String("claude-config-dirs",
		envDefault("CLAUDIO_CLAUDE_CONFIG_DIRS", "~/.claude,~/.local/share/claude-swap/sessions/*"),
		"comma separated Claude Code config dirs (globs allowed, ~ expanded) searched for a merged task's transcript, to record its token usage; empty disables; env CLAUDIO_CLAUDE_CONFIG_DIRS")
	cswapBin := flag.String("cswap", envDefault("CLAUDIO_CSWAP", defaultCswap(runtime.GOOS)), "cswap executable asked for each Claude account's weekly percentage; only one runner may have it (default \"cswap\" on Linux, empty elsewhere; empty or not installed disables); env CLAUDIO_CSWAP")
	weeklyLimitInterval := flag.Duration("weekly-limit-interval", 30*time.Minute, "how often to ask cswap for the weekly Claude percentages")
	agyDir := flag.String("agy-dir", envDefault("CLAUDIO_AGY_DIR", filepath.Join(home, ".gemini", "antigravity-cli")),
		"agy's data dir (conversation_summaries.db and conversations/), opened read-only to collect run statistics; empty skips agy statistics; env CLAUDIO_AGY_DIR")
	agyTaskModel := flag.String("agy-task-model", envDefault("CLAUDIO_AGY_TASK_MODEL", ""), "agy --model for tasks (empty = agy's own default); env CLAUDIO_AGY_TASK_MODEL")
	agyPlanModel := flag.String("agy-plan-model", envDefault("CLAUDIO_AGY_PLAN_MODEL", ""), "agy --model for plan tasks (empty falls back to -agy-task-model); env CLAUDIO_AGY_PLAN_MODEL")
	agyPlanEffort := flag.String("agy-plan-effort", envDefault("CLAUDIO_AGY_PLAN_EFFORT", ""), "agy --effort for plan tasks (none|low|medium|high|xhigh|max; empty omits --effort); env CLAUDIO_AGY_PLAN_EFFORT")
	agyExecuteModel := flag.String("agy-execute-model", envDefault("CLAUDIO_AGY_EXECUTE_MODEL", ""), "agy --model for execute tasks and tasks that carry out a plan (empty falls back to -agy-task-model); env CLAUDIO_AGY_EXECUTE_MODEL")
	agyExecuteEffort := flag.String("agy-execute-effort", envDefault("CLAUDIO_AGY_EXECUTE_EFFORT", ""), "agy --effort for execute tasks and tasks that carry out a plan (none|low|medium|high|xhigh|max; empty omits --effort); env CLAUDIO_AGY_EXECUTE_EFFORT")
	agyExplainerModel := flag.String("agy-explainer-model", envDefault("CLAUDIO_AGY_EXPLAINER_MODEL", ""), "agy --model for explainer tasks, which run on agy whatever -agent-cmd says (empty falls back to -agy-task-model); env CLAUDIO_AGY_EXPLAINER_MODEL")
	agyExplainerEffort := flag.String("agy-explainer-effort", envDefault("CLAUDIO_AGY_EXPLAINER_EFFORT", ""), "agy --effort for explainer tasks (none|low|medium|high|xhigh|max; empty omits --effort); env CLAUDIO_AGY_EXPLAINER_EFFORT")
	pickerBin := flag.String("agent-picker", filepath.Join(home, "c", "claude-menu", "claude-menu"), "claude-menu picker that -agent-cmd agent asks for the agent with the most headroom")
	geminiConfig := flag.String("agy-config", filepath.Join(home, ".gemini", "config"), "agy's global config dir, where the runner installs its orchestrator agent")
	modelName := flag.String("orchestrator-model", "sonnet", "model passed to clauto -p")
	agyModel := flag.String("orchestrator-agy-model", runner.DefaultAgyModel, "model passed to agy -p for the orchestrator (an id from `agy models`)")
	checkTimeout := flag.Duration("check-timeout", 10*time.Minute, "limit for an app's .claudio/check before a merge")
	reapInterval := flag.Duration("reap-interval", 5*time.Minute, "how often to look for stuck task sessions (0 = never)")
	idleTimeout := flag.Duration("idle-timeout", 45*time.Minute, "check on a task after its tmux session is idle this long, and again every time this much passes: one waiting for a long job keeps running with no limit, one that asked in its terminal is told to use the inbox, any other is flagged needs_review (0 = flag it only when the session is gone)")
	idleJudgeModel := flag.String("idle-judge-model", envDefault("CLAUDIO_IDLE_JUDGE_MODEL", runner.DefaultIdleJudgeModel),
		"Claude --model, run through clauto -p, that tells what an idle session is doing (empty = flag every idle session needs_review); env CLAUDIO_IDLE_JUDGE_MODEL")
	devlogAddr := flag.String("devlog-addr", envDefault("CLAUDIO_DEVLOG_ADDR", devlog.DefaultAddr),
		"listen address for the iOS app's DevLog records (LAN only, unauthenticated debugging; empty disables); env CLAUDIO_DEVLOG_ADDR")
	devlogFile := flag.String("devlog-file", cmp.Or(os.Getenv("CLAUDIO_DEVLOG_FILE"), devlog.DefaultFile(home)),
		"JSON-lines file the DevLog records are appended to (rotated to <file>.1 at 32 MiB); env CLAUDIO_DEVLOG_FILE")
	flag.Parse()
	*serverURL = serverurl.Resolve(*serverURL)

	agent, err := runner.ParseAgentCmd(*agentCmd)
	if err != nil {
		log.Fatalf("claudio-runner: -agent-cmd: %v", err)
	}
	if agent != runner.AgentCmdClauto {
		if err := runner.EnsureAgySetup(*geminiConfig); err != nil {
			if agent == runner.AgentCmdAgy {
				log.Fatalf("claudio-runner: agy is not ready: %v", err)
			}
			log.Printf("agy is not ready, so every task but explainers, which check again, runs on Claude: %v", err)
			agent = runner.AgentCmdClauto
		}
	}

	claudeDirs := usage.ParseDirList(*claudeConfigDirs, home)
	models := &runner.ModelCatalog{ClaudeBin: *claudeBin, ClaudeConfigDirs: claudeDirs, TTL: *modelsTTL}
	if _, err := exec.LookPath(*agyBin); err == nil {
		models.AgyBin = *agyBin
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *devlogAddr != "" {
		// A busy port only costs the DevLog receiver, never the runner.
		go func() {
			rcv := &devlog.Receiver{File: *devlogFile}
			if err := rcv.Serve(ctx, *devlogAddr); err != nil {
				log.Printf("devlog: not receiving: %v", err)
			}
		}()
	}

	r := &runner.Runner{
		Client: runner.NewClient(*serverURL, nil),
		Orchestrator: &runner.Orchestrator{
			AgentCmd:  agent,
			ClautoBin: *clautoBin,
			Model:     *modelName,
			AgyBin:    *agyBin,
			AgyModel:  *agyModel,
		},
		AgentCmd:     agent,
		AgyBin:       *agyBin,
		AgyTaskModel: *agyTaskModel,
		AgyTaskModels: runner.AgyTaskModels{
			PlanModel:       *agyPlanModel,
			PlanEffort:      *agyPlanEffort,
			ExecuteModel:    *agyExecuteModel,
			ExecuteEffort:   *agyExecuteEffort,
			ExplainerModel:  *agyExplainerModel,
			ExplainerEffort: *agyExplainerEffort,
		},
		PickerBin:  *pickerBin,
		AppsDir:    *appsDir,
		Machine:    *machine,
		Slots:      *slots,
		ClautonBin: *clautonBin,
		TaskModels: runner.TaskModels{
			Plan:          *planModel,
			PlanEffort:    *planEffort,
			Execute:       *executeModel,
			ExecuteEffort: *executeEffort,
		},
		Models:           models,
		CheckTimeout:     *checkTimeout,
		ReapInterval:     *reapInterval,
		IdleTimeout:      *idleTimeout,
		ClaudeConfigDirs: claudeDirs,
		AgyDir:           *agyDir,
		AgyConfigDir:     *geminiConfig,
	}
	r.WeeklyLimitInterval = *weeklyLimitInterval
	if *cswapBin != "" {
		if _, err := exec.LookPath(*cswapBin); err == nil {
			r.CswapBin = *cswapBin
		} else {
			log.Printf("weekly-limits: off: %v", err)
		}
	}
	if *idleJudgeModel != "" {
		r.IdleJudge = runner.ClaudeIdleJudge(*clautoBin, *idleJudgeModel)
	}
	// Re-exec a rebuilt binary on its own (./activate replaces it), so a deploy of the
	// orchestrator prompt or its checks takes effect even when the runner was busy then.
	exe, exeErr := os.Executable()
	if exeErr == nil {
		if watch, err := runner.WatchBinary(exe, 10*time.Second); err == nil {
			r.BinaryReplaced = watch
		} else {
			log.Printf("not watching %s for upgrades: %v", exe, err)
		}
	}
	log.Printf("claudio-runner starting: machine=%s agent=%s slots=%d apps=%s server=%s check-timeout=%s reap-interval=%s idle-timeout=%s idle-judge-model=%s claude-config-dirs=%v",
		*machine, agent, *slots, *appsDir, *serverURL, *checkTimeout, *reapInterval, *idleTimeout, *idleJudgeModel, r.ClaudeConfigDirs)
	err = r.Run(ctx)
	if errors.Is(err, runner.ErrBinaryReplaced) {
		stop()
		log.Printf("claudio-runner: %v; re-executing %s", err, exe)
		err = syscall.Exec(exe, os.Args, os.Environ())
		log.Fatalf("claudio-runner: re-exec %s: %v", exe, err)
	}
	if err != nil && ctx.Err() == nil {
		log.Fatalf("claudio-runner exited: %v", err)
	}
}

// defaultCswap is the -cswap default. Weekly limits are measured on one machine, the Linux PC
// that runs the tasks: two runners polling would erase each other's weights.
func defaultCswap(goos string) string {
	if goos == "linux" {
		return "cswap"
	}
	return ""
}

// envDefault returns the value of key when set in the environment (even if empty),
// or def when unset.
func envDefault(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return def
}

// appsDirFlag defines -apps-dir and its old name -projects-dir on fs, both setting the
// returned value. The default is $CLAUDIO_APPS_DIR, then its old name, then <home>/c.
func appsDirFlag(fs *flag.FlagSet, getenv func(string) string, home string) *string {
	def := cmp.Or(getenv("CLAUDIO_APPS_DIR"), getenv("CLAUDIO_PROJECTS_DIR"), filepath.Join(home, "c"))
	dir := fs.String("apps-dir", def, "directory containing <app> repos")
	fs.StringVar(dir, "projects-dir", def, "deprecated: old name of -apps-dir")
	return dir
}
