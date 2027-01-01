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
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"claudio/internal/apppicker"
	"claudio/internal/model"
)

// Default Claude model overrides by task kind (for clauton).
const (
	DefaultPlanModel    = "opus"
	DefaultExecuteModel = "sonnet"
)

// TaskModels configures per-task-kind Claude model and effort overrides for clauton.
// An empty field disables the override for that kind (falling back to clauton's default).
// clauton forwards unknown flags directly to claude, which supports --effort <level>
// (low, medium, high, xhigh, max) per `claude --help`.
type TaskModels struct {
	Plan          string
	PlanEffort    string
	Execute       string
	ExecuteEffort string
}

// mergeTaskModels applies non-empty DB overrides on top of the runner's flag/env defaults.
func mergeTaskModels(base TaskModels, overrides model.ModelSettings) TaskModels {
	return TaskModels{
		Plan:          cmp.Or(overrides.PlanModel, base.Plan),
		PlanEffort:    cmp.Or(overrides.PlanEffort, base.PlanEffort),
		Execute:       cmp.Or(overrides.ExecuteModel, base.Execute),
		ExecuteEffort: cmp.Or(overrides.ExecuteEffort, base.ExecuteEffort),
	}
}

// claudeConfigForKind returns the Claude --model and --effort values to pass to clauton
// for a task of the given kind, or "" to omit each flag.
func claudeConfigForKind(kind string, cfg TaskModels) (mdl, effort string) {
	switch kind {
	case model.TaskKindPlan:
		return cfg.Plan, cfg.PlanEffort
	case model.TaskKindExecute:
		return cfg.Execute, cfg.ExecuteEffort
	default:
		return "", ""
	}
}

// modelForKind returns the Claude model to pass to clauton for a task of the given kind,
// or "" to use clauton's default.
func modelForKind(kind string, cfg TaskModels) string {
	mdl, _ := claudeConfigForKind(kind, cfg)
	return mdl
}

