package reviewfile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"claudio/internal/model"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadInsideCwd(t *testing.T) {
	cwd, home := t.TempDir(), t.TempDir()
	write(t, filepath.Join(cwd, "docs", "spec.md"), "intro\n\n# The Spec\n\nbody\n")
	doc, err := Read(cwd, "docs/spec.md", home)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Path != "docs/spec.md" || doc.Title != "The Spec" || !strings.Contains(doc.Content, "body") {
		t.Fatalf("unexpected doc: %+v", doc)
	}
	// An absolute path inside the cwd is reported relative to it.
	abs, err := filepath.EvalSymlinks(filepath.Join(cwd, "docs", "spec.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err = Read(cwd, abs, home)
	if err != nil || doc.Path != "docs/spec.md" || doc.Dir != filepath.Dir(abs) {
		t.Fatalf("absolute path: %+v, %v", doc, err)
	}
}

func TestReadUnderHomeC(t *testing.T) {
	cwd, home := t.TempDir(), t.TempDir()
	write(t, filepath.Join(home, "c", "other", "notes.txt"), "plain notes")
	doc, err := Read(cwd, filepath.Join(home, "c", "other", "notes.txt"), home)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(filepath.Join(home, "c", "other", "notes.txt"))
	if doc.Path != filepath.ToSlash(want) || doc.Title != "notes" {
		t.Fatalf("outside the cwd the resolved absolute path is reported; got %+v", doc)
	}
}

func TestReadRejects(t *testing.T) {
	cwd, home, outside := t.TempDir(), t.TempDir(), t.TempDir()
	write(t, filepath.Join(outside, "secret.md"), "# secret")
	write(t, filepath.Join(cwd, "script.sh"), "echo hi")
	write(t, filepath.Join(cwd, "big.md"), strings.Repeat("a", model.MaxReviewContent+1))
	write(t, filepath.Join(cwd, "bad.md"), "ok \xff\xfe not utf8")
	if err := os.Symlink(filepath.Join(outside, "secret.md"), filepath.Join(cwd, "link.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(cwd, "script.sh"), filepath.Join(cwd, "disguised.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cwd, "dir.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"":                                  "empty",
		"missing.md":                        "cannot read",
		"link.md":                           "outside", // symlink escaping both roots
		filepath.Join(outside, "secret.md"): "outside", // absolute path outside both roots
		"../" + filepath.Base(outside) + "/secret.md": "outside",
		"script.sh":    "extension",
		"disguised.md": "extension", // the resolved name counts
		"dir.md":       "regular file",
		"big.md":       "too large",
		"bad.md":       "UTF-8",
	}
	for path, want := range cases {
		_, err := Read(cwd, path, home)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Read(%q) error = %v, want it to mention %q", path, err, want)
		}
	}
}

func TestCheckContent(t *testing.T) {
	if err := CheckContent("# ok"); err != nil {
		t.Errorf("valid content rejected: %v", err)
	}
	for name, c := range map[string]string{"empty": "  \n", "huge": strings.Repeat("a", model.MaxReviewContent+1), "utf8": "a\xffb"} {
		if CheckContent(c) == nil {
			t.Errorf("%s content accepted", name)
		}
	}
}

func TestTitleOf(t *testing.T) {
	cases := []struct{ content, path, want string }{
		{"# Heading\n\ntext", "x.md", "Heading"},
		{"```\n# not a heading\n```\n# Real\n", "x.md", "Real"},
		{"## second level only\n", "/a/b/design-notes.md", "design-notes"},
		{"", "", "Untitled document"},
		{"# " + strings.Repeat("é", 300), "", strings.Repeat("é", model.MaxReviewTitle)},
	}
	for _, c := range cases {
		if got := TitleOf(c.content, c.path); got != c.want {
			t.Errorf("TitleOf(%q, %q) = %q, want %q", c.content, c.path, got, c.want)
		}
	}
}

func TestAppFromCwd(t *testing.T) {
	for cwd, want := range map[string]string{
		"/home/u/c/claudio":                 "claudio",
		"/Users/u/c/claudio/.worktrees/t-4": "claudio",
		"/home/u/c":                         "",
		"/tmp/x":                            "",
	} {
		if got := AppFromCwd(cwd); got != want {
			t.Errorf("AppFromCwd(%q) = %q, want %q", cwd, got, want)
		}
	}
}

func TestAbsURL(t *testing.T) {
	for _, c := range []struct{ base, u, want string }{
		{"http://h:4610", "/r/42", "http://h:4610/r/42"},
		{"http://h:4610/", "/r/42", "http://h:4610/r/42"},
		{"http://h:4610", "http://other/r/42", "http://other/r/42"},
		{"http://h:4610", "", ""},
	} {
		if got := AbsURL(c.base, c.u); got != c.want {
			t.Errorf("AbsURL(%q, %q) = %q, want %q", c.base, c.u, got, c.want)
		}
	}
}
