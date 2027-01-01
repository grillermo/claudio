package runner

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"claudio/internal/model"
	"claudio/internal/usage"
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

// idleCheck is what the reaper remembers of a live session between passes.
type idleCheck struct {
	session  string
	judgedAt time.Time // the last verdict that left it running; the idle clock restarts there
	nudged   bool      // told to ask its question in the inbox, and no card seen since
}

// Reap flags needs_review, and frees the slot of, every running task on this machine whose tmux
// session is gone, or has been idle for IdleTimeout and is not busy with a long job (see
// judgeIdle). It never kills a session: an idle one stays open to be read or continued, and
// complete_task still works from needs_review (it fires retry_merge).
func (r *Runner) Reap(ctx context.Context) error {
	r.init()
	tasks, err := r.Client.ListRunningTasks(ctx, r.Machine)
	if err != nil {
		return err
	}
	r.forgetIdle(tasks)
	// A task that errors is logged and skipped, so it cannot block the reaping of the tasks
	// after it; the first such error is still returned once the pass is done.
	var mu sync.Mutex
	var firstErr error
	fail := func(t model.Task, err error) {
		log.Printf("reaper: task #%d (%s): %v", t.ID, t.Title, err)
		mu.Lock()
		defer mu.Unlock()
		if firstErr == nil {
			firstErr = err
		}
	}
	flag := func(t model.Task, reason string) {
		log.Printf("reaper: task #%d (%s) %s -> needs_review", t.ID, t.Title, reason)
		// session_lost is permitted only from running: if complete_task, the user or another
		// runner moved the task since the list, the server answers 409 and nothing is overwritten.
		if _, err := r.fireOrMoved(ctx, t.ID, triggerSessionLost, model.TransitionRequest{Actor: actorReaper, Error: reason}); err != nil {
			fail(t, err)
			return
		}
		r.freeSlot(t.ID)
	}
	// The judge takes seconds, so each idle session gets its own goroutine: the tasks that need
	// no judge are not kept waiting, and the pass lasts as long as the slowest one.
	var judging sync.WaitGroup
	for _, t := range tasks {
		reason, idleSince, err := r.stuckReason(ctx, t)
		switch {
		case err != nil:
			fail(t, err)
		case !idleSince.IsZero():
			judging.Add(1)
			go func() {
				defer judging.Done()
				reason, err := r.judgeIdle(ctx, t, idleSince, reason)
				if err != nil {
					fail(t, err)
				} else if reason != "" {
					flag(t, reason)
				}
			}()
		case reason != "":
			flag(t, reason)
		}
	}
	judging.Wait()
	return firstErr
}

// stuckReason says why a running task needs review, or returns "" when it looks healthy. When
// the session is idle and only the judge can tell why, idleSince is set too. An error means
// tmux could not be asked, which says nothing about the task.
func (r *Runner) stuckReason(ctx context.Context, t model.Task) (reason string, idleSince time.Time, err error) {
	var none time.Time
	last, alive, err := r.sessionActivity(ctx, t.TmuxSession)
	if err != nil {
		return "", none, err
	}
	if !alive {
		return fmt.Sprintf("tmux session %q ended without calling complete_task", t.TmuxSession), none, nil
	}
	// A session blocked on an inbox question is waiting for the user, however long that takes.
	if t.WaitingForAnswer {
		r.setIdle(t, func(c *idleCheck) { c.nudged = false })
	}
	if r.IdleTimeout <= 0 || t.WaitingForAnswer {
		return "", none, nil
	}
	idle := time.Since(last)
	if idle < r.IdleTimeout || time.Since(r.idleCheck(t).judgedAt) < r.IdleTimeout {
		return "", none, nil
	}
	reason = fmt.Sprintf("tmux session %q idle for %s without calling complete_task",
		t.TmuxSession, idle.Round(time.Minute))
	if line := r.paneModelRejection(ctx, t.TmuxSession); line != "" {
		agent := model.AgentClaude
		if strings.HasPrefix(t.TmuxSession, "agy-") {
			agent = model.AgentAgy
		}
		r.recordModelWarning(ctx, model.ModelWarning{
			Agent: agent, Model: cmp.Or(rejectedModel(line), "unknown"), TaskID: t.ID,
			Message: fmt.Sprintf("Task #%d stopped because %s rejected its model: %s. Pick another model in Settings.", t.ID, agent, line),
		})
		return reason + ": the agent rejected its model (" + line + ")", none, nil
	}
	if strings.HasPrefix(t.TmuxSession, "agy-") {
		if why := agyPaneFailure(r.capturePane(ctx, t.TmuxSession), t.Prompt); why != "" {
			return reason + ": " + why, none, nil
		}
	}
	if r.IdleJudge == nil {
		return reason, none, nil
	}
	return reason, last, nil
}

