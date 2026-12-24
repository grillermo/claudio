package usage

import (
	"errors"
	"os"
	"testing"
	"time"

	"claudio/internal/usage/usagetest"
)

const agyTime = "2026-12-22 19:28:24.587093672+00:00"

func neon(in, out, cacheRead, peak uint64) []byte {
	return usagetest.Blob(usagetest.Call{Model: "gemini-4-neon", In: in, Out: out, CacheRead: cacheRead, Peak: peak, Window: 512000})
}

func TestParseAgyConversationSumsCallsAndSkipsBadBlobs(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	d.Add(t, "c1", "", "/w/task-1", agyTime,
		neon(1000, 100, 500, 2000),
		[]byte{0xff, 0xff, 0xff}, // not protobuf at all
		[]byte{0x10, 0x01},       // valid protobuf, but no usage message
		neon(200, 50, 1500, 3500),
		neon(300, 25, 0, 3000),
	)

	run, err := ParseAgyConversation(d.ConversationPath("c1"))
	if err != nil {
		t.Fatal(err)
	}
	if run.Agent != "agy" || run.Source != "agy-gen-metadata" || run.SourceRef != "c1" {
		t.Fatalf("identity = %q %q %q", run.Agent, run.Source, run.SourceRef)
	}
	if run.InputTokens != 1500 || run.OutputTokens != 175 || run.CacheReadTokens != 2000 || run.CacheWriteTokens != 0 {
		t.Fatalf("tokens in/out/cr/cw = %d/%d/%d/%d", run.InputTokens, run.OutputTokens, run.CacheReadTokens, run.CacheWriteTokens)
	}
	if run.APICalls != 3 || run.PeakContextTokens != 3500 || run.ContextWindow != 512000 {
		t.Fatalf("calls/peak/window = %d/%d/%d", run.APICalls, run.PeakContextTokens, run.ContextWindow)
	}
	if run.Model != "gemini-4-neon" || run.Effort != "" || run.CostUSD != nil || run.Complete {
		t.Fatalf("model/effort/cost/complete = %q %q %v %v", run.Model, run.Effort, run.CostUSD, run.Complete)
	}
	if len(run.Usage) != 1 || run.Usage[0].Model != "gemini-4-neon" || run.Usage[0].APICalls != 3 ||
		run.Usage[0].InputTokens != 1500 || run.Usage[0].PeakContextTokens != 3500 {
		t.Fatalf("usage = %+v", run.Usage)
	}
}

func TestParseAgyConversationMixedModelsMainModelHasMostCalls(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	d.Add(t, "c1", "", "/w/task-1", agyTime,
		usagetest.Blob(usagetest.Call{Model: "claude-sonnet-5-5-medium", In: 10, Out: 5, Peak: 100, Window: 1000000}),
		neon(20, 6, 0, 200),
		neon(30, 7, 0, 300),
	)
	run, err := ParseAgyConversation(d.ConversationPath("c1"))
	if err != nil {
		t.Fatal(err)
	}
	if run.Model != "gemini-4-neon" {
		t.Fatalf("main model = %q, want the model with most calls", run.Model)
	}
	if len(run.Usage) != 2 || run.InputTokens != 60 || run.ContextWindow != 1000000 {
		t.Fatalf("usage rows %d, input %d, window %d", len(run.Usage), run.InputTokens, run.ContextWindow)
	}
}

func TestParseAgyConversationReadsEffortFromModelSuffix(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	d.Add(t, "c1", "", "/w/task-1", agyTime,
		usagetest.Blob(usagetest.Call{Model: "claude-sonnet-5-5-medium", In: 1, Out: 1, Peak: 1, Window: 1}))
	run, err := ParseAgyConversation(d.ConversationPath("c1"))
	if err != nil {
		t.Fatal(err)
	}
	if run.Effort != "medium" {
		t.Fatalf("effort = %q, want medium", run.Effort)
	}
}

