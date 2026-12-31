package reviewfile

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"claudio/internal/model"
)

const reviewed = "# Upload\n\nIt retries twice.\n\n- one\n- two\n\nThe end.\n"

func editOf(line, end int, quote, body string) model.ReviewAnnotation {
	return model.ReviewAnnotation{Kind: model.AnnotationKindEdit, LineStart: line, LineEnd: end, Quote: quote, Body: body}
}

// editedReview has two edits, stored out of order, and a comment.
func editedReview() model.Review {
	return model.Review{ID: 7, Content: reviewed, Annotations: []model.ReviewAnnotation{
		editOf(8, 8, "The end.", "The very end."),
		{Kind: model.AnnotationKindComment, LineStart: 1, LineEnd: 1, Quote: "Upload", Body: "Rename."},
		editOf(3, 3, "It retries twice.", "It retries three times.\n\nThen it stops."),
	}}
}

const edited = "# Upload\n\nIt retries three times.\n\nThen it stops.\n\n- one\n- two\n\nThe very end.\n"

func TestEditedText(t *testing.T) {
	if got, err := EditedText(editedReview()); err != nil || got != edited {
		t.Fatalf("EditedText = %q, %v", got, err)
	}
	plain := model.Review{Content: reviewed, Annotations: []model.ReviewAnnotation{{Kind: model.AnnotationKindComment, Quote: "Upload"}}}
	if got, err := EditedText(plain); err != nil || got != reviewed {
		t.Fatalf("without edits: %q, %v", got, err)
	}
}

func TestEditedLines(t *testing.T) {
	at, err := EditedLines(editedReview())
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string][4]int{
		"before every edit":   {1, 1, 1, 1},
		"the edit that grew":  {3, 3, 3, 5},
		"after it":            {5, 6, 7, 8},
		"the last edit":       {8, 8, 10, 10},
		"across an edit":      {1, 5, 1, 7},
		"starting at an edit": {3, 6, 3, 8},
	} {
		if s, e := at(c[0], c[1]); s != c[2] || e != c[3] {
			t.Errorf("%s: lines %d-%d became %d-%d, want %d-%d", name, c[0], c[1], s, e, c[2], c[3])
		}
	}
	plain, err := EditedLines(model.Review{Content: reviewed})
	if err != nil {
		t.Fatal(err)
	}
	if s, e := plain(5, 6); s != 5 || e != 6 {
		t.Errorf("without edits: %d-%d", s, e)
	}
}

// ApplyEdits adds blank lines around the new text here: they are not part of the block.
func TestEditedLinesLeavesOutAddedBlankLines(t *testing.T) {
	r := model.Review{Content: "intro\n# H\ntail\n", Annotations: []model.ReviewAnnotation{editOf(2, 2, "# H", "plain")}}
	if got, err := EditedText(r); err != nil || got != "intro\n\nplain\n\ntail\n" {
		t.Fatalf("EditedText = %q, %v", got, err)
	}
	at, err := EditedLines(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range [][4]int{{2, 2, 3, 3}, {1, 2, 1, 3}, {2, 3, 3, 5}} {
		if s, e := at(c[0], c[1]); s != c[2] || e != c[3] {
			t.Errorf("lines %d-%d became %d-%d, want %d-%d", c[0], c[1], s, e, c[2], c[3])
		}
	}
	r.Annotations[0].Body = ""
	at, err = EditedLines(r)
	if err != nil {
		t.Fatal(err)
	}
	if s, e := at(2, 2); s < 1 || e < s {
		t.Errorf("deleted block: %d-%d", s, e)
	}
}

// ApplyEdits adds a blank line for one edit that it does not add for that edit alone.
func TestEditedLinesWithBlankLinesAddedByLaterEdits(t *testing.T) {
	r := model.Review{Content: "a\n# H\n\nx\n# I\ny\n", Annotations: []model.ReviewAnnotation{
		editOf(2, 2, "# H", "# H2"), editOf(5, 5, "# I", "plain"),
	}}
	if got, err := EditedText(r); err != nil || got != "a\n\n# H2\n\nx\n\nplain\n\ny\n" {
		t.Fatalf("EditedText = %q, %v", got, err)
	}
	at, err := EditedLines(r)
	if err != nil {
		t.Fatal(err)
	}
	for line, want := range map[int]int{1: 1, 2: 3, 4: 5, 5: 7, 6: 9} {
		if s, e := at(line, line); s != want || e != want {
			t.Errorf("line %d became %d-%d, want %d", line, s, e, want)
		}
	}
}

func TestMergeEdits(t *testing.T) {
	ctx := context.Background()
	elsewhere := strings.Replace(reviewed, "- two\n", "- two\n- three\n", 1)
	for name, c := range map[string]struct{ file, want string }{
		"unchanged file":            {reviewed, edited},
		"file changed elsewhere":    {elsewhere, strings.Replace(edited, "- two\n", "- two\n- three\n", 1)},
		"already has the edits":     {edited, edited},
		"already has one of them":   {strings.Replace(reviewed, "The end.", "The very end.", 1), edited},
		"has text like git markers": {"<<<<<<< a\n=======\n>>>>>>> b\n\n" + reviewed, "<<<<<<< a\n=======\n>>>>>>> b\n\n" + edited},
	} {
		got, err := MergeEdits(ctx, c.file, reviewed, edited)
		if err != nil || got != c.want {
			t.Errorf("%s: %q, %v; want %q", name, got, err, c.want)
			continue
		}
		if again, err := MergeEdits(ctx, got, reviewed, edited); err != nil || again != got {
			t.Errorf("%s, twice: %q, %v", name, again, err)
		}
	}
}

func TestMergeEditsNamesConflicts(t *testing.T) {
	file := strings.NewReplacer("It retries twice.", "It never retries.", "The end.", "Fin.").Replace(reviewed)
	_, err := MergeEdits(context.Background(), file, reviewed, edited)
	var conflict *EditConflict
	if !errors.As(err, &conflict) || !slices.Equal(conflict.Passages, []string{"It retries three times.", "The very end."}) {
		t.Fatalf("err = %v", err)
	}
	if msg := err.Error(); !strings.Contains(msg, `"It retries three times.", "The very end."`) {
		t.Errorf("message: %s", msg)
	}
	// The user deleted a paragraph that the file has reworded: the file's text names it.
	_, err = MergeEdits(context.Background(), file, reviewed, strings.Replace(reviewed, "It retries twice.\n\n", "", 1))
	if !errors.As(err, &conflict) || !slices.Equal(conflict.Passages, []string{"It never retries."}) {
		t.Fatalf("deleted text: err = %v", err)
	}
}

func TestMergeEditsIgnoresTheUsersConflictStyle(t *testing.T) {
	// merge-file runs in a temporary directory: inside this repo it reads the repo's config.
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"config", "merge.conflictStyle", "diff3"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, out)
		}
	}
	t.Setenv("TMPDIR", repo)
	_, err := MergeEdits(context.Background(), "a\nsame\nfile\nb\n", "a\nbase\nb\n", "a\nsame\nmine\nb\n")
	var conflict *EditConflict
	if !errors.As(err, &conflict) || !slices.Equal(conflict.Passages, []string{"mine"}) {
		t.Fatalf("err = %v", err)
	}
}

