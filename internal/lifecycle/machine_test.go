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
	"queued":         {MoveToDraft: Draft, Cancel: Cancelled, Hold: OnHold, Claim: Running, LaunchFailed: NeedsReview},
	"on_hold:draft":  {Approve: Queued, Cancel: Cancelled, Hold: OnHold, Release: Draft},
	"on_hold:":       {Approve: Queued, Cancel: Cancelled, Hold: OnHold, Release: Draft},
	"on_hold:queued": {MoveToDraft: Draft, Cancel: Cancelled, Hold: OnHold, Release: Queued},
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
				internal := row.Status == OnHold && trig == Hold
				switch {
				case internal && rec.setCalls != 0:
					t.Fatalf("internal hold must not call SetStatus, got %d", rec.setCalls)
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
		"queued":         {MoveToDraft, Cancel},
		"on_hold:queued": {MoveToDraft, Cancel},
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

func (f *failingDone) OnDone(context.Context) error { return f.err }