// Runner polls claudio-server and executes orchestrate, run, and merge jobs.
type Runner struct {
	Client       *Client
	Orchestrator *Orchestrator
	AppsDir      string // e.g. ~/c
	Machine      string
	Slots        int // soft cap on this runner's tasks; <= 0 leaves the cap to the server (CLAUDIO_MAX_AGENTS)
	// AgentCmd picks the agent each task runs on: AgentCmdAgent (per task, by headroom),
	// AgentCmdAgy or AgentCmdClauto. Empty means AgentCmdClauto.
	AgentCmd   string
	ClautonBin string
	TaskModels TaskModels // per-kind Claude --model overrides for clauton (empty disables)
	// Models discovers the models each agent offers, publishes them to the server, and vets
	// configured models before a launch. nil skips all of that.
	Models        *ModelCatalog
	AgyBin        string        // agy binary for agy tasks; "agy" when empty
	AgyTaskModel  string        // agy --model for tasks; agy's own default when empty
	AgyTaskModels AgyTaskModels // per-kind agy --model and --effort overrides (empty falls back to AgyTaskModel / omits --effort)
	PickerBin     string        // claude-menu, asked "--auto --unattended --with-agy" in agent mode
	TmuxBin       string
	GhBin         string // GitHub CLI, for the private repo of a New App task; "gh" when empty
	PollTimeoutS  int
	CheckTimeout  time.Duration // limit for an app's .claudio/check; <= 0 means defaultCheckTimeout
	ReapInterval  time.Duration // how often Run looks for stuck sessions; <= 0 never does
	// ClaimRetry are the waits between attempts to claim a launched task while the server cannot
	// be reached; nil means defaultClaimRetry.
	ClaimRetry  []time.Duration
	IdleTimeout time.Duration // idle time after which a session is checked; <= 0 only flags gone sessions
	// IdleJudge tells an idle session that waits for a long job, or asks something in its
	// terminal, from a stuck one; nil calls every idle session stuck. JudgeTimeout limits one
	// answer (<= 0 means 90 s). NudgePause is the wait between typing into a session and
	// reading what came of it (<= 0 means 1 s).
	IdleJudge    IdleJudge
	JudgeTimeout time.Duration
	NudgePause   time.Duration
	// ClaudeConfigDirs are the Claude Code config dirs (glob patterns allowed) searched for a
	// merged task's transcript; empty disables usage collection. UsageWait is how long a merge
	// waits for the session's closing cost-state (0 = 10 s, negative = do not wait).
	ClaudeConfigDirs []string
	UsageWait        time.Duration
	// AgyDir is agy's data dir (~/.gemini/antigravity-cli), opened read-only by the statistics
	// sweep; empty skips agy statistics.
	AgyDir string
	// AgyConfigDir is agy's global config dir (~/.gemini/config), checked by EnsureAgySetup before
	// each explainer launch; empty skips the check.
	AgyConfigDir string
	// AgyStartWait is how long an explainer launch watches agy's pane for a failed start before
	// the task is claimed (0 = 20 s, negative = look once).
	AgyStartWait time.Duration
	// StatsInterval is how often statsLoop sweeps for tasks without statistics; <= 0 means 10
	// minutes. The loop runs only when AgyDir or ClaudeConfigDirs is set.
	StatsInterval time.Duration
	// ModelInterval is how often modelLoop checks which model each running task's session is
	// using; <= 0 means 30 seconds. The loop runs only when AgyDir or ClaudeConfigDirs is set.
	ModelInterval time.Duration
	// BinaryReplaced reports that a new runner build is installed (see WatchBinary). Run then
	// returns ErrBinaryReplaced between steps, once no orchestrator pass is in flight, so the
	// caller can re-exec it; task sessions live in tmux and Reconcile restores them. nil never does.
	BinaryReplaced func() bool

	// CswapBin is the cswap executable asked for each Claude account's weekly percentage; empty
	// disables. WeeklyLimitInterval is how often; <= 0 means 30 minutes.
	CswapBin            string
	WeeklyLimitInterval time.Duration
	// WeeklyLimitNow overrides time.Now for the weekly limit readings, in tests.
	WeeklyLimitNow func() time.Time

	// Only PollWeeklyLimits touches these: each account's last reading the server has (keys
	// lowercased), and whether the server has been asked for them.
	weeklyLimitLastRead map[string]time.Time
	weeklyLimitSeeded   bool
	cswapTimeout        time.Duration // <= 0 means 30 s; shortened in tests

	mu     sync.Mutex
	active map[int64]string // taskID -> tmux_session, of the tasks that take a slot (see occupy)
	orch   sync.WaitGroup   // the orchestrator pass running in the background, if any
	orchN  atomic.Int32     // how many orchestrator passes are in flight

	// polled is set once a poll was answered. Until then each poll says the runner has just
	// started, so the server queues again a pass that died with the last process. Step only.
	polled bool

	idle map[int64]idleCheck // taskID -> the reaper's last look at its idle session

	modelErrs map[int64]string // taskID -> last live-model error logged; modelLoop only
}

func (r *Runner) init() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active == nil {
		r.active = map[int64]string{}
	}
	if r.PollTimeoutS <= 0 {
		r.PollTimeoutS = 30
	}
	if r.ClautonBin == "" {
		r.ClautonBin = "clauton"
	}
	if r.AgyBin == "" {
		r.AgyBin = "agy"
	}
	if r.TmuxBin == "" {
		r.TmuxBin = "tmux"
	}
	if r.Orchestrator == nil {
		r.Orchestrator = &Orchestrator{}
	}
	if r.Orchestrator.Review == nil && r.Client != nil {
		r.Orchestrator.Review = r.Client.Review
	}
	if r.Orchestrator.Task == nil && r.Client != nil {
		r.Orchestrator.Task = r.Client.Task
	}
	if r.Orchestrator.SaveImages == nil && r.Client != nil {
		r.Orchestrator.SaveImages = r.Client.saveImages
	}
	if r.Orchestrator.SavePassRuns == nil && r.Client != nil {
		r.Orchestrator.SavePassRuns = r.savePassRuns
	}
	if r.Orchestrator.ClaudeConfigDirs == nil {
		r.Orchestrator.ClaudeConfigDirs = r.ClaudeConfigDirs
	}
	if r.Orchestrator.AgyDir == "" {
		r.Orchestrator.AgyDir = r.AgyDir
	}
	if r.Orchestrator.Apps == nil && r.AppsDir != "" {
		r.Orchestrator.Apps = (&apppicker.Picker{Root: r.AppsDir}).Folders
	}
}

