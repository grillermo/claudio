package lifecycle

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"
)

// recorder counts the calls the machine makes.
type recorder struct {
	NopHooks
	from, to  Status
	setCalls  int
	holdCalls int
	exitHold  int
	released  []Status
}

func (r *recorder) SetStatus(_ context.Context, from, to Status) error {
	r.setCalls++
	r.from, r.to = from, to
	return nil
}
func (r *recorder) OnHold(context.Context, time.Duration) error { r.holdCalls++; return nil }
func (r *recorder) OnExitHold(context.Context) error            { r.exitHold++; return nil }
func (r *recorder) OnReleased(_ context.Context, to Status) error {
	r.released = append(r.released, to)
	return nil
}

// matrix is the expected table: row key -> trigger -> destination. "on_hold:<prev>" rows are
// keyed by prev_status. Everything not listed must be refused.
var matrix = map[string]map[Trigger]Status{
	"draft":          {Approve: Queued, Cancel: Cancelled, Hold: OnHold},
	"queued":         {ForceRun: Queued, MoveToDraft: Draft, Cancel: Cancelled, Hold: OnHold, Claim: Running, LaunchFailed: NeedsReview},
	"on_hold:draft":  {Approve: Queued, Cancel: Cancelled, Hold: OnHold, Release: Draft},
	"on_hold:":       {Approve: Queued, Cancel: Cancelled, Hold: OnHold, Release: Draft},
	"on_hold:queued": {ForceRun: OnHold, MoveToDraft: Draft, Cancel: Cancelled, Hold: OnHold, Release: Queued},
	"on_hold:junk":   {Cancel: Cancelled, Hold: OnHold, Release: Draft},
	"running":        {Complete: Completing, SessionLost: NeedsReview, Cancel: Cancelled},
	"completing":     {Merged: Done, MergeFailed: NeedsReview},
	"needs_review":   {RetryMerge: Completing, Resolve: Done},
	"done":           {},
	"cancelled":      {},
}

func rowFor(key string) Row {
	var status, prev string
	for i := range key {
		if key[i] == ':' {
			status, prev = key[:i], key[i+1:]
			break
		}
	}
	if status == "" {
		status = key
	}
	return Row{Status: Status(status), PrevStatus: Status(prev)}
}

func TestMatrixExhaustive(t *testing.T) {
	for key, allowed := range matrix {
		row := rowFor(key)
		for _, trig := range AllTriggers {
			t.Run(fmt.Sprintf("%s/%s", key, trig), func(t *testing.T) {
				rec := &recorder{}
				err := New(row, rec).FireCtx(context.Background(), trig, Args{Lease: time.Minute})
				want, ok := allowed[trig]
				if !ok {
					if err == nil {
						t.Fatalf("%s from %s must be refused", trig, key)
					}
					if rec.setCalls != 0 {
						t.Fatalf("a refused trigger must not call SetStatus")
					}
					return
				}
				if err != nil {
					t.Fatalf("%s from %s: %v", trig, key, err)
				}
				internal := (row.Status == OnHold && trig == Hold) || trig == ForceRun
				switch {
				case internal && rec.setCalls != 0:
					t.Fatalf("an internal %s must not call SetStatus, got %d", trig, rec.setCalls)
				case !internal && (rec.setCalls != 1 || rec.to != want || rec.from != row.Status):
					t.Fatalf("SetStatus calls=%d %s->%s, want 1 %s->%s", rec.setCalls, rec.from, rec.to, row.Status, want)
				}
			})
		}
	}
}

