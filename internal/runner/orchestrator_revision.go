package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"claudio/internal/model"
)

// followUp is the one draft a pass decides on: whether its information changes the unstarted tasks
// of the project it follows up (model.ProjectRevision), or it is a task like any other.
type followUp struct {
	info      model.Task
	originIDs []int64 // the unstarted project tasks it follows up; empty with feedback
	projects  []int64 // the projects of those tasks: one, unless the info task could join none
	feedback  bool    // the user asked for changes to the revision that an earlier pass proposed
}

// followUpOf returns the follow-up the pass decides on, or nil, and the waiting drafts it leaves
// for later passes, which the server must not settle. A pass takes one follow-up and no other
// draft, so that it can give the whole project its attention. A pass that has other instructions
// (a document, or a summary somebody wrote) takes none.
func followUpOf(graph model.AppGraph, job model.OrchestrateJob) (*followUp, []int64) {
	tasks := graphTasks(graph)
	var waiting, followUps []int64
	var next *followUp
	for _, n := range graph.Nodes {
		if n.Task == nil || n.Task.Status != model.TaskStatusDraft || !n.Task.OrchestratorNeeded || n.Task.ID == job.InfoTaskID {
			continue
		}
		waiting = append(waiting, n.Task.ID)
		if n.Task.RevisionReviewID != nil || n.Task.Kind == model.TaskKindDeploy {
			continue
		}
		if origins := unstartedOrigins(*n.Task, graph, tasks); len(origins) > 0 {
			followUps = append(followUps, n.Task.ID)
			if next == nil || n.Task.ID < next.info.ID {
				next = &followUp{info: *n.Task}
				for _, o := range origins {
					next.originIDs = append(next.originIDs, o.ID)
					if !slices.Contains(next.projects, *o.ProjectID) {
						next.projects = append(next.projects, *o.ProjectID)
					}
				}
			}
		}
	}
	switch {
	case job.InfoTaskID != 0:
		f := &followUp{info: tasks[job.InfoTaskID], feedback: true}
		if f.info.ProjectID != nil {
			f.projects = []int64{*f.info.ProjectID}
		}
		if shownStatus(f.info) != model.TaskStatusDraft || len(f.projects) == 0 {
			f = nil // cancelled or approved meanwhile: there is nothing left to propose
		}
		return f, waiting
	case job.AttachesDocument() || (job.Summary != "" && job.Summary != model.PlaceTasksSummary):
		return nil, followUps
	case next == nil:
		return nil, nil
	}
	return next, slices.DeleteFunc(waiting, func(id int64) bool { return id == next.info.ID })
}

// followUpHeading is how the composed prompt of a follow-up names its original. The clients add the
// task first and its edge right after, and keep the task when the edge fails: then only this says
// what it follows up.
var followUpHeading = regexp.MustCompile(`Follow-up to task #(\d+) "`)

// unstartedOrigins returns the tasks that t follows up, by an edge the user drew, and that are in a
// project t is in or can join and have not started.
func unstartedOrigins(t model.Task, graph model.AppGraph, tasks map[int64]model.Task) []model.Task {
	var ids []int64
	for _, e := range graph.Edges {
		if e.ToKind == model.DepKindTask && e.ToID == t.ID && e.FromKind == model.DepKindTask && e.Source == model.DepSourceUser {
			ids = append(ids, e.FromID)
		}
	}
	if len(ids) == 0 {
		if m := followUpHeading.FindStringSubmatch(t.Prompt); m != nil {
			if id, err := strconv.ParseInt(m[1], 10, 64); err == nil {
				ids = append(ids, id)
			}
		}
	}
	var out []model.Task
	for _, id := range ids {
		o, ok := tasks[id]
		if ok && o.ProjectID != nil && unstarted(o) && (t.ProjectID == nil || *t.ProjectID == *o.ProjectID) {
			out = append(out, o)
		}
	}
	return out
}

func graphTasks(graph model.AppGraph) map[int64]model.Task {
	tasks := map[int64]model.Task{}
	for _, n := range graph.Nodes {
		if n.Task != nil {
			tasks[n.Task.ID] = *n.Task
		}
	}
	return tasks
}

