package usage

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"claudio/internal/model"
)

// maxChecks bounds the checks reported for a task; the most recently run ones are kept.
const maxChecks = 50

// bashCall is one Bash tool call of a transcript and what is known about how it ended.
type bashCall struct {
	command    string
	at         time.Time // when its result was written
	done       bool      // a result was written
	ran        bool      // false when it was refused (hook, permission) and never executed
	background bool      // the result only says it was started
	exit       exitStatus
	output     string // only searched for failure markers, never kept
	hidden     string // Claude Code's own note of a failure the exit status hides: "tests" or "other"
}

// checkLine is the part of a transcript line the checks parser reads.
type checkLine struct {
	Type       string `json:"type"`
	Timestamp  string `json:"timestamp"`
	Content    string `json:"content"` // of a queue-operation
	Attachment *struct {
		Prompt json.RawMessage `json:"prompt"`
	} `json:"attachment"`
	Message *struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	ToolUseResult json.RawMessage `json:"toolUseResult"`
}

type checkBlock struct {
	Type  string `json:"type"`
	ID    string `json:"id"`
	Name  string `json:"name"`
	Input struct {
		Command string `json:"command"`
	} `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
	Content   json.RawMessage `json:"content"` // a string or a list of text blocks
}

type bashResult struct {
	Stdout           string `json:"stdout"`
	Stderr           string `json:"stderr"`
	Interrupted      bool   `json:"interrupted"`
	BackgroundTaskID string `json:"backgroundTaskId"`
	// ExitMeaning explains a non-zero exit status Claude Code does not report as an error
	// ("No matches found" for grep's 1).
	ExitMeaning      string `json:"returnCodeInterpretation"`
	HiddenRunFailure string `json:"hiddenRunFailure"`
}

// ParseClaudeChecks reads the given session transcripts of one task, and their subagents/
// folders, and sums up the tests, type checks, linters and builds that were executed with the
// Bash tool. The result comes from the exit status, or from clear failure markers in the
// output when the exit status is hidden; otherwise it is "unknown". Checks come in the order of
// model.CheckKinds, then by command. A transcript it cannot read is left out; ctx stops it early
// with ctx's error.
func ParseClaudeChecks(ctx context.Context, paths []string) ([]model.TaskCheck, error) {
	// Keyed by tool call id: resumed sessions and forked subagents repeat earlier lines.
	calls := map[string]*bashCall{}
	for _, path := range paths {
		for _, file := range append([]string{path}, subagentFiles(path)...) {
			if err := readBashCalls(ctx, file, calls); err != nil && ctx.Err() != nil {
				return nil, ctx.Err()
			}
		}
	}
	return summarizeChecks(calls), nil
}

// subagentFiles lists the transcripts of a session's subagents.
func subagentFiles(sessionPath string) []string {
	dir := filepath.Join(strings.TrimSuffix(sessionPath, ".jsonl"), "subagents")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), "agent-") && strings.HasSuffix(e.Name(), ".jsonl") {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

func readBashCalls(ctx context.Context, path string, calls map[string]*bashCall) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := r.ReadBytes('\n')
		// Most lines hold neither; skip decoding them.
		if bytes.Contains(line, []byte(`"tool_`)) || bytes.Contains(line, []byte("task-notification")) {
			addBashLine(line, calls)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func addBashLine(line []byte, calls map[string]*bashCall) {
	var l checkLine
	if json.Unmarshal(line, &l) != nil {
		return
	}
	switch l.Type {
	case "queue-operation":
		addNotification(l.Content, calls)
		return
	case "attachment":
		if l.Attachment != nil {
			addNotification(contentText(l.Attachment.Prompt), calls)
		}
		return
	case "assistant", "user":
	default: // api-request-blob lines repeat the conversation
		return
	}
	if l.Message == nil {
		return
	}
	var blocks []checkBlock
	if json.Unmarshal(l.Message.Content, &blocks) != nil {
		if l.Type == "user" {
			addNotification(contentText(l.Message.Content), calls)
		}
		return
	}
	at, _ := time.Parse(time.RFC3339Nano, l.Timestamp)
	for _, b := range blocks {
		switch {
		case l.Type == "assistant" && b.Type == "tool_use" && b.Name == "Bash":
			if calls[b.ID] == nil {
				calls[b.ID] = &bashCall{command: b.Input.Command}
			}
		case l.Type == "user" && b.Type == "tool_result":
			if c := calls[b.ToolUseID]; c != nil && !c.done {
				c.finish(b, l.ToolUseResult, at)
			}
		}
	}
}

var (
	exitCodeLine = regexp.MustCompile(`^Exit code (\d+)`)
	ansiEscape   = regexp.MustCompile("\x1b\\[[0-9;?]*[A-Za-z]")
	// The shell refused to parse the command, so nothing in it ran.
	evalParseError = regexp.MustCompile(`(?m)^\(eval\):\d+: parse error`)
	notification   = regexp.MustCompile(`(?s)<tool-use-id>([^<]+)</tool-use-id>.*?<summary>[^<]*exit code (\d+)\)?</summary>`)
)

func (c *bashCall) finish(b checkBlock, raw json.RawMessage, at time.Time) {
	c.done, c.ran, c.at = true, true, at
	text := contentText(b.Content)
	var res bashResult
	if json.Unmarshal(raw, &res) != nil { // a string for an error, absent in some subagents
		res = bashResult{}
	}
	// The content can be cut short or left empty; stdout and stderr hold more of the output.
	c.output = ansiEscape.ReplaceAllString(text+"\n"+res.Stdout+"\n"+res.Stderr, "")
	c.hidden = res.HiddenRunFailure
	switch {
	case b.IsError:
		m := exitCodeLine.FindStringSubmatch(text)
		if m == nil || evalParseError.MatchString(c.output) {
			c.ran = false
			return
		}
		code, _ := strconv.Atoi(m[1])
		c.exit = exitStatus{known: true, code: code}
	case res.BackgroundTaskID != "" || strings.HasPrefix(text, "Command running in background"):
		c.background = true
	case res.Interrupted:
	case res.ExitMeaning != "":
		c.exit = exitStatus{known: true, code: 1}
	default:
		c.exit = exitStatus{known: true}
	}
}

// addNotification takes the exit status of a background command from the note Claude Code
// writes when it ends.
func addNotification(text string, calls map[string]*bashCall) {
	for _, m := range notification.FindAllStringSubmatch(text, -1) {
		if c := calls[m[1]]; c != nil && c.background {
			code, err := strconv.Atoi(m[2])
			c.exit = exitStatus{known: err == nil, code: code}
		}
	}
}

// contentText returns a message content that is a string or a list of text blocks.
func contentText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	parts := make([]string, len(blocks))
	for i, b := range blocks {
		parts[i] = b.Text
	}
	return strings.Join(parts, "\n")
}

