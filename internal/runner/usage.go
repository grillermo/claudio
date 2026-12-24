package runner

import (
	"context"
	"errors"
	"log"
	"sort"
	"strings"
	"time"

	"claudio/internal/model"
	"claudio/internal/usage"
)

const (
	// defaultUsageWait is how long a merge waits, after killing the tmux session, for Claude
	// Code to write its closing cost-state line.
	defaultUsageWait = 10 * time.Second
	usagePoll        = 500 * time.Millisecond
)

// collectClaudeRuns reads the task's Claude sessions from the configured config dirs. until is
// the end of the window used to match sessions that carry no title. It waits up to UsageWait
// for every session to hold its cost-state, then returns what it has (runs without a
// cost-state have Complete=false and a price-table cost). It never fails: a session it cannot
// read is logged and left out.
func (r *Runner) collectClaudeRuns(ctx context.Context, task model.Task, until time.Time) []model.TaskRun {
	wait := r.UsageWait
	if wait == 0 {
		wait = defaultUsageWait
	}
	var since time.Time
	if task.StartedAt != nil {
		since = *task.StartedAt
	}
	deadline := time.Now().Add(max(wait, 0))
	for {
		runs, allComplete := r.readClaudeRuns(task, since, until)
		if allComplete || !time.Now().Before(deadline) {
			return runs
		}
		select {
		case <-ctx.Done():
			return runs
		case <-time.After(usagePoll):
		}
	}
}

func (r *Runner) readClaudeRuns(task model.Task, since, until time.Time) (runs []model.TaskRun, allComplete bool) {
	dirs := usage.ExpandDirs(r.ClaudeConfigDirs)
	allComplete = true
	for _, path := range usage.FindClaudeSessions(dirs, task.WorktreePath, task.TmuxSession, since, until) {
		run, err := usage.ParseClaudeSession(path)
		if errors.Is(err, usage.ErrNoUsage) {
			continue
		}
		if err != nil {
			log.Printf("task #%d: usage: read %s: %v", task.ID, path, err)
			continue
		}
		runs = append(runs, run)
		allComplete = allComplete && run.Complete
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].StartedAt.Before(runs[j].StartedAt) })
	return runs, allComplete && len(runs) > 0
}

// postRunsForMerge collects and posts a merged task's runs. Everything that can go wrong is
// logged and swallowed: statistics must never fail or delay a merge beyond UsageWait.
func (r *Runner) postRunsForMerge(ctx context.Context, task model.Task) {
	if r.Client == nil || len(r.ClaudeConfigDirs) == 0 || task.TmuxSession == "" {
		return
	}
	if strings.HasPrefix(task.TmuxSession, "agy-") {
		log.Printf("task #%d: usage: agy runs are collected by the sweep, not at merge", task.ID)
		return
	}
	runs := r.collectClaudeRuns(ctx, task, time.Now())
	if len(runs) == 0 {
		log.Printf("task #%d: usage: no Claude session found for %q", task.ID, task.TmuxSession)
		return
	}
	if err := r.Client.PutTaskRuns(ctx, task.ID, runs); err != nil {
		log.Printf("task #%d: usage: post %d run(s): %v", task.ID, len(runs), err)
	}
}
