package api

import (
	"strings"
	"testing"
	"time"

	"claudio/internal/model"
)

const editMD = "# Spec\n\nIntro paragraph.\n\n| A | B |\n|---|---|\n| one | two |\n\n---\n\n```radio\nWhich?\n- X\n- Y\n```\n"

func editReview(t *testing.T, e *reviewEnv, content string) model.Review {
	t.Helper()
	var r model.Review
	if c := e.call(t, "POST", "/api/reviews", newReviewBody(content), &r); c != 201 {
		t.Fatalf("create: %d", c)
	}
	e.wantPush(t)
	return r
}

func putEdit(t *testing.T, e *reviewEnv, r model.Review, block string, cell *int, html string, expected *time.Time, out any) int {
	t.Helper()
	return e.call(t, "PUT", "/api/reviews/"+itoa(r.ID)+"/edits/"+block,
		model.EditInput{Cell: cell, HTML: html, ExpectedUpdatedAt: expected, Source: model.ReviewSourceIOS}, out)
}

func fetch(t *testing.T, e *reviewEnv, r model.Review) model.Review {
	t.Helper()
	var got model.Review
	if c := e.call(t, "GET", "/api/reviews/"+itoa(r.ID), nil, &got); c != 200 {
		t.Fatalf("get: %d", c)
	}
	return got
}

func TestEditingAParagraph(t *testing.T) {
	e := newReviewEnv(t)
	r := editReview(t, e, editMD)
	original := fetch(t, e, r)
	if !original.Editable || original.EditedContent != "" {
		t.Fatalf("before: %+v", original)
	}
	events := e.events()

	var first, second, removed model.EditResult
	if c := putEdit(t, e, r, "b1", nil, "<p>Intro, <strong>reworded</strong>.</p>", nil, &first); c != 200 || first.Annotation == nil ||
		first.Annotation.Kind != "edit" || first.Annotation.Quote != "Intro paragraph." || first.Annotation.Body != "Intro, **reworded**." {
		t.Fatalf("first: %d %+v", c, first)
	}
	if b := first.Block; b.ID != "b1" || b.Kind != "paragraph" || b.LineStart != 3 || !strings.Contains(b.HTML, "<strong>reworded</strong>") {
		t.Fatalf("redrawn block: %+v", b)
	}
	got := fetch(t, e, r)
	if got.Content != editMD || got.EditedContent != strings.Replace(editMD, "Intro paragraph.", "Intro, **reworded**.", 1) {
		t.Fatalf("content %q, edited %q", got.Content, got.EditedContent)
	}
	if got.Blocks[1] != first.Block || len(got.Blocks) != len(original.Blocks) || got.Blocks[2] != original.Blocks[2] {
		t.Fatalf("blocks: %+v", got.Blocks)
	}

	// The same save again, as after a lost reply.
	if c := putEdit(t, e, r, "b1", nil, "<p>Intro, <strong>reworded</strong>.</p>", nil, &second); c != 200 ||
		second.Annotation == nil || second.Annotation.ID != first.Annotation.ID || !second.Annotation.UpdatedAt.Equal(first.Annotation.UpdatedAt) {
		t.Fatalf("repeat: %d %+v", c, second)
	}
	if c := putEdit(t, e, r, "b1", nil, "<p>Shorter.</p>", &first.Annotation.UpdatedAt, &second); c != 200 || second.Annotation.Body != "Shorter." {
		t.Fatalf("second: %d %+v", c, second)
	}
	if c := putEdit(t, e, r, "b1", nil, "<p>Intro paragraph.</p>", &second.Annotation.UpdatedAt, &removed); c != 200 ||
		removed.Annotation != nil || removed.Block != original.Blocks[1] {
		t.Fatalf("original text: %d %+v", c, removed)
	}
	if got := eventTypes(events()); got != "review.annotation.created,review.annotation.updated,review.annotation.deleted" {
		t.Fatalf("events: %s", got)
	}
}

func TestDeletingAndRevertingABlock(t *testing.T) {
	e := newReviewEnv(t)
	r := editReview(t, e, editMD)
	var res model.EditResult
	for range 2 { // the second is a repeat
		if c := putEdit(t, e, r, "b1", nil, "", nil, &res); c != 200 || res.Annotation == nil || res.Annotation.Body != "" || res.Block.ID != "b1" || res.Block.HTML != "" {
			t.Fatalf("delete: %d %+v", c, res)
		}
	}
	got := fetch(t, e, r)
	if strings.Contains(got.EditedContent, "Intro") || got.Blocks[2].ID != "b2" || got.Blocks[2].Kind != "table" {
		t.Fatalf("after deleting: %q %+v", got.EditedContent, got.Blocks)
	}
	if c := e.call(t, "DELETE", "/api/reviews/"+itoa(r.ID)+"/annotations/"+itoa(res.Annotation.ID), nil, nil); c != 204 {
		t.Fatalf("revert: %d", c)
	}
	if got := fetch(t, e, r); got.EditedContent != "" || !strings.Contains(got.Blocks[1].HTML, "Intro paragraph.") {
		t.Fatalf("after reverting: %+v", got)
	}
}