// occupy records that t runs in session. A task the user forced takes no slot: it neither counts
// against Slots here nor against the server's cap.
func (r *Runner) occupy(t model.Task, session string) {
	if t.Forced {
		return
	}
	r.mu.Lock()
	r.active[t.ID] = session
	r.mu.Unlock()
}

// ActiveSlots returns the current number of occupied execution slots, forced tasks not counted.
func (r *Runner) ActiveSlots() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.active)
}

// Reconcile checks tmux for all running tasks owned by this runner machine.
// Live sessions are restored into the slot map; missing sessions are flagged needs_review.
func (r *Runner) Reconcile(ctx context.Context) error {
	r.init()
	tasks, err := r.Client.ListRunningTasks(ctx, r.Machine)
	if err != nil {
		return err
	}
	for _, t := range tasks {
		if t.TmuxSession != "" && r.tmuxHasSession(ctx, t.TmuxSession) {
			r.occupy(t, t.TmuxSession)
			continue
		}
		log.Printf("reconcile: task #%d (%s) tmux session %q missing -> needs_review", t.ID, t.Title, t.TmuxSession)
		if _, err := r.fireOrMoved(ctx, t.ID, triggerSessionLost, model.TransitionRequest{
			Actor: actorRunner,
			Error: fmt.Sprintf("tmux session %q not found on runner startup", t.TmuxSession),
		}); err != nil {
			log.Printf("reconcile: task #%d: %v", t.ID, err)
		}
	}
	return nil
}

