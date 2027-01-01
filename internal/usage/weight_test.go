package usage

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeWeightFixture(t *testing.T, path, content string, modTime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if !modTime.IsZero() {
		if err := os.Chtimes(path, modTime, modTime); err != nil {
			t.Fatal(err)
		}
	}
}

func TestClaudeAccountWeightWindowSubagentsAndAccountFilter(t *testing.T) {
	home := t.TempDir()
	// Account A has two config dirs: ~/.claude and a claude-swap session dir.
	dirA1 := filepath.Join(home, ".claude")
	dirA2 := filepath.Join(home, "1-alice_example.com")
	dirB := filepath.Join(home, "2-bob_example.com")
	for _, d := range []string{dirA1, dirA2, dirB} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, ".claude.json"),
		[]byte(`{"oauthAccount":{"emailAddress":"alice@example.com"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	since := ts(t, "2027-01-01T10:00:00Z")
	until := ts(t, "2027-01-01T10:30:00Z")

	// Session in dirA1 (outside Claudio):
	// - msg_early at 09:59:59 (before since -> excluded)
	// - msg_stream chunk 1 at 10:05:00 (out 100) and final chunk at 10:05:02 (out 1_000_000) -> deduped, $20
	// - msg_late at 10:30:01 (after until -> excluded)
	// - <synthetic> -> excluded
	writeWeightFixture(t, filepath.Join(dirA1, "projects", "-home-u-notes", "s1.jsonl"),
		`{"type":"assistant","timestamp":"2027-01-01T09:59:59Z","message":{"id":"msg_early","model":"claude-opus-5-6","usage":{"input_tokens":1000000,"output_tokens":0}}}
{"type":"assistant","timestamp":"2027-01-01T10:05:00Z","message":{"id":"msg_stream","model":"claude-opus-5-6","usage":{"input_tokens":0,"output_tokens":100}}}
{"type":"assistant","timestamp":"2027-01-01T10:05:02Z","message":{"id":"msg_stream","model":"claude-opus-5-6","usage":{"input_tokens":0,"output_tokens":1000000}}}
{"type":"assistant","timestamp":"2027-01-01T10:30:01Z","message":{"id":"msg_late","model":"claude-opus-5-6","usage":{"input_tokens":1000000,"output_tokens":0}}}
{"type":"assistant","timestamp":"2027-01-01T10:10:00Z","message":{"id":"msg_syn","model":"<synthetic>","usage":{"input_tokens":1000000,"output_tokens":1000000}}}
`, until)

	// Subagent in dirA2 (Haiku 5.5 with cache read + 5m cache write):
	// 1M cache read ($0.01) + 1M 5m cache write ($0.125) = $0.135.
	writeWeightFixture(t, filepath.Join(dirA2, "projects", "-home-u-app", "s2", "subagents", "agent-1.jsonl"),
		`{"type":"assistant","timestamp":"2027-01-01T10:30:00Z","message":{"id":"msg_sub","model":"claude-haiku-5-5","usage":{"input_tokens":0,"output_tokens":0,"cache_read_input_tokens":1000000,"cache_creation_input_tokens":1000000}}}
`, until)

	// Old file in dirA2 whose ModTime is before since -> skipped fast.
	writeWeightFixture(t, filepath.Join(dirA2, "projects", "-home-u-old", "old.jsonl"),
		`{"type":"assistant","timestamp":"2027-01-01T10:15:00Z","message":{"id":"msg_old","model":"claude-opus-5-6","usage":{"input_tokens":1000000,"output_tokens":0}}}
`, since.Add(-time.Minute))

	// Another account (bob) in the same time window -> must not count for alice.
	writeWeightFixture(t, filepath.Join(dirB, "projects", "-home-u-bob", "sb.jsonl"),
		`{"type":"assistant","timestamp":"2027-01-01T10:15:00Z","message":{"id":"msg_bob","model":"claude-opus-5-6","usage":{"input_tokens":1000000,"output_tokens":0}}}
`, until)

	got, err := ClaudeAccountWeight([]string{dirA1, dirA2, dirB}, "ALICE@example.com", since, until)
	if err != nil {
		t.Fatal(err)
	}
	if !near(got, 20.135) {
		t.Fatalf("ClaudeAccountWeight(alice) = %v, want 20.135", got)
	}

	gotBob, err := ClaudeAccountWeight([]string{dirA1, dirA2, dirB}, "bob@example.com", since, until)
	if err != nil {
		t.Fatal(err)
	}
	if !near(gotBob, 4.0) {
		t.Fatalf("ClaudeAccountWeight(bob) = %v, want 4.0", gotBob)
	}

	// Empty or inverted window returns 0.
	if zero, err := ClaudeAccountWeight([]string{dirA1}, "alice@example.com", until, since); err != nil || zero != 0 {
		t.Fatalf("inverted window = %v, %v; want 0, nil", zero, err)
	}
}

// weightLine is one assistant line with 1M input tokens of Opus 5.6 ($4) and out output tokens.
func weightLine(id, at string, out int) string {
	return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":%q,"model":"claude-opus-5-6","usage":{"input_tokens":1000000,"output_tokens":%d}}}`+"\n", at, id, out)
}

