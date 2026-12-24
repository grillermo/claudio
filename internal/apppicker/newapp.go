package apppicker

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// New App is a hard-coded entry in the app list: a task in it does not run in an existing
// folder; the runner first creates ~/c/<name> with a private GitHub repo, then runs the task
// there and renames the task's app to <name>.
const (
	// NewAppName is the entry as the app list, the picker and a task's app carry it.
	NewAppName = "New App"
	// NewAppFolder is its folder-name form, also accepted as a task's app.
	NewAppFolder = "new-app"
	// NewAppDescription is what the classifier is told the entry means.
	NewAppDescription = "Create a brand new app: folder and private GitHub repo"
	// MaxAppNameLen caps a new app's folder name (GitHub allows 100).
	MaxAppNameLen = 64
)

// IsNewApp reports whether app names the New App entry ("New App" or "new-app", any case).
func IsNewApp(app string) bool {
	app = strings.TrimSpace(app)
	return strings.EqualFold(app, NewAppName) || strings.EqualFold(app, NewAppFolder)
}

// reservedNames are folder names a new app may not take.
var reservedNames = []string{NewAppFolder, "new", "app", "apps", "c", "tmp", "temp", "worktrees", "node-modules", "con", "nul", "prn", "aux"}

var appNameRE = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// ErrBadAppName is a name ValidateAppName refuses.
var ErrBadAppName = errors.New("invalid app name")

// ValidateAppName accepts a kebab-case folder name: lowercase letters, digits and single
// hyphens, at most MaxAppNameLen characters, not a reserved name. That rules out spaces,
// uppercase, slashes, dots and so any path traversal.
func ValidateAppName(name string) error {
	switch {
	case name == "":
		return fmt.Errorf("%w: empty", ErrBadAppName)
	case len(name) > MaxAppNameLen:
		return fmt.Errorf("%w: %q is longer than %d characters", ErrBadAppName, name, MaxAppNameLen)
	case !appNameRE.MatchString(name):
		return fmt.Errorf("%w: %q must be lowercase letters, digits and single hyphens (kebab-case)", ErrBadAppName, name)
	case slices.Contains(reservedNames, name):
		return fmt.Errorf("%w: %q is reserved", ErrBadAppName, name)
	}
	return nil
}

var nonSlugRE = regexp.MustCompile(`[^a-z0-9]+`)

// Slugify turns free text into a kebab-case folder name, keeping at most MaxAppNameLen
// characters and cutting at a hyphen. It may return "" (nothing usable in the text).
func Slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.NewReplacer("'", "", "’", "").Replace(s)
	s = strings.Trim(nonSlugRE.ReplaceAllString(s, "-"), "-")
	if len(s) > MaxAppNameLen {
		s = s[:MaxAppNameLen]
		if i := strings.LastIndex(s, "-"); i > 0 {
			s = s[:i]
		}
		s = strings.Trim(s, "-")
	}
	return s
}

var (
	// "App name: foo" on its own line: the explicit way to name a new app in a prompt.
	appNameLineRE = regexp.MustCompile(`(?im)^\s*(?:new\s+)?app\s+name\s*[:=]\s*(.+?)\s*$`)
	// "... called foo", "... named 'foo bar'", "name it foo".
	calledRE = regexp.MustCompile(`(?i)\b(?:called|named|name\s+it)\s+["'“‘]?([a-z0-9][a-z0-9 _.-]*)`)
	// A name stops at these words ("an app called recipes that tracks meals").
	nameStopWords = []string{"that", "which", "who", "with", "to", "for", "and", "in", "on", "using", "where", "so", "it", "please", "from", "as"}
	// newAppRE finds the phrases that mean a brand new app.
	newAppRE = regexp.MustCompile(`(?i)\b(?:(?:create|make|build|start|set\s+up|scaffold|bootstrap|spin\s+up)\s+(?:me\s+)?(?:a|an|the)?\s*(?:brand[\s-]+)?(?:new\s+)?(?:app|application|project|repo|repository)\s+(?:called|named)\b|(?:a|an)\s+(?:brand[\s-]+)?new\s+(?:app|application|project|repo|repository)\b|new\s+(?:app|application|project|repo|repository)\s+from\s+scratch\b|^\s*new\s+app\b)`)
	// A "new app" followed by these is a part of an existing app, not a new one.
	newAppPartWords = []string{"icon", "icons", "screen", "screens", "page", "pages", "view", "views", "feature", "features", "button", "version", "versions", "build", "builds", "release", "store", "update", "updates", "flow", "setting", "settings", "tab", "menu", "logo", "name"}
)

