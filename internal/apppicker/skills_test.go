package apppicker

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func writeSkill(t *testing.T, root, folder, content string) {
	t.Helper()
	dir := filepath.Join(root, "agents-configs", "skills", folder)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSkillsMissingFolder(t *testing.T) {
	p := &Picker{Root: t.TempDir()}
	got := p.Skills("")
	if got == nil || len(got) != 0 {
		t.Fatalf("Skills() = %#v, want empty non-nil slice", got)
	}
}

func TestSkillsReadsFrontmatterSortedAndSkipsBroken(t *testing.T) {
	root := t.TempDir()
	writeSkill(t, root, "report", "---\nname: report\ndescription: >\n  Answer as a standalone HTML page\n  instead of a long terminal reply.\n---\n# Body\n")
	writeSkill(t, root, "brainstorming", "---\r\nname: brainstorming\r\ndescription: \"Use when starting \\\"creative\\\" work.\"\r\n---\r\n")
	writeSkill(t, root, "adr", "---\nname: adr\ndescription: Capture ADRs.\nmetadata:\n  name: ignored-nested\n  description: ignored-nested\n---\n")
	writeSkill(t, root, "single-quoted", "---\nname: 'single-quoted'\ndescription: 'It''s single quoted.'\n---\n")
	writeSkill(t, root, "literal", "---\nname: literal\ndescription: |-\n  Line one.\n  Line two.\n---\n")
	writeSkill(t, root, "no-desc", "---\nname: no-desc\n---\n")

	// Broken or non-skill entries that must be skipped without error.
	writeSkill(t, root, "broken-no-fm", "# Just a heading\nNo frontmatter here.\n")
	writeSkill(t, root, "broken-unclosed", "---\nname: broken-unclosed\ndescription: never closed\n")
	writeSkill(t, root, "broken-no-name", "---\ndescription: missing name\n---\n")
	writeSkill(t, root, "broken-empty-name", "---\nname:   \ndescription: blank name\n---\n")
	writeSkill(t, root, ".hidden", "---\nname: hidden\ndescription: dot folder\n---\n")
	if err := os.MkdirAll(filepath.Join(root, "agents-configs", "skills", "empty-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "agents-configs", "skills", "README.md"), []byte("not a folder"), 0o644); err != nil {
		t.Fatal(err)
	}

	p := &Picker{Root: root}
	got := p.Skills("")
	want := []Skill{
		{Name: "adr", Description: "Capture ADRs."},
		{Name: "brainstorming", Description: `Use when starting "creative" work.`},
		{Name: "literal", Description: "Line one. Line two."},
		{Name: "no-desc", Description: ""},
		{Name: "report", Description: "Answer as a standalone HTML page instead of a long terminal reply."},
		{Name: "single-quoted", Description: "It's single quoted."},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Skills() =\n%#v\nwant:\n%#v", got, want)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSkillsOfAnApp(t *testing.T) {
	root := t.TempDir()
	writeSkill(t, root, "report", "---\nname: report\ndescription: global report\n---\n")
	writeSkill(t, root, "adr", "---\nname: adr\ndescription: global adr\n---\n")
	writeSkill(t, root, "deploy", "---\nname: deploy\ndescription: global deploy\n---\n")
	local := filepath.Join(root, "jobs", ".claude")
	writeFile(t, filepath.Join(local, "skills", "start", "SKILL.md"), "---\ndescription: no name, so the folder's\n---\n")
	writeFile(t, filepath.Join(local, "skills", "folder", "SKILL.md"), "---\nname: report\ndescription: local report\n---\n")
	writeFile(t, filepath.Join(local, "skills", "broken", "SKILL.md"), "no frontmatter\n")
	writeFile(t, filepath.Join(local, "skills", "README.md"), "not a folder\n")
	writeFile(t, filepath.Join(local, "commands", "apply.md"), "# /apply\nNo frontmatter.\n")
	writeFile(t, filepath.Join(local, "commands", "deploy.md"), "---\nname: ignored\ndescription: local deploy\n---\n")
	writeFile(t, filepath.Join(local, "commands", "start.md"), "---\ndescription: loses to the skill\n---\n")
	writeFile(t, filepath.Join(local, "commands", "notes.txt"), "not a command\n")
	writeFile(t, filepath.Join(local, "commands", "dir.md", "x"), "a folder, not a command\n")
	writeFile(t, filepath.Join(root, "other", ".claude", "skills", "secret", "SKILL.md"), "---\nname: secret\n---\n")
	if err := os.MkdirAll(filepath.Join(root, "plain"), 0o755); err != nil {
		t.Fatal(err)
	}

	p := &Picker{Root: root}
	want := []Skill{
		{Name: "adr", Description: "global adr"},
		{Name: "apply"},
		{Name: "deploy", Description: "local deploy"},
		{Name: "report", Description: "local report"},
		{Name: "start", Description: "no name, so the folder's"},
	}
	if got := p.Skills("jobs"); !slices.Equal(got, want) {
		t.Fatalf("Skills(jobs) =\n%#v\nwant:\n%#v", got, want)
	}

	global := []Skill{
		{Name: "adr", Description: "global adr"},
		{Name: "deploy", Description: "global deploy"},
		{Name: "report", Description: "global report"},
	}
	for _, app := range []string{"", "plain", "unknown", NewAppName} {
		if got := p.Skills(app); !slices.Equal(got, global) {
			t.Errorf("Skills(%q) = %#v, want the global list", app, got)
		}
	}
}

func TestSkillsAppCannotLeaveRoot(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "c")
	writeSkill(t, root, "adr", "---\nname: adr\n---\n")
	for _, dir := range []string{filepath.Join(parent, "x"), root, filepath.Join(root, "jobs", "nested"), filepath.Join(root, ".hidden")} {
		writeFile(t, filepath.Join(dir, ".claude", "skills", "secret", "SKILL.md"), "---\nname: secret\n---\n")
	}
	p := &Picker{Root: root}
	for _, app := range []string{"../x", "jobs/../../x", filepath.Join(parent, "x"), ".", "..", "jobs/nested", "jobs/", ".hidden"} {
		if got := p.Skills(app); !slices.Equal(got, []Skill{{Name: "adr"}}) {
			t.Errorf("Skills(%q) = %#v, want the global list", app, got)
		}
	}
}
