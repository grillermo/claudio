package usage

import (
	"os"
	"path/filepath"
	"strings"
)

// ClaudeProjectKey is the folder name Claude Code uses under <config dir>/projects/ for a
// working directory: every character that is not an ASCII letter or digit becomes "-".
// /home/u/c/app/.worktrees/task-5 -> -home-u-c-app--worktrees-task-5.
func ClaudeProjectKey(worktreePath string) string {
	var b strings.Builder
	for _, r := range worktreePath {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

// ParseDirList splits a comma separated list of directories (the -claude-config-dirs flag),
// trims blanks, drops empties and expands a leading "~" to home. Glob characters are kept;
// ExpandDirs resolves them when the dirs are used.
func ParseDirList(csv, home string) []string {
	var out []string
	for _, p := range strings.Split(csv, ",") {
		p = strings.TrimSpace(p)
		switch {
		case p == "":
			continue
		case p == "~":
			p = home
		case strings.HasPrefix(p, "~/"):
			p = filepath.Join(home, p[2:])
		}
		out = append(out, p)
	}
	return out
}

// ExpandDirs resolves glob patterns to the existing directories they match (claude-swap
// adds a sessions/<n>-<account> folder per login, so the set changes over time). A pattern
// without glob characters is kept as is, even if it does not exist yet. Duplicates are dropped.
func ExpandDirs(patterns []string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, p := range patterns {
		if !strings.ContainsAny(p, "*?[") {
			add(p)
			continue
		}
		matches, _ := filepath.Glob(p) // sorted; only a malformed pattern errors, and then there is nothing to add
		for _, m := range matches {
			if fi, err := os.Stat(m); err == nil && fi.IsDir() {
				add(m)
			}
		}
	}
	return out
}
