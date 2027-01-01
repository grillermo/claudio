package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"claudio/internal/apppicker"
	"claudio/internal/hub"
	"claudio/internal/model"
	"claudio/internal/store"
)

func newPickerServer(t *testing.T, picker *apppicker.Picker) *httptest.Server {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := httptest.NewServer((&Server{Store: st, Hub: hub.New(), MaxWait: 5 * time.Second, Picker: picker}).Handler())
	t.Cleanup(srv.Close)
	return srv
}

func TestAppFoldersAndPickApp(t *testing.T) {
	root := t.TempDir()
	for _, n := range []string{"yosubee", "claudio"} {
		if err := os.Mkdir(filepath.Join(root, n), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	jev := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"answers":{"app":{"choice":"yosubee","confidence":0.92}}}`))
	}))
	t.Cleanup(jev.Close)
	srv := newPickerServer(t, &apppicker.Picker{Root: root, APIKey: "k", URL: jev.URL})

	resp, err := http.Get(srv.URL + "/api/app-folders")
	if err != nil {
		t.Fatal(err)
	}
	var folders struct{ Apps []string }
	_ = json.NewDecoder(resp.Body).Decode(&folders)
	resp.Body.Close()
	if !slices.Equal(folders.Apps, []string{"claudio", "yosubee", apppicker.NewAppName}) {
		t.Fatalf("app-folders = %v", folders.Apps)
	}

	resp = post(t, srv.URL+"/api/pick-app", map[string]string{"text": "fix yosubee"})
	var res apppicker.Result
	_ = json.NewDecoder(resp.Body).Decode(&res)
	resp.Body.Close()
	if resp.StatusCode != 200 || res.App != "yosubee" {
		t.Fatalf("pick-app = %d %+v", resp.StatusCode, res)
	}

	resp = post(t, srv.URL+"/api/pick-app", map[string]string{"text": " "})
	resp.Body.Close()
	if resp.StatusCode != 422 {
		t.Fatalf("empty text: status %d", resp.StatusCode)
	}
}

func TestPickAppWithoutPicker(t *testing.T) {
	srv := newPickerServer(t, nil)
	resp := post(t, srv.URL+"/api/pick-app", map[string]string{"text": "fix yosubee"})
	var res apppicker.Result
	_ = json.NewDecoder(resp.Body).Decode(&res)
	resp.Body.Close()
	if resp.StatusCode != 200 || res.App != "" || res.Reason != apppicker.ReasonNotSetUp {
		t.Fatalf("pick-app = %d %+v", resp.StatusCode, res)
	}
	r, err := http.Get(srv.URL + "/api/app-folders")
	if err != nil {
		t.Fatal(err)
	}
	var folders struct{ Apps []string }
	_ = json.NewDecoder(r.Body).Decode(&folders)
	r.Body.Close()
	if !slices.Equal(folders.Apps, []string{apppicker.NewAppName}) {
		t.Fatalf("app-folders = %#v", folders.Apps)
	}
}

func TestPickAppSelectsNewApp(t *testing.T) {
	srv := newPickerServer(t, &apppicker.Picker{Root: t.TempDir()})
	resp := post(t, srv.URL+"/api/pick-app", map[string]string{"text": "create an app called Meal Planner"})
	var res apppicker.Result
	_ = json.NewDecoder(resp.Body).Decode(&res)
	resp.Body.Close()
	if resp.StatusCode != 200 || res.App != apppicker.NewAppName || res.Name != "meal-planner" {
		t.Fatalf("pick-app = %d %+v", resp.StatusCode, res)
	}
}

func TestRenameTaskAppRoute(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := httptest.NewServer((&Server{Store: st, Hub: hub.New(), MaxWait: 5 * time.Second}).Handler())
	t.Cleanup(srv.Close)
	task, err := st.CreateTask(model.CreateTaskRequest{App: "new-app", Prompt: "a new app called recipes"})
	if err != nil || task.App != apppicker.NewAppName {
		t.Fatalf("CreateTask = %+v, %v", task, err)
	}
	for body, want := range map[string]int{`{"app":"../etc"}`: 422, `{"app":"Recipes App"}`: 422} {
		resp, err := http.Post(srv.URL+"/api/tasks/"+strconv.FormatInt(task.ID, 10)+"/app", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("%s: status %d, want %d", body, resp.StatusCode, want)
		}
	}
	resp := post(t, srv.URL+"/api/tasks/"+strconv.FormatInt(task.ID, 10)+"/app", map[string]string{"app": "recipes"})
	var got model.Task
	_ = json.NewDecoder(resp.Body).Decode(&got)
	resp.Body.Close()
	if resp.StatusCode != 200 || got.App != "recipes" || got.Status != task.Status {
		t.Fatalf("rename = %d %+v", resp.StatusCode, got)
	}
	resp = post(t, srv.URL+"/api/tasks/"+strconv.FormatInt(task.ID, 10)+"/app", map[string]string{"app": "other"})
	resp.Body.Close()
	if resp.StatusCode != 409 {
		t.Fatalf("rename a real app's task: status %d", resp.StatusCode)
	}
	resp = post(t, srv.URL+"/api/tasks/999/app", map[string]string{"app": "recipes"})
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("missing task: status %d", resp.StatusCode)
	}
}

func TestSkillsRoute(t *testing.T) {
	root := t.TempDir()
	for name, body := range map[string]string{
		"report": "---\nname: report\ndescription: HTML report\n---\n",
		"adr":    "---\nname: adr\ndescription: Record ADR\n---\n",
		"broken": "no frontmatter\n",
	} {
		dir := filepath.Join(root, "agents-configs", "skills", name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	srv := newPickerServer(t, &apppicker.Picker{Root: root})

	resp, err := http.Get(srv.URL + "/api/skills")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("GET /api/skills status = %d", resp.StatusCode)
	}
	var got struct {
		Skills []apppicker.Skill `json:"skills"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	want := []apppicker.Skill{
		{Name: "adr", Description: "Record ADR"},
		{Name: "report", Description: "HTML report"},
	}
	if !slices.Equal(got.Skills, want) {
		t.Fatalf("skills = %#v, want %#v", got.Skills, want)
	}
}

func TestSkillsRouteWithoutPickerOrFolder(t *testing.T) {
	for _, picker := range []*apppicker.Picker{nil, {Root: t.TempDir()}} {
		srv := newPickerServer(t, picker)
		resp, err := http.Get(srv.URL + "/api/skills")
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Skills []apppicker.Skill `json:"skills"`
		}
		err = json.NewDecoder(resp.Body).Decode(&got)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 200 || got.Skills == nil || len(got.Skills) != 0 {
			t.Fatalf("skills = %d %#v, want 200 []", resp.StatusCode, got.Skills)
		}
	}
}