func TestPermittedAllMatchesMatrix(t *testing.T) {
	for key, allowed := range matrix {
		got := PermittedAll(rowFor(key))
		var want []Trigger
		for _, trig := range AllTriggers {
			if _, ok := allowed[trig]; ok {
				want = append(want, trig)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: PermittedAll = %v, want %v", key, got, want)
		}
	}
}

func TestPermittedButtons(t *testing.T) {
	cases := map[string][]Trigger{
		"draft":          {Approve, Cancel},
		"on_hold:draft":  {Approve, Cancel},
		"on_hold:":       {Approve, Cancel},
		"queued":         {ForceRun, MoveToDraft, Cancel},
		"on_hold:queued": {ForceRun, MoveToDraft, Cancel},
		"running":        {Complete, Cancel},
		"needs_review":   {RetryMerge, Resolve},
		"completing":     nil,
		"done":           nil,
		"cancelled":      nil,
		"on_hold:junk":   {Cancel},
	}
	for key, want := range cases {
		if got := Permitted(rowFor(key)); !slices.Equal(got, want) {
			t.Errorf("%s: Permitted = %v, want %v", key, got, want)
		}
	}
}

func TestReleaseRunsExitAndEntryHooks(t *testing.T) {
	rec := &recorder{}
	if err := New(Row{Status: OnHold, PrevStatus: Draft}, rec).FireCtx(context.Background(), Release, Args{}); err != nil {
		t.Fatal(err)
	}
	if rec.exitHold != 1 || len(rec.released) != 1 || rec.released[0] != Draft {
		t.Fatalf("exit=%d released=%v", rec.exitHold, rec.released)
	}
}

func TestHoldRefreshOnHoldCallsOnHoldOnly(t *testing.T) {
	rec := &recorder{}
	if err := New(Row{Status: OnHold, PrevStatus: Queued}, rec).FireCtx(context.Background(), Hold, Args{Lease: time.Minute}); err != nil {
		t.Fatal(err)
	}
	if rec.holdCalls != 1 || rec.setCalls != 0 || rec.exitHold != 0 {
		t.Fatalf("hold=%d set=%d exit=%d", rec.holdCalls, rec.setCalls, rec.exitHold)
	}
}

func TestHookErrorIsReturned(t *testing.T) {
	boom := fmt.Errorf("boom")
	h := &failingDone{err: boom}
	if err := New(Row{Status: Completing}, h).FireCtx(context.Background(), Merged, Args{}); err == nil {
		t.Fatal("an entry hook error must come back from FireCtx")
	}
}

type failingDone struct {
	NopHooks
	err error
}

func (f *failingDone) OnDone(context.Context, []string) error { return f.err }

// hookLog records which hooks ran and what they received.
type hookLog struct {
	NopHooks
	claim      ClaimArgs
	claims     int
	summary    string
	completing int
	errText    string
	needsRev   int
	cleared    int
	cancelled  int
	holds      int
	done       int
	commits    []string
}

func (h *hookLog) OnClaim(_ context.Context, a ClaimArgs) error { h.claims++; h.claim = a; return nil }
func (h *hookLog) OnCompleting(_ context.Context, s string) error {
	h.completing++
	h.summary = s
	return nil
}
func (h *hookLog) OnNeedsReview(_ context.Context, e string) error {
	h.needsRev++
	h.errText = e
	return nil
}
func (h *hookLog) ClearError(context.Context) error            { h.cleared++; return nil }
func (h *hookLog) OnCancelled(context.Context) error           { h.cancelled++; return nil }
func (h *hookLog) OnHold(context.Context, time.Duration) error { h.holds++; return nil }
func (h *hookLog) OnDone(_ context.Context, commits []string) error {
	h.done++
	h.commits = commits
	return nil
}

func TestHooksReceiveTheirArguments(t *testing.T) {
	ctx := context.Background()
	fire := func(row Row, trig Trigger, a Args) *hookLog {
		t.Helper()
		h := &hookLog{}
		if err := New(row, h).FireCtx(ctx, trig, a); err != nil {
			t.Fatalf("%s from %s: %v", trig, row.Status, err)
		}
		return h
	}

	claim := ClaimArgs{RunnerMachine: "m", WorktreePath: "/w", Branch: "b", TmuxSession: "s"}
	if h := fire(Row{Status: Queued}, Claim, Args{Claim: claim}); h.claims != 1 || h.claim != claim {
		t.Errorf("OnClaim calls=%d got %+v, want %+v", h.claims, h.claim, claim)
	}
	if h := fire(Row{Status: Running}, Complete, Args{Summary: "  done it \n"}); h.completing != 1 || h.summary != "done it" {
		t.Errorf("OnCompleting calls=%d summary=%q, want trimmed", h.completing, h.summary)
	}
	if h := fire(Row{Status: Running}, SessionLost, Args{Error: "gone"}); h.needsRev != 1 || h.errText != "gone" {
		t.Errorf("OnNeedsReview calls=%d err=%q", h.needsRev, h.errText)
	}
	if h := fire(Row{Status: NeedsReview}, Resolve, Args{}); h.cleared != 1 {
		t.Errorf("ClearError calls=%d on leaving needs_review, want 1", h.cleared)
	}
	if h := fire(Row{Status: Draft}, Cancel, Args{}); h.cancelled != 1 {
		t.Errorf("OnCancelled calls=%d, want 1", h.cancelled)
	}
	for _, from := range []Status{Draft, Queued} {
		if h := fire(Row{Status: from}, Hold, Args{Lease: time.Minute}); h.holds != 1 {
			t.Errorf("OnHold calls=%d entering on_hold from %s, want 1", h.holds, from)
		}
	}
	commits := []string{"a1b2c3", "d4e5f6"}
	if h := fire(Row{Status: Completing}, Merged, Args{Commits: commits}); h.done != 1 || !slices.Equal(h.commits, commits) {
		t.Errorf("OnDone calls=%d commits=%v, want 1 and %v", h.done, h.commits, commits)
	}
}
