package reviewfile

import (
	"context"
	"errors"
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
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "merge.conflictStyle")
	t.Setenv("GIT_CONFIG_VALUE_0", "zdiff3")
	_, err := MergeEdits(context.Background(), "a\nfile\nb\n", "a\nbase\nb\n", "a\nmine\nb\n")
	var conflict *EditConflict
	if !errors.As(err, &conflict) || !slices.Equal(conflict.Passages, []string{"mine"}) {
		t.Fatalf("err = %v", err)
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
		"/home/u/c/claudio-old/docs/superpowers/plans/a.md": "/home/u/c/claudio-old/docs/superpowers/plans/a.md",
	} {
		if got := RepoPath("claudio", p); got != want {
			t.Errorf("RepoPath(%q) = %q, want %q", p, got, want)
		}
	}
}
