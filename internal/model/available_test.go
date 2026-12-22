package model

import "testing"

func TestAvailableModelsAllows(t *testing.T) {
	empty := AvailableModels{}
	full := AvailableModels{Claude: []string{"opus", "sonnet"}, Agy: []string{"gemini-4-neon-high"}}
	for _, c := range []struct {
		a     AvailableModels
		agent string
		m     string
		want  bool
	}{
		{empty, AgentAgy, "anything", true},
		{empty, AgentClaude, "anything", true},
		{full, AgentAgy, "", true},
		{full, AgentAgy, "gemini-4-neon-high", true},
		{full, AgentAgy, "gemini-3-retired", false},
		{full, AgentAgy, "claude-opus-5-5", false}, // agy only takes its own ids
		{full, AgentClaude, "opus", true},
		{full, AgentClaude, "claude-opus-5-5", true},
		{full, AgentClaude, "claude-sonnet-4-6[1m]", true},
		{full, AgentClaude, "gpt-5", false},
		{full, AgentClaude, "claude-", false},
		{full, AgentClaude, "Claude Opus", false},
	} {
		if got := c.a.Allows(c.agent, c.m); got != c.want {
			t.Errorf("Allows(%s, %q) with %v = %v, want %v", c.agent, c.m, c.a.Claude, got, c.want)
		}
	}
}
