package api

import (
	"strings"
	"testing"

	"claudio/internal/model"
)

const introEdited = "A new intro."

// editIntro replaces the paragraph "Intro paragraph." of specV1 as the page does.
func editIntro(t *testing.T, e *reviewEnv, r model.Review) {
	t.Helper()
	body := map[string]any{"cell": nil, "html": "<p>" + introEdited + "</p>", "expected_updated_at": nil, "source": "ios"}
	if c := e.call(t, "PUT", "/api/reviews/"+itoa(r.ID)+"/edits/b1", body, nil); c != 200 {
		t.Fatalf("edit: %d", c)
	}
}

func TestApprovalNoteListsTheEdits(t *testing.T) {
	e := newReviewEnv(t)
	r, task := openReview(t, e, nil)
	editIntro(t, e, r)
	var got model.Review
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "approved", "source": "ios"}, &got); c != 200 || got.Decision != model.ReviewDecisionApprovedWithNote {
		t.Fatalf("approve: %d %+v", c, got)
	}
	after, err := e.st.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	job, err := e.st.OrchestrateJobForReview(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	for where, note := range map[string]string{"task": after.ApprovalNote, "job": job.Summary} {
		for _, want := range []string{"Intro paragraph.", introEdited, "Claudio writes them to the file", "do not apply them again"} {
			if !strings.Contains(note, want) {
				t.Errorf("the %s's note is missing %q:\n%s", where, want, note)
			}
		}
	}
}

func TestSendFeedbackWithOnlyAnEdit(t *testing.T) {
	e := newReviewEnv(t)
	r, _ := openReview(t, e, nil)
	editIntro(t, e, r)
	var got model.Review
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "changes_requested", "source": "ios"}, &got); c != 200 || got.RevisionTaskID == nil {
		t.Fatalf("feedback: %d %+v", c, got)
	}
	task, err := e.st.GetTask(*got.RevisionTaskID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1. Before anything else, run `~/.local/bin/claudio review-apply " + itoa(r.ID) + "`", "Intro paragraph.", introEdited} {
		if !strings.Contains(task.Prompt, want) {
			t.Errorf("prompt is missing %q:\n%s", want, task.Prompt)
		}
	}
}

func TestRejectWithOnlyAnEditWritesNothing(t *testing.T) {
	e := newReviewEnv(t)
	r, task := openReview(t, e, nil)
	editIntro(t, e, r)
	if c := e.call(t, "POST", decisionPath(r), map[string]string{"decision": "rejected", "source": "ios"}, nil); c != 200 {
		t.Fatalf("reject: %d", c)
	}
	if after, _ := e.st.GetTask(task.ID); after.ApprovalNote != "" {
		t.Errorf("approval note = %q", after.ApprovalNote)
	}
	if jobs := docJobsOf(t, e); len(jobs) != 0 {
		t.Errorf("jobs: %+v", jobs)
	}
}

// frozenEdits is a review with an edit that adds two lines and a comment below it.
func frozenEdits(path string) model.Review {
	return model.Review{ID: 5, Version: 1, Title: "Spec", App: "claudio", Path: path, Content: specV1, Annotations: []model.ReviewAnnotation{
		{Kind: model.AnnotationKindEdit, StartBlock: "b1", EndBlock: "b1", LineStart: 3, LineEnd: 3,
			Quote: "Intro paragraph.", Body: "First.\n\nSecond."},
		{Kind: model.AnnotationKindComment, StartBlock: "b3", EndBlock: "b3", LineStart: 7, LineEnd: 7,
			Quote: "The design is simple.", Body: "Say how."},
	}}
}

func TestRevisionPromptWithEditsAndAFile(t *testing.T) {
	p := revisionPrompt(frozenEdits("docs/spec.md"))
	for _, want := range []string{
		"1. Before anything else, run `~/.local/bin/claudio review-apply 5` in this checkout.",
		"resolve the conflict in the reviewer's favor",
		"\n2. Revise the document",
		"Keep the reviewer's wording exactly, except where another comment of theirs asks for a change.",
		"\n3. Commit the revised file",
		"\n4. Call the `create_review` tool with review_id: 5, path: \"docs/spec.md\"",
		"\n5. Call `complete_task`",
		"(line 9)", // the comment, two lines below where it was
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt is missing %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "(line 7)") {
		t.Errorf("the comment has its line in the unedited text:\n%s", p)
	}
}

// A retried revision task must not apply the edits again, and a failing command must not stop it.
func TestRevisionPromptSaysWhenToSkipOrReplaceReviewApply(t *testing.T) {
	p := revisionPrompt(frozenEdits("docs/spec.md"))
	step, _, _ := strings.Cut(p[strings.Index(p, "\n1. "):], "\n2. ")
	for _, want := range []string{"already has a commit", "skip this step", "any other reason", "by hand"} {
		if !strings.Contains(step, want) {
			t.Errorf("step 1 lacks %q: %s", want, step)
		}
	}
}

func TestRevisionPromptWithEditsAndNoFile(t *testing.T) {
	p := revisionPrompt(frozenEdits(""))
	for _, want := range []string{
		"with the reviewer's own edits already in it",
		"\n1. Revise the document",
		"Keep the reviewer's wording exactly",
		"2. Do not touch any file.",
		"\n## Edited document\n\n```markdown\n# Spec\n\nFirst.\n\nSecond.\n\n## Design\n\nThe design is simple.\n```\n",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt is missing %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "review-apply") || strings.Contains(p, "## Original document") {
		t.Errorf("prompt:\n%s", p)
	}
}

func TestRevisionPromptWithoutEditsIsAsBefore(t *testing.T) {
	r := frozenEdits("docs/spec.md")
	r.Annotations = r.Annotations[1:]
	p := revisionPrompt(r)
	if strings.Contains(p, "review-apply") || strings.Contains(p, "wording") || !strings.Contains(p, "\n1. Revise the document") || !strings.Contains(p, "(line 7)") {
		t.Errorf("prompt:\n%s", p)
	}
}

func TestApprovalNoteOfAReviewWithoutAFile(t *testing.T) {
	note := approvalNote(frozenEdits(""), model.ReviewDecisionApprovedWithNote, "")
	if !strings.Contains(note, "`get_review` returns the text with the edits in it") || strings.Contains(note, "writes them to the file") {
		t.Errorf("note:\n%s", note)
	}
}

// A review published from a subfolder names its file from the root of the repo, which is where
// the revision task runs.
func TestEditedReviewFromASubfolderNamesTheFileFromTheRoot(t *testing.T) {
	r := frozenEdits("spec.md")
	r.Cwd = "/home/u/c/claudio/.worktrees/task-7/docs"
	p := revisionPrompt(r)
	for _, want := range []string{"the file `docs/spec.md`", "path: \"docs/spec.md\"", "\ndocs/spec.md\n"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt is missing %q:\n%s", want, p)
		}
	}
	if note := approvalNote(r, model.ReviewDecisionApprovedWithNote, ""); !strings.Contains(note, "\ndocs/spec.md\n") {
		t.Errorf("note:\n%s", note)
	}
}
