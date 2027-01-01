package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"claudio/internal/model"
)

var (
	wlT1 = time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	wlT2 = time.Date(2027, 1, 1, 10, 30, 0, 0, time.UTC)
	wlT3 = time.Date(2027, 1, 1, 11, 0, 0, 0, time.UTC)
)

const wlEmail = "claude@grillermo.com"

// wlFixture is a fake cswap, one Claude config dir and a fake server.
type wlFixture struct {
	t          *testing.T
	srv        *httptest.Server
	cswap      string // the script
	cswapOut   string // the JSON it prints
	configRoot string
	transcript string

	mu       sync.Mutex
	posted   []model.PutWeeklyLimitsRequest
	getCode  int // non-zero: GET answers with it
	putCode  int // non-zero: PUT answers with it
	lastRead time.Time

	now time.Time
}

func newWLFixture(t *testing.T) *wlFixture {
	t.Helper()
	f := &wlFixture{t: t, configRoot: t.TempDir(), now: wlT1}
	// A $4 Opus 5.6 call at 10:15Z.
	proj := filepath.Join(f.configRoot, "3-claude_grillermo.com", "projects", "-home-u-app")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	f.transcript = filepath.Join(proj, "s1.jsonl")
	if err := os.WriteFile(f.transcript, []byte(
		`{"type":"assistant","timestamp":"2027-01-01T10:15:00Z","message":{"id":"m1","model":"claude-opus-5-6","usage":{"input_tokens":1000000,"output_tokens":0}}}`+"\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(f.transcript, wlT2, wlT2); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	f.cswapOut = filepath.Join(bin, "cswap.json")
	f.cswap = writeScript(t, filepath.Join(bin, "cswap"),
		`[ "$*" = "list --json" ] || exit 3`+"\ncat "+f.cswapOut+"\n")

	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/runner/weekly-limits":
			if f.getCode != 0 {
				http.Error(w, "no", f.getCode)
				return
			}
			st := model.WeeklyLimitStatus{Accounts: []model.WeeklyLimitAccount{}}
			if !f.lastRead.IsZero() {
				st.Accounts = append(st.Accounts, model.WeeklyLimitAccount{Account: wlEmail, LastReadAt: f.lastRead})
			}
			_ = json.NewEncoder(w).Encode(st)
		case r.Method == http.MethodPut && r.URL.Path == "/api/runner/weekly-limits":
			var req model.PutWeeklyLimitsRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			f.posted = append(f.posted, req)
			if f.putCode != 0 {
				http.Error(w, "no", f.putCode)
				return
			}
			for _, rd := range req.Readings {
				f.lastRead = rd.ReadAt
			}
			_ = json.NewEncoder(w).Encode(model.WeeklyLimitStatus{Accounts: []model.WeeklyLimitAccount{}})
		case r.URL.Path == "/api/runner/next":
			time.Sleep(10 * time.Millisecond)
			_ = json.NewEncoder(w).Encode(model.RunnerWork{Kind: "none"})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *wlFixture) runner() *Runner {
	return &Runner{
		Client:           NewClient(f.srv.URL, f.srv.Client()),
		CswapBin:         f.cswap,
		ClaudeConfigDirs: []string{filepath.Join(f.configRoot, "*")},
		WeeklyLimitNow:   func() time.Time { return f.now },
	}
}

func (f *wlFixture) writeJSON(v any) {
	f.t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(f.cswapOut, b, 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func wlAccount(email, fetched string, pct float64) map[string]any {
	return map[string]any{
		"number": 3, "email": email, "usageStatus": "ok",
		"usage": map[string]any{"sevenDay": map[string]any{
			"pct": pct, "resetsAt": "2027-01-07T20:00:00+00:00",
		}},
		"usageFetchedAt": fetched,
	}
}

// writeCswap prints an unreadable account and a readable one.
func (f *wlFixture) writeCswap(fetched time.Time, pct float64) {
	f.t.Helper()
	f.writeJSON(map[string]any{"schemaVersion": 1, "accounts": []map[string]any{
		{"number": 1, "email": "hola@grillermo.com", "usageStatus": "relogin_required", "usage": nil},
		wlAccount(wlEmail, fetched.Format(time.RFC3339), pct),
	}})
}

// poll runs one poll and returns the single reading it posted.
func (f *wlFixture) poll(r *Runner) model.WeeklyLimitReading {
	f.t.Helper()
	before := len(f.posted)
	if err := r.PollWeeklyLimits(context.Background()); err != nil {
		f.t.Fatal(err)
	}
	if len(f.posted) != before+1 || len(f.posted[before].Readings) != 1 {
		f.t.Fatalf("posted = %+v, want one new reading", f.posted[before:])
	}
	return f.posted[before].Readings[0]
}

func wantReading(t *testing.T, rd model.WeeklyLimitReading, since, readAt time.Time, pct, weight float64) {
	t.Helper()
	if rd.Account != wlEmail || !rd.Since.Equal(since) || !rd.ReadAt.Equal(readAt) || rd.Pct != pct ||
		math.Abs(rd.WeightUSD-weight) > 1e-6 {
		t.Fatalf("reading = %+v, want since=%s read_at=%s pct=%g weight=%g", rd, since, readAt, pct, weight)
	}
}

func TestPollWeeklyLimitsReadsCswapSkipsUnreadableAndComputesWeight(t *testing.T) {
	f := newWLFixture(t)
	r := f.runner()

	// Baseline: no previous reading, so the window is empty.
	f.writeCswap(wlT1, 10)
	wantReading(t, f.poll(r), wlT1, wlT1, 10, 0)

	// The same usageFetchedAt posts nothing.
	if err := r.PollWeeklyLimits(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(f.posted) != 1 {
		t.Fatalf("duplicate fetchedAt posted: %d posts", len(f.posted))
	}

	// A failed PUT must not advance the last read time.
	f.now = wlT2
	f.writeCswap(wlT2, 20)
	f.putCode = 500
	if err := r.PollWeeklyLimits(context.Background()); err == nil {
		t.Fatal("expected error when PUT returns 500")
	}
	f.putCode = 0
	wantReading(t, f.poll(r), wlT1, wlT2, 20, 4)
}

func TestPollWeeklyLimitsResumesFromTheServerAfterARestart(t *testing.T) {
	f := newWLFixture(t)
	f.lastRead, f.now = wlT1, wlT2
	f.writeCswap(wlT2, 20)
	wantReading(t, f.poll(f.runner()), wlT1, wlT2, 20, 4)
}

// When the server cannot say where the last reading was, the weight is unknown (Since = ReadAt),
// and the seeding is tried again at the next poll.
func TestPollWeeklyLimitsWithoutASeedSendsAnEmptyWindow(t *testing.T) {
	f := newWLFixture(t)
	f.lastRead, f.now, f.getCode = wlT1, wlT2, 500
	r := f.runner()

	f.writeJSON(map[string]any{"accounts": []any{}})
	if err := r.PollWeeklyLimits(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.getCode = 0 // the retry finds the reading at T1
	f.writeCswap(wlT2, 20)
	wantReading(t, f.poll(r), wlT1, wlT2, 20, 4)

	f2 := newWLFixture(t)
	f2.lastRead, f2.now, f2.getCode = wlT1, wlT2, 500
	f2.writeCswap(wlT2, 20)
	wantReading(t, f2.poll(f2.runner()), wlT2, wlT2, 20, 0)
}

func TestPollWeeklyLimitsClampsAFutureFetchTime(t *testing.T) {
	f := newWLFixture(t)
	f.now = wlT1.Add(123456789 * time.Nanosecond)
	f.writeCswap(wlT1.Add(48*time.Hour), 10)
	now := wlT1.Add(123 * time.Millisecond) // the server keeps milliseconds
	wantReading(t, f.poll(f.runner()), now, now, 10, 0)
}

func TestPollWeeklyLimitsLeavesOutWhatTheServerWouldRefuse(t *testing.T) {
	f := newWLFixture(t)
	noReset := wlAccount("noreset@x.com", "", 10)
	noReset["usage"] = map[string]any{"sevenDay": map[string]any{"pct": 10, "resetsAt": ""}}
	f.writeJSON(map[string]any{"accounts": []map[string]any{
		wlAccount("high@x.com", "", 1001),
		wlAccount("low@x.com", "", -1),
		wlAccount("two words@x.com", "", 10),
		wlAccount(strings.Repeat("a", 320)+"@x.com", "", 10),
		noReset,
		wlAccount(wlEmail, "not a time", 10), // read now
		wlAccount(wlEmail, "", 11),           // listed twice: only the first counts
	}})
	wantReading(t, f.poll(f.runner()), wlT1, wlT1, 10, 0)
}

func TestPollWeeklyLimitsSendsAnImpossibleWeightAsUnknown(t *testing.T) {
	f := newWLFixture(t)
	if err := os.WriteFile(f.transcript, []byte(fmt.Sprintf(
		`{"type":"assistant","timestamp":"2027-01-01T10:15:00Z","message":{"id":"m1","model":"claude-opus-5-6","usage":{"input_tokens":%d}}}`+"\n",
		int64(4_000_000_000_000))), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(f.transcript, wlT2, wlT2); err != nil {
		t.Fatal(err)
	}
	f.lastRead, f.now = wlT1, wlT2
	f.writeCswap(wlT2, 20)
	wantReading(t, f.poll(f.runner()), wlT2, wlT2, 20, 0)
}

// A batch the server refuses is dropped, not sent again and again.
func TestPollWeeklyLimitsDropsARefusedBatch(t *testing.T) {
	f := newWLFixture(t)
	r := f.runner()
	f.writeCswap(wlT1, 10)
	f.putCode = 422
	if err := r.PollWeeklyLimits(context.Background()); err == nil {
		t.Fatal("expected the refusal to be reported")
	}
	f.putCode = 0
	if err := r.PollWeeklyLimits(context.Background()); err != nil || len(f.posted) != 1 {
		t.Fatalf("refused reading sent again: err=%v posts=%d", err, len(f.posted))
	}
	f.now = wlT2
	f.writeCswap(wlT2, 20)
	wantReading(t, f.poll(r), wlT1, wlT2, 20, 4)
}

func TestPollWeeklyLimitsKeepsItsPlaceWhenTranscriptsCannotBeRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	f := newWLFixture(t)
	f.lastRead, f.now = wlT1, wlT2
	r := f.runner()
	f.writeCswap(wlT2, 20)
	if err := os.Chmod(f.transcript, 0); err != nil {
		t.Fatal(err)
	}
	if err := r.PollWeeklyLimits(context.Background()); err == nil || len(f.posted) != 0 {
		t.Fatalf("err=%v posted=%+v, want an error and no reading", err, f.posted)
	}
	if err := os.Chmod(f.transcript, 0o600); err != nil {
		t.Fatal(err)
	}
	f.now = wlT3
	f.writeCswap(wlT3, 30)
	wantReading(t, f.poll(r), wlT1, wlT3, 30, 4)
}

func TestWeeklyLimitLoopLogsARepeatedFailureOnce(t *testing.T) {
	var last string
	var lines []string
	logf := func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	boom := fmt.Errorf("boom")
	for _, err := range []error{boom, boom, nil, nil, boom} {
		logChange(logf, &last, err)
	}
	if len(lines) != 3 {
		t.Fatalf("logged %q, want failure, recovery, failure", lines)
	}
}

// Stopping lets a running cswap finish (it may be saving a refreshed token) and waits for it.
func TestStopWeeklyLimitsWaitsForCswap(t *testing.T) {
	f := newWLFixture(t)
	dir := t.TempDir()
	started, done := filepath.Join(dir, "started"), filepath.Join(dir, "done")
	r := f.runner()
	r.CswapBin = writeScript(t, filepath.Join(dir, "cswap"),
		"touch "+started+"\nsleep 0.3\ntouch "+done+"\necho '{\"accounts\":[]}'\n")
	stop := r.startWeeklyLimits(context.Background())
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("cswap never started")
		}
	}
	stop()
	if _, err := os.Stat(done); err != nil {
		t.Fatal("stop returned before cswap finished")
	}
}

func TestWeeklyLimitsAreOffWithoutCswap(t *testing.T) {
	f := newWLFixture(t)
	r := f.runner()
	r.CswapBin = ""
	if err := r.PollWeeklyLimits(context.Background()); err != nil || len(f.posted) != 0 {
		t.Fatalf("err=%v posted=%+v", err, f.posted)
	}
	r.startWeeklyLimits(context.Background())()
}

// script replaces the fixture's cswap with body.
func (f *wlFixture) script(body string) string {
	f.t.Helper()
	return writeScript(f.t, filepath.Join(f.t.TempDir(), "cswap"), body)
}

// waitPID waits for a script to write a process id to path.
func waitPID(t *testing.T, path string) int {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		b, err := os.ReadFile(path)
		if pid, perr := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && perr == nil {
			return pid
		}
	}
	t.Fatalf("no pid in %s", path)
	return 0
}

// A signal to the runner's process group (Ctrl-C, a closed tmux pane) must not reach cswap.
func TestCswapRunsInItsOwnProcessGroup(t *testing.T) {
	f := newWLFixture(t)
	pidFile := filepath.Join(t.TempDir(), "pid")
	r := f.runner()
	r.CswapBin = f.script("echo $$ > " + pidFile + "\nsleep 0.5\necho '{\"accounts\":[]}'\n")
	done := make(chan error, 1)
	go func() { done <- r.PollWeeklyLimits(context.Background()) }()
	pid := waitPID(t, pidFile)
	pgid, err := syscall.Getpgid(pid)
	if err != nil || pgid != pid {
		t.Errorf("cswap %d is in process group %d (err %v), want its own", pid, pgid, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestCswapTimeoutKillsItsWholeGroup(t *testing.T) {
	f := newWLFixture(t)
	pidFile := filepath.Join(t.TempDir(), "child")
	r := f.runner()
	r.cswapTimeout = 300 * time.Millisecond
	r.CswapBin = f.script("sleep 20 &\necho $! > " + pidFile + "\nwait\n")
	if err := r.PollWeeklyLimits(context.Background()); err == nil {
		t.Fatal("expected the timeout to be reported")
	}
	pid := waitPID(t, pidFile)
	for deadline := time.Now().Add(5 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatal("cswap's child outlived the timeout")
		}
	}
}

// A child that keeps cswap's output open does not spoil the complete reply.
func TestPollWeeklyLimitsKeepsTheOutputWhenAChildHoldsThePipes(t *testing.T) {
	f := newWLFixture(t)
	f.writeCswap(wlT1, 10)
	r := f.runner()
	r.CswapBin = f.script("sleep 3 &\ncat " + f.cswapOut + "\n")
	wantReading(t, f.poll(r), wlT1, wlT1, 10, 0)
}

func TestPollWeeklyLimitsReportsWhenNoListedAccountIsUsable(t *testing.T) {
	relogin := map[string]any{"email": "a@x.com", "usageStatus": "relogin_required", "usage": nil}
	renamedWindow := wlAccount("b@x.com", "", 10)
	renamedWindow["usage"] = map[string]any{"weekly": map[string]any{"pct": 10}}
	renamedPct := wlAccount("c@x.com", "", 10)
	renamedPct["usage"] = map[string]any{"sevenDay": map[string]any{"percent": 10, "resetsAt": "2027-01-07T20:00:00Z"}}
	for name, c := range map[string]struct {
		out  any
		want string // "": no error
	}{
		"all logged out":    {map[string]any{"accounts": []any{relogin, relogin}}, "relogin_required: 2"},
		"no sevenDay":       {map[string]any{"accounts": []any{relogin, renamedWindow}}, "ok but unreadable: 1"},
		"no pct":            {map[string]any{"accounts": []any{renamedPct}}, "ok but unreadable: 1"},
		"no accounts field": {map[string]any{"profiles": []any{}}, "no accounts field"},
		"no accounts":       {map[string]any{"accounts": []any{}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := newWLFixture(t)
			f.writeJSON(c.out)
			err := f.runner().PollWeeklyLimits(context.Background())
			if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
			if len(f.posted) != 0 {
				t.Fatalf("posted %+v", f.posted)
			}
		})
	}
}

// Run starts the poller and, returning for a new binary (its context still live), waits for it.
func TestRunStartsAndStopsTheWeeklyLimitPoller(t *testing.T) {
	f := newWLFixture(t)
	dir := t.TempDir()
	started, done := filepath.Join(dir, "started"), filepath.Join(dir, "done")
	r := f.runner()
	r.CswapBin = f.script("touch " + started + "\nsleep 0.3\ntouch " + done + "\necho '{\"accounts\":[]}'\n")
	r.BinaryReplaced = func() bool {
		_, err := os.Stat(started)
		return err == nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := r.Run(ctx); !errors.Is(err, ErrBinaryReplaced) {
		t.Fatalf("Run = %v", err)
	}
	if _, err := os.Stat(done); err != nil {
		t.Fatal("Run returned before the poll in flight finished")
	}
}
