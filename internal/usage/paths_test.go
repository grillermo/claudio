package usage

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestClaudeProjectKey(t *testing.T) {
	cases := map[string]string{
		"/home/grillermo/c/claudio/.worktrees/task-521": "-home-grillermo-c-claudio--worktrees-task-521",
		"/tmp/a b_c/d.e": "-tmp-a-b-c-d-e",
		"":               "",
	}
	for in, want := range cases {
		if got := ClaudeProjectKey(in); got != want {
			t.Errorf("ClaudeProjectKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseDirList(t *testing.T) {
	got := ParseDirList(" ~/.claude , ~/.local/share/claude-swap/sessions/* ,,/abs ", "/home/u")
	want := []string{"/home/u/.claude", "/home/u/.local/share/claude-swap/sessions/*", "/abs"}
	if !slices.Equal(got, want) {
		t.Fatalf("ParseDirList = %q, want %q", got, want)
	}
	if got := ParseDirList("", "/home/u"); len(got) != 0 {
		t.Fatalf("an empty list = %q, want none", got)
	}
}

func TestExpandDirs(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"sessions/1-a", "sessions/2-b"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(root, "sessions", "notes.txt"), nil, 0o644) // a file is not a config dir
	plain := filepath.Join(root, ".claude")                                // does not exist: kept as is
	got := ExpandDirs([]string{plain, filepath.Join(root, "sessions", "*"), plain})
	want := []string{plain, filepath.Join(root, "sessions", "1-a"), filepath.Join(root, "sessions", "2-b")}
	if !slices.Equal(got, want) {
		t.Fatalf("ExpandDirs = %q, want %q", got, want)
	}
}

// writeSession writes a transcript whose head is the given custom title (omitted when "")
// and a first event at ts (omitted when "").
func writeSession(t *testing.T, cfg, worktree, id, title, ts string) string {
	t.Helper()
	dir := filepath.Join(cfg, "projects", ClaudeProjectKey(worktree))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if title != "" {
		b.WriteString(`{"type":"custom-title","customTitle":"` + title + `"}` + "\n")
		b.WriteString(`{"type":"agent-name","agentName":"` + title + `"}` + "\n")
	}
	if ts != "" {
		b.WriteString(`{"type":"api-request","timestamp":"` + ts + `"}` + "\n")
	}
	p := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFindClaudeSessionsMatchesByTitleAcrossConfigDirs(t *testing.T) {
	const wt = "/w/c/app/.worktrees/task-9"
	a, b := t.TempDir(), t.TempDir() // two claude-swap slots
	mine1 := writeSession(t, a, wt, "s1", "claude-task-9-app-task-9", "2026-12-22T10:00:00Z")
	mine2 := writeSession(t, b, wt, "s2", "claude-task-9-app-task-9", "2026-12-22T12:00:00Z") // resumed on another account
	writeSession(t, a, wt, "other", "claude-task-10-app-task-10", "2026-12-22T10:00:00Z")     // a reused worktree path
	// A subagent folder and a non-jsonl file next to the sessions are not sessions.
	os.MkdirAll(filepath.Join(a, "projects", ClaudeProjectKey(wt), "s1", "subagents"), 0o755)
	os.WriteFile(filepath.Join(a, "projects", ClaudeProjectKey(wt), "notes.txt"), nil, 0o644)

	got := FindClaudeSessions([]string{a, b, filepath.Join(t.TempDir(), "missing")}, wt, "claude-task-9-app-task-9", time.Time{}, time.Time{})
	if !slices.Equal(got, []string{mine1, mine2}) {
		t.Fatalf("got %q, want %q", got, []string{mine1, mine2})
	}
}

func TestFindClaudeSessionsFallsBackToTheTimeWindow(t *testing.T) {
	const wt = "/w/c/app/.worktrees/task-9"
	cfg := t.TempDir()
	inside := writeSession(t, cfg, wt, "inside", "", "2026-12-22T10:03:00Z")
	writeSession(t, cfg, wt, "before", "", "2026-12-22T09:00:00Z")                                 // an older run in the same path
	writeSession(t, cfg, wt, "after", "", "2026-12-22T14:00:00Z")                                  // a newer one
	writeSession(t, cfg, wt, "titled-other", "claude-task-10-app-task-10", "2026-12-22T10:03:00Z") // another task's: never a fallback
	since := time.Date(2026, 12, 22, 10, 5, 0, 0, time.UTC)                                        // 2 minutes after "inside" began: the 5 minute grace covers it
	until := time.Date(2026, 12, 22, 11, 0, 0, 0, time.UTC)

	got := FindClaudeSessions([]string{cfg}, wt, "claude-task-9-app-task-9", since, until)
	if !slices.Equal(got, []string{inside}) {
		t.Fatalf("got %q, want only %q", got, inside)
	}
}

func TestFindClaudeSessionsPrefersTitleOverWindow(t *testing.T) {
	const wt = "/w/c/app/.worktrees/task-9"
	cfg := t.TempDir()
	titled := writeSession(t, cfg, wt, "titled", "claude-task-9-app-task-9", "2026-01-01T00:00:00Z") // far outside any window
	writeSession(t, cfg, wt, "untitled", "", "2026-12-22T10:03:00Z")
	since := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

	got := FindClaudeSessions([]string{cfg}, wt, "claude-task-9-app-task-9", since, since.Add(time.Hour))
	if !slices.Equal(got, []string{titled}) {
		t.Fatalf("got %q, want only the titled session %q", got, titled)
	}
}

func TestFindClaudePromptMatchesTheWholeFirstPrompt(t *testing.T) {
	const repo = "/home/u/c/app"
	cfg := t.TempDir()
	dir := filepath.Join(cfg, "projects", ClaudeProjectKey(repo))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	write := func(name, content string, at time.Time) string {
		t.Helper()
		p := filepath.Join(dir, name+".jsonl")
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
		return p
	}
	const user = `{"type":"user","message":{"role":"user","content":"Place the draft"}}` + "\n"
	text := write("a", `{"type":"queue-operation"}`+"\n"+user, now)
	blocks := write("b", `{"type":"user","message":{"content":[{"type":"text","text":"Place the draft"}]}}`+"\n", now)
	write("longer", `{"type":"user","message":{"content":"Place the draft, and more"}}`+"\n", now)
	write("later", `{"type":"user","message":{"content":"Hello"}}`+"\n"+user, now)
	write("old", user, now.Add(-time.Hour))

	got := FindClaudePrompt([]string{cfg}, repo, "Place the draft\n", now)
	if !slices.Equal(got, []string{text, blocks}) {
		t.Fatalf("got %q, want %q", got, []string{text, blocks})
	}
	if got := FindClaudePrompt([]string{cfg}, repo, " ", now); got != nil {
		t.Errorf("an empty prompt matches nothing, got %q", got)
	}
}
