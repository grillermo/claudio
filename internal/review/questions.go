package review

import (
	"bytes"
	"fmt"
	"html"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
)

// Question is a fenced block the reviewer answers by picking options: a "radio" fence takes
// one option, a "checkbox" fence takes any number. Lines before the first list item are the
// question; each top-level list item is an option, with indented lines continuing it:
//
//	```radio
//	Which store do we use?
//	- SQLite (recommended)
//	- Postgres
//	```
//
// The fence is what opts in: a plain "- [ ]" list stays a list, because plans use it for steps.
type Question struct {
	Block              string // "b4", the block's id
	Multi              bool   // checkbox: any number of options
	Text               string // markdown
	Options            []string
	LineStart, LineEnd int
}

const kindQuestion = "question"

// optionRe is a list item, with or without a "[ ]" or "( )" marker, which is dropped.
var optionRe = regexp.MustCompile(`^ {0,3}[-*+][ \t]+(?:(?:\[[ xX]?\]|\([ xX]?\))[ \t]+)?(\S.*)$`)

// parseQuestion reads a fenced block as a question. ok is false for any other fence, and for
// one with no question text or fewer than two options, which then shows as plain code.
func parseQuestion(n *ast.FencedCodeBlock, src []byte) (q Question, ok bool) {
	switch strings.ToLower(string(n.Language(src))) {
	case "radio":
	case "checkbox":
		q.Multi = true
	default:
		return q, false
	}
	textLines, options := questionParts(n, src)
	for _, o := range options {
		s, _ := joinLines(o)
		q.Options = append(q.Options, s)
	}
	s, _ := joinLines(textLines)
	q.Text = strings.TrimSpace(s)
	return q, q.Text != "" && len(q.Options) >= 2
}

// fenceLine is one line of a question fence, and where it starts in the document.
type fenceLine struct {
	text string
	off  int
}

// questionParts splits a fence into the question's lines and each option's lines.
func questionParts(n *ast.FencedCodeBlock, src []byte) (text []fenceLine, options [][]fenceLine) {
	for i := 0; i < n.Lines().Len(); i++ {
		seg := n.Lines().At(i)
		line := strings.TrimRight(string(seg.Value(src)), " \t\r\n")
		if m := optionRe.FindStringSubmatch(line); m != nil {
			options = append(options, []fenceLine{{m[1], seg.Start}})
		} else if k := len(options); k == 0 {
			text = append(text, fenceLine{line, seg.Start})
		} else if t := strings.TrimSpace(line); t != "" {
			options[k-1] = append(options[k-1], fenceLine{t, seg.Start})
		}
	}
	return text, options
}

// optionMarkdown is what an option is rendered from: its line breaks are kept.
func optionMarkdown(o string) string { return strings.ReplaceAll(o, "\n", "  \n") }

// html is the question as form controls. The inputs are disabled until the page enables them
// (web/questions.js), so a closed review stays read-only.
func (q Question) html(m goldmark.Markdown) (string, error) {
	var b strings.Builder
	typ, role, hint := "radio", "radiogroup", "Choose one"
	if q.Multi {
		typ, role, hint = "checkbox", "group", "Choose any"
	}
	text, err := fragment(m, q.Text)
	if err != nil {
		return "", err
	}
	id := html.EscapeString(q.Block)
	fmt.Fprintf(&b, "<div class=\"question\" role=\"%s\" aria-labelledby=\"q-%s\">\n<div class=\"q-text\" id=\"q-%s\">%s</div>\n<div class=\"q-hint\">%s</div>\n",
		role, id, id, text, hint)
	for i, o := range q.Options {
		label, err := fragment(m, optionMarkdown(o))
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "<label class=\"q-opt\"><input type=\"%s\" name=\"q-%s\" value=\"%d\" disabled><div class=\"q-label\">%s</div></label>\n",
			typ, id, i, label)
	}
	b.WriteString("</div>")
	return b.String(), nil
}

// fragment renders markdown under the same rules as the document (no raw HTML).
func fragment(m goldmark.Markdown, src string) (string, error) {
	var buf bytes.Buffer
	err := m.Convert([]byte(src), &buf)
	return strings.TrimSpace(buf.String()), err
}

// Questions lists a document's questions in document order.
func Questions(src string) ([]Question, error) {
	blocks, err := Render(src)
	if err != nil {
		return nil, err
	}
	var out []Question
	for _, b := range blocks {
		if b.Question != nil {
			out = append(out, *b.Question)
		}
	}
	return out, nil
}

// CheckAnswer reports why selected (option indexes) cannot answer q, or nil. Empty is valid:
// it clears the answer.
func (q Question) CheckAnswer(selected []int) error {
	if !q.Multi && len(selected) > 1 {
		return fmt.Errorf("%s takes one option", q.Block)
	}
	seen := map[int]bool{}
	for _, i := range selected {
		if i < 0 || i >= len(q.Options) || seen[i] {
			return fmt.Errorf("bad option %d for %s", i, q.Block)
		}
		seen[i] = true
	}
	return nil
}

// Answer is a question with the option indexes the reviewer picked (none: not answered).
type Answer struct {
	Question
	Selected []int
}

// Answers pairs every question of a document with its picks, keyed by block id. It is nil when
// nothing was answered. The questions left blank are kept, so the agent knows they are open.
func Answers(src string, picks map[string][]int) ([]Answer, error) {
	if len(picks) == 0 {
		return nil, nil
	}
	qs, err := Questions(src)
	if err != nil {
		return nil, err
	}
	var out []Answer
	answered := false
	for _, q := range qs {
		sel := picks[q.Block]
		answered = answered || len(sel) > 0
		out = append(out, Answer{Question: q, Selected: sel})
	}
	if !answered {
		return nil, nil
	}
	return out, nil
}

func writeAnswers(sb *strings.Builder, answers []Answer) {
	if len(answers) == 0 {
		return
	}
	sb.WriteString("\n## Answers to the document's questions\n")
	for _, a := range answers {
		hint := "choose one"
		if a.Multi {
			hint = "choose any"
		}
		fmt.Fprintf(sb, "\n### %s (%s, %s)\n", oneLine(a.Text), lineRef(a.LineStart, a.LineEnd), hint)
		picked := map[int]bool{}
		for _, i := range a.Selected {
			picked[i] = true
		}
		for i, o := range a.Options {
			mark := " "
			if picked[i] {
				mark = "x"
			}
			fmt.Fprintf(sb, "- [%s] %s\n", mark, oneLine(o))
		}
		if len(a.Selected) == 0 {
			sb.WriteString("\nNot answered.\n")
		}
	}
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