// A resumed or forked session copies earlier calls into a new file: each counts once.
func TestClaudeAccountWeightCountsACopiedCallOnce(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "1-alice_example.com")
	since, until := ts(t, "2027-01-01T10:00:00Z"), ts(t, "2027-01-01T10:30:00Z")
	line := weightLine("msg_a", "2027-01-01T10:05:00Z", 0)
	writeWeightFixture(t, filepath.Join(dir, "projects", "-p", "s1.jsonl"), line, until)
	writeWeightFixture(t, filepath.Join(dir, "projects", "-p", "s2.jsonl"), line, until)

	got, err := ClaudeAccountWeight([]string{dir}, "alice@example.com", since, until)
	if err != nil || !near(got, 4) {
		t.Fatalf("weight = %v, %v; want 4, nil", got, err)
	}
}

// A call whose later chunk grows belongs to the window of its first chunk only, so two
// neighbouring polls cannot both count it.
func TestClaudeAccountWeightCallStraddlingTwoWindows(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "1-alice_example.com")
	t0, t1, t2 := ts(t, "2027-01-01T10:00:00Z"), ts(t, "2027-01-01T10:30:00Z"), ts(t, "2027-01-01T11:00:00Z")
	writeWeightFixture(t, filepath.Join(dir, "projects", "-p", "s.jsonl"),
		weightLine("msg_a", "2027-01-01T10:29:59Z", 0)+weightLine("msg_a", "2027-01-01T10:30:01Z", 1_000_000), t2)

	first, err := ClaudeAccountWeight([]string{dir}, "alice@example.com", t0, t1)
	if err != nil {
		t.Fatal(err)
	}
	second, err := ClaudeAccountWeight([]string{dir}, "alice@example.com", t1, t2)
	if err != nil {
		t.Fatal(err)
	}
	if !near(first, 24) || second != 0 {
		t.Fatalf("windows = %v, %v; want 24, 0", first, second)
	}
}

// A projects folder that is a symlink is still read.
func TestClaudeAccountWeightSymlinkedProjects(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "1-alice_example.com")
	since, until := ts(t, "2027-01-01T10:00:00Z"), ts(t, "2027-01-01T10:30:00Z")
	writeWeightFixture(t, filepath.Join(home, "shared", "-p", "s.jsonl"), weightLine("msg_a", "2027-01-01T10:05:00Z", 0), until)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "shared"), filepath.Join(dir, "projects")); err != nil {
		t.Fatal(err)
	}

	got, err := ClaudeAccountWeight([]string{dir}, "alice@example.com", since, until)
	if err != nil || !near(got, 4) {
		t.Fatalf("weight = %v, %v; want 4, nil", got, err)
	}
}

// Two config dirs that are one on disk count once, even for calls with no message id.
func TestClaudeAccountWeightSymlinkedConfigDir(t *testing.T) {
	home := t.TempDir()
	dir, link := filepath.Join(home, "1-alice_example.com"), filepath.Join(home, "2-alice_example.com")
	since, until := ts(t, "2027-01-01T10:00:00Z"), ts(t, "2027-01-01T10:30:00Z")
	writeWeightFixture(t, filepath.Join(dir, "projects", "-p", "s.jsonl"), weightLine("", "2027-01-01T10:05:00Z", 0), until)
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}

	got, err := ClaudeAccountWeight([]string{dir, link}, "alice@example.com", since, until)
	if err != nil || !near(got, 4) {
		t.Fatalf("weight = %v, %v; want 4, nil", got, err)
	}
}

