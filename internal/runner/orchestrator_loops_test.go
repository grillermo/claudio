package runner

import (
	"strings"
	"testing"

	"claudio/internal/model"
)

// loopGraph is followUpGraph with project 1 as a loop run's own, which takes no new tasks.
func loopGraph() model.AppGraph {
	g := followUpGraph()
	g.Projects[0].LoopID = ptr(7)
	return g
}

func TestFollowUpOfALoopRunTaskIsPlacedNormally(t *testing.T) {
	open, _ := followUpOf(followUpGraph(), model.OrchestrateJob{ID: 1, App: "claudio"})
	if open == nil || open.info.ID != 40 {
		t.Fatalf("fixture: %+v", open)
	}
	if f, _ := followUpOf(loopGraph(), model.OrchestrateJob{ID: 1, App: "claudio"}); f != nil {
		t.Fatalf("no revision can be proposed for a loop run's project: %+v", f)
	}
}

func TestRevisionMayNotAddToALoopRunProject(t *testing.T) {
	g := loopGraph()
	for name, rev := range map[string]model.ProjectRevision{
		"information task": {ProjectID: 1, InfoTaskID: 40, Summary: "s", Cancels: []model.RevisionCancel{{TaskID: 10, Reason: "r"}}},
		"new task": {ProjectID: 1, Summary: "s",
			NewTasks: []model.RevisionTask{{ClientID: "a", Title: "A", Prompt: "p", Reason: "r"}}},
	} {
		err := CheckSuggestions(model.SuggestionsRequest{Revision: &rev}, g, nil)
		if err == nil || !strings.Contains(err.Error(), "loop run") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestFeedbackOnALoopRunProjectMakesALinkedFollowUp(t *testing.T) {
	g := loopGraph()
	f, _ := followUpOf(g, model.OrchestrateJob{ID: 2, App: "claudio", ProjectID: 1, Summary: "do more"})
	if f == nil || !f.projectClosed {
		t.Fatalf("followUpOf = %+v", f)
	}
	req := model.SuggestionsRequest{
		NewTasks: []model.SuggestedTask{{ClientID: "f1", Title: "Follow up", Prompt: "do it", Kind: model.TaskKindTask,
			Placement: &model.Placement{Mode: model.PlacementFollowUp, NewProjectTitle: "More work", LinkedProjectID: ptr(1), Reason: "follows"}}},
		Edges: []model.SuggestedEdge{{FromKind: model.DepKindTask, FromID: 9, ToClientID: "f1", Reason: "after 9"}},
	}
	if err := CheckSuggestions(req, g, nil); err != nil {
		t.Errorf("linked follow-up rejected: %v", err)
	}
	req.NewTasks[0].Placement = &model.Placement{Mode: model.PlacementFollowUp, ProjectID: ptr(1), Reason: "joins"}
	if err := CheckSuggestions(req, g, nil); err == nil || !strings.Contains(err.Error(), "can no longer change") {
		t.Errorf("joining a loop run's project: err = %v", err)
	}
	if !strings.Contains(orchestratorSystemPrompt, "A project with a loop_id") {
		t.Error("the system prompt does not state the rule")
	}
}