func TestEditingTwoCellsInARow(t *testing.T) {
	e := newReviewEnv(t)
	r := editReview(t, e, editMD)
	third, fourth := 2, 3 // the header's cells are 0 and 1
	var one, two model.EditResult
	if c := putEdit(t, e, r, "b2", &third, "<td>uno</td>", nil, &one); c != 200 {
		t.Fatalf("first cell: %d", c)
	}
	if c := putEdit(t, e, r, "b2", &fourth, "<td>dos</td>", &one.Annotation.UpdatedAt, &two); c != 200 || two.Annotation.ID != one.Annotation.ID {
		t.Fatalf("second cell: %d %+v", c, two)
	}
	for _, want := range []string{"uno", "dos", "| A | B |"} {
		if !strings.Contains(two.Annotation.Body, want) {
			t.Errorf("table lacks %q: %q", want, two.Annotation.Body)
		}
	}
	if !strings.Contains(two.Block.HTML, "uno") || !strings.Contains(two.Block.HTML, "dos") {
		t.Errorf("redrawn table: %s", two.Block.HTML)
	}
}

func TestAStaleEditAnswers409WithTheOtherText(t *testing.T) {
	e := newReviewEnv(t)
	r := editReview(t, e, editMD)
	var phone model.EditResult
	putEdit(t, e, r, "b1", nil, "<p>From the phone.</p>", nil, &phone)
	var c model.EditConflict
	if code := putEdit(t, e, r, "b1", nil, "<p>From the Mac.</p>", nil, &c); code != 409 || c.Code != model.ConflictStale ||
		c.Annotation == nil || c.Annotation.Body != "From the phone." || !strings.Contains(c.Block.HTML, "From the phone.") {
		t.Fatalf("Mac: %d %+v", code, c)
	}
	// Reverted on the phone: there is no edit any more.
	e.call(t, "DELETE", "/api/reviews/"+itoa(r.ID)+"/annotations/"+itoa(phone.Annotation.ID), nil, nil)
	c = model.EditConflict{}
	if code := putEdit(t, e, r, "b1", nil, "<p>From the Mac.</p>", &phone.Annotation.UpdatedAt, &c); code != 409 ||
		c.Annotation != nil || !strings.Contains(c.Block.HTML, "Intro paragraph.") {
		t.Fatalf("Mac, after the revert: %d %+v", code, c)
	}
}

func TestEditsThatAreRefused(t *testing.T) {
	e := newReviewEnv(t)
	r := editReview(t, e, editMD)
	cell, far := 0, 99
	for name, c := range map[string]struct {
		block string
		cell  *int
		html  string
		want  int
	}{
		"unknown block":           {"b9", nil, "x", 404},
		"horizontal line":         {"b3", nil, "x", 422},
		"question":                {"b4", nil, "x", 422},
		"table without a cell":    {"b2", nil, "x", 422},
		"cell of a paragraph":     {"b1", &cell, "x", 422},
		"cell the table has not":  {"b2", &far, "<td>x</td>", 422},
		"over the length allowed": {"b1", nil, "<p>" + strings.Repeat("a", model.MaxEditBody+1) + "</p>", 422},
		"request too large":       {"b1", nil, strings.Repeat("a", maxEditRequest), 413},
	} {
		if got := putEdit(t, e, r, c.block, c.cell, c.html, nil, nil); got != c.want {
			t.Errorf("%s: got %d, want %d", name, got, c.want)
		}
	}
	var res model.EditResult
	putEdit(t, e, r, "b1", nil, "<p>New.</p>", nil, &res)
	notes := "/api/reviews/" + itoa(r.ID) + "/annotations"
	if c := e.call(t, "PATCH", notes+"/"+itoa(res.Annotation.ID), model.AnnotationUpdate{Body: "x"}, nil); c != 422 {
		t.Errorf("PATCH of an edit: %d", c)
	}
	body := commentBody()
	body["kind"] = "edit"
	if c := e.call(t, "POST", notes, body, nil); c != 422 {
		t.Errorf("POST of an edit: %d", c)
	}
	e.call(t, "POST", decisionPath(r), map[string]string{"decision": "rejected", "source": "ios"}, nil)
	if c := putEdit(t, e, r, "b1", nil, "<p>Late.</p>", &res.Annotation.UpdatedAt, nil); c != 409 {
		t.Errorf("a decided review: %d", c)
	}
	if got := fetch(t, e, r); got.Editable || got.Blocks[1].HTML != res.Block.HTML || !strings.Contains(got.EditedContent, "New.") {
		t.Errorf("the edits must stay visible after rejecting: %+v", got)
	}
}

func TestAProjectRevisionIsNotEditable(t *testing.T) {
	e := newReviewEnv(t)
	r, _, _ := proposeRevision(t, e)
	if got := fetch(t, e, r); got.Editable {
		t.Error("shown as editable")
	}
	if c := putEdit(t, e, r, "b0", nil, "<h1>Mine</h1>", nil, nil); c != 422 {
		t.Errorf("got %d, want 422", c)
	}
}

