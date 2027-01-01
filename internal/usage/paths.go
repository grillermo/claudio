package usage

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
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

// headLines is how many lines of a transcript FindClaudeSessions reads to learn its title and
// first timestamp. The title lines are among the first ten.
const headLines = 200

// timeGrace is how long before a task's start a transcript may begin and still be the task's.
const timeGrace = 5 * time.Minute

// sessionHead returns a transcript's title (the custom-title or agent-name Claude Code writes,
// equal to the tmux session) and the time of its first event. Either may be zero.
func sessionHead(path string) (title string, first time.Time) {
	f, err := os.Open(path)
	if err != nil {
		return "", time.Time{}
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	for range headLines {
		line, err := r.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			var l struct {
				CustomTitle string `json:"customTitle"`
				AgentName   string `json:"agentName"`
				Timestamp   string `json:"timestamp"`
			}
			if json.Unmarshal(line, &l) == nil {
				if title == "" {
					title = l.CustomTitle
				}
				if title == "" {
					title = l.AgentName
				}
				if first.IsZero() {
					if t, err := time.Parse(time.RFC3339Nano, l.Timestamp); err == nil {
						first = t
					}
				}
			}
		}
		if (title != "" && !first.IsZero()) || err != nil {
			break
		}
	}
	return title, first
}

// FindClaudePrompt lists the transcripts of sessions that ran in cwd and whose first prompt is
// exactly prompt, among those written since the given time. It finds a claude -p session that ended
// without printing its id: no other session in the folder starts with the same text. The result is
// sorted.
func FindClaudePrompt(configDirs []string, cwd, prompt string, since time.Time) []string {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return nil
	}
	var out []string
	for _, dir := range configDirs {
		paths, _ := filepath.Glob(filepath.Join(dir, "projects", ClaudeProjectKey(cwd), "*.jsonl"))
		for _, path := range paths {
			fi, err := os.Stat(path)
			// A file system may round the time down.
			if err != nil || fi.IsDir() || fi.ModTime().Before(since.Add(-time.Second)) {
				continue
			}
			if strings.TrimSpace(firstPrompt(path)) == prompt {
				out = append(out, path)
			}
		}
	}
	sort.Strings(out)
	return out
}

// firstPrompt returns the text of a transcript's first user message, "" when the first
// headLines lines have none.
func firstPrompt(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	for range headLines {
		line, err := r.ReadBytes('\n')
		var l struct {
			Type    string `json:"type"`
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &l) == nil && l.Type == "user" {
			var text string
			if json.Unmarshal(l.Message.Content, &text) == nil {
				return text
			}
			var blocks []struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(l.Message.Content, &blocks) == nil && len(blocks) > 0 {
				return blocks[0].Text
			}
			return ""
		}
		if err != nil {
			return ""
		}
	}
	return ""
}

// FindClaudeSessions lists the session transcripts of a task, across every config dir
// (claude-swap keeps one per account, so a task can span several). A session belongs to the
// task when its title equals the task's tmux session. If none does, sessions with no title
// whose first event falls in [since-5m, until] are used instead (a zero until is open ended),
// which guards against a reused worktree path. A session titled for another task is never
// taken. The result is sorted.
func FindClaudeSessions(configDirs []string, worktreePath, tmuxSession string, since, until time.Time) []string {
	key := ClaudeProjectKey(worktreePath)
	var titled, untitled []string
	for _, dir := range configDirs {
		projectDir := filepath.Join(dir, "projects", key)
		entries, err := os.ReadDir(projectDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
				continue
			}
			path := filepath.Join(projectDir, e.Name())
			title, first := sessionHead(path)
			switch {
			case title == "":
				if !first.IsZero() && !first.Before(since.Add(-timeGrace)) && (until.IsZero() || !first.After(until)) {
					untitled = append(untitled, path)
				}
			case title == tmuxSession:
				titled = append(titled, path)
			}
		}
	}
	out := titled
	if len(out) == 0 {
		out = untitled
	}
	sort.Strings(out)
	return out
}
