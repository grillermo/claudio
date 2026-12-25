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
	got := p.Skills()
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
	got := p.Skills()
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
