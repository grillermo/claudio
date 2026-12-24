package usage

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestClaudeProjectKey(t *testing.T) {
	cases := map[string]string{
		"/home/grillermo/c/claudio/.worktrees/task-521": "-home-grillermo-c-claudio--worktrees-task-521",
		"/tmp/a b_c/d.e":                                "-tmp-a-b-c-d-e",
		"":                                              "",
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
	plain := filepath.Join(root, ".claude")                                  // does not exist: kept as is
	got := ExpandDirs([]string{plain, filepath.Join(root, "sessions", "*"), plain})
	want := []string{plain, filepath.Join(root, "sessions", "1-a"), filepath.Join(root, "sessions", "2-b")}
	if !slices.Equal(got, want) {
		t.Fatalf("ExpandDirs = %q, want %q", got, want)
	}
}