// judgeIdle has the judge look at a session idle since idleSince, and returns why it needs
// review, starting with idle, or "" when it keeps running: it is busy with a long job, which
// has no time limit and is looked at again after another IdleTimeout, or it asked the user
// something in its terminal and was told, once, to ask in the inbox.
func (r *Runner) judgeIdle(ctx context.Context, t model.Task, idleSince time.Time, idle string) (string, error) {
	v, judgeErr := r.judge(ctx, t, time.Since(idleSince))
	if ctx.Err() != nil { // the runner is stopping: that says nothing about the task
		return "", ctx.Err()
	}
	// The session may have moved while the judge was thinking.
	if last, alive, err := r.sessionActivity(ctx, t.TmuxSession); err != nil {
		return "", err
	} else if !alive || last.After(idleSince) {
		return "", nil // gone is for the next pass to flag
	}
	if judgeErr != nil {
		return idle + ": the idle check failed: " + oneLine(judgeErr.Error(), 400), nil
	}
	why := oneLine(v.Reason, 300)
	switch v.Verdict {
	case VerdictLongJob:
		log.Printf("reaper: task #%d (%s) heartbeat: silent for %s on a long job: %s",
			t.ID, t.Title, time.Since(idleSince).Round(time.Minute), why)
		r.setIdle(t, func(c *idleCheck) { c.judgedAt = time.Now() })
		return "", nil
	case VerdictQuestion:
		asked := fmt.Sprintf("%s: it asked in its terminal, not in the inbox: %q", idle, cmp.Or(oneLine(v.Question, 600), why))
		if r.wasNudged(t) {
			return asked + " (it was already told to use ask_question)", nil
		}
		if err := r.canAskInInbox(t); err != nil {
			return asked + " (not told to use ask_question: " + oneLine(err.Error(), 200) + ")", nil
		}
		if err := r.nudge(ctx, t.TmuxSession); err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return asked + " (could not tell it to use ask_question: " + oneLine(err.Error(), 200) + ")", nil
		}
		log.Printf("reaper: task #%d (%s) asked in its terminal, told it to use ask_question: %s", t.ID, t.Title, oneLine(v.Question, 300))
		r.setIdle(t, func(c *idleCheck) { c.judgedAt, c.nudged = time.Now(), true })
		return "", nil
	}
	return idle + ": " + why, nil
}

// wasNudged reports whether the session was nudged and has put no card in the inbox since. Its
// transcript also remembers a nudge from before the runner restarted, and a card that was
// answered between two passes.
func (r *Runner) wasNudged(t model.Task) bool {
	if path := r.liveTranscript(t); path != "" {
		if typed, card, err := usage.AskedAgain(path, nudgePrefix); err == nil && typed {
			return !card
		}
	}
	return r.idleCheck(t).nudged
}

// canAskInInbox returns an error when the session's agent has no ask_question tool. Claude's
// has it; agy's comes from its own MCP config.
func (r *Runner) canAskInInbox(t model.Task) error {
	if taskAgent(t) != model.AgentAgy || r.AgyConfigDir == "" {
		return nil
	}
	return EnsureAgySetup(r.AgyConfigDir)
}

// idleCheck returns what is remembered of t's session: nothing for a new one.
func (r *Runner) idleCheck(t model.Task) idleCheck {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c := r.idle[t.ID]; c.session == t.TmuxSession {
		return c
	}
	return idleCheck{session: t.TmuxSession}
}

func (r *Runner) setIdle(t model.Task, change func(*idleCheck)) {
	c := r.idleCheck(t)
	change(&c)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.idle == nil {
		r.idle = map[int64]idleCheck{}
	}
	r.idle[t.ID] = c
}

// forgetIdle drops what is remembered of tasks that no longer run.
func (r *Runner) forgetIdle(running []model.Task) {
	r.mu.Lock()
	defer r.mu.Unlock()
	maps.DeleteFunc(r.idle, func(id int64, _ idleCheck) bool {
		return !slices.ContainsFunc(running, func(t model.Task) bool { return t.ID == id })
	})
}

// oneLine puts s on one line of about n bytes at most.
func oneLine(s string, n int) string {
	return cutMiddle(strings.Join(strings.Fields(s), " "), n)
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
// the lines the pane wrapped, so a long error is read whole. extra are more capture-pane flags.
func (r *Runner) capturePane(ctx context.Context, session string, extra ...string) string {
	args := append([]string{"capture-pane", "-p", "-J", "-t", "=" + session + ":", "-S", "-200"}, extra...)
	out, err := exec.CommandContext(ctx, r.TmuxBin, args...).Output()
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