func summarizeChecks(calls map[string]*bashCall) []model.TaskCheck {
	var done []*bashCall
	for _, id := range sortedKeys(calls) {
		if c := calls[id]; c.done && c.ran {
			done = append(done, c)
		}
	}
	sort.SliceStable(done, func(i, j int) bool { return done[i].at.Before(done[j].at) })

	type key struct{ kind, command string }
	byKey := map[key]*model.TaskCheck{}
	for _, c := range done {
		for _, r := range checksOf(c) {
			k := key{r.kind, r.label}
			sum := byKey[k]
			if sum == nil {
				sum = &model.TaskCheck{Kind: r.kind, Command: r.label}
				byKey[k] = sum
			}
			sum.Runs++
			sum.LastResult, sum.LastRunAt = r.result, c.at
		}
	}
	out := make([]model.TaskCheck, 0, len(byKey))
	for _, c := range byKey {
		if !c.LastRunAt.IsZero() {
			out = append(out, *c)
		}
	}
	if len(out) > maxChecks {
		sort.Slice(out, func(i, j int) bool { return out[i].LastRunAt.After(out[j].LastRunAt) })
		out = out[:maxChecks]
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := slices.Index(model.CheckKinds, out[i].Kind), slices.Index(model.CheckKinds, out[j].Kind)
		if a != b {
			return a < b
		}
		return out[i].Command < out[j].Command
	})
	return out
}
