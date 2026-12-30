package store

import (
	"errors"
	"fmt"
	"strings"

	"claudio/internal/model"
)

// cancelledTextCap bounds how much of a cancelled task's prompt the document shows: enough to
// recognize it.
const cancelledTextCap = 400

// revisionDocument is the Markdown the user judges a revision by. It must run on the state that
// run left: the new tasks and the dependency changes are read from it. info is nil for a revision
// proposed from feedback on the whole project.
func (s *Store) revisionDocument(proj model.Project, info *model.Task, rev model.ProjectRevision, texts map[int64]taskText, run *revisionRun) (string, error) {
	var b strings.Builder
	created := map[int64]bool{}
	for _, t := range run.tasks {
		created[t.ID] = true
	}
	var infoID int64
	if info != nil {
		infoID = info.ID
	}
	deps, err := s.dependencyLines(proj.ID, infoID, rev, created, run)
	if err != nil {
		return "", err
	}

	fmt.Fprintf(&b, "# Changes to %s\n\n%s\n\n", mdLine(proj.Title), strings.TrimSpace(rev.Summary))
	if info != nil {
		fmt.Fprintf(&b, "**Where the news comes from:** #%d %s\n\n", info.ID, mdLine(info.Title))
	} else {
		b.WriteString("**Where this comes from:** Your feedback on the project.\n\n")
	}
	var counts []string
	for _, c := range []struct {
		n    int
		what string
	}{{len(rev.Edits), "rewritten"}, {len(rev.Cancels), "cancelled"}, {len(run.tasks), "added"}} {
		if c.n > 0 {
			counts = append(counts, fmt.Sprintf("%d %s", c.n, c.what))
		}
	}
	if n := len(deps); n > 0 {
		counts = append(counts, fmt.Sprintf("%d dependency %s", n, plural(n, "change")))
	}
	fmt.Fprintf(&b, "**In short:** %s. Nothing changes until you decide.\n", strings.Join(counts, ", "))

	if len(rev.Edits) > 0 {
		b.WriteString("\n## Rewritten tasks\n")
	}
	for _, e := range rev.Edits {
		old := texts[e.TaskID]
		fmt.Fprintf(&b, "\n### #%d %s\n\n**Why:** %s\n", e.TaskID, mdLine(old.Title), strings.TrimSpace(e.Reason))
		if title := strings.TrimSpace(e.Title); title != "" && title != old.Title {
			fmt.Fprintf(&b, "\n**Old title:** %s\n\n**New title:** %s\n", mdLine(old.Title), mdLine(title))
		}
		if prompt := strings.TrimSpace(e.Prompt); prompt != "" && prompt != old.Prompt {
			fmt.Fprintf(&b, "\n**Old text**\n\n%s\n**New text**\n\n%s", verbatim(old.Prompt), verbatim(prompt))
		}
	}
	if len(rev.Cancels) > 0 {
		b.WriteString("\n## Cancelled tasks\n")
	}
	for _, c := range rev.Cancels {
		old := texts[c.TaskID]
		text := []rune(strings.TrimSpace(old.Prompt))
		if len(text) > cancelledTextCap {
			text = append(text[:cancelledTextCap:cancelledTextCap], '…')
		}
		fmt.Fprintf(&b, "\n### #%d %s\n\n**Why:** %s\n\n**It was**\n\n%s", c.TaskID, mdLine(old.Title), strings.TrimSpace(c.Reason), verbatim(string(text)))
	}
	if len(run.tasks) > 0 {
		b.WriteString("\n## New tasks\n")
	}
	for i, t := range run.tasks {
		if i >= len(rev.NewTasks) { // ensureFinalTask's
			fmt.Fprintf(&b, "\n### %s\n\n**Why:** the project now has several tasks and had no deploy task, so the server adds its usual one.\n", mdLine(t.Title))
			continue
		}
		n := rev.NewTasks[i]
		fmt.Fprintf(&b, "\n### %s\n\n**Why:** %s\n", mdLine(t.Title), strings.TrimSpace(n.Reason))
		if t.Kind != model.TaskKindTask {
			fmt.Fprintf(&b, "\n**Kind:** %s\n", t.Kind)
		}
		fmt.Fprintf(&b, "\n**Text**\n\n%s", verbatim(t.Prompt))
	}
	if len(deps) > 0 {
		b.WriteString("\n## Dependency changes\n\n" + strings.Join(deps, "\n") + "\n")
	}
	final, err := s.finalTask(proj.ID)
	if err != nil {
		return "", err
	}
	if final != nil {
		name, err := s.taskName(final.ID, created)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "\nThe deploy task %s waits for every task left in the project.\n", name)
	}
	if info != nil {
		fmt.Fprintf(&b, `
## What each decision does

- **Approve:** makes all these changes at once and cancels #%[1]d, because its information is then in the project. A task that has started or that you edited in the meantime is left alone, and you are told which.
- **Send feedback:** changes nothing. The orchestrator reads your comments and proposes again.
- **Reject:** changes nothing. #%[1]d stays a draft that you can approve or delete.
`, info.ID)
	} else {
		b.WriteString(`
## What each decision does

- **Approve:** makes all these changes at once. A task that has started or that you edited in the meantime is left alone, and you are told which.
- **Send feedback:** changes nothing. The orchestrator reads your comments and proposes again.
- **Reject:** changes nothing.
`)
	}
	return b.String(), nil
}