// Run loops until ctx is cancelled.
func (r *Runner) Run(ctx context.Context) error {
	r.init()
	if err := r.Reconcile(ctx); err != nil {
		log.Printf("reconcile warning: %v", err)
	}
	if r.ReapInterval > 0 {
		go r.reapLoop(ctx)
	}
	if r.Models != nil {
		go r.modelsLoop(ctx)
	}
	if r.statsEnabled() {
		go r.statsLoop(ctx)
		go r.modelLoop(ctx)
	}
	defer r.startWeeklyLimits(ctx)()
	defer r.WaitOrchestrator()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if r.BinaryReplaced != nil && r.orchN.Load() == 0 && r.BinaryReplaced() {
			return ErrBinaryReplaced
		}
		if err := r.Step(ctx); err != nil {
			log.Printf("runner step error: %v", err)
			select {
			case <-time.After(3 * time.Second):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
}

// Step fetches one work item from /api/runner/next and handles it. An orchestrate job runs in
// the background, so merges and launches keep flowing during a pass; the server hands out
// one job at a time. The user's edits of the job's review are written first, in this call.
func (r *Runner) Step(ctx context.Context) error {
	r.init()
	// At its own cap the runner still gets merges, orchestrate jobs and forced tasks.
	canRun := r.Slots <= 0 || r.ActiveSlots() < r.Slots
	work, err := r.Client.NextWork(ctx, r.Machine, canRun, !r.polled, r.PollTimeoutS)
	if err != nil {
		return err
	}
	r.polled = true
	switch work.Kind {
	case "none", "":
		return nil
	case "kill":
		if work.Kill != nil {
			log.Printf("task #%d cancelled or deleted: killing tmux session %q", work.Kill.TaskID, work.Kill.TmuxSession)
			r.tmuxKillSession(ctx, work.Kill.TmuxSession)
			r.freeSlot(work.Kill.TaskID)
		}
	case "merge":
		if work.Task != nil {
			return r.handleMerge(ctx, *work.Task)
		}
	case "orchestrate":
		if work.OrchestrateJob != nil {
			job := *work.OrchestrateJob
			// Here and not in the background, so that no merge or launch uses the checkout meanwhile.
			docPath, err := r.writeReviewEdits(ctx, job)
			if err != nil {
				log.Printf("orchestrate job #%d (%s): %v", job.ID, job.App, err)
				return r.Client.PostSuggestions(ctx, job.App, model.SuggestionsRequest{JobID: job.ID, Error: err.Error()})
			}
			if job.DocumentKind == model.DocumentKindEdits { // that was all of it
				return r.Client.PostSuggestions(ctx, job.App, model.SuggestionsRequest{JobID: job.ID})
			}
			job.DocumentPath = docPath
			r.orch.Add(1)
			r.orchN.Add(1)
			go func() {
				defer r.orch.Done()
				defer r.orchN.Add(-1)
				if err := r.handleOrchestrate(ctx, job); err != nil {
					log.Printf("orchestrate job #%d (%s): %v", job.ID, job.App, err)
				}
			}()
		}
	case "run":
		if work.Task != nil {
			return r.handleRun(ctx, *work.Task, work.UpstreamTasks, work.UpstreamQs)
		}
	}
	return nil
}

// WaitOrchestrator waits for the background orchestrator pass, if one is running.
func (r *Runner) WaitOrchestrator() { r.orch.Wait() }

// orchestrateTimeout bounds one orchestrator pass, including time spent waiting on a human
// answer to ask_question. It is shorter than the server's lease (api.DefaultOrchestrateLease),
// so a hung or unanswered pass is reported failed before its job is handed to another runner.
const orchestrateTimeout = 60 * time.Minute

// handleOrchestrate runs one pass and posts its result. If it can't post (the server is
// down, or the runner is stopping), the server queues the job again when this runner next
// starts, or when the lease runs out.
func (r *Runner) handleOrchestrate(ctx context.Context, job model.OrchestrateJob) error {
	graph, err := r.Client.AppGraph(ctx, job.App)
	if err != nil {
		// Fail the job so it doesn't hold the one orchestrator slot until its lease runs out.
		// If the server itself is down this post fails too, and the lease is the fallback.
		postErr := r.Client.PostSuggestions(ctx, job.App, model.SuggestionsRequest{
			JobID: job.ID,
			Error: "read the app graph: " + err.Error(),
		})
		return errors.Join(err, postErr)
	}
	repoDir := filepath.Join(r.AppsDir, job.App)
	if apppicker.IsNewApp(job.App) {
		// New App has no folder yet: the orchestrator places its tasks from an empty one.
		tmp, err := os.MkdirTemp("", "claudio-new-app-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		repoDir = tmp
	}
	octx, cancel := context.WithTimeout(ctx, orchestrateTimeout)
	defer cancel()
	suggestions, err := r.Orchestrator.Run(octx, repoDir, graph, job)
	if err != nil {
		log.Printf("orchestrate %s failed: %v", job.App, err)
		return r.Client.PostSuggestions(ctx, job.App, model.SuggestionsRequest{
			JobID: job.ID,
			Error: err.Error(),
		})
	}
	return r.Client.PostSuggestions(ctx, job.App, suggestions)
}

func (r *Runner) handleRun(ctx context.Context, task model.Task, upTasks []model.Task, upQs []model.Question) error {
	if apppicker.IsNewApp(task.App) {
		// Not a folder yet: create ~/c/<name> and its private GitHub repo, move the task
		// there, then run it like any other.
		name, err := r.setUpNewApp(ctx, task)
		if err != nil {
			return r.failLaunch(ctx, task.ID, err)
		}
		task.App = name
	}
	repoDir := filepath.Join(r.AppsDir, task.App)
	wtPath, branch, err := PrepareWorktree(ctx, repoDir, task.ID)
	if err != nil {
		return r.failLaunch(ctx, task.ID, err)
	}
	prompt := ComposeTaskPrompt(task, r.attachTaskImages(ctx, wtPath, task), upTasks, upQs)
	if task.Kind == model.TaskKindExplainer {
		prompt = r.composeExplainer(ctx, task.ID, prompt)
	}
	l, err := r.launchTaskWithOverrides(ctx, wtPath, branch, task.ID, modelKind(task), task.Model, task.Effort, prompt)
	if err != nil {
		return r.failLaunch(ctx, task.ID, err)
	}
	return r.claimLaunched(ctx, task, l, wtPath, branch)
}

// defaultClaimRetry spaces the attempts to claim a task whose agent already runs.
var defaultClaimRetry = []time.Duration{time.Second, 3 * time.Second, 10 * time.Second}

// claimTimeout bounds each request and kill made for a claim.
const claimTimeout = 10 * time.Second

// detached is ctx for one step of a claim: a runner that is shutting down must still learn
// whether its claim landed, and still stop an agent that was refused.
func detached(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), claimTimeout)
}

// claimLaunched claims the task for the agent just started. The claim names the revision the
// prompt came from, so a task edited, held, deleted or taken since is refused, and the session
// is killed: an edited task is handed out again with its new prompt. When the server cannot be
// reached the claim is repeated: its reply may be all that was lost, so a refusal then counts as
// claimed if the task already has this session. An agent whose claim never got through is killed
// too, so none works on a task the server may hand out again. Cancelling ctx only cuts the waits
// between attempts short.
func (r *Runner) claimLaunched(ctx context.Context, task model.Task, l launched, wtPath, branch string) error {
	req := model.TransitionRequest{
		Actor:            actorRunner,
		RunnerMachine:    r.Machine,
		WorktreePath:     wtPath,
		Branch:           branch,
		TmuxSession:      l.Session,
		Agent:            l.Agent,
		Model:            l.Model,
		Effort:           l.Effort,
		ExpectedRevision: task.Revision,
	}
	waits := r.ClaimRetry
	if waits == nil {
		waits = defaultClaimRetry
	}
	stop := func() {
		kctx, cancel := detached(ctx)
		defer cancel()
		r.tmuxKillSession(kctx, l.Session)
	}
	for attempt := 0; ; attempt++ {
		actx, cancel := detached(ctx)
		claimed, err := r.Client.Fire(actx, task.ID, triggerClaim, req)
		cancel()
		// Only a repeated claim can be refused because of an earlier one of ours.
		var conflict *ConflictError
		if attempt > 0 && errors.As(err, &conflict) {
			t, lerr := r.taskOfConflict(ctx, task.ID, conflict)
			switch {
			case lerr != nil:
				err = lerr // ErrNotFound: deleted. Anything else: unreachable, try again.
			case r.claimedBy(t, l.Session):
				claimed, err = t, nil
			}
		}
		switch {
		case err == nil:
			// A task that has moved on since (completing, say) keeps its agent but needs no slot.
			// An older server may answer a claim without the task's status.
			if claimed.Status == model.TaskStatusRunning || claimed.Status == "" {
				claimed.ID = task.ID
				r.occupy(claimed, l.Session)
			}
			return nil
		case errors.Is(err, ErrConflict), errors.Is(err, ErrNotFound):
			log.Printf("task #%d: claim refused, stopping its agent: %v", task.ID, err)
			stop()
			return nil
		case attempt >= len(waits):
			stop()
			return fmt.Errorf("claim task #%d: %w", task.ID, err)
		}
		select {
		case <-time.After(waits[attempt]):
		case <-ctx.Done():
			waits = waits[:attempt+1] // one last try, then give up
		}
	}
}

// taskOfConflict is the task a refused claim was about: the one in the reply, or, from a server
// that sends none, the one it has now.
func (r *Runner) taskOfConflict(ctx context.Context, id int64, c *ConflictError) (model.Task, error) {
	if c.Task != nil {
		return *c.Task, nil
	}
	lctx, cancel := detached(ctx)
	defer cancel()
	return r.Client.Task(lctx, id)
}

// claimedBy reports whether t was claimed for this runner's session, whatever it has done since.
// A task that is still waiting to start was not, even if an earlier attempt left those fields.
func (r *Runner) claimedBy(t model.Task, session string) bool {
	switch t.Status {
	case model.TaskStatusDraft, model.TaskStatusQueued, model.TaskStatusOnHold:
		return false
	}
	return t.RunnerMachine == r.Machine && t.TmuxSession == session
}

// failLaunch tells the server the task never started (queued -> needs_review) and returns cause.
// A 409 means the task was cancelled or taken meanwhile; that is logged, and cause is still returned.
func (r *Runner) failLaunch(ctx context.Context, id int64, cause error) error {
	_, ferr := r.fireOrMoved(ctx, id, triggerLaunchFailed, model.TransitionRequest{Actor: actorRunner, Error: cause.Error()})
	if ferr != nil {
		log.Printf("task #%d: could not report the launch failure: %v", id, ferr)
	}
	return cause
}

func (r *Runner) handleMerge(ctx context.Context, task model.Task) error {
	defer r.freeSlot(task.ID)
	repoDir := filepath.Join(r.AppsDir, task.App)
	commits, cerr := BranchCommits(ctx, repoDir, task.Branch)
	if cerr != nil {
		log.Printf("task #%d: could not list branch commits: %v", task.ID, cerr)
	}
	if err := MergeAndCleanup(ctx, repoDir, task.WorktreePath, task.Branch, r.CheckTimeout); err != nil {
		_, ferr := r.fireOrMoved(ctx, task.ID, triggerMergeFailed, model.TransitionRequest{Actor: actorRunner, Error: err.Error()})
		return ferr
	}
	if task.TmuxSession != "" {
		r.tmuxKillSession(ctx, task.TmuxSession)
	}
	r.postRunsForMerge(ctx, task)
	_, ferr := r.fireOrMoved(ctx, task.ID, triggerMerged, model.TransitionRequest{Actor: actorRunner, Commits: commits})
	return ferr
}

func (r *Runner) freeSlot(taskID int64) {
	r.mu.Lock()
	delete(r.active, taskID)
	r.mu.Unlock()
}

// maxInlinePrompt is the largest prompt passed to the agent as an argument. clauton (and the
// agy launch) hands it to tmux new-session, which refuses commands over about 16 KB ("command too long"),
// so longer prompts (a task with many upstream summaries) go through a file instead.
const maxInlinePrompt = 8 * 1024

// promptFileName is the file, inside the worktree's own git dir, that holds a prompt too
// long to pass inline. Living under .git keeps the worktree clean for the merge, and it
// is removed with the worktree.
const promptFileName = "claudio-task-prompt.md"

// launchPrompt returns the prompt to pass to the agent: the prompt itself when it is short,
// or a short pointer to a file holding it.
func launchPrompt(ctx context.Context, worktreePath string, taskID int64, prompt string) (string, error) {
	if len(prompt) <= maxInlinePrompt {
		return prompt, nil
	}
	path, err := gitDirPath(ctx, worktreePath, promptFileName)
	if err != nil {
		return "", fmt.Errorf("locate prompt file: %w", err)
	}
	if err := os.WriteFile(path, []byte(prompt), 0o600); err != nil {
		return "", fmt.Errorf("write prompt file: %w", err)
	}
	return fmt.Sprintf("You are Claudio task #%d. Your full task prompt is too long to pass inline, so it is in %s. Read that whole file first and follow it exactly: it is your task, including its upstream context and how to finish (complete_task).", taskID, path), nil
}

// launched is what a launch decided: the tmux session and what the agent was asked to run.
// Model and Effort are what was passed on the command line after vetting and fallback;
// "" means the agent's own default. They go to the server in the claim (run statistics).
type launched struct {
	Session string
	Agent   string // model.AgentClaude or model.AgentAgy
	Model   string
	Effort  string
}

// launchTask starts the task's agent in its own tmux session and returns the session name.
func (r *Runner) launchTask(ctx context.Context, worktreePath, branch string, taskID int64, taskKind, prompt string) (string, error) {
	l, err := r.launchTaskInfo(ctx, worktreePath, branch, taskID, taskKind, prompt)
	return l.Session, err
}

// launchTaskInfo is launchTask plus the agent, model and effort the task was launched with.
// taskKind picks the model and effort, and sends an explainer to agy past the picker; handleRun
// passes modelKind(task).
func (r *Runner) launchTaskInfo(ctx context.Context, worktreePath, branch string, taskID int64, taskKind, prompt string) (launched, error) {
	return r.launchTaskWithOverrides(ctx, worktreePath, branch, taskID, taskKind, "", "", prompt)
}

// launchTaskWithOverrides is launchTaskInfo with the task's own model and effort, each "" when
// the task has none; they win over Settings and flags. A task with its own model always runs on
// Claude (never agy), whatever AgentCmd, the picker or its kind say.
func (r *Runner) launchTaskWithOverrides(ctx context.Context, worktreePath, branch string, taskID int64, taskKind, taskModel, taskEffort, prompt string) (launched, error) {
	var overrides model.ModelSettings
	if r.Client != nil {
		s, err := r.Client.ModelSettings(ctx)
		if err != nil {
			log.Printf("task #%d: fetch model settings failed (falling back to runner flags): %v", taskID, err)
		} else {
			overrides = s
		}
	}
	taskModel = strings.TrimSpace(taskModel)
	taskEffort = strings.TrimSpace(taskEffort)
	if taskModel != "" {
		log.Printf("task #%d: launching on %s (task model %q)", taskID, AgentCmdClauto, taskModel)
		return r.launchClautonWithOverrides(ctx, worktreePath, taskID, taskKind, taskModel, taskEffort, prompt, overrides)
	}
	if taskKind == model.TaskKindExplainer {
		return r.launchExplainer(ctx, worktreePath, branch, taskID, taskEffort, prompt, overrides)
	}
	agent := r.pickAgent(ctx)
	log.Printf("task #%d: launching on %s", taskID, agent)
	if agent == AgentCmdAgy {
		return r.launchAgyWithOverrides(ctx, worktreePath, branch, taskID, taskKind, taskEffort, prompt, overrides)
	}
	return r.launchClautonWithOverrides(ctx, worktreePath, taskID, taskKind, "", taskEffort, prompt, overrides)
}

func (r *Runner) launchClauton(ctx context.Context, worktreePath string, taskID int64, taskKind, prompt string) (string, error) {
	l, err := r.launchClautonWithSettings(ctx, worktreePath, taskID, taskKind, prompt, model.ModelSettings{})
	return l.Session, err
}

// stopHookCommand is the absolute path to this machine's own claudio binary, which `activate`
// builds into ~/.local/bin on every runner machine, followed by the stop-hook subcommand. It
// falls back to the bare name (trusting PATH) when the home directory cannot be resolved.
func stopHookCommand() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "claudio stop-hook"
	}
	return filepath.Join(home, ".local", "bin", "claudio") + " stop-hook"
}