func TestParseAgyConversationNoUsableBlobs(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	d.Add(t, "c1", "", "/w/task-1", agyTime, []byte{0xff, 0xff})
	if _, err := ParseAgyConversation(d.ConversationPath("c1")); !errors.Is(err, ErrNoUsage) {
		t.Fatalf("err = %v, want ErrNoUsage", err)
	}
}

func TestParseAgyConversationIsReadOnly(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	d.Add(t, "c1", "", "/w/task-1", agyTime, neon(1, 1, 0, 1))
	path := d.ConversationPath("c1")
	before, _ := os.Stat(path)

	if _, err := ParseAgyConversation(path); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(path)
	if before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		t.Fatalf("database changed: %v -> %v", before, after)
	}

	missing := d.ConversationPath("nope")
	if _, err := ParseAgyConversation(missing); err == nil {
		t.Fatal("a missing database must be an error")
	}
	if _, err := os.Stat(missing); err == nil {
		t.Fatal("a missing database must not be created")
	}
}

func TestEffortFromModel(t *testing.T) {
	for model, want := range map[string]string{
		"claude-sonnet-5-5-medium": "medium",
		"gemini-4-neon-high":       "high",
		"gemini-4-neon":            "",
		"gemini-4-neon-xhigh":      "xhigh",
		"":                         "",
	} {
		if got := effortFromModel(model); got != want {
			t.Errorf("effortFromModel(%q) = %q, want %q", model, got, want)
		}
	}
}

func TestFindAgyConversationsMatchesTheExactWorktreeAndItsChildren(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	d.Add(t, "other19", "", "/w/task-19", agyTime, neon(1, 1, 0, 1))
	d.Add(t, "root197", "", "/w/task-197", agyTime, neon(1, 1, 0, 1))
	d.Add(t, "child1", "root197", "/w/elsewhere", "2026-12-22 19:30:00.5+00:00", neon(1, 1, 0, 1))
	d.Add(t, "grandchild", "child1", "/w/elsewhere", agyTime, neon(1, 1, 0, 1))
	d.Add(t, "stranger", "other19", "/w/task-19", agyTime, neon(1, 1, 0, 1))

	got, err := FindAgyConversations(d.Dir+"/conversation_summaries.db", "/w/task-197")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range got {
		ids = append(ids, c.ID)
	}
	want := []string{"root197", "child1", "grandchild"}
	if len(ids) != 3 || ids[0] != want[0] || ids[1] != want[1] || ids[2] != want[2] {
		t.Fatalf("ids = %v, want %v (task-19 must not match task-197)", ids, want)
	}
	if got[1].ParentID != "root197" || got[1].LastModified.IsZero() {
		t.Fatalf("child = %+v", got[1])
	}
}

func TestFindAgyConversationsNothingForAnUnknownWorktree(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	d.Add(t, "root197", "", "/w/task-197", agyTime, neon(1, 1, 0, 1))
	got, err := FindAgyConversations(d.Dir+"/conversation_summaries.db", "/w/task-5")
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v; want none", got, err)
	}
}