// dependencyLines lists the edges that run added and removed. The ones between the project's
// deploy task and its tasks follow from the rest and are left out.
func (s *Store) dependencyLines(projectID, infoID int64, rev model.ProjectRevision, created map[int64]bool, run *revisionRun) ([]string, error) {
	cancelled := map[int64]bool{}
	if infoID != 0 {
		cancelled[infoID] = true
	}
	for _, c := range rev.Cancels {
		cancelled[c.TaskID] = true
	}
	removal := map[[2]int64]string{}
	for _, e := range rev.RemoveEdges {
		removal[[2]int64{e.FromID, e.ToID}] = strings.TrimSpace(e.Reason)
	}
	var lines []string
	line := func(d model.Dependency, verb, why string) error {
		to, err := s.GetTask(d.TaskID)
		if err != nil {
			return err
		}
		if d.DepKind == model.DepKindTask {
			from, err := s.GetTask(d.DepID)
			if err != nil && !errors.Is(err, ErrNotFound) {
				return err
			}
			if err == nil && to.Kind == model.TaskKindDeploy && sameProject(to.ProjectID, &projectID) && sameProject(from.ProjectID, &projectID) {
				return nil
			}
		}
		toName, err := s.taskName(d.TaskID, created)
		if err != nil {
			return err
		}
		fromName := fmt.Sprintf("the answer to question #%d", d.DepID)
		if d.DepKind == model.DepKindTask {
			if fromName, err = s.taskName(d.DepID, created); err != nil {
				return err
			}
		}
		lines = append(lines, fmt.Sprintf("- %s %s %s: %s", toName, verb, fromName, why))
		return nil
	}
	for _, d := range run.removed {
		why := cmpOr(removal[[2]int64{d.DepID, d.TaskID}], "it is no longer needed")
		if d.DepKind == model.DepKindTask && cancelled[d.DepID] {
			why = "that one is cancelled"
		}
		if err := line(d, "**no longer waits** for", why); err != nil {
			return nil, err
		}
	}
	for _, d := range run.added {
		if err := line(d, "**now waits** for", cmpOr(strings.TrimSpace(d.Reason), "no reason given")); err != nil {
			return nil, err
		}
	}
	return lines, nil
}

// taskName is how the document names a task. A new one has no id yet: the preview's is undone.
func (s *Store) taskName(id int64, created map[int64]bool) (string, error) {
	t, err := s.GetTask(id)
	if errors.Is(err, ErrNotFound) {
		return fmt.Sprintf("#%d", id), nil
	}
	if err != nil {
		return "", err
	}
	if created[id] {
		return fmt.Sprintf("“%s” (new)", mdLine(t.Title)), nil
	}
	return fmt.Sprintf("#%d %s", id, mdLine(t.Title)), nil
}

// skippedSection is added to the document of an approved revision that could not be applied whole.
func skippedSection(skipped []string) string {
	var b strings.Builder
	b.WriteString("\n---\n\n## Skipped when you approved this\n\nThese changes were not made:\n\n")
	for _, s := range skipped {
		fmt.Fprintf(&b, "- %s.\n", mdLine(s))
	}
	return b.String()
}

var mdEscaper = strings.NewReplacer(`\`, `\\`, "`", "\\`", "*", `\*`, "_", `\_`, "[", `\[`, "]", `\]`, "<", `\<`, "#", `\#`)

// mdLine is a title as one line of literal Markdown text.
func mdLine(s string) string { return mdEscaper.Replace(strings.Join(strings.Fields(s), " ")) }

// verbatim shows a task's text exactly as it is, in a fence no run of backticks in it can end. The
// language is one the review page wraps (web/review.css): a prompt has long lines, and a phone is
// narrow. As plain Markdown its <placeholders> would vanish and its question blocks would be asked.
func verbatim(s string) string {
	fence := "```"
	for strings.Contains(s, fence) {
		fence += "`"
	}
	return fence + "prompt\n" + strings.TrimSpace(s) + "\n" + fence + "\n"
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}