// stopHookSettings is the --settings value every launched Claude session gets: a Stop hook
// that blocks the agent from ending its turn silently while CLAUDIO_TASK_ID's task is still
// running on the server (see cmd/claudio's `stop-hook` subcommand). Claude Code's hooks merge
// across settings sources rather than one replacing another, so this adds to the user's own
// ~/.claude/settings.json hooks instead of overriding them.
func stopHookSettings() string {
	b, _ := json.Marshal(map[string]any{
		"hooks": map[string]any{
			"Stop": []map[string]any{{
				"hooks": []map[string]any{{
					"type":    "command",
					"command": stopHookCommand(),
				}},
			}},
		},
	})
	return string(b)
}

func (r *Runner) launchClautonWithSettings(ctx context.Context, worktreePath string, taskID int64, taskKind, prompt string, overrides model.ModelSettings) (launched, error) {
	return r.launchClautonWithOverrides(ctx, worktreePath, taskID, taskKind, "", "", prompt, overrides)
}

// launchClautonWithOverrides is launchClautonWithSettings with the task's own model and effort.
func (r *Runner) launchClautonWithOverrides(ctx context.Context, worktreePath string, taskID int64, taskKind, taskModel, taskEffort, prompt string, overrides model.ModelSettings) (launched, error) {
	arg, err := launchPrompt(ctx, worktreePath, taskID, prompt)
	if err != nil {
		return launched{}, err
	}
	args := []string{
		"--unattended", "--detached",
		"-e", fmt.Sprintf("CLAUDIO_TASK_ID=%d", taskID),
		// Belt and braces alongside the task prompt's own rule: nothing launched here may block
		// on a typed reply. clauton is `clauto --new-session "$@"` and clauto is `claude --auto
		// "$@"` (~/c/claude-menu/claude-menu.zsh); claude-menu strips only the flags it owns
		// (--auto, --last, --unattended, --no-tmux, --new-session, --detached, -e/--env,
		// --dangerously-skip-permissions) and forwards the rest, in order and ahead of the `--`
		// added below, straight to the real claude binary.
		"--disallowedTools", "AskUserQuestion",
		"--settings", stopHookSettings(),
	}
	effective := mergeTaskModels(r.TaskModels, overrides)
	mdl, effort := claudeConfigForKind(taskKind, effective)
	flagModel, _ := claudeConfigForKind(taskKind, r.TaskModels)
	mdl = cmp.Or(taskModel, mdl)
	effort = cmp.Or(taskEffort, effort)
	mdl = r.vetModel(ctx, model.AgentClaude, taskID, mdl, flagModel)
	stdout, stderr, err := r.runClauton(ctx, worktreePath, args, mdl, effort, arg)
	if err != nil && mdl != "" && IsModelRejection(stderr+stdout) {
		// The model passed the check but clauton still refused it: launch once more on the
		// runner's own model for this kind, or Claude's default, rather than fail the task.
		fallback := ""
		if flagModel != mdl {
			fallback = flagModel
		}
		msg := fmt.Sprintf("Claude Code rejected model %q: %s. Task #%d launched with %s instead; pick another model in Settings.",
			mdl, firstRejectionLine(stderr+stdout), taskID, cmp.Or(fallback, "Claude's default model"))
		log.Printf("task #%d: %s", taskID, msg)
		r.recordModelWarning(ctx, model.ModelWarning{Agent: model.AgentClaude, Model: mdl, Fallback: fallback, TaskID: taskID, Message: msg})
		mdl = fallback
		stdout, stderr, err = r.runClauton(ctx, worktreePath, args, mdl, effort, arg)
	}
	if err != nil {
		return launched{}, fmt.Errorf("clauton failed: %v (stderr: %s)", err, strings.TrimSpace(stderr))
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	session := strings.TrimSpace(lines[len(lines)-1])
	if session == "" {
		return launched{}, fmt.Errorf("clauton did not print a tmux session name")
	}
	return launched{Session: session, Agent: model.AgentClaude, Model: mdl, Effort: effort}, nil
}

// runClauton runs clauton with the base args plus --model/--effort when set and the prompt.
func (r *Runner) runClauton(ctx context.Context, worktreePath string, base []string, mdl, effort, prompt string) (stdout, stderr string, err error) {
	args := slices.Clone(base)
	if mdl != "" {
		args = append(args, "--model", mdl)
	}
	if effort != "" {
		args = append(args, "--effort", effort)
	}
	args = append(args, "--", prompt)
	cmd := exec.CommandContext(ctx, r.ClautonBin, args...)
	cmd.Dir = worktreePath
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err = cmd.Run()
	return out.String(), errb.String(), err
}

func (r *Runner) tmuxHasSession(ctx context.Context, session string) bool {
	return exec.CommandContext(ctx, r.TmuxBin, "has-session", "-t", "="+session).Run() == nil
}

func (r *Runner) tmuxKillSession(ctx context.Context, session string) {
	_ = exec.CommandContext(ctx, r.TmuxBin, "kill-session", "-t", "="+session).Run()
}

// ComposeTaskPrompt appends the task's images and an Upstream Context section with all upstream
// task summaries and upstream question answers so the launched agent inherits prior decisions.
func ComposeTaskPrompt(task model.Task, images []attachedImage, upTasks []model.Task, upQs []model.Question) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(task.Prompt))
	if len(images) > 0 {
		b.WriteString("\n\n## Attached images\nThe user attached these images to the request, in this order. They are part of it: read every one before you start.\n")
		b.WriteString(imageLines(images))
	}
	if len(upTasks) > 0 || len(upQs) > 0 {
		b.WriteString("\n\n## Upstream Context\n")
		for _, ut := range upTasks {
			b.WriteString(fmt.Sprintf("- **Task #%d (%s):** ", ut.ID, ut.Title))
			if ut.Summary != "" {
				b.WriteString(ut.Summary)
			} else {
				b.WriteString("completed")
			}
			b.WriteString("\n")
		}
		for _, q := range upQs {
			b.WriteString(fmt.Sprintf("- **Question #%d (%s):** %s → ", q.ID, q.Header, q.Question))
			if q.Answer != nil {
				var parts []string
				if len(q.Answer.Selected) > 0 {
					parts = append(parts, strings.Join(q.Answer.Selected, ", "))
				}
				if q.Answer.Text != "" {
					parts = append(parts, q.Answer.Text)
				}
				if q.Answer.Note != "" {
					parts = append(parts, "note: "+q.Answer.Note)
				}
				b.WriteString(strings.Join(parts, " — "))
			}
			b.WriteString("\n")
		}
	}
	b.WriteString("\n\n## If you need to ask something\nYou run unattended: never assume the user is in front of the terminal to answer a typed question. Never use AskUserQuestion, and never end a turn waiting for a typed reply. Put every question or decision through the claudio MCP server's `ask_question` tool, a document review (`create_review`), or a Claudio notification (`~/.local/bin/claudio notify --title ...`, never ntfy).\n")
	b.WriteString(fmt.Sprintf("\n\nWhen finished and all changes are committed, call `complete_task` (or run `claudio done --summary \"...\" %d`).\n", task.ID))
	return b.String()
}