// MentionsNewApp reports whether text asks for a brand new app: "a new app", "new project
// from scratch", "create an app called X". "A new app icon" is not one.
func MentionsNewApp(text string) bool {
	for _, loc := range newAppRE.FindAllStringIndex(text, -1) {
		match := strings.ToLower(text[loc[0]:loc[1]])
		if strings.Contains(match, "called") || strings.Contains(match, "named") || strings.Contains(match, "scratch") {
			return true
		}
		next := strings.Fields(strings.ToLower(text[loc[1]:]))
		if len(next) > 0 && slices.Contains(newAppPartWords, strings.Trim(next[0], ".,;:!?\"'")) {
			continue
		}
		return true
	}
	return false
}

// ExtractNewAppName finds the name text gives a new app ("App name: foo", "an app called
// Foo Bar") as a valid kebab-case folder name, or "" when it names none.
func ExtractNewAppName(text string) string {
	if m := appNameLineRE.FindStringSubmatch(text); m != nil {
		if name := Slugify(strings.Trim(m[1], `"'“”‘’`)); ValidateAppName(name) == nil {
			return name
		}
	}
	for _, m := range calledRE.FindAllStringSubmatch(text, -1) {
		if name := Slugify(nameWords(m[1])); ValidateAppName(name) == nil {
			return name
		}
	}
	return ""
}

// nameWords keeps the words of a "called ..." phrase up to the first stop word, at most four.
func nameWords(phrase string) string {
	var kept []string
	for w := range strings.FieldsSeq(phrase) {
		lw := strings.ToLower(strings.Trim(w, ".,;:!?\"'”’"))
		if lw == "" || slices.Contains(nameStopWords, lw) || len(kept) == 4 {
			break
		}
		kept = append(kept, lw)
		if strings.ContainsAny(w, ".,;:!?\"'”’") {
			break // the phrase ended with this word
		}
	}
	return strings.Join(kept, " ")
}

// titleNoiseRE strips the request words from a title so "Create a new app for recipes"
// becomes "recipes".
var titleNoiseRE = regexp.MustCompile(`(?i)^\s*(?:please\s+)?(?:(?:create|make|build|start|set\s+up|scaffold|bootstrap|add|new)\s+)?(?:me\s+)?(?:(?:a|an|the)\s+)?(?:brand[\s-]+)?(?:new\s+)?(?:app|application|project|repo|repository)?\s*(?:from\s+scratch\s*)?(?:called|named|for|to|that|which)?\s*`)

// NewAppTarget picks the folder name for a New App task: the name its title or prompt gives
// ("App name: foo", "called foo"), else one derived from the title. It errors when neither
// yields a valid name, telling the user to add an "App name:" line to the prompt.
func NewAppTarget(title, prompt string) (string, error) {
	for _, text := range []string{prompt, title} {
		if name := ExtractNewAppName(text); name != "" {
			return name, nil
		}
	}
	words := strings.Fields(titleNoiseRE.ReplaceAllString(title, ""))
	if len(words) > 5 {
		words = words[:5]
	}
	if name := Slugify(strings.Join(words, " ")); ValidateAppName(name) == nil {
		return name, nil
	}
	return "", fmt.Errorf("could not tell the new app's name from the task: add a line \"App name: <kebab-case-name>\" to its prompt")
}
