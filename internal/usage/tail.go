package usage

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// Reading what a live session said last, for the runner's check of an idle task.

// Who wrote a TailEvent.
const (
	TailAgent  = "agent"
	TailTool   = "agent tool call"
	TailResult = "tool result"
	TailUser   = "user"
	TailSystem = "Claude Code" // background-task notices
)

// TailEvent is one thing said or done in the main thread of a session.
type TailEvent struct {
	At   time.Time
	Who  string
	Text string // whole: the caller cuts it
}

type tailLine struct {
	Type             string    `json:"type"`
	Timestamp        time.Time `json:"timestamp"`
	IsSidechain      bool      `json:"isSidechain"`
	IsMeta           bool      `json:"isMeta"`
	IsCompactSummary bool      `json:"isCompactSummary"`
	Operation        string    `json:"operation"` // of a queue-operation
	Content          string    `json:"content"`   // of a queue-operation
	Attachment       *struct {
		Type        string          `json:"type"`
		Prompt      json.RawMessage `json:"prompt"`
		Description string          `json:"description"`
		Status      string          `json:"status"`
	} `json:"attachment"`
	Message *struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type tailBlock struct {
	Type    string          `json:"type"`
	Text    string          `json:"text"`
	Name    string          `json:"name"`
	Input   json.RawMessage `json:"input"`
	Content json.RawMessage `json:"content"`
}

// ClaudeTail returns the end of a transcript, oldest first: it stops once it holds texts
// messages written by the agent, or limit events. Subagent lines, the harness's own context
// and compaction summaries are left out.
func ClaudeTail(path string, texts, limit int) ([]TailEvent, error) {
	var out []TailEvent // newest first
	err := scanBack(path, func(line []byte) bool {
		events := tailEvents(line)
		slices.Reverse(events)
		for _, e := range events {
			out = append(out, e)
			if e.Who == TailAgent {
				texts--
			}
			if texts <= 0 || len(out) >= limit {
				return true
			}
		}
		return false
	})
	slices.Reverse(out)
	return out, err
}

// tailEvents returns what one transcript line says, or nothing when it is bookkeeping.
func tailEvents(line []byte) []TailEvent {
	var l tailLine
	if json.Unmarshal(line, &l) != nil || l.IsSidechain || l.IsMeta || l.IsCompactSummary {
		return nil
	}
	one := func(who, text string) []TailEvent {
		if text = strings.TrimSpace(text); text == "" {
			return nil
		}
		if strings.HasPrefix(text, "<task-notification>") {
			who = TailSystem
		}
		return []TailEvent{{At: l.Timestamp, Who: who, Text: text}}
	}
	switch l.Type {
	case "queue-operation":
		// A notice is queued here first; one the agent never read appears nowhere else.
		if l.Operation == "enqueue" {
			return one(TailUser, l.Content)
		}
		return nil
	case "attachment":
		switch a := l.Attachment; {
		case a == nil:
		case a.Type == "queued_command":
			return one(TailUser, contentText(a.Prompt))
		case a.Type == "task_status":
			return one(TailSystem, "background task "+a.Description+": "+a.Status)
		}
		return nil
	case "assistant", "user":
	default: // api-request-blob lines repeat the conversation
		return nil
	}
	if l.Message == nil {
		return nil
	}
	who := TailUser
	if l.Type == "assistant" {
		who = TailAgent
	}
	var blocks []tailBlock
	if json.Unmarshal(l.Message.Content, &blocks) != nil {
		return one(who, contentText(l.Message.Content))
	}
	var out []TailEvent
	for _, b := range blocks {
		switch b.Type {
		case "text":
			out = append(out, one(who, b.Text)...)
		case "tool_use":
			out = append(out, one(TailTool, b.Name+" "+string(b.Input))...)
		case "tool_result":
			out = append(out, one(TailResult, contentText(b.Content))...)
		}
	}
	return out
}

// AskedAgain looks for the last message typed to the agent that starts with prefix, and says
// whether it is there and whether the agent has put a card in the user's inbox since.
func AskedAgain(path, prefix string) (typed, card bool, err error) {
	err = scanBack(path, func(line []byte) bool {
		for _, e := range tailEvents(line) {
			switch {
			case e.Who == TailTool && (strings.HasPrefix(e.Text, "mcp__claudio__ask_question ") ||
				strings.HasPrefix(e.Text, "mcp__claudio__create_review ")):
				card = true
			case e.Who == TailUser && strings.HasPrefix(e.Text, prefix):
				typed = true
			}
		}
		return typed
	})
	return typed, typed && card, err
}
