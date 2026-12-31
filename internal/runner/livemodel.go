package runner

import (
	"context"
	"log"
	"path/filepath"
	"time"

	"claudio/internal/model"
	"claudio/internal/usage"
)

// The live model check: while tasks run on this machine the runner reads which model each
// session is really using, and on which Claude account, and tells the server when either
// changed, for the app's task details. Only the model's name and the account's email leave the
// machine, never anything else from the account's files. It runs in its own goroutine and every failure is
// only logged, so it can neither fail nor delay a launch or a merge.
const (
	defaultModelInterval = 30 * time.Second
	// modelGrace is how long before the claim a call may have been made and still be this
	// attempt's: the agent starts just before the claim, and the server's clock stamps it.
	modelGrace = time.Minute
)

// modelLoop calls ReportModels every ModelInterval until ctx ends.
func (r *Runner) modelLoop(ctx context.Context) {
	interval := r.ModelInterval
	if interval <= 0 {
		interval = defaultModelInterval
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			r.ReportModels(ctx)
		}
	}
}

// ReportModels checks every task running on this machine once and reports the models and
// accounts that differ from what the server has. An account that is not known is not reported,
// so the server keeps the last one. A server without the account field never shows it back and
// is told again every time, which changes nothing there.
func (r *Runner) ReportModels(ctx context.Context) {
	tasks, err := r.Client.ListRunningTasks(ctx, r.Machine)
	if err != nil {
		r.logModelError(0, "list running tasks", err)
		return
	}
	for _, t := range tasks {
		mdl, account, err := r.sessionModel(t)
		if err != nil {
			r.logModelError(t.ID, "read the session", err)
			continue
		}
		if mdl == "" || (mdl == t.ModelObserved && (account == "" || account == t.Account)) {
			continue
		}
		if err := r.Client.ReportTaskModel(ctx, t.ID, t.TmuxSession, mdl, account); err != nil {
			r.logModelError(t.ID, "report "+mdl, err)
		}
	}
}

// logModelError logs an error once per task until a different one comes, so a server without
// the route (or an unreadable file) does not fill the log every 30 seconds. Only modelLoop's
// goroutine uses modelErrs.
func (r *Runner) logModelError(taskID int64, what string, err error) {
	msg := what + ": " + err.Error()
	if r.modelErrs[taskID] == msg {
		return
	}
	if r.modelErrs == nil {
		r.modelErrs = map[int64]string{}
	}
	r.modelErrs[taskID] = msg
	log.Printf("task #%d: live model: %s", taskID, msg)
}

// sessionModel returns the model of the latest main-session call of a running task, or "" when
// it has made none yet or its files are not configured, and the email of the Claude account
// that made it, or "" when that is not known (always for agy).
func (r *Runner) sessionModel(t model.Task) (mdl, account string, err error) {
	if t.WorktreePath == "" {
		return "", "", nil
	}
	var since time.Time
	if t.StartedAt != nil {
		since = t.StartedAt.Add(-modelGrace)
	}
	switch taskAgent(t) {
	case model.AgentAgy:
		if r.AgyDir == "" {
			return "", "", nil
		}
		mdl, err = usage.LatestAgyModel(r.AgyDir, t.WorktreePath, since)
		return mdl, "", err
	case model.AgentClaude:
		return r.claudeSessionModel(t, since)
	}
	return "", "", nil
}

// claudeSessionModel takes the newest call across the task's transcripts: there is one per
// account the session ran on, and an earlier attempt may have left some with the same title.
// The account is the one whose config dir holds that call's transcript; failing to read it is
// only logged, so the model is still reported.
func (r *Runner) claudeSessionModel(t model.Task, since time.Time) (mdl, account string, err error) {
	var from string
	var newest time.Time
	var firstErr error
	dirs := usage.ExpandDirs(r.ClaudeConfigDirs)
	for _, path := range usage.FindClaudeSessions(dirs, t.WorktreePath, t.TmuxSession, since, time.Time{}) {
		m, at, err := usage.LatestClaudeModel(path)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if m != "" && !at.Before(since) && (mdl == "" || at.After(newest)) {
			mdl, newest, from = m, at, path
		}
	}
	if mdl == "" {
		return "", "", firstErr
	}
	// <config dir>/projects/<project key>/<session>.jsonl
	account, err = usage.ClaudeAccount(filepath.Dir(filepath.Dir(filepath.Dir(from))))
	if err != nil {
		r.logModelError(t.ID, "read the account", err)
	}
	return mdl, account, nil
}