// An earlier edit loses how the source was written; typing the original text again gets it back.
func TestRestoringTheOriginalTextRemovesTheEdit(t *testing.T) {
	e := newReviewEnv(t)
	r := editReview(t, e, "An _old_ word.\n")
	var changed, restored model.EditResult
	if c := putEdit(t, e, r, "b0", nil, "<p>A new word.</p>", nil, &changed); c != 200 || changed.Annotation == nil {
		t.Fatalf("change: %d %+v", c, changed)
	}
	var stale model.EditConflict
	if c := putEdit(t, e, r, "b0", nil, "<p>An <em>old</em> word.</p>", nil, &stale); c != 409 || stale.Annotation == nil {
		t.Fatalf("stale restore: %d %+v", c, stale)
	}
	if c := putEdit(t, e, r, "b0", nil, "<p>An <em>old</em> word.</p>", &changed.Annotation.UpdatedAt, &restored); c != 200 || restored.Annotation != nil {
		t.Fatalf("restore: %d %+v", c, restored.Annotation)
	}
	if got := fetch(t, e, r); got.EditedContent != "" || len(got.Annotations) != 0 {
		t.Fatalf("after restoring: %q %+v", got.EditedContent, got.Annotations)
	}
}

func TestTheNextVersionIsComparedWithTheEditedText(t *testing.T) {
	e := newReviewEnv(t)
	r := editReview(t, e, specV1)
	putEdit(t, e, r, "b1", nil, "<p>My own intro.</p>", nil, nil)
	next := newReviewBody(strings.Replace(specV1, "Intro paragraph.", "My own intro.", 1) + "\nMore.\n")
	next["review_id"] = r.ID
	var v2 model.Review
	if c := e.call(t, "POST", "/api/reviews", next, &v2); c != 201 || !strings.HasPrefix(v2.DiffSummary, "+2 / -0 lines") {
		t.Fatalf("v2: %d %q", c, v2.DiffSummary)
	}
	var d struct {
		Hunks []struct {
			Op    string   `json:"op"`
			Lines []string `json:"lines"`
		} `json:"hunks"`
	}
	e.call(t, "GET", "/api/reviews/"+itoa(v2.ID)+"/diff", nil, &d)
	for _, h := range d.Hunks {
		if h.Op == "del" || h.Op == "add" && strings.Contains(strings.Join(h.Lines, "\n"), "intro") {
			t.Errorf("the diff shows the user's own edit: %+v", h)
		}
	}
}

// The agent replaces a version the user had only edited.
func TestPublishingOverAnOpenVersionReturnsItsEdits(t *testing.T) {
	e := newReviewEnv(t)
	r := editReview(t, e, specV1)
	putEdit(t, e, r, "b1", nil, "<p>My own intro.</p>", nil, nil)
	next := newReviewBody(specV1 + "\nMore.\n")
	next["review_id"] = r.ID
	for _, want := range []int{201, 200} { // the second is a repeat
		var v2 model.Review
		c := e.call(t, "POST", "/api/reviews", next, &v2)
		if c != want || v2.EditedContent != "" {
			t.Fatalf("%d, want %d: %+v", c, want, v2)
		}
		for _, s := range []string{"Intro paragraph.", "My own intro.", unwrittenEdits} {
			if !strings.Contains(v2.UndeliveredFeedback, s) {
				t.Errorf("feedback lacks %q:\n%s", s, v2.UndeliveredFeedback)
			}
		}
	}
}

func TestAnImageTheUserDeletedIsNoChangeOfTheNextVersion(t *testing.T) {
	r := model.Review{Content: "![a](a.png)\n\n![b](b.png)\n", EditedContent: "![b](b.png)\n",
		Images:      []model.ReviewImage{{Ref: "a.png", SHA256: "1"}, {Ref: "b.png", SHA256: "2"}},
		Annotations: []model.ReviewAnnotation{{Kind: model.AnnotationKindEdit, StartBlock: "b0", Quote: "![a](a.png)"}}}
	if got := imagesLeft(r); len(got) != 1 || got["b.png"] != "2" {
		t.Fatalf("got %v", got)
	}
}

// Deleting an edited review fails the job that was to write its edits; the queue is told.
func TestDeletingAnEditedReviewAnnouncesItsFailedJob(t *testing.T) {
	e := newReviewEnv(t)
	r := editReview(t, e, editMD)
	var res model.EditResult
	if c := putEdit(t, e, r, "b1", nil, "<p>Reworded.</p>", nil, &res); c != 200 {
		t.Fatalf("edit: %d", c)
	}
	if c := e.call(t, "POST", "/api/reviews/"+itoa(r.ID)+"/decision", model.ReviewDecision{
		Decision: model.ReviewDecisionApproved, Source: model.ReviewSourceIOS}, nil); c != 200 {
		t.Fatalf("approve: %d", c)
	}
	events := e.events()
	if c := e.call(t, "DELETE", "/api/reviews/"+itoa(r.ID), nil, nil); c != 204 {
		t.Fatalf("delete: %d", c)
	}
	if got := eventTypes(events()); got != "orchestrate.updated,review.deleted" {
		t.Fatalf("events: %s", got)
	}
}
