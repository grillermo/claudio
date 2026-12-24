package apppicker

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestValidateAppName(t *testing.T) {
	for _, ok := range []string{"recipes", "meal-planner", "app2", "a", strings.Repeat("a", MaxAppNameLen)} {
		if err := ValidateAppName(ok); err != nil {
			t.Errorf("ValidateAppName(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", "..", "../etc", "a/b", "/abs", "My App", "MyApp", "with space", "-lead", "trail-", "double--dash", "dot.name", "under_score", "new-app", "app", "tmp", strings.Repeat("a", MaxAppNameLen+1)} {
		if err := ValidateAppName(bad); !errors.Is(err, ErrBadAppName) {
			t.Errorf("ValidateAppName(%q) = %v, want ErrBadAppName", bad, err)
		}
	}
}

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"Meal Planner":            "meal-planner",
		"  ../../etc/passwd ":     "etc-passwd",
		"Grillo's Recipes!":       "grillos-recipes",
		"under_score.and.dots":    "under-score-and-dots",
		"¡¿?!":                    "",
		strings.Repeat("ab-", 40): strings.TrimSuffix(strings.Repeat("ab-", 21), "-"),
	}
	for in, want := range cases {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsNewApp(t *testing.T) {
	for _, s := range []string{"New App", "new app", " new-app ", "NEW-APP"} {
		if !IsNewApp(s) {
			t.Errorf("IsNewApp(%q) = false", s)
		}
	}
	for _, s := range []string{"claudio", "new", "newapp", ""} {
		if IsNewApp(s) {
			t.Errorf("IsNewApp(%q) = true", s)
		}
	}
}

func TestMentionsNewApp(t *testing.T) {
	for _, yes := range []string{
		"a new app",
		"I want a new app that tracks my runs",
		"new project from scratch for invoices",
		"Create an app called Meal Planner",
		"build me a brand new app named recipes",
		"New app: a CLI to rename photos",
	} {
		if !MentionsNewApp(yes) {
			t.Errorf("MentionsNewApp(%q) = false", yes)
		}
	}
	for _, no := range []string{
		"fix the yosubee login",
		"add a new app icon to claudio",
		"the claudio app needs a new screen",
		"ship a new app version of yosubee",
	} {
		if MentionsNewApp(no) {
			t.Errorf("MentionsNewApp(%q) = true", no)
		}
	}
}

func TestExtractNewAppName(t *testing.T) {
	cases := map[string]string{
		"Create an app called Meal Planner that tracks meals": "meal-planner",
		"a new app named 'recipes'.":                          "recipes",
		"Make a new project, name it photo-renamer, in Go":    "photo-renamer",
		"Something.\nApp name: Run Stats\nMore text":          "run-stats",
		"a new app called ../../etc":                          "",
		"a new app":                                           "",
		"a new app called new-app":                            "",
	}
	for in, want := range cases {
		if got := ExtractNewAppName(in); got != want {
			t.Errorf("ExtractNewAppName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNewAppTarget(t *testing.T) {
	cases := []struct{ title, prompt, want string }{
		{"Recipes app", "Create an app called Meal Planner", "meal-planner"},
		{"Create a new app for recipes", "a new app", "recipes"},
		{"New app: invoice tracker", "make it", "invoice-tracker"},
		{"Run Stats", "App name: running-stats\nbuild it", "running-stats"},
	}
	for _, c := range cases {
		if got, err := NewAppTarget(c.title, c.prompt); err != nil || got != c.want {
			t.Errorf("NewAppTarget(%q, %q) = %q, %v; want %q", c.title, c.prompt, got, err, c.want)
		}
	}
	if _, err := NewAppTarget("A new app", "a new app"); err == nil || !strings.Contains(err.Error(), "App name:") {
		t.Fatalf("no name: err = %v", err)
	}
}

func TestChoicesAlwaysListNewApp(t *testing.T) {
	p := &Picker{Root: appsDir(t, "yosubee")}
	if got, err := p.Choices(); err != nil || !slices.Equal(got, []string{"yosubee", NewAppName}) {
		t.Fatalf("Choices() = %v, %v", got, err)
	}
	p.Root = p.Root + "/missing"
	if got, err := p.Choices(); err == nil || !slices.Equal(got, []string{NewAppName}) {
		t.Fatalf("Choices() on a missing root = %v, %v", got, err)
	}
}

func TestPickSelectsNewAppWithoutTheClassifier(t *testing.T) {
	p := &Picker{Root: appsDir(t, "yosubee")} // no API key: the classifier is never asked
	got, err := p.Pick(context.Background(), "Create an app called Meal Planner")
	if err != nil || got.App != NewAppName || got.Name != "meal-planner" || got.Confidence == nil || *got.Confidence != 1 {
		t.Fatalf("Pick() = %+v, %v", got, err)
	}
}

func TestPickAcceptsTheClassifiersNewAppChoice(t *testing.T) {
	srv := jev(t, NewAppName, 0.8, nil)
	p := &Picker{Root: appsDir(t, "yosubee"), APIKey: "key", URL: srv.URL}
	got, err := p.Pick(context.Background(), "let's start something for tracking plants, call it plant-log")
	if err != nil || got.App != NewAppName {
		t.Fatalf("Pick() = %+v, %v", got, err)
	}
}
