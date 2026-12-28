package store

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"claudio/internal/model"
)

func addDraft(t *testing.T, s *Store, app string) int64 {
	t.Helper()
	task, err := s.CreateTask(model.CreateTaskRequest{App: app, Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	return task.ID
}

// waitingOrder lists the drafts that wait to be placed as the app does: by placement_order.
func waitingOrder(t *testing.T, s *Store) []int64 {
	t.Helper()
	ts, err := s.queryTasks(`WHERE t.status != 'cancelled'`)
	if err != nil {
		t.Fatal(err)
	}
	ts = slices.DeleteFunc(ts, func(t model.Task) bool { return t.PlacementOrder == 0 })
	slices.SortFunc(ts, func(a, b model.Task) int { return int(a.PlacementOrder - b.PlacementOrder) })
	var ids []int64
	for _, task := range ts {
		ids = append(ids, task.ID)
	}
	return ids
}

func setPlacement(t *testing.T, s *Store, ids ...int64) (changed []model.Task) {
	t.Helper()
	if _, changed, err := s.SetPlacementOrder(ids); err != nil {
		t.Fatal(err)
	} else {
		return changed
	}
	return nil
}

func claim(t *testing.T, s *Store) model.OrchestrateJob {
	t.Helper()
	job, err := s.ClaimOrchestrateJob("pc", time.Hour)
	if err != nil || job == nil {
		t.Fatalf("claim: %+v, %v", job, err)
	}
	return *job
}

// place ends job's pass as one that placed its draft.
func place(t *testing.T, s *Store, job model.OrchestrateJob) {
	t.Helper()
	if _, err := s.ApplySuggestions(job.App, model.SuggestionsRequest{JobID: job.ID, ReplaceTaskID: &job.PlaceTaskID,
		NewTasks: []model.SuggestedTask{{ClientID: "a", Title: "A", Prompt: "a",
			Placement: &model.Placement{Mode: model.PlacementIndependent, NewProjectTitle: "New thing", Reason: "r"}}}}); err != nil {
		t.Fatal(err)
	}
}

func TestSetPlacementOrder(t *testing.T) {
	s, _ := newStore(t)
	a, b, c, d := addDraft(t, s, "claudio"), addDraft(t, s, "mema"), addDraft(t, s, "claudio"), addDraft(t, s, "mema")
	check := func(want ...int64) {
		t.Helper()
		if got := waitingOrder(t, s); !slices.Equal(got, want) {
			t.Fatalf("order %v, want %v", got, want)
		}
	}
	check(a, b, c, d)
	before, _ := s.GetTask(d)
	if changed := setPlacement(t, s, d, a, b, c); len(changed) != 4 {
		t.Fatalf("changed %d", len(changed))
	}
	check(d, a, b, c)
	if after, _ := s.GetTask(d); after.Revision != before.Revision || after.Priority != 0 {
		t.Fatalf("an order is not an edit nor a priority: %+v", after)
	}
	if changed := setPlacement(t, s, d, a, b, c); len(changed) != 0 {
		t.Fatalf("the same order changed %d", len(changed))
	}

	// A list of one app's drafts leaves the others where they are.
	setPlacement(t, s, c, a)
	check(d, c, b, a)

	e := addDraft(t, s, "claudio")
	check(d, c, b, a, e)

	// A held draft and an unknown one are left out. The held one comes back to its place.
	if _, err := s.HoldTask(c, 0); err != nil {
		t.Fatal(err)
	}
	check(d, b, a, e)
	got, _, err := s.SetPlacementOrder([]int64{9999, e, c, d})
	if err != nil || len(got) != 2 || got[0].ID != e || got[1].ID != d {
		t.Fatalf("answered %+v, %v", got, err)
	}
	if _, err := s.ReleaseTask(c); err != nil {
		t.Fatal(err)
	}
	check(e, c, b, a, d)

	// Neither an approved task nor one an earlier pass gave up on is in the order.
	queued := model.TaskStatusQueued
	if _, err := s.UpdateTask(e, model.UpdateTaskRequest{Status: &queued}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE tasks SET orchestrator_needed=0, orchestrator_error='boom' WHERE id=?`, b); err != nil {
		t.Fatal(err)
	}
	check(c, a, d)
}

func TestTheTopDraftIsPlacedFirst(t *testing.T) {
	s, _ := newStore(t)
	addDraft(t, s, "claudio")
	m1, m2 := addDraft(t, s, "mema"), addDraft(t, s, "mema")
	c1 := waitingOrder(t, s)[0]
	setPlacement(t, s, m2, c1, m1)

	if next, err := s.NextOrchestrateJob(); err != nil || next == nil || next.App != "mema" || next.PlaceTaskID != 0 {
		t.Fatalf("next: %+v, %v", next, err)
	}
	if jobs, err := s.ListOrchestrateJobs(); err != nil || len(jobs) != 2 || jobs[0].App != "mema" {
		t.Fatalf("the queue is not in claim order: %+v, %v", jobs, err)
	}
	job := claim(t, s)
	if job.App != "mema" || job.PlaceTaskID != m2 {
		t.Fatalf("claimed %+v, want draft %d", job, m2)
	}
	if got, _ := s.GetTask(m2); !got.BeingPlaced {
		t.Fatal("the pass's draft is not shown as being placed")
	}

	// A reorder does not change the pass that runs.
	setPlacement(t, s, m1, c1, m2)
	if got, _ := s.GetOrchestrateJob(job.ID); got.PlaceTaskID != m2 {
		t.Fatalf("the reorder moved the pass to %d", got.PlaceTaskID)
	}
	if got, _ := s.GetTask(m1); got.BeingPlaced {
		t.Fatal("the new top draft is not being placed yet")
	}
	place(t, s, job)
	if got := waitingOrder(t, s); !slices.Equal(got, []int64{m1, c1}) {
		t.Fatalf("still waiting: %v", got)
	}

	for _, want := range []int64{m1, c1} {
		if job = claim(t, s); job.PlaceTaskID != want {
			t.Fatalf("claimed %+v, want draft %d", job, want)
		}
		place(t, s, job)
	}
	if next, _ := s.NextOrchestrateJob(); next != nil {
		t.Fatalf("passes do not end: %+v", next)
	}
}

// A document's job keeps its turn, however the drafts around it are ordered.
func TestDocumentJobsKeepTheirTurn(t *testing.T) {
	s, _ := newStore(t)
	c1 := addDraft(t, s, "claudio")
	doc, err := s.QueueOrchestrate("web", model.OrchestrateRequest{DocumentPath: "docs/superpowers/specs/x.md"})
	if err != nil {
		t.Fatal(err)
	}
	m1, m2 := addDraft(t, s, "mema"), addDraft(t, s, "mema")
	setPlacement(t, s, m1, m2, c1)

	first := claim(t, s)
	if first.PlaceTaskID != m1 {
		t.Fatalf("first: %+v", first)
	}
	place(t, s, first)
	// m1's pass took the first turn, so the document is next, not another pass that places drafts.
	if job := claim(t, s); job.ID != doc.ID || job.PlaceTaskID != 0 {
		t.Fatalf("want the document's job %d, got %+v", doc.ID, job)
	} else if _, err := s.FinishOrchestrateJob(job.ID, ""); err != nil {
		t.Fatal(err)
	}
	for _, want := range []int64{m2, c1} {
		job := claim(t, s)
		if job.PlaceTaskID != want {
			t.Fatalf("want draft %d, got %+v", want, job)
		}
		place(t, s, job)
	}
}

// A draft of an app whose only queued job is a document's gets a job of its own, so it can go first.
// The document's pass places the app's first draft too.
func TestADraftDoesNotWaitForItsAppsDocument(t *testing.T) {
	s, _ := newStore(t)
	m := addDraft(t, s, "mema")
	doc, _ := s.QueueOrchestrate("claudio", model.OrchestrateRequest{DocumentPath: "docs/superpowers/specs/x.md"})
	c1, c2, c3 := addDraft(t, s, "claudio"), addDraft(t, s, "claudio"), addDraft(t, s, "claudio")
	setPlacement(t, s, c3, c2, c1, m)
	job := claim(t, s)
	if job.ID == doc.ID || job.PlaceTaskID != c3 {
		t.Fatalf("got %+v, want draft %d", job, c3)
	}
	place(t, s, job)
	if job = claim(t, s); job.ID != doc.ID || job.PlaceTaskID != c2 {
		t.Fatalf("got %+v, want the document with draft %d", job, c2)
	}
}

// A pass that is handed out again takes the draft that is first by then.
func TestARequeuedPassTakesTheNewTopDraft(t *testing.T) {
	s, _ := newStore(t)
	a, b := addDraft(t, s, "claudio"), addDraft(t, s, "claudio")
	if job := claim(t, s); job.PlaceTaskID != a {
		t.Fatalf("got %+v", job)
	}
	setPlacement(t, s, b, a)
	if _, err := s.RequeueRunnerJobs("pc"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTask(a); got.BeingPlaced {
		t.Fatal("still being placed after its pass went back to the queue")
	}
	if job := claim(t, s); job.PlaceTaskID != b {
		t.Fatalf("got %+v, want draft %d", job, b)
	}
}

func TestOpenAddsThePlacementOrderToAnOldDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	a, b := addDraft(t, s, "claudio"), addDraft(t, s, "mema")
	for _, q := range []string{
		`ALTER TABLE tasks DROP COLUMN placement_order`,
		`ALTER TABLE orchestrate_jobs DROP COLUMN turn`,
		`ALTER TABLE orchestrate_jobs DROP COLUMN place_task_id`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()

	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	if got := waitingOrder(t, s); !slices.Equal(got, []int64{a, b}) {
		t.Fatalf("the oldest draft should be first: %v", got)
	}
	setPlacement(t, s, b, a)
	c := addDraft(t, s, "claudio")
	s.Close()

	// The order outlives a restart.
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := waitingOrder(t, s); !slices.Equal(got, []int64{b, a, c}) {
		t.Fatalf("after a restart: %v", got)
	}
	if job := claim(t, s); job.PlaceTaskID != b {
		t.Fatalf("got %+v, want draft %d", job, b)
	}
}
