// Package reviewfile holds what claudio-proxy and the claudio CLI share before they post a
// document to claudio-server: the path rules of spec section 12, the title default and the
// app name taken from the working directory. The server never reads files itself (spec D4).
package reviewfile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"claudio/internal/model"
)

var allowedExt = map[string]bool{".md": true, ".markdown": true, ".mdx": true, ".txt": true}

// Doc is a file that passed the path rules.
type Doc struct {
	Path    string // relative to cwd when the file is inside it, else the resolved absolute path
	Content string
	Title   string
	Dir     string // the resolved folder of the file, where its image references start
}

// Read applies the path rules to path (relative to cwd or absolute) and returns the file.
// The resolved file must lie under the resolved cwd or the resolved <home>/c; an empty home
// leaves only the cwd.
func Read(cwd, path, home string) (Doc, error) {
	if strings.TrimSpace(path) == "" {
		return Doc{}, errors.New("path is empty")
	}
	abs := path
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(cwd, abs)
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return Doc{}, fmt.Errorf("cannot read %s: %w", path, err)
	}
	if !allowed(cwd, home, real) {
		return Doc{}, fmt.Errorf("%s resolves to %s, outside this session's directory and ~/c", path, real)
	}
	if !allowedExt[strings.ToLower(filepath.Ext(real))] {
		return Doc{}, fmt.Errorf("%s: extension must be .md, .markdown, .mdx or .txt", path)
	}
	info, err := os.Stat(real)
	if err != nil {
		return Doc{}, fmt.Errorf("cannot read %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return Doc{}, fmt.Errorf("%s is not a regular file", path)
	}
	if info.Size() > model.MaxReviewContent {
		return Doc{}, fmt.Errorf("%s is too large (%d bytes, limit %d)", path, info.Size(), model.MaxReviewContent)
	}
	data, err := os.ReadFile(real)
	if err != nil {
		return Doc{}, fmt.Errorf("cannot read %s: %w", path, err)
	}
	if err := CheckContent(string(data)); err != nil {
		return Doc{}, fmt.Errorf("%s: %w", path, err)
	}
	return Doc{
		Path:    shownPath(evalOrEmpty(cwd), real),
		Content: string(data),
		Title:   TitleOf(string(data), real),
		Dir:     filepath.Dir(real),
	}, nil
}

// CheckContent enforces the limits that apply to content whether it came from a file or not.
func CheckContent(content string) error {
	switch {
	case strings.TrimSpace(content) == "":
		return errors.New("the document is empty")
	case len(content) > model.MaxReviewContent:
		return fmt.Errorf("the document is too large (%d bytes, limit %d)", len(content), model.MaxReviewContent)
	case !utf8.ValidString(content):
		return errors.New("the document is not valid UTF-8")
	}
	return nil
}

// TitleOf is the first level-1 heading outside a code fence, else the file name without its
// extension, else "Untitled document". It is cut to model.MaxReviewTitle runes.
func TitleOf(content, path string) string {
	fence := false
	for _, line := range strings.Split(content, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			fence = !fence
			continue
		}
		if !fence && strings.HasPrefix(line, "# ") {
			if h := strings.TrimSpace(line[2:]); h != "" {
				return clip(h)
			}
		}
	}
	if path != "" {
		base := filepath.Base(path)
		return clip(strings.TrimSuffix(base, filepath.Ext(base)))
	}
	return "Untitled document"
}

// AppFromCwd names the app a session runs in: the folder right under the "c" directory that
// holds every app (~/c/<app>), so a task worktree such as ~/c/<app>/.worktrees/x counts too.
// It returns "" outside ~/c.
func AppFromCwd(cwd string) string {
	parts := strings.Split(filepath.ToSlash(filepath.Clean(cwd)), "/")
	for i := 0; i+1 < len(parts); i++ {
		if parts[i] == "c" && parts[i+1] != "" {
			return parts[i+1]
		}
	}
	return ""
}

// AbsURL makes the server's review URL absolute: the server may answer "/r/42".
func AbsURL(base, u string) string {
	if u == "" || strings.Contains(u, "://") {
		return u
	}
	return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(u, "/")
}

func clip(s string) string {
	r := []rune(s)
	if len(r) > model.MaxReviewTitle {
		r = r[:model.MaxReviewTitle]
	}
	return string(r)
}

func evalOrEmpty(p string) string {
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		return ""
	}
	return r
}

func allowed(cwd, home, real string) bool {
	roots := []string{evalOrEmpty(cwd)}
	if home != "" {
		roots = append(roots, evalOrEmpty(filepath.Join(home, "c")))
	}
	for _, r := range roots {
		if _, ok := within(r, real); ok {
			return true
		}
	}
	return false
}

func shownPath(cwdReal, p string) string {
	if rel, ok := within(cwdReal, p); ok {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(p)
}

// within reports p relative to root (slash-separated) when p lies strictly under root.
func within(root, p string) (string, bool) {
	if root == "" {
		return "", false
	}
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return rel, true
}
