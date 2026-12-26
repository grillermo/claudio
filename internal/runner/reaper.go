package runner

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"claudio/internal/model"
)

// reapLoop calls Reap every ReapInterval until ctx is cancelled.
func (r *Runner) reapLoop(ctx context.Context) {
	tick := time.NewTicker(r.ReapInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := r.Reap(ctx); err != nil {
				log.Printf("reaper: %v", err)
			}
		}
	}
}

// Reap flags needs_review, and frees the slot of, every running task on this machine whose tmux
// session is gone or has been idle for IdleTimeout. It never kills a session: an idle one stays
// open to be read or continued, and complete_task still works from needs_review (it fires retry_merge).
func (r *Runner) Reap(ctx context.Context) error {
	r.init()
	tasks, err := r.Client.ListRunningTasks(ctx, r.Machine)
	if err != nil {
		return err
	}
	// A task that errors is logged and skipped, so it cannot block the reaping of the tasks
	// after it; the first such error is still returned once the pass is done.
	var firstErr error
	fail := func(t model.Task, err error) {
		log.Printf("reaper: task #%d (%s): %v", t.ID, t.Title, err)
		if firstErr == nil {
			firstErr = err
		}
	}
	for _, t := range tasks {
		reason, err := r.stuckReason(ctx, t)
		if err != nil {
			fail(t, err)
			continue
		}
		if reason == "" {
			continue
		}
		log.Printf("reaper: task #%d (%s) %s -> needs_review", t.ID, t.Title, reason)
		// session_lost is permitted only from running: if complete_task, the user or another
		// runner moved the task since the list, the server answers 409 and nothing is overwritten.
		if _, err := r.fireOrMoved(ctx, t.ID, triggerSessionLost, model.TransitionRequest{Actor: actorReaper, Error: reason}); err != nil {
			fail(t, err)
			continue
		}
		r.freeSlot(t.ID)
	}
	return firstErr
}

// stuckReason says why a running task needs review, or returns "" when it looks healthy.
// An error means tmux could not be asked, which says nothing about the task.
func (r *Runner) stuckReason(ctx context.Context, t model.Task) (string, error) {
	last, alive, err := r.sessionActivity(ctx, t.TmuxSession)
	if err != nil {
		return "", err
	}
	if !alive {
		return fmt.Sprintf("tmux session %q ended without calling complete_task", t.TmuxSession), nil
	}
	// A session blocked on an inbox question is waiting for the user, however long that takes.
	if r.IdleTimeout <= 0 || t.WaitingForAnswer {
		return "", nil
	}
	if idle := time.Since(last); idle >= r.IdleTimeout {
		reason := fmt.Sprintf("tmux session %q idle for %s without calling complete_task",
			t.TmuxSession, idle.Round(time.Minute))
		if line := r.paneModelRejection(ctx, t.TmuxSession); line != "" {
			reason += ": the agent rejected its model (" + line + ")"
			agent := model.AgentClaude
			if strings.HasPrefix(t.TmuxSession, "agy-") {
				agent = model.AgentAgy
			}
			r.recordModelWarning(ctx, model.ModelWarning{
				Agent: agent, Model: cmp.Or(rejectedModel(line), "unknown"), TaskID: t.ID,
				Message: fmt.Sprintf("Task #%d stopped because %s rejected its model: %s. Pick another model in Settings.", t.ID, agent, line),
			})
		} else if strings.HasPrefix(t.TmuxSession, "agy-") {
			if why := agyPaneFailure(r.capturePane(ctx, t.TmuxSession), t.Prompt); why != "" {
				reason += ": " + why
			}
		}
		return reason, nil
	}
	return "", nil
}

// paneModelRejection returns the line of the session's pane that shows the agent rejecting
// its model, or "" when there is none (or the pane cannot be read). A session that failed on
// its model sits idle (agy's pane is kept open on exit), so the reaper finds it here.
func (r *Runner) paneModelRejection(ctx context.Context, session string) string {
	out := r.capturePane(ctx, session)
	if !IsModelRejection(out) {
		return ""
	}
	return firstRejectionLine(out)
}

// capturePane returns the last lines of the session's pane, or "" when it cannot be read. The
// colon matters: capture-pane takes a pane, and tmux finds none for a bare "=session". -J joins
// the lines the pane wrapped, so a long error is read whole.
func (r *Runner) capturePane(ctx context.Context, session string) string {
	out, err := exec.CommandContext(ctx, r.TmuxBin, "capture-pane", "-p", "-J", "-t", "="+session+":", "-S", "-200").Output()
	if err != nil {
		return ""
	}
	return string(out)
}

var rejectedModelRe = regexp.MustCompile(`selected model \(([^)\s]+)\)|model "?([^"\s]+)"? is not recognized`)

// rejectedModel pulls the model name out of a rejection line, or returns "".
func rejectedModel(line string) string {
	m := rejectedModelRe.FindStringSubmatch(line)
	if m == nil {
		return ""
	}
	return cmp.Or(m[1], m[2])
}

// sessionActivity returns when the session last had input or output, and whether it exists.
// It takes the newest of session_activity and every window's window_activity, because
// session_activity alone never moves while the session is detached, as task sessions are:
// tmux updates it for a client's input, and window_activity for a pane's output.
func (r *Runner) sessionActivity(ctx context.Context, session string) (last time.Time, alive bool, err error) {
	if session == "" {
		return time.Time{}, false, nil
	}
	out, err := exec.CommandContext(ctx, r.TmuxBin, "list-windows", "-t", "="+session,
		"-F", "#{session_activity} #{window_activity}").Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return time.Time{}, false, nil // no such session, or no tmux server
		}
		return time.Time{}, false, fmt.Errorf("tmux list-windows %s: %w", session, err)
	}
	var newest int64
	for _, f := range strings.Fields(string(out)) {
		if n, perr := strconv.ParseInt(f, 10, 64); perr == nil {
			newest = max(newest, n)
		}
	}
	if newest == 0 {
		return time.Time{}, false, fmt.Errorf("tmux list-windows %s: no activity times in %q", session, out)
	}
	return time.Unix(newest, 0), true, nil
}