// shownStatus is the task's status, or for a held one the status it goes back to.
func shownStatus(t model.Task) string {
	if t.Status != model.TaskStatusOnHold {
		return t.Status
	}
	if t.PrevStatus == "" {
		return model.TaskStatusDraft
	}
	return t.PrevStatus
}

func unstarted(t model.Task) bool {
	s := shownStatus(t)
	return s == model.TaskStatusDraft || s == model.TaskStatusQueued
}

var (
	namedTasks = regexp.MustCompile(`(?i)(?:#|\b(?:tasks?|tareas?)[\s-]*(?:(?:number|n[uú]mero|no\.?)\s*)?#?)\d+(?:(?:\s*,\s*(?:(?:and|or|y|o)\s+)?|\s+(?:and|or|y|o|&)\s+)#?\d+)*`)
	digits     = regexp.MustCompile(`\d+`)
)

// taskNumbers returns the task numbers a text names, as in "#12", "task 12" or "tasks 12, 13 and
// 14", each once. It may return a number that names something else (a review, a question).
func taskNumbers(text string) []int64 {
	var ids []int64
	for _, m := range namedTasks.FindAllString(text, -1) {
		for _, d := range digits.FindAllString(m, -1) {
			if id, err := strconv.ParseInt(d, 10, 64); err == nil && id > 0 && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

// named returns the task numbers in the follow-up's text and, with feedback, in the user's.
func (f *followUp) named(job model.OrchestrateJob) []int64 {
	text := f.info.Title + "\n" + f.info.Prompt
	if f.feedback {
		text += "\n" + job.Summary
	}
	return slices.DeleteFunc(taskNumbers(text), func(id int64) bool { return id == f.info.ID })
}

// maxNamedLookups bounds the requests a text full of numbers can cause.
const maxNamedLookups = 20

// finishedElsewhere reads the finished tasks the follow-up names that the graph lacks, which are
// tasks of other apps. One that cannot be read is left out: the pass can still ask.
func (o *Orchestrator) finishedElsewhere(ctx context.Context, f *followUp, graph model.AppGraph, job model.OrchestrateJob) []model.Task {
	if f == nil || o.Task == nil {
		return nil
	}
	tasks := graphTasks(graph)
	ids := slices.DeleteFunc(f.named(job), func(id int64) bool { _, here := tasks[id]; return here })
	var out []model.Task
	for _, id := range ids[:min(len(ids), maxNamedLookups)] {
		t, err := o.Task(ctx, id)
		if err != nil {
			if !errors.Is(err, ErrNotFound) {
				log.Printf("orchestrate %s: read task %d, which follow-up %d names: %v", job.App, id, f.info.ID, err)
			}
			continue
		}
		if t.Status == model.TaskStatusDone {
			out = append(out, t)
		}
	}
	return out
}

// instruction is the Job section's line that tells the pass what to do.
func (f *followUp) instruction(job model.OrchestrateJob) string {
	if f == nil { // feedback on a revision whose information task is gone
		return fmt.Sprintf("The Trigger summary is the user's feedback on a project revision, but its information task %d is no longer a draft: change nothing, return no revision and empty new_tasks and edges, and say so in summary.", job.InfoTaskID)
	}
	if f.feedback {
		return fmt.Sprintf("The Trigger summary is the user's feedback on the project revision you proposed from draft task %d, and that proposal. Propose it again as the feedback asks (see \"When a follow-up may change its project\"), with info_task_id %d and project_id %d. Leave every other draft for a later pass.",
			f.info.ID, f.info.ID, f.projects[0])
	}
	return fmt.Sprintf("Draft task %d follows up %s %s of %s %s, not started yet. Decide what it does to that project (see \"When a follow-up may change its project\"). Leave every other draft without a place for a later pass.",
		f.info.ID, plural(len(f.originIDs), "task"), joinIDs(f.originIDs), plural(len(f.projects), "project"), joinIDs(f.projects))
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

func joinIDs(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(parts, ", ")
}

// finishedSection shows the finished tasks that are not in the graph.
func finishedSection(tasks []model.Task) (string, error) {
	if len(tasks) == 0 {
		return "", nil
	}
	type finished struct {
		ID      int64  `json:"id"`
		App     string `json:"app"`
		Title   string `json:"title"`
		Prompt  string `json:"prompt"`
		Summary string `json:"summary"`
	}
	out := make([]finished, len(tasks))
	for i, t := range tasks {
		out[i] = finished{t.ID, t.App, t.Title, t.Prompt, t.Summary}
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return "", err
	}
	return "\n## Finished Tasks of Other Apps That the Follow-up Names (JSON)\nFor information only: they are not in the graph, so never use their ids in an edge.\n```json\n" + string(b) + "\n```\n", nil
}

// checkRevisionPass checks a pass's revision against what the pass was asked: only a pass that
// decides on a follow-up may propose one, from that follow-up, and it proposes nothing else.
func checkRevisionPass(req model.SuggestionsRequest, f *followUp) error {
	if req.Revision == nil {
		return nil
	}
	if f == nil {
		return errors.New("revision: the Job section names no follow-up to decide on, so the output must have no revision")
	}
	if req.Revision.InfoTaskID != f.info.ID {
		return fmt.Errorf("revision: info_task_id is %d, but the follow-up to decide on is task %d", req.Revision.InfoTaskID, f.info.ID)
	}
	if !slices.Contains(f.projects, req.Revision.ProjectID) {
		return fmt.Errorf("revision: project_id is %d, but the follow-up belongs to %s %s", req.Revision.ProjectID, plural(len(f.projects), "project"), joinIDs(f.projects))
	}
	return nil
}

// checkRevision is CheckSuggestions for the revision: the rules the server enforces that the graph
// is enough to check. Like the rest, they must be stated in orchestratorSystemPrompt. The server
// alone finds dependency cycles.
func checkRevision(req model.SuggestionsRequest, graph model.AppGraph, tasks map[int64]model.Task, questions map[int64]bool) []error {
	rev := *req.Revision
	errs := rev.Check()
	fail := func(format string, a ...any) { errs = append(errs, fmt.Errorf("revision: "+format, a...)) }

	if len(req.NewTasks)+len(req.Edges)+len(req.MoveTasks) > 0 || req.ReplaceTaskID != nil || req.Project != nil {
		fail("it must be the only change of the pass: leave out project, replace_task_id and move_tasks, and leave the top-level new_tasks and edges empty")
	}
	if !slices.ContainsFunc(graph.Projects, func(p model.Project) bool { return p.ID == rev.ProjectID }) {
		fail("project %d is not one of this app's projects", rev.ProjectID)
	}
	inProject := func(t model.Task) bool { return t.ProjectID != nil && *t.ProjectID == rev.ProjectID }

	switch info, ok := tasks[rev.InfoTaskID]; {
	case !ok:
		fail("information task %d is not a task in this app's graph", rev.InfoTaskID)
	case shownStatus(info) != model.TaskStatusDraft:
		fail("information task %d is %s, not a draft", info.ID, info.Status)
	case info.Kind == model.TaskKindDeploy:
		fail("information task %d is a deploy task", info.ID)
	case info.ProjectID != nil && !inProject(info):
		fail("information task %d is in project %d, not %d", info.ID, *info.ProjectID, rev.ProjectID)
	}

	target := func(what string, id int64) {
		if id == 0 || id == rev.InfoTaskID { // Check says so
			return
		}
		switch t, ok := tasks[id]; {
		case !ok:
			fail("%s task %d: it is not a task in this app's graph", what, id)
		case !inProject(t):
			fail("%s task %d: it is not in project %d", what, id, rev.ProjectID)
		case !unstarted(t):
			fail("%s task %d: it is %s, and only a draft or queued task can change", what, id, t.Status)
		}
	}
	for _, e := range rev.Edits {
		target("edits", e.TaskID)
		t := tasks[e.TaskID]
		title, prompt := strings.TrimSpace(e.Title), strings.TrimSpace(e.Prompt)
		if (title != "" || prompt != "") && (title == "" || title == t.Title) && (prompt == "" || prompt == t.Prompt) {
			fail("edits task %d: the new text is the one it has", e.TaskID)
		}
	}
	cancelled := map[int64]bool{}
	for _, c := range rev.Cancels {
		target("cancels", c.TaskID)
		cancelled[c.TaskID] = true
	}

	var deploy *model.Task // the project's deploy task
	var left []int64       // its other unfinished tasks that stay
	for _, n := range graph.Nodes {
		if n.Task == nil || !inProject(*n.Task) || n.Task.Status == model.TaskStatusCancelled {
			continue
		}
		switch t := n.Task; {
		case t.Kind == model.TaskKindDeploy:
			deploy = t
		case t.Status != model.TaskStatusDone && !cancelled[t.ID] && t.ID != rev.InfoTaskID:
			left = append(left, t.ID)
		}
	}
	if deploy != nil {
		if !unstarted(*deploy) {
			fail("the deploy task %d of project %d is %s: the project can no longer change", deploy.ID, rev.ProjectID, deploy.Status)
		}
		if cancelled[deploy.ID] && len(left)+len(rev.NewTasks) > 0 {
			fail("cancels the deploy task %d while the project still has work: edit it instead", deploy.ID)
		}
	}

	news := map[string]model.RevisionTask{}
	for _, t := range rev.NewTasks {
		news[t.ClientID] = t
	}
	for _, t := range rev.NewTasks {
		plan, hasPlan := news[t.PlanClientID]
		switch t.Kind {
		case "", model.TaskKindTask, model.TaskKindExplainer:
		case model.TaskKindDeploy:
			if deploy != nil {
				fail("new task %q: project %d already has the deploy task %d", t.ClientID, rev.ProjectID, deploy.ID)
			}
		case model.TaskKindPlan:
			if strings.TrimSpace(t.PlanPath) == "" {
				fail("new task %q: a plan task needs a plan_path", t.ClientID)
			}
		case model.TaskKindExecute:
			if !hasPlan || plan.Kind != model.TaskKindPlan || plan.PlanPath != t.PlanPath {
				fail("new task %q: an execute task needs the plan_client_id and the plan_path of a plan task of the same revision", t.ClientID)
			}
		default:
			fail("new task %q: unknown kind %q", t.ClientID, t.Kind)
		}
	}

	checkFrom := func(what string, e model.SuggestedEdge) {
		switch e.FromKind {
		case model.DepKindTask:
			if _, ok := tasks[e.FromID]; e.FromID != 0 && !ok {
				fail("%s from task %d: it is not a task in this app's graph", what, e.FromID)
			}
		case model.DepKindQuestion:
			if e.FromClientID != "" {
				fail("%s from question %q: a question has no client id", what, e.FromClientID)
			} else if !questions[e.FromID] {
				fail("%s from question %d: it is not a question in this app's graph", what, e.FromID)
			}
		default:
			fail("%s into %s: unknown from_kind %q", what, edgeEnd(e.ToID, e.ToClientID), e.FromKind)
		}
	}
	for _, e := range rev.AddEdges {
		checkFrom("add_edges", e)
		target("add_edges into", e.ToID)
	}
	for _, e := range rev.RemoveEdges {
		target("remove_edges into", e.ToID)
		if !slices.ContainsFunc(graph.Edges, func(g model.GraphEdge) bool {
			return g.ToKind == model.DepKindTask && g.ToID == e.ToID && g.FromKind == e.FromKind && g.FromID == e.FromID
		}) {
			fail("remove_edges: task %d does not wait for %s %d", e.ToID, e.FromKind, e.FromID)
		}
		if from, ok := tasks[e.FromID]; ok && deploy != nil && e.ToID == deploy.ID && e.FromKind == model.DepKindTask && inProject(from) && !cancelled[from.ID] {
			fail("remove_edges: the deploy task %d waits for all the other tasks of its project, %d included", deploy.ID, from.ID)
		}
	}
	return errs
}
