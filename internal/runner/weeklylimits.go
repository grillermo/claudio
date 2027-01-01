package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"

	"claudio/internal/model"
	"claudio/internal/usage"
)

const (
	defaultWeeklyLimitInterval = 30 * time.Minute
	defaultCswapTimeout        = 30 * time.Second
)

// The server refuses a whole batch for one reading past these bounds, so such a reading is never
// sent as it is.
const (
	maxReadingPct       = 1000.0
	maxReadingWeightUSD = 1e7
	maxReadingAccount   = 320
)

// cswapList is the part of `cswap list --json` the runner reads. An account that cannot be read
// has a null usage and a usageStatus other than "ok". Accounts and Pct tell a missing field from
// an empty list or a zero, which is how a changed output shape is noticed.
type cswapList struct {
	Accounts []struct {
		Email          string `json:"email"`
		UsageStatus    string `json:"usageStatus"`
		UsageFetchedAt string `json:"usageFetchedAt"`
		Usage          *struct {
			SevenDay *struct {
				Pct      *float64 `json:"pct"`
				ResetsAt string   `json:"resetsAt"`
			} `json:"sevenDay"`
		} `json:"usage"`
	} `json:"accounts"`
}

func (r *Runner) weeklyLimitEnabled() bool {
	return r.Client != nil && r.CswapBin != "" && len(r.ClaudeConfigDirs) > 0
}