func TestFindAgyConversationsMissingSummariesIsAnError(t *testing.T) {
	if _, err := FindAgyConversations(t.TempDir()+"/conversation_summaries.db", "/w/task-1"); err == nil {
		t.Fatal("want an error when agy has no summaries database")
	}
}
func TestCollectAgyFoldsSubagentsIntoTheirRoot(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	d.Add(t, "root1", "", "/w/task-7", "2026-12-22 19:00:00+00:00",
		neon(1000, 100, 500, 2000), neon(200, 50, 1500, 3500))
	d.Add(t, "sub1", "root1", "/w/task-7", "2026-12-22 19:20:00+00:00",
		usagetest.Blob(usagetest.Call{Model: "claude-sonnet-5-5-medium", In: 40, Out: 8, CacheRead: 4, Peak: 9000, Window: 1000000}))
	d.Add(t, "sub2", "root1", "/w/task-7", "2026-12-22 19:10:00+00:00",
		neon(7, 3, 0, 100))
	d.Add(t, "emptysub", "root1", "/w/task-7", "2026-12-22 19:11:00+00:00") // no calls yet

	now := time.Date(2026, 12, 22, 21, 0, 0, 0, time.UTC)
	runs, err := CollectAgy(d.Dir, "/w/task-7", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 {
		t.Fatalf("runs = %d, want 1", len(runs))
	}
	r := runs[0]
	if r.SourceRef != "root1" || r.Subagents != 2 {
		t.Fatalf("ref %q subagents %d, want root1 and 2 (the empty one is not counted)", r.SourceRef, r.Subagents)
	}
	if r.APICalls != 2 || r.PeakContextTokens != 3500 {
		t.Fatalf("headline calls/peak = %d/%d, want the root's 2/3500", r.APICalls, r.PeakContextTokens)
	}
	if r.InputTokens != 1000+200+40+7 || r.OutputTokens != 100+50+8+3 || r.CacheReadTokens != 500+1500+4 {
		t.Fatalf("tokens in/out/cr = %d/%d/%d", r.InputTokens, r.OutputTokens, r.CacheReadTokens)
	}
	if len(r.Usage) != 2 {
		t.Fatalf("usage rows = %+v", r.Usage)
	}
	var neonRow, sonnetRow bool
	for _, u := range r.Usage {
		switch u.Model {
		case "gemini-4-neon":
			neonRow = u.InputTokens == 1207 && u.APICalls == 3
		case "claude-sonnet-5-5-medium":
			sonnetRow = u.InputTokens == 40 && u.PeakContextTokens == 9000
		}
	}
	if !neonRow || !sonnetRow {
		t.Fatalf("usage rows not folded as expected: %+v", r.Usage)
	}
	wantEnd := time.Date(2026, 12, 22, 19, 20, 0, 0, time.UTC)
	if !r.EndedAt.Equal(wantEnd) || !r.StartedAt.IsZero() {
		t.Fatalf("ended %v started %v, want the newest modification and a zero start", r.EndedAt, r.StartedAt)
	}
	if !r.Complete {
		t.Fatal("idle for 1h40m: want Complete")
	}
}

func TestCollectAgyRecentConversationIsNotComplete(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	d.Add(t, "root1", "", "/w/task-7", "2026-12-22 19:00:00+00:00", neon(1, 1, 0, 1))
	runs, err := CollectAgy(d.Dir, "/w/task-7", time.Date(2026, 12, 22, 19, 30, 0, 0, time.UTC))
	if err != nil || len(runs) != 1 || runs[0].Complete {
		t.Fatalf("runs %+v err %v; want one incomplete run", runs, err)
	}
}

func TestCollectAgyNothingFound(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	runs, err := CollectAgy(d.Dir, "/w/task-404", time.Now())
	if err != nil || len(runs) != 0 {
		t.Fatalf("runs %v err %v, want none", runs, err)
	}
	// a data dir that does not exist is "nothing found", not an error: agy may never have run here
	runs, err = CollectAgy(t.TempDir()+"/absent", "/w/task-404", time.Now())
	if err != nil || len(runs) != 0 {
		t.Fatalf("absent dir: runs %v err %v, want none", runs, err)
	}
}

func TestCollectAgyRootWithoutAConversationFileIsSkipped(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	d.Add(t, "gone", "", "/w/task-7", agyTime, neon(1, 1, 0, 1))
	if err := os.Remove(d.ConversationPath("gone")); err != nil {
		t.Fatal(err)
	}
	runs, err := CollectAgy(d.Dir, "/w/task-7", time.Now())
	if err != nil || len(runs) != 0 {
		t.Fatalf("runs %v err %v, want none", runs, err)
	}
}
