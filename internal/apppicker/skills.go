package apppicker

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Skill is one skill read from <apps-dir>/agents-configs/skills/<folder>/SKILL.md.
type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Skills reads the skills from agents-configs/skills under Root, sorted by name.
// A missing directory or a broken SKILL.md is skipped rather than failing, so callers
// get an empty or shorter list.
func (p *Picker) Skills() []Skill {
	out := []Skill{}
	if p == nil || p.Root == "" {
		return out
	}
	dir := filepath.Join(p.Root, "agents-configs", "skills")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		skillDir := filepath.Join(dir, e.Name())
		fi, err := os.Stat(skillDir)
		if err != nil || !fi.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(skillDir, "SKILL.md"))
		if err != nil {
			continue
		}
		if sk, ok := parseSkillFrontmatter(string(data)); ok {
			out = append(out, sk)
		}
	}
	slices.SortFunc(out, func(a, b Skill) int {
		if c := cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return cmp.Compare(a.Name, b.Name)
	})
	return out
}

// parseSkillFrontmatter extracts top-level name and description from a SKILL.md YAML
// frontmatter block. Returns false when frontmatter is missing, unclosed or lacks a name.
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
	if sk.Name == "" {
		return Skill{}, false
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
