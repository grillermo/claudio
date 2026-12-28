package model

import "time"

// What a check looks at (TaskCheck.Kind).
const (
	CheckKindTest      = "test"
	CheckKindTypecheck = "typecheck"
	CheckKindLint      = "lint"
	CheckKindBuild     = "build"
)

// CheckKinds are the Kind values, in the order a task's checks are listed.
var CheckKinds = []string{CheckKindTest, CheckKindTypecheck, CheckKindLint, CheckKindBuild}

// How a check's last run ended (TaskCheck.LastResult). Unknown means the check ran but nothing
// shows how it ended, e.g. a pipe hid its exit status: never read it as a pass.
const (
	CheckPassed  = "passed"
	CheckFailed  = "failed"
	CheckUnknown = "unknown"
)

// CheckResults are the LastResult values.
var CheckResults = []string{CheckPassed, CheckFailed, CheckUnknown}

// MaxCheckCommand bounds TaskCheck.Command, in characters.
const MaxCheckCommand = 80

// TaskCheck sums up the runs of one check (a test, type check, lint or build command) the
// task's agent executed. Command is a short label, not the full command line: it leaves out
// options, environment variables and output. Like run numbers, checks never ride on the Task
// (decision D9); GET /api/tasks/{id}/checks returns them.
type TaskCheck struct {
	Kind       string    `json:"kind"` // CheckKind*
	Command    string    `json:"command"`
	Runs       int       `json:"runs"`
	LastResult string    `json:"last_result"` // Check{Passed,Failed,Unknown}
	LastRunAt  time.Time `json:"last_run_at"`
}

// PutChecksRequest is the body of PUT /api/tasks/{id}/checks: every check of the task,
// replacing the ones stored before. Checks is required; an empty list clears them.
type PutChecksRequest struct {
	Checks []TaskCheck `json:"checks"`
}
