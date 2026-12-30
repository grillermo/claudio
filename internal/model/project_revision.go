package model

import (
	"fmt"
	"strings"
)

// ProjectRevision is a set of changes to the unstarted part of one project, proposed by an
// orchestrator pass because a follow-up draft (the information task) brought news or because the
// user gave feedback on the whole project. It is the `revision` field of SuggestionsRequest.
// Nothing in it is applied until the user approves the document review the server publishes for
// it. An older runner never sends one.
type ProjectRevision struct {
	ProjectID int64 `json:"project_id"`
	// InfoTaskID is the draft that brought the news, or 0 for whole-project feedback. When set, it
	// cannot run or be approved while the review waits for a decision, and is cancelled as absorbed
	// when the revision is applied.
	InfoTaskID int64            `json:"info_task_id,omitempty"`
	Summary    string           `json:"summary"` // why the project changes, for the user
	Edits      []RevisionEdit   `json:"edits,omitempty"`
	Cancels    []RevisionCancel `json:"cancels,omitempty"`
	NewTasks   []RevisionTask   `json:"new_tasks,omitempty"` // placed in the project
	// AddEdges may name the revision's own new tasks by client id (not those of the request's
	// new_tasks). RemoveEdges name existing tasks and questions by id.
	AddEdges    []SuggestedEdge `json:"add_edges,omitempty"`
	RemoveEdges []SuggestedEdge `json:"remove_edges,omitempty"`
}

// RevisionEdit rewrites a draft or queued task. An empty Title or Prompt keeps the current one.
type RevisionEdit struct {
	TaskID int64  `json:"task_id"`
	Title  string `json:"title,omitempty"`
	Prompt string `json:"prompt,omitempty"`
	Reason string `json:"reason"`
}

// RevisionCancel cancels a draft or queued task. Whatever waited for it stops waiting for it.
type RevisionCancel struct {
	TaskID int64  `json:"task_id"`
	Reason string `json:"reason"`
}

// RevisionTask is a task a revision adds to its project.
type RevisionTask struct {
	ClientID     string `json:"client_id"`
	Title        string `json:"title"`
	Prompt       string `json:"prompt"`
	Kind         string `json:"kind,omitempty"` // TaskKind*; empty means task
	PlanPath     string `json:"plan_path,omitempty"`
	PlanClientID string `json:"plan_client_id,omitempty"` // on an execute task: client_id of the task that writes its plan
	Reason       string `json:"reason"`
}

// RevisionOutcome is what deciding a revision's review did.
type RevisionOutcome struct {
	Tasks               []Task       // the tasks it added
	Dependencies        []Dependency // the edges it added
	RemovedDependencies []Dependency
	Skipped             []string // the changes that were not made and why, one sentence each
	JobID               int64    // the pass that carries the user's feedback, when changes were requested
}

// Check returns what is wrong with the revision as far as it tells by itself. Whether its tasks
// exist, are in the project and have not started is left to the caller.
func (r ProjectRevision) Check() []error {
	var errs []error
	fail := func(format string, a ...any) { errs = append(errs, fmt.Errorf("revision: "+format, a...)) }
	blank := func(s string) bool { return strings.TrimSpace(s) == "" }

	if r.ProjectID <= 0 {
		fail("project_id required")
	}
	if r.InfoTaskID < 0 {
		fail("info_task_id must not be negative")
	}
	if blank(r.Summary) {
		fail("summary required")
	}
	if len(r.Edits)+len(r.Cancels)+len(r.NewTasks)+len(r.AddEdges)+len(r.RemoveEdges) == 0 {
		fail("it changes nothing")
	}
	changed, cancelled := map[int64]bool{}, map[int64]bool{}
	change := func(what string, id int64, reason string) {
		switch {
		case id <= 0:
			fail("%s without a task_id", what)
		case id == r.InfoTaskID:
			fail("%s of task %d: it is the information task, which is absorbed on approval", what, id)
		case changed[id]:
			fail("task %d is changed twice", id)
		}
		changed[id] = true
		if blank(reason) {
			fail("%s of task %d has no reason", what, id)
		}
	}
	for _, e := range r.Edits {
		change("edit", e.TaskID, e.Reason)
		if blank(e.Title) && blank(e.Prompt) {
			fail("edit of task %d has no new title or prompt", e.TaskID)
		}
	}
	for _, c := range r.Cancels {
		change("cancel", c.TaskID, c.Reason)
		cancelled[c.TaskID] = true
	}
	clients, deploys := map[string]bool{}, 0
	for _, t := range r.NewTasks {
		if blank(t.ClientID) {
			fail("a new task has no client_id")
		} else if clients[t.ClientID] {
			fail("client_id %q is used by two tasks", t.ClientID)
		}
		clients[t.ClientID] = true
		if blank(t.Title) || blank(t.Prompt) || blank(t.Reason) {
			fail("new task %q needs a title, a prompt and a reason", t.ClientID)
		}
		if t.Kind == TaskKindDeploy {
			deploys++
		}
	}
	if deploys > 1 {
		fail("it adds %d deploy tasks", deploys)
	}
	for _, t := range r.NewTasks {
		if t.PlanClientID != "" && !clients[t.PlanClientID] {
			fail("new task %q: plan_client_id %q is not one of the revision's new tasks", t.ClientID, t.PlanClientID)
		}
	}
	for _, e := range r.AddEdges {
		name := "add_edges " + edgeName(e)
		if blank(e.Reason) {
			fail("%s has no reason", name)
		}
		if (e.FromID == 0) == (e.FromClientID == "") || (e.ToID == 0) == (e.ToClientID == "") {
			fail("%s: each end names one thing, by id or by client id", name)
		}
		for _, c := range []string{e.FromClientID, e.ToClientID} {
			if c != "" && !clients[c] {
				fail("%s: %q is not one of the revision's new tasks", name, c)
			}
		}
		fromTask := e.FromKind != DepKindQuestion
		if (fromTask && e.FromID == r.InfoTaskID && e.FromID != 0) || (e.ToID == r.InfoTaskID && e.ToID != 0) {
			fail("%s names the information task, which is absorbed on approval", name)
		}
		if (fromTask && cancelled[e.FromID]) || cancelled[e.ToID] {
			fail("%s names a task that the revision cancels", name)
		}
	}
	for _, e := range r.RemoveEdges {
		name := "remove_edges " + edgeName(e)
		if blank(e.Reason) {
			fail("%s has no reason", name)
		}
		if e.FromID <= 0 || e.ToID <= 0 || e.FromClientID != "" || e.ToClientID != "" {
			fail("%s: name both ends with from_id and to_id", name)
		}
		if e.ToID == r.InfoTaskID && e.ToID != 0 {
			fail("%s names the information task, which is absorbed on approval", name)
		}
	}
	return errs
}

func edgeName(e SuggestedEdge) string {
	end := func(id int64, client string) string {
		if client != "" {
			return fmt.Sprintf("%q", client)
		}
		return fmt.Sprint(id)
	}
	return end(e.FromID, e.FromClientID) + " -> " + end(e.ToID, e.ToClientID)
}