// PollWeeklyLimits runs `cswap list --json`, adds up the PC Claude weight of each readable account
// since its last reading, and posts the readings to the server. Each reading says where its window
// starts (Since), so one that is lost or sent again is never counted twice. An account's place
// moves only once the server has its reading. Calls must not overlap.
func (r *Runner) PollWeeklyLimits(ctx context.Context) error {
	if !r.weeklyLimitEnabled() {
		return nil
	}
	r.seedWeeklyLimits(ctx)
	list, err := r.cswapList(ctx)
	if err != nil {
		return err
	}
	if ctx.Err() != nil { // stopping: do not start on the transcripts
		return ctx.Err()
	}

	now := time.Now()
	if r.WeeklyLimitNow != nil {
		now = r.WeeklyLimitNow()
	}
	dirs := usage.ExpandDirs(r.ClaudeConfigDirs)
	var readings []model.WeeklyLimitReading
	var errs []error
	seen := map[string]bool{}
	unusable := map[string]int{} // why -> how many accounts
	for _, a := range list.Accounts {
		email := strings.TrimSpace(a.Email)
		key := strings.ToLower(email)
		if email == "" || len(email) > maxReadingAccount || strings.ContainsAny(email, " \t\r\n") || seen[key] {
			continue
		}
		if a.UsageStatus != "ok" {
			unusable[a.UsageStatus]++
			continue
		}
		if a.Usage == nil || a.Usage.SevenDay == nil || a.Usage.SevenDay.Pct == nil {
			unusable["ok but unreadable"]++
			continue
		}
		pct := *a.Usage.SevenDay.Pct
		resetsAt, err := time.Parse(time.RFC3339Nano, a.Usage.SevenDay.ResetsAt)
		if err != nil || resetsAt.IsZero() || !(pct >= 0 && pct <= maxReadingPct) {
			unusable["ok but unreadable"]++
			continue
		}
		seen[key] = true
		readAt := now
		if t, err := time.Parse(time.RFC3339Nano, a.UsageFetchedAt); err == nil && !t.IsZero() && t.Before(now) {
			readAt = t
		}
		// The server keeps milliseconds: a finer time would look newer than its own stored copy
		// after a restart, and replace that reading with an empty window.
		readAt = readAt.UTC().Truncate(time.Millisecond)
		reading := model.WeeklyLimitReading{Account: email, ReadAt: readAt, Since: readAt, Pct: pct, ResetsAt: resetsAt.UTC()}
		if prev, ok := r.weeklyLimitLastRead[key]; ok {
			if !readAt.After(prev) {
				continue
			}
			weight, err := usage.ClaudeAccountWeight(dirs, email, prev, readAt)
			if err != nil {
				errs = append(errs, fmt.Errorf("weight of %s: %w", email, err))
				continue
			}
			if weight >= 0 && weight <= maxReadingWeightUSD {
				reading.Since, reading.WeightUSD = prev, weight
			}
		}
		readings = append(readings, reading)
	}

	if len(seen) == 0 {
		if list.Accounts == nil {
			errs = append(errs, errors.New("cswap output not understood: no accounts field"))
		} else if len(unusable) > 0 {
			var why []string
			for reason, n := range unusable {
				why = append(why, fmt.Sprintf("%s: %d", reason, n))
			}
			slices.Sort(why) // the same failure must read the same, to be logged once
			errs = append(errs, fmt.Errorf("cswap lists no account with a readable weekly percentage (%s)", strings.Join(why, ", ")))
		}
	}

	if len(readings) > 0 {
		err := r.Client.PutWeeklyLimitReadings(ctx, readings)
		// A refused batch would be refused again, so move past it: the next window then starts
		// after the server's last reading, and it counts no weight across the gap.
		var status *statusError
		if err == nil || errors.As(err, &status) && status.code == http.StatusUnprocessableEntity {
			for _, rd := range readings {
				r.weeklyLimitLastRead[strings.ToLower(rd.Account)] = rd.ReadAt
			}
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// seedWeeklyLimits learns from the server where each account's last reading was, until it has
// answered once. Meanwhile an account with no known reading sends an empty window.
func (r *Runner) seedWeeklyLimits(ctx context.Context) {
	if r.weeklyLimitLastRead == nil {
		r.weeklyLimitLastRead = map[string]time.Time{}
	}
	if r.weeklyLimitSeeded {
		return
	}
	st, err := r.Client.WeeklyLimitStatus(ctx)
	if err != nil {
		return // the PUT that follows reports a server that is down or too old
	}
	r.weeklyLimitSeeded = true
	for _, a := range st.Accounts {
		key := strings.ToLower(a.Account)
		if a.LastReadAt.After(r.weeklyLimitLastRead[key]) {
			r.weeklyLimitLastRead[key] = a.LastReadAt
		}
	}
}

// cswapList runs cswap. Cancelling ctx does not kill it: it may be saving a refreshed login
// token, which would be lost. For the same reason it gets its own process group, out of reach of
// a Ctrl-C or a closed pane. The timeout still bounds it, killing that whole group.
func (r *Runner) cswapList(ctx context.Context) (cswapList, error) {
	var out cswapList
	timeout := r.cswapTimeout
	if timeout <= 0 {
		timeout = defaultCswapTimeout
	}
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, r.CswapBin, "list", "--json")
	cmd.WaitDelay = time.Second // a child of cswap holding the pipes must not hang the poll
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	// ErrWaitDelay means cswap exited well and only the pipes stayed open: its reply is whole,
	// and the parse below would catch one that is not.
	if err := cmd.Run(); err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return out, fmt.Errorf("cswap list --json: %w (stderr: %s)", err, tail(stderr.Bytes(), 200))
	}
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		return out, fmt.Errorf("parse cswap output: %w", err)
	}
	return out, nil
}

// startWeeklyLimits polls in the background until ctx ends or stop is called. stop returns once
// the poll in flight is over.
func (r *Runner) startWeeklyLimits(ctx context.Context) (stop func()) {
	if !r.weeklyLimitEnabled() {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.weeklyLimitLoop(ctx)
	}()
	return func() {
		cancel()
		<-done
	}
}

func (r *Runner) weeklyLimitLoop(ctx context.Context) {
	interval := r.WeeklyLimitInterval
	if interval <= 0 {
		interval = defaultWeeklyLimitInterval
	}
	var last string
	for {
		err := r.PollWeeklyLimits(ctx)
		if ctx.Err() != nil {
			return
		}
		logChange(log.Printf, &last, err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

// logChange logs err only when it differs from the last one, so a lasting failure (cswap with no
// login, an older server) is not repeated at every poll.
func logChange(logf func(string, ...any), last *string, err error) {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	if msg == *last {
		return
	}
	*last = msg
	if msg == "" {
		logf("weekly-limits: working again")
		return
	}
	logf("weekly-limits: poll: %s", msg)
}