// A clean merge that a second run would change again is refused: it would add the text twice.
func TestMergeEditsRefusesAMergeThatIsNotStable(t *testing.T) {
	got, err := MergeEdits(context.Background(), "167\n\n170\n\n169\n", "167\n\n168\n\n169\n", "167\n\n168\n\n171\n\n169\n")
	var conflict *EditConflict
	if !errors.As(err, &conflict) || !slices.Equal(conflict.Passages, []string{"171"}) {
		t.Fatalf("MergeEdits = %q, %v", got, err)
	}
}

func TestMergeEditsBlankConflict(t *testing.T) {
	// The file added a blank line where the user removed one: the line before names the place.
	_, err := MergeEdits(context.Background(), "a\n\n\nb\n", "a\n\nb\n", "a\nb\n")
	var conflict *EditConflict
	if !errors.As(err, &conflict) || !slices.Equal(conflict.Passages, []string{"a"}) {
		t.Fatalf("err = %v", err)
	}
	// With no text before it there is nothing to name.
	_, err = MergeEdits(context.Background(), "\n\nb\n", "\nb\n", "b\n")
	if !errors.As(err, &conflict) || len(conflict.Passages) != 0 || strings.Contains(err.Error(), " at") {
		t.Fatalf("at the start: err = %v", err)
	}
}

func TestMergeEditsSaysWhenLineEndingsDiffer(t *testing.T) {
	crlf := func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
	for name, c := range map[string]struct {
		file, reviewed, edited string
		differ                 bool
	}{
		"CRLF file": {crlf(reviewed), reviewed, edited, true},
		"LF file":   {reviewed, crlf(reviewed), crlf(edited), true},
		"both CRLF": {crlf("x\n"), crlf("a\n"), crlf("b\n"), false},
	} {
		_, err := MergeEdits(context.Background(), c.file, c.reviewed, c.edited)
		var conflict *EditConflict
		if !errors.As(err, &conflict) || strings.Contains(err.Error(), "line endings differ") != c.differ {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestRepoPath(t *testing.T) {
	for p, want := range map[string]string{
		"docs/a.md":                   "docs/a.md",
		"./docs/a.md":                 "docs/a.md",
		"/home/u/c/claudio/docs/a.md": "docs/a.md",
		"/Users/u/c/claudio/.worktrees/task-9/docs/a.md":    "docs/a.md",
		".worktrees/task-9/docs/a.md":                       "docs/a.md",
		"/home/u/c/other/docs/a.md":                         "/home/u/c/other/docs/a.md",
		"/home/u/c/other/.worktrees/task-1/docs/a.md":       "/home/u/c/other/.worktrees/task-1/docs/a.md",
		"/home/u/c/claudio-old/docs/superpowers/plans/a.md": "/home/u/c/claudio-old/docs/superpowers/plans/a.md",
	} {
		if got := RepoPath("claudio", p); got != want {
			t.Errorf("RepoPath(%q) = %q, want %q", p, got, want)
		}
	}
	const worktree = "/home/u/c/claudio/.worktrees/task-9/docs/a.md"
	if got := RepoPath("", worktree); got != worktree {
		t.Errorf("without an app: %q", got)
	}
}
