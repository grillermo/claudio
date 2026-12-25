package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"claudio/internal/model"
)

func TestWatchBinaryReportsAReplacedBuildOnceItSettles(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "claudio-runner")
	if err := os.WriteFile(bin, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	os.Chtimes(bin, old, old)
	replaced, err := WatchBinary(bin, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if replaced() {
		t.Fatal("an untouched binary must not count as replaced")
	}

	// ./activate installs a new build: a new file at the same path.
	os.Remove(bin)
	os.WriteFile(bin, []byte("new build"), 0o755)
	if replaced() {
		t.Fatal("a build written just now may still be in progress: wait for it to settle")
	}
	settled := time.Now().Add(-2 * time.Minute)
	os.Chtimes(bin, settled, settled)
	if !replaced() {
		t.Fatal("want a settled new build reported as replaced")
	}

	os.Remove(bin)
	if replaced() {
		t.Fatal("a missing binary cannot be re-executed")
	}
}

// The runner that rejected a one-task project with "has 0 deploy tasks, want exactly 1" had been
// rebuilt with the new rule but kept running its old binary. Run now stops for a re-exec, but
// not while an orchestrator pass is in flight: it keeps merging and launching until the pass ends.
func TestRunStopsForANewBinaryOnceNoOrchestratorPassRuns(t *testing.T) {
	st, ts := newTestAPI(t)
	tmp := t.TempDir()
	release := filepath.Join(tmp, "release")
	fakeClauto := filepath.Join(tmp, "clauto")
	script := "#!/bin/sh\nwhile [ ! -e " + release + " ]; do sleep 0.05; done\n" +
		`echo '{"structured_output":{"summary":"ok","new_tasks":[],"edges":[]}}'` + "\n"
	os.WriteFile(fakeClauto, []byte(script), 0o755)
	os.Mkdir(filepath.Join(tmp, "demo"), 0o755)

	job, _ := st.QueueOrchestrate("demo", model.OrchestrateRequest{Summary: "draft"})
	r := &Runner{
		Client:         NewClient(ts.URL, ts.Client()),
		Orchestrator:   &Orchestrator{ClautoBin: fakeClauto},
		AppsDir:        tmp,
		Machine:        "pc",
		PollTimeoutS:   1,
		BinaryReplaced: func() bool { return true },
	}
	if err := r.Step(context.Background()); err != nil {
		t.Fatalf("Step (orchestrate): %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- r.Run(context.Background()) }()

	// A task finishes during the pass; its worktree is gone, so its merge fails fast.
	task, _ := st.CreateTask(model.CreateTaskRequest{App: "demo", Prompt: "go"})
	queued := model.TaskStatusQueued
	st.UpdateTask(task.ID, model.UpdateTaskRequest{Status: &queued})
	st.ClaimTask(task.ID, model.ClaimRequest{RunnerMachine: "pc", WorktreePath: filepath.Join(tmp, "gone"), Branch: "claudio/task-1"})
	st.CompleteTask(task.ID, "done")
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if got, _ := st.GetTask(task.ID); got.Status == model.TaskStatusNeedsReview {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("want Run to keep handling merges while the pass runs, not stop for the re-exec")
		}
	}
	select {
	case err := <-done:
		t.Fatalf("Run returned %v while the orchestrator pass was still running", err)
	default:
	}

	os.WriteFile(release, nil, 0o644)
	select {
	case err := <-done:
		if !errors.Is(err, ErrBinaryReplaced) {
			t.Fatalf("want ErrBinaryReplaced, got %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not stop for the new binary after the pass finished")
	}
	if got, _ := st.GetOrchestrateJob(job.ID); got.Status != model.OrchestrateDone {
		t.Fatalf("want the pass finished before the re-exec, got %+v", got)
	}
}

// A runner killed 28 seconds into a pass left its job claimed, and every app waited for the
// 65-minute lease. The runner that starts next must get the job again on its first poll, and
// must not take it from itself on later ones.
func TestARestartedRunnerGetsItsDeadPassBack(t *testing.T) {
	st, ts := newTestAPI(t)
	tmp := t.TempDir()
	os.Mkdir(filepath.Join(tmp, "demo"), 0o755)
	release := filepath.Join(tmp, "release")
	fakeClauto := filepath.Join(tmp, "clauto")
	script := "#!/bin/sh\nwhile [ ! -e " + release + " ]; do sleep 0.05; done\n" +
		`echo '{"structured_output":{"summary":"ok","new_tasks":[],"edges":[]}}'` + "\n"
	os.WriteFile(fakeClauto, []byte(script), 0o755)

	job, _ := st.QueueOrchestrate("demo", model.OrchestrateRequest{Summary: "draft"})
	if got, err := st.ClaimOrchestrateJob("pc", time.Hour); err != nil || got == nil {
		t.Fatalf("claim by the runner that died: %+v, %v", got, err)
	}

	r := &Runner{
		Client:       NewClient(ts.URL, ts.Client()),
		Orchestrator: &Orchestrator{ClautoBin: fakeClauto},
		AppsDir:      tmp,
		Machine:      "pc",
		PollTimeoutS: 1,
	}
	// Even a failed assertion must let the pass end, or its shell loops on after the test.
	defer r.WaitOrchestrator()
	defer os.WriteFile(release, nil, 0o644)
	if err := r.Step(context.Background()); err != nil {
		t.Fatalf("first Step: %v", err)
	}
	if n := r.orchN.Load(); n != 1 {
		t.Fatalf("want the dead pass running again, got %d passes in flight", n)
	}
	if err := r.Step(context.Background()); err != nil {
		t.Fatalf("second Step: %v", err)
	}
	if n := r.orchN.Load(); n != 1 {
		t.Fatalf("a later poll must leave the live pass alone, got %d passes in flight", n)
	}
	os.WriteFile(release, nil, 0o644)
	r.WaitOrchestrator()
	if got, _ := st.GetOrchestrateJob(job.ID); got.Status != model.OrchestrateDone {
		t.Fatalf("want the job done, got %+v", got)
	}
}
