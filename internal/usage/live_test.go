package usage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"claudio/internal/usage/usagetest"
)

func writeLiveSession(t *testing.T, lines ...string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func assistant(at, mdl string, sidechain bool) string {
	side := "false"
	if sidechain {
		side = "true"
	}
	return `{"type":"assistant","isSidechain":` + side + `,"timestamp":"` + at + `","message":{"id":"m","model":"` + mdl + `","usage":{"output_tokens":1}}}`
}

func TestLatestClaudeModelIsTheLastMainThreadCall(t *testing.T) {
	p := writeLiveSession(t,
		assistant("2026-12-22T10:00:00Z", "claude-opus-5-5", false),
		assistant("2026-12-22T10:01:00Z", "claude-sonnet-5-5", false), // opusplan left plan mode
		assistant("2026-12-22T10:02:00Z", "claude-haiku-5-5", true),   // a subagent
		assistant("2026-12-22T10:03:00Z", "<synthetic>", false),
		`{"type":"user","message":"a string that says \"type\":\"assistant\""}`,
		`{"type":"assistant","message":{"model":"claude-ha`, // still being written
	)
	mdl, at, err := LatestClaudeModel(p)
	if err != nil || mdl != "claude-sonnet-5-5" || !at.Equal(ts(t, "2026-12-22T10:01:00Z")) {
		t.Fatalf("got %q at %v, %v", mdl, at, err)
	}
}

// The reader works back from the end of the file, so a call before a huge line must still be found.
func TestLatestClaudeModelReadsPastLargeLines(t *testing.T) {
	big := `{"type":"user","message":"` + strings.Repeat("x", 3*tailChunk) + `"}`
	p := writeLiveSession(t, big, assistant("2026-12-22T10:00:00Z", "claude-opus-5-5", false), big, big)
	if mdl, _, err := LatestClaudeModel(p); err != nil || mdl != "claude-opus-5-5" {
		t.Fatalf("got %q, %v", mdl, err)
	}
}

func TestLatestClaudeModelWithNoCallYet(t *testing.T) {
	for _, p := range []string{writeLiveSession(t), writeLiveSession(t, `{"type":"custom-title","customTitle":"x"}`)} {
		if mdl, _, err := LatestClaudeModel(p); err != nil || mdl != "" {
			t.Fatalf("got %q, %v; want nothing", mdl, err)
		}
	}
	if _, _, err := LatestClaudeModel(filepath.Join(t.TempDir(), "missing.jsonl")); err == nil {
		t.Fatal("a missing file must be an error")
	}
}

func TestLatestAgyModelIsTheNewestRootsLastCall(t *testing.T) {
	d := usagetest.NewAgyDir(t)
	call := func(m string) []byte {
		return usagetest.Blob(usagetest.Call{Model: m, In: 1, Out: 1, Peak: 1, Window: 1})
	}
	d.Add(t, "old", "", "/w/task-1", "2026-12-22 10:00:00+00:00", call("old-attempt"))
	d.Add(t, "root", "", "/w/task-1", "2026-12-22 19:00:00+00:00",
		call("gemini-4-neon"), call("gemini-4-neon"), call("claude-sonnet-5-5-medium"), []byte{0xff})
	d.Add(t, "child", "root", "/w/task-1", "2026-12-22 19:05:00+00:00", call("subagent-model"))
	d.Add(t, "other", "", "/w/task-12", "2026-12-22 19:06:00+00:00", call("other-task"))

	since := ts(t, "2026-12-22T18:00:00Z")
	if mdl, err := LatestAgyModel(d.Dir, "/w/task-1", since); err != nil || mdl != "claude-sonnet-5-5-medium" {
		t.Fatalf("got %q, %v", mdl, err)
	}
	// Only an earlier attempt's conversation exists: nothing is known yet.
	if mdl, err := LatestAgyModel(d.Dir, "/w/task-1", since.Add(24*time.Hour)); err != nil || mdl != "" {
		t.Fatalf("got %q, %v; want nothing from an earlier attempt", mdl, err)
	}
	if mdl, err := LatestAgyModel(t.TempDir(), "/w/task-1", since); err != nil || mdl != "" {
		t.Fatalf("no agy data: %q, %v", mdl, err)
	}
}
