package usage

import (
	"reflect"
	"testing"
)

const nudgeLine = `{"type":"user","message":{"content":"NUDGE: ask again"}}`

func TestClaudeTail(t *testing.T) {
	p := writeLiveSession(t,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"too old"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Running it."},{"type":"tool_use","name":"Bash","input":{"command":"make"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","content":[{"type":"text","text":"in background"}]}]}}`,
		`{"type":"assistant","isSidechain":true,"message":{"content":[{"type":"text","text":"a subagent"}]}}`,
		`{"type":"user","isCompactSummary":true,"message":{"content":"summary"}}`,
		`{"type":"queue-operation","operation":"enqueue","content":"<task-notification>done</task-notification>"}`,
		`{"type":"attachment","attachment":{"type":"task_status","description":"make","status":"running"}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Waiting."}]}}`,
		`{"type":"assistant","message":{"cont`, // still being written
	)
	got, err := ClaudeTail(p, 2, 30)
	if err != nil {
		t.Fatal(err)
	}
	// It stops at the second agent message, counted from the end.
	want := []TailEvent{
		{Who: TailAgent, Text: "Running it."},
		{Who: TailTool, Text: `Bash {"command":"make"}`},
		{Who: TailResult, Text: "in background"},
		{Who: TailSystem, Text: "<task-notification>done</task-notification>"},
		{Who: TailSystem, Text: "background task make: running"},
		{Who: TailAgent, Text: "Waiting."},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if got, _ := ClaudeTail(p, 9, 1); len(got) != 1 || got[0].Text != "Waiting." {
		t.Errorf("limit 1: got %q", got)
	}
}

func TestAskedAgain(t *testing.T) {
	card := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"mcp__claudio__ask_question","input":{}}]}}`
	quoted := `{"type":"user","message":{"content":[{"type":"tool_result","content":"NUDGE: in a file"}]}}`
	for _, c := range []struct {
		name        string
		lines       []string
		typed, card bool
	}{
		{"never", []string{card, quoted}, false, false},
		{"ignored", []string{card, nudgeLine, quoted}, true, false},
		{"followed", []string{nudgeLine, card}, true, true},
		{"ignored the second time", []string{nudgeLine, card, nudgeLine}, true, false},
	} {
		typed, card, err := AskedAgain(writeLiveSession(t, c.lines...), "NUDGE")
		if err != nil || typed != c.typed || card != c.card {
			t.Errorf("%s: got %v %v %v", c.name, typed, card, err)
		}
	}
}
