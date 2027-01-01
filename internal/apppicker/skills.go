package apppicker

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Skill is one skill or slash command the New Task `/` autocomplete offers.
type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Skills lists the global skills (<Root>/agents-configs/skills) and, when app is a folder
// under Root, that app's own skills (.claude/skills) and slash commands (.claude/commands),
// sorted by name. Each name appears once: the app's skill wins over its command, and both
// win over the global skill. New App, "" or an unknown app get only the global ones.
// Missing directories and broken files are skipped rather than failing, so callers get an
// empty or shorter list.
func (p *Picker) Skills(app string) []Skill {
	out := []Skill{}
	if p == nil || p.Root == "" {
		return out
	}
	seen := map[string]bool{}
	add := func(list []Skill) {
		for _, sk := range list {
			if !seen[sk.Name] {
				seen[sk.Name] = true
				out = append(out, sk)
			}
		}
	}
	if p.isAppFolder(app) {
		local := filepath.Join(p.Root, app, ".claude")
		add(readSkills(filepath.Join(local, "skills"), true))
		add(readCommands(filepath.Join(local, "commands")))
	}
	add(readSkills(filepath.Join(p.Root, "agents-configs", "skills"), false))
	slices.SortFunc(out, func(a, b Skill) int {
		if c := cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return cmp.Compare(a.Name, b.Name)
	})
	return out
}

// isAppFolder reports whether app is exactly one of Folders, so a value from a request such
// as "../x" never becomes a path.
func (p *Picker) isAppFolder(app string) bool {
	if app == "" || IsNewApp(app) {
		return false
	}
	folders, err := p.Folders()
	return err == nil && slices.Contains(folders, app)
}

// readSkills reads <dir>/<folder>/SKILL.md. A skill without a name takes its folder's name
// when folderNames is set, and is skipped otherwise.
func readSkills(dir string, folderNames bool) []Skill {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []Skill
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		// Reading through the folder follows a symlinked skill, and fails on a plain file.
		data, err := os.ReadFile(filepath.Join(dir, e.Name(), "SKILL.md"))
		if err != nil {
			continue
		}
		sk, ok := parseSkillFrontmatter(string(data))
		if !ok {
			continue
		}
		if sk.Name == "" && folderNames {
			sk.Name = e.Name()
		}
		if sk.Name != "" {
			out = append(out, sk)
		}
	}
	return out
}

// readCommands reads <dir>/<name>.md slash commands. The file name is the command's name;
// frontmatter is optional and only gives the description.
func readCommands(dir string) []Skill {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []Skill
	for _, e := range entries {
		name, isMD := strings.CutSuffix(e.Name(), ".md")
		if !isMD || name == "" || strings.HasPrefix(name, ".") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		sk, _ := parseSkillFrontmatter(string(data))
		out = append(out, Skill{Name: name, Description: sk.Description})
	}
	return out
}

// parseSkillFrontmatter extracts top-level name and description from a SKILL.md YAML
// frontmatter block. Either may be empty. Returns false when frontmatter is missing or unclosed.
func parseSkillFrontmatter(content string) (Skill, bool) {
	content = strings.TrimPrefix(content, "\ufeff")
	content = strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(content, "\n")
	if len(lines) < 3 || strings.TrimRight(lines[0], " \t") != "---" {
		return Skill{}, false
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimRight(lines[i], " \t") == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		return Skill{}, false
	}

	var sk Skill
	fm := lines[1:end]
	for i := 0; i < len(fm); i++ {
		line := fm[i]
		if line == "" || line[0] == ' ' || line[0] == '\t' || strings.HasPrefix(line, "#") {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon < 0 {
			continue
		}
		key := strings.TrimSpace(line[:colon])
		raw := strings.TrimSpace(line[colon+1:])

		var val string
		if isBlockScalar(raw) {
			var parts []string
			for i+1 < len(fm) {
				next := fm[i+1]
				if next != "" && next[0] != ' ' && next[0] != '\t' {
					break
				}
				i++
				if t := strings.TrimSpace(next); t != "" {
					parts = append(parts, t)
				}
			}
			val = strings.Join(parts, " ")
		} else {
			val = unquoteYAML(raw)
		}

		switch key {
		case "name":
			sk.Name = strings.TrimSpace(val)
		case "description":
			sk.Description = strings.TrimSpace(val)
		}
	}
	return sk, true
}

func isBlockScalar(s string) bool {
	return s == ">" || s == ">-" || s == ">+" || s == "|" || s == "|-" || s == "|+"
}

func unquoteYAML(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		if u, err := strconv.Unquote(s); err == nil {
			return u
		}
		return s[1 : len(s)-1]
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
	}
	return s
}
