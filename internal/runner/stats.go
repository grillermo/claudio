package runner

import (
	"context"
	"log"
	"strings"
	"time"

	"claudio/internal/model"
	"claudio/internal/usage"
)

// The statistics sweep: the runner asks the server which finished tasks have no run statistics
// (GET /api/runner/stats-pending), reads the agents' own files for each one and posts the
// numbers (PUT /api/tasks/{id}/runs). The same code backfills the tasks run before statistics
// existed: a sweep keeps asking for batches while it makes progress.
const (
	statsBatch           = 20 // tasks asked for per stats-pending call
	defaultStatsInterval = 10 * time.Minute
	maxSweepPasses       = 50 // batches one sweepAll may drain, so one tick cannot run away
)

// taskAgent says which agent ran a task, from its tmux session name (claude-task-N-… or
// agy-task-N-…, see agySessionBase). "" when it never launched.
func taskAgent(t model.Task) string {
	switch {
	case strings.HasPrefix(t.TmuxSession, model.AgentAgy+"-"):
		return model.AgentAgy
	case strings.HasPrefix(t.TmuxSession, model.AgentClaude+"-"):
		return model.AgentClaude
	}
	return ""
}

// collectTaskRuns reads the runs the agent left for t. No runs and no error means nothing is
// on disk (never launched, files deleted, directory not configured). Unlike the merge-time
// collection it never waits for a closing cost-state: swept tasks have been idle for an hour.
func (r *Runner) collectTaskRuns(t model.Task, now time.Time) ([]model.TaskRun, error) {
	var runs []model.TaskRun
	switch taskAgent(t) {
	case model.AgentAgy:
		if r.AgyDir != "" && t.WorktreePath != "" {
			var err error
			if runs, err = usage.CollectAgy(r.AgyDir, t.WorktreePath, now); err != nil {
				return nil, err
			}
		}
	case model.AgentClaude:
		if len(r.ClaudeConfigDirs) > 0 && t.WorktreePath != "" {
			var since time.Time
			if t.StartedAt != nil {
				since = *t.StartedAt
			}
			runs, _ = r.readClaudeRuns(t, since, now)
		}
	}
	for i := range runs {
		fillRunTimes(&runs[i], t)
	}
	return runs, nil
}

// fillRunTimes gives a run the start and end times the agent's files lacked (agy records no
// start), from the task row, so the server always gets a value.
func fillRunTimes(run *model.TaskRun, t model.Task) {
	if run.StartedAt.IsZero() {
		if t.StartedAt != nil {
			run.StartedAt = *t.StartedAt
		} else {
			run.StartedAt = t.CreatedAt
		}
	}
	if run.EndedAt.IsZero() {
		if t.CompletedAt != nil {
			run.EndedAt = *t.CompletedAt
		} else {
			run.EndedAt = run.StartedAt
		}
	}
}

// Sweep handles one batch of tasks the server says need statistics: it collects each task's
// runs and posts them, or posts the "none" mark when nothing is on disk. It returns how many
// tasks it posted. A task that fails (unreadable files, a failed post) is logged and left
// pending for the next sweep; it never stops the others.
func (r *Runner) Sweep(ctx context.Context) (int, error) {
	r.init()
	tasks, err := r.Client.StatsPending(ctx, r.Machine, statsBatch)
	if err != nil {
		return 0, err
	}
	done := 0
	for _, t := range tasks {
		if ctx.Err() != nil {
			break
		}
		runs, err := r.collectTaskRuns(t, time.Now())
		if err != nil {
			log.Printf("stats: task #%d: collect: %v", t.ID, err)
			continue
		}
		if len(runs) == 0 {
			err = r.Client.MarkNoRuns(ctx, t.ID)
		} else {
			err = r.Client.PutTaskRuns(ctx, t.ID, runs)
			if err == nil && taskAgent(t) == model.AgentClaude {
				r.postChecks(ctx, t, time.Now())
			}
		}
		if err != nil {
			log.Printf("stats: task #%d: post: %v", t.ID, err)
			continue
		}
		done++
	}
	return done, nil
}

// sweepAll runs Sweep until a batch posts nothing (the server has no more pending tasks, or
// every one of them failed), at most maxSweepPasses times. That is what drains the backfill in
// one go instead of one batch per interval.
func (r *Runner) sweepAll(ctx context.Context) {
	for pass := 0; pass < maxSweepPasses && ctx.Err() == nil; pass++ {
		done, err := r.Sweep(ctx)
		if err != nil {
			log.Printf("stats: sweep: %v", err)
			return
		}
		if done == 0 {
			return
		}
		log.Printf("stats: collected %d task(s)", done)
	}
}

// statsEnabled reports whether this runner has any agent data to read. Without it the sweep
// would only mark every task "none", so Run does not start it.
func (r *Runner) statsEnabled() bool {
	return r.AgyDir != "" || len(r.ClaudeConfigDirs) > 0
}

// statsLoop sweeps at start (which is the backfill on a runner that has never collected) and
// then every StatsInterval until ctx ends.
func (r *Runner) statsLoop(ctx context.Context) {
	interval := r.StatsInterval
	if interval <= 0 {
		interval = defaultStatsInterval
	}
	for {
		r.sweepAll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}
