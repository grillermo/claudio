package review

import (
	"reflect"
	"strings"
	"testing"
)

const questionDoc = "# Plan\n\n- [ ] a step, not a question\n\n```radio\nWhich **store**?\n- [ ] SQLite `wal`\n  One file.\n- ( ) Postgres\n```\n\ntext\n\n~~~checkbox\nWhich exports?\n\n* CSV\n* PDF\n* <b>JSON</b>\n~~~\n"

func TestRenderQuestions(t *testing.T) {
	blocks, err := Render(questionDoc)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, b := range blocks {
		kinds = append(kinds, b.Kind)
	}
	if want := []string{"heading", "list", "question", "paragraph", "question"}; !reflect.DeepEqual(kinds, want) {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
	one, many := blocks[2], blocks[4]
	if one.LineStart != 5 || one.LineEnd != 10 {
		t.Errorf("radio lines %d-%d", one.LineStart, one.LineEnd)
	}
	if one.Question.Multi || !reflect.DeepEqual(one.Question.Options, []string{"SQLite `wal`\nOne file.", "Postgres"}) {
		t.Errorf("radio: %+v", one.Question)
	}
	for _, want := range []string{`type="radio" name="q-b2" value="1" disabled`, "<strong>store</strong>", "<code>wal</code>"} {
		if !strings.Contains(one.HTML, want) {
			t.Errorf("radio html lacks %q:\n%s", want, one.HTML)
		}
	}
	if !many.Question.Multi || len(many.Question.Options) != 3 || strings.Count(many.HTML, `type="checkbox"`) != 3 {
		t.Errorf("checkbox: %+v\n%s", many.Question, many.HTML)
	}
	if strings.Contains(many.HTML, "<b>") {
		t.Error("raw HTML in an option must stay off")
	}
}

func TestIncompleteQuestionStaysCode(t *testing.T) {
	for _, src := range []string{
		"```radio\nOnly one option?\n- a\n```", "```radio\n- no\n- question\n```", "```checkbox\n```", "```yaml\nx:\n- a\n- b\n```",
	} {
		blocks, err := Render(src)
		if err != nil || len(blocks) != 1 || blocks[0].Kind != "code" || blocks[0].Question != nil {
			t.Errorf("%q: %+v, %v", src, blocks, err)
		}
	}
}

func TestCheckAnswer(t *testing.T) {
	one := Question{Options: []string{"a", "b"}}
	many := Question{Options: []string{"a", "b"}, Multi: true}
	if one.CheckAnswer(nil) != nil || one.CheckAnswer([]int{1}) != nil || many.CheckAnswer([]int{0, 1}) != nil {
		t.Error("a valid answer was refused")
	}
	if one.CheckAnswer([]int{0, 1}) == nil || one.CheckAnswer([]int{2}) == nil || one.CheckAnswer([]int{-1}) == nil || many.CheckAnswer([]int{0, 0}) == nil {
		t.Error("a bad answer was accepted")
	}
}

func TestFeedbackListsAnswers(t *testing.T) {
	if a, err := Answers(questionDoc, nil); a != nil || err != nil {
		t.Fatalf("no picks: %v, %v", a, err)
	}
	a, err := Answers(questionDoc, map[string][]int{"b2": {1}})
	if err != nil {
		t.Fatal(err)
	}
	got := Feedback(FeedbackInput{Version: 1, Decision: "changes_requested", Answers: a})
	want := `# Document Feedback — version 1, changes requested

## Answers to the document's questions

### Which **store**? (lines 5-10, choose one)
- [ ] SQLite ` + "`wal`" + ` One file.
- [x] Postgres

### Which exports? (lines 14-20, choose any)
- [ ] CSV
- [ ] PDF
- [ ] <b>JSON</b>

Not answered.
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}
