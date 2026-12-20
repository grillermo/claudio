// Package model holds the types shared by the server, the proxy and the app's JSON.
package model

import "time"

// Option is one choice of a multiple-choice question.
type Option struct {
	Label       string `json:"label" jsonschema:"short label shown on the button"`
	Description string `json:"description,omitempty" jsonschema:"one line explaining the option"`
}

// QuestionInput is one question as a session asks it.
type QuestionInput struct {
	Question    string   `json:"question" jsonschema:"the full question"`
	Header      string   `json:"header" jsonschema:"very short label, at most 12 characters"`
	Options     []Option `json:"options" jsonschema:"2 to 4 choices; may be empty for a free-text question"`
	MultiSelect bool     `json:"multiSelect" jsonschema:"true when several options may be chosen"`
}

// Answer is what the user decided. At least one of Selected or Text is set.
type Answer struct {
	Selected []string `json:"selected,omitempty"`
	Note     string   `json:"note,omitempty"`
	Text     string   `json:"text,omitempty"`
	Source   string   `json:"source"` // "app" or "terminal"
}

// Session identifies one running claudio-proxy (one Claude Code session).
type Session struct {
	ID      string `json:"id"`
	Machine string `json:"machine"`
	Cwd     string `json:"cwd"`
}

// Question is a stored card.
type Question struct {
	ID          int64      `json:"id"`
	SessionID   string     `json:"session_id"`
	Machine     string     `json:"machine"`
	Cwd         string     `json:"cwd"`
	Project     string     `json:"project"`
	Question    string     `json:"question"`
	Header      string     `json:"header"`
	Options     []Option   `json:"options"`
	MultiSelect bool       `json:"multi_select"`
	Summary     string     `json:"summary"`
	Attention   string     `json:"attention"`
	Status      string     `json:"status"` // "open" or "answered"
	Stale       bool       `json:"stale"`  // session sent no heartbeat for StaleAfter
	Answer      *Answer    `json:"answer,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	AnsweredAt  *time.Time `json:"answered_at,omitempty"`
}

// AskRequest is the body of POST /api/questions.
type AskRequest struct {
	Session   Session         `json:"session"`
	Summary   string          `json:"summary"`
	Attention string          `json:"attention"`
	Questions []QuestionInput `json:"questions"`
}

// Event is pushed to app clients over the WebSocket.
type Event struct {
	Type     string    `json:"type"` // "question.created" or "question.updated"
	Question *Question `json:"question"`
}

const (
	StatusOpen     = "open"
	StatusAnswered = "answered"

	// StaleAfter is how long a session may go without a heartbeat before its cards show as stale.
	StaleAfter = 2 * time.Minute
	// ReattachWindow is how long an answered question can be picked up again by an identical ask.
	ReattachWindow = 24 * time.Hour
)

// Device is an APNs-registered client device.
type Device struct {
	Token       string `json:"token"`
	Environment string `json:"environment"` // "sandbox" or "production"
	Platform    string `json:"platform"`    // "ios" or "macos"
}