func TestSkillsRouteOfAnApp(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "c")
	for path, body := range map[string]string{
		"c/agents-configs/skills/report/SKILL.md": "---\nname: report\ndescription: global\n---\n",
		"c/my jobs/.claude/skills/start/SKILL.md": "---\ndescription: Start here\n---\n",
		"c/my jobs/.claude/commands/report.md":    "---\ndescription: local\n---\n",
		"x/.claude/skills/secret/SKILL.md":        "---\nname: secret\n---\n",
	} {
		file := filepath.Join(parent, path)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	srv := newPickerServer(t, &apppicker.Picker{Root: root})
	global := []apppicker.Skill{{Name: "report", Description: "global"}}
	for query, want := range map[string][]apppicker.Skill{
		"?app=my%20jobs": {{Name: "report", Description: "local"}, {Name: "start", Description: "Start here"}},
		"":               global,
		"?app=":          global,
		"?app=New%20App": global,
		"?app=unknown":   global,
		"?app=..%2Fx":    global,
		"?app=../x":      global,
	} {
		resp, err := http.Get(srv.URL + "/api/skills" + query)
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Skills []apppicker.Skill `json:"skills"`
		}
		err = json.NewDecoder(resp.Body).Decode(&got)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 200 || !slices.Equal(got.Skills, want) {
			t.Errorf("GET /api/skills%s = %d %#v, want 200 %#v", query, resp.StatusCode, got.Skills, want)
		}
	}
}