// The window is (since, until]: a call at since belongs to the previous one.
func TestClaudeAccountWeightExcludesCallAtSince(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "1-alice_example.com")
	since, until := ts(t, "2027-01-01T10:00:00Z"), ts(t, "2027-01-01T10:30:00Z")
	writeWeightFixture(t, filepath.Join(dir, "projects", "-p", "s.jsonl"), weightLine("msg_a", "2027-01-01T10:00:00Z", 0), until)

	got, err := ClaudeAccountWeight([]string{dir}, "alice@example.com", since, until)
	if err != nil || got != 0 {
		t.Fatalf("weight = %v, %v; want 0, nil", got, err)
	}
}

// One call in two files takes the larger usage and the earlier time.
func TestClaudeAccountWeightMergesCopiesAcrossFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "1-alice_example.com")
	t0, t1, t2 := ts(t, "2027-01-01T09:30:00Z"), ts(t, "2027-01-01T10:00:00Z"), ts(t, "2027-01-01T10:30:00Z")
	writeWeightFixture(t, filepath.Join(dir, "projects", "-p", "s1.jsonl"), weightLine("msg_a", "2027-01-01T09:59:00Z", 0), t2)
	writeWeightFixture(t, filepath.Join(dir, "projects", "-p", "s2.jsonl"), weightLine("msg_a", "2027-01-01T10:05:00Z", 1_000_000), t2)

	first, err := ClaudeAccountWeight([]string{dir}, "alice@example.com", t0, t1)
	if err != nil {
		t.Fatal(err)
	}
	second, err := ClaudeAccountWeight([]string{dir}, "alice@example.com", t1, t2)
	if err != nil {
		t.Fatal(err)
	}
	if !near(first, 24) || second != 0 {
		t.Fatalf("windows = %v, %v; want 24, 0", first, second)
	}
}

// A partial sum would be lost for good, because the caller moves on: what cannot be read is
// an error. A missing projects dir or a file that vanished is not.
func TestClaudeAccountWeightReadErrors(t *testing.T) {
	since, until := ts(t, "2027-01-01T10:00:00Z"), ts(t, "2027-01-01T10:30:00Z")
	line := weightLine("msg_a", "2027-01-01T10:05:00Z", 0)
	// setup returns alice's config dir with one readable call in it.
	setup := func(t *testing.T) string {
		dir := filepath.Join(t.TempDir(), "1-alice_example.com")
		writeWeightFixture(t, filepath.Join(dir, "projects", "-p", "s.jsonl"), line, until)
		return dir
	}
	lock := func(t *testing.T, path string) {
		if os.Geteuid() == 0 {
			t.Skip("root reads everything")
		}
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(path, fi.Mode().Perm()) })
	}
	wantError := func(t *testing.T, dirs ...string) {
		t.Helper()
		if got, err := ClaudeAccountWeight(dirs, "alice@example.com", since, until); err == nil {
			t.Fatalf("weight = %v, nil; want an error", got)
		}
	}

	t.Run("projects root", func(t *testing.T) {
		dir := setup(t)
		lock(t, filepath.Join(dir, "projects"))
		wantError(t, dir)
	})
	t.Run("project folder", func(t *testing.T) {
		dir := setup(t)
		lock(t, filepath.Join(dir, "projects", "-p"))
		wantError(t, dir)
	})
	t.Run("transcript", func(t *testing.T) {
		dir := setup(t)
		lock(t, filepath.Join(dir, "projects", "-p", "s.jsonl"))
		wantError(t, dir)
	})
	t.Run("account", func(t *testing.T) {
		other := filepath.Join(t.TempDir(), "work")
		writeWeightFixture(t, filepath.Join(other, ".claude.json"), "{cut off", time.Time{})
		writeWeightFixture(t, filepath.Join(other, "projects", "-p", "s.jsonl"), line, until)
		wantError(t, setup(t), other)
	})
	t.Run("nothing to lose", func(t *testing.T) {
		dir := setup(t)
		if err := os.Symlink("gone", filepath.Join(dir, "projects", "-p", "vanished.jsonl")); err != nil {
			t.Fatal(err)
		}
		// A broken state file in a dir without transcripts.
		empty := filepath.Join(t.TempDir(), "work")
		writeWeightFixture(t, filepath.Join(empty, ".claude.json"), "{cut off", time.Time{})
		missing := filepath.Join(t.TempDir(), "2-alice_example.com")

		got, err := ClaudeAccountWeight([]string{dir, empty, missing}, "alice@example.com", since, until)
		if err != nil || !near(got, 4) {
			t.Fatalf("weight = %v, %v; want 4, nil", got, err)
		}
	})
}
