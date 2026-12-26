# Explainer Tasks, Plan 1 (Go side) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use subagent-driven-development (recommended) or executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add the task kind `explainer`: the orchestrator detects it, it runs on agy (on Claude when agy cannot), and it delivers a web page tailored to a profile kept in Settings.

**Architecture:** The profile is one row of the `settings` table behind `GET`/`PUT /api/settings/explainer`. `handleRun` wraps an explainer's composed prompt with the profile and the delivery steps, at launch only. `launchTaskInfo` sends the kind to `launchExplainer`, which checks agy, starts it, watches its pane briefly, and otherwise launches Claude and records a `ModelWarning`.

**Tech Stack:** Go, SQLite, tmux, agy 1.6.4, Claude Code through `clauton`.

**Spec:** `docs/superpowers/specs/2026-12-25-explainer-task-design.md`, with the user's review decisions, which win where they differ: detection by the orchestrator only (no composer toggle), Claude fallback with a warning, agy tried even with `-agent-cmd clauto`, HTML report delivery, profile text approved as written.

---

## Contract for plan 2 (Swift, `ios/`, not touched here)

- Task kind `"explainer"`, also accepted by `POST /api/tasks`.
- `GET` and `PUT /api/settings/explainer`, JSON `{"profile": string}`. `PUT` answers the stored value (outer blank space trimmed), `""` clears it, a body without `profile` gets 422. No WebSocket event.
- `agy_explainer_model` and `agy_explainer_effort` on `GET`/`PUT /api/settings/models`.
- A fallback shows up as the existing `model_warning`, with `agent` `agy`, `fallback` `Claude` and a full sentence in `message`.

## What happens when agy cannot run an explainer

Checked against the real agy 1.6.4 on PC-linux while planning, except where a row says otherwise.

| Failure | How it is detected | What happens |
|---|---|---|
| Binary missing | `exec.LookPath` before launch | Claude + warning |
| MCP config missing, or without the `claudio` server | `EnsureAgySetup`, now run before each explainer launch, so a repaired config works without a restart and `-agent-cmd clauto` is covered | Claude + warning |
| Signed out | `agy usage` exits 1 with "Please sign in" (about 2 s). In the TUI, agy waits at "Select login method" for ever | Claude + warning |
| Quota spent before launch | `agy usage` shows a limit of the model's group at `0%`. With no `--model`, the group comes from `model` in agy's `settings.json`. The `0%` form is assumed: no quota was spent while planning | Claude + warning |
| Quota error, sign-in menu or exit right after the start | The pane is watched for 20 s before the task is claimed. The quota texts are from agy's own logs of 22 and 24 December; how the TUI draws them was not seen, so line breaks are ignored | agy's session is killed, Claude + warning |
| tmux cannot start the session | Error from `launchAgyWithSettings` | Claude + warning |
| Model not in `agy models` | Existing `vetModel` | **Stays on agy** with the flag model or agy's default, and the existing warning. agy itself ignores an unknown `--model` in an interactive start |
| `agy usage` fails otherwise (network, 10 s timeout) | Exit code without "sign in" | agy is tried anyway; the pane watch is the backstop |
| Quota runs out later in the run | The reaper, after `-idle-timeout` (45m) | `needs_review`, with the quota message in the error. No automatic second run: agy may already have published and notified. A retry sees the spent quota and goes to Claude |
| `file_server` missing or failing | The agent sees the tool error | The prompt says to put the whole explanation in the `complete_task` summary |
| Claude fails too | `launchClautonWithSettings` error | `needs_review`, as for any launch |

The checks hold the runner's loop for about 22 s per explainer launch; merges and other launches wait that long.

**agy delivery check (passed):** a plain agy session, started the way the runner starts one, wrote an HTML page, published it with `file_server`'s `upload_file` (arguments `path`, `name`, `ensure_unique_name`), and `~/.local/bin/claudio notify --title --link --label` printed `notification #36 sent to 1 device` and exited 0. Claude sessions have the same tool and arguments.

**Bug found on the way (Task 4):** the reaper reads panes with `capture-pane -t "=<session>"`. tmux answers `can't find pane`; the target needs a trailing colon. So the reaper never named a model rejection.

## Files

- Create `internal/runner/explainer.go` (prompt, launch, agy checks) and `internal/runner/explainer_test.go`.
- Modify `internal/model/model.go`; `internal/store/{tasks,settings}.go`; `internal/api/{api,settings}.go`; `internal/runner/{orchestrator,agy,runner,client,reaper}.go`; `cmd/claudio-runner/main.go`; their tests; `docs/orchestrator-prompt.md`, `docs/agy-orchestrator-compat.md`, `README.md`.

## How to apply the patches

Every code step is a complete patch, built and tested in this order against commit `925fcb0`. Create this helper once:

```bash
cat > /tmp/plan-patch.sh <<'EOF'
#!/bin/sh
# usage: plan-patch.sh <patch name>, from the repo root
awk -v m="<!-- patch: $1 -->" '$0==m{f=1;next} f==1&&/^````diff$/{f=2;next} f==2&&/^````$/{exit} f==2' \
  docs/superpowers/plans/2026-12-25-explainer-tasks-1.md | git apply --3way -
EOF
chmod +x /tmp/plan-patch.sh
```

Read each patch before applying it. If one conflicts because the file has changed, make the same edit by hand. End every commit message with your session's attribution line, if it has one.

---

### Task 1: Kind, settings fields and profile endpoint

**Files:** Modify `internal/model/model.go`, `internal/store/tasks.go`, `internal/store/settings.go`, `internal/api/api.go`, `internal/api/settings.go`. Test: `internal/store/{tasks,settings}_test.go`, `internal/api/{settings,settings_agents,settings_available}_test.go`.

- [ ] **Step 1: Write the failing tests** with `/tmp/plan-patch.sh t1-test`

<!-- patch: t1-test -->
````diff
diff --git a/internal/api/settings_agents_test.go b/internal/api/settings_agents_test.go
index a805e82ad80c0a7c2a4b1e8801d5c759923f0427..494d7d1a339961295a1e830e4961718da083beb3 100644
--- a/internal/api/settings_agents_test.go
+++ b/internal/api/settings_agents_test.go
@@ -104,5 +104,5 @@ func TestAgentSettingsEndpoints(t *testing.T) {
 	var models map[string]any
 	getJSON(t, srv.URL+"/api/settings/models", &models)
-	if _, ok := models["max_agents"]; ok || len(models) != 9 {
+	if _, ok := models["max_agents"]; ok || len(models) != 11 {
 		t.Fatalf("GET /api/settings/models = %v", models)
 	}
diff --git a/internal/api/settings_available_test.go b/internal/api/settings_available_test.go
index 27706486bdb0e01827a0812fe1c188164bb780e7..61ce1a91a15f92f9ef4e2c7dfb9ae56670308967 100644
--- a/internal/api/settings_available_test.go
+++ b/internal/api/settings_available_test.go
@@ -184,5 +184,5 @@ func TestAvailableModelsEndpoints(t *testing.T) {
 	json.NewDecoder(r2.Body).Decode(&keys)
 	r2.Body.Close()
-	if len(keys) != 9 {
+	if len(keys) != 11 {
 		t.Fatalf("GET /api/settings/models keys = %v", keys)
 	}
diff --git a/internal/api/settings_test.go b/internal/api/settings_test.go
index 22baf69ffcc80d8c6d59c2be9f65b83edea78e83..ca9111f84e4c9ad6c1137466fb53f08f3a2ed0f9 100644
--- a/internal/api/settings_test.go
+++ b/internal/api/settings_test.go
@@ -33,5 +33,5 @@ func TestModelSettingsEndpoints(t *testing.T) {
 	defer cancel()
 
-	// GET returns all 9 keys with empty strings when unset.
+	// GET returns all 11 keys with empty strings when unset.
 	resp, err := http.Get(srv.URL + "/api/settings/models")
 	if err != nil {
@@ -49,5 +49,5 @@ func TestModelSettingsEndpoints(t *testing.T) {
 		"plan_model", "plan_effort", "execute_model", "execute_effort",
 		"agy_plan_model", "agy_plan_effort", "agy_execute_model", "agy_execute_effort",
-		"agy_task_model",
+		"agy_task_model", "agy_explainer_model", "agy_explainer_effort",
 	}
 	if len(raw) != len(wantKeys) {
@@ -112,2 +112,37 @@ func TestModelSettingsEndpoints(t *testing.T) {
 	}
 }
+
+func TestExplainerSettingsEndpoints(t *testing.T) {
+	srv, _, h := newCappedServer(t, 4)
+	events, cancel := h.Subscribe()
+	defer cancel()
+	url := srv.URL + "/api/settings/explainer"
+	get := func(want string) {
+		t.Helper()
+		var got map[string]any
+		getJSON(t, url, &got)
+		if len(got) != 1 || got["profile"] != want {
+			t.Fatalf("GET = %v, want only profile %q", got, want)
+		}
+	}
+	get("")
+	for _, c := range []struct {
+		body any
+		code int
+		want string
+	}{
+		{map[string]string{"profile": " Knows Rails. "}, 200, "Knows Rails."},
+		{map[string]string{}, 422, "Knows Rails."}, // a missing field must not wipe the profile
+		{map[string]string{"profile": ""}, 200, ""},
+	} {
+		resp := putJSON(t, url, c.body)
+		resp.Body.Close()
+		if resp.StatusCode != c.code {
+			t.Fatalf("PUT %v = %d, want %d", c.body, resp.StatusCode, c.code)
+		}
+		get(c.want)
+	}
+	if len(events) != 0 {
+		t.Errorf("the profile was published: %+v", <-events)
+	}
+}
diff --git a/internal/store/settings_test.go b/internal/store/settings_test.go
index 2a7635ecd06ce8f49099bfba497d3b0a2e2be4c1..7a7546505770e447471f04fba416a88a893ff6ca 100644
--- a/internal/store/settings_test.go
+++ b/internal/store/settings_test.go
@@ -143,2 +143,19 @@ func TestMaxAgentsSettingValidation(t *testing.T) {
 	}
 }
+
+func TestExplainerSettings(t *testing.T) {
+	s, _ := newStore(t)
+	if _, err := s.SetExplainerProfile(" Knows Rails.\n"); err != nil {
+		t.Fatal(err)
+	}
+	if got, err := s.GetExplainerSettings(); err != nil || got.Profile != "Knows Rails." {
+		t.Fatalf("profile = %q, %v", got.Profile, err)
+	}
+	got, err := s.SetSettings(model.UpdateModelSettingsRequest{AgyExplainerModel: strPtr("gemini-4-neon-high"), AgyExplainerEffort: strPtr("high")})
+	if err != nil || got != (model.ModelSettings{AgyExplainerModel: "gemini-4-neon-high", AgyExplainerEffort: "high"}) {
+		t.Fatalf("model settings = %+v, %v", got, err)
+	}
+	if _, err := s.SetSettings(model.UpdateModelSettingsRequest{AgyExplainerEffort: strPtr("extreme")}); !errors.Is(err, ErrInvalidSetting) {
+		t.Fatalf("bad effort: err = %v, want ErrInvalidSetting", err)
+	}
+}
diff --git a/internal/store/tasks_test.go b/internal/store/tasks_test.go
index 4869698677f186c3e971ff43a5f87107a75fb29c..9e73dcab31d332db3780233f64b3fcffcff8effe 100644
--- a/internal/store/tasks_test.go
+++ b/internal/store/tasks_test.go
@@ -439,5 +439,5 @@ func TestCreateTaskKindAndPlanPath(t *testing.T) {
 	}
 	proj := newProject(t, s, "claudio", "Live")
-	for _, kind := range []string{model.TaskKindTask, model.TaskKindPlan, model.TaskKindExecute, model.TaskKindDeploy} {
+	for _, kind := range []string{model.TaskKindTask, model.TaskKindPlan, model.TaskKindExecute, model.TaskKindDeploy, model.TaskKindExplainer} {
 		got, err := s.CreateTask(model.CreateTaskRequest{App: "claudio", Prompt: "go", Kind: kind, PlanPath: " docs/p.md ", ProjectID: &proj.ID})
 		if err != nil || got.Kind != kind || got.PlanPath != "docs/p.md" {
````

- [ ] **Step 2: See them fail**

```bash
go vet ./internal/store ./internal/api
```

Expected: `s.SetExplainerProfile undefined` and similar.

- [ ] **Step 3: Implement** with `/tmp/plan-patch.sh t1-impl`

<!-- patch: t1-impl -->
````diff
diff --git a/internal/api/api.go b/internal/api/api.go
index 47470c8580beeb670cdc9c97f4043d5d5586b22a..aa0da00e557c240068b7c5feac7f59f6549d11ca 100644
--- a/internal/api/api.go
+++ b/internal/api/api.go
@@ -127,4 +127,6 @@ func (s *Server) Handler() http.Handler {
 	mux.HandleFunc("GET /api/settings/agents", s.getAgentSettings)
 	mux.HandleFunc("PUT /api/settings/agents", s.updateAgentSettings)
+	mux.HandleFunc("GET /api/settings/explainer", s.getExplainerSettings)
+	mux.HandleFunc("PUT /api/settings/explainer", s.updateExplainerSettings)
 	mux.HandleFunc("GET /api/settings/models", s.getModelSettings)
 	mux.HandleFunc("PUT /api/settings/models", s.updateModelSettings)
diff --git a/internal/api/settings.go b/internal/api/settings.go
index de63a8373554de551c48e8d7aed284ce0809fc93..f381cc19a2746c479e6f193fc0ba60a92ad03569 100644
--- a/internal/api/settings.go
+++ b/internal/api/settings.go
@@ -139,2 +139,32 @@ func (s *Server) updateAgentSettings(w http.ResponseWriter, r *http.Request) {
 	writeJSON(w, 200, out)
 }
+
+// getExplainerSettings: GET /api/settings/explainer returns the profile explainer tasks are
+// tailored to, "" when unset.
+func (s *Server) getExplainerSettings(w http.ResponseWriter, r *http.Request) {
+	out, err := s.Store.GetExplainerSettings()
+	if err != nil {
+		writeErr(w, 500, err.Error())
+		return
+	}
+	writeJSON(w, 200, out)
+}
+
+// updateExplainerSettings: PUT /api/settings/explainer replaces the profile ("" clears it). It
+// publishes no event: the profile is personal, and only the next explainer launch reads it.
+func (s *Server) updateExplainerSettings(w http.ResponseWriter, r *http.Request) {
+	var req model.UpdateExplainerSettingsRequest
+	if !readJSON(w, r, &req) {
+		return
+	}
+	if req.Profile == nil {
+		writeErr(w, 422, `profile is required ("" clears it)`)
+		return
+	}
+	out, err := s.Store.SetExplainerProfile(*req.Profile)
+	if err != nil {
+		writeErr(w, 500, err.Error())
+		return
+	}
+	writeJSON(w, 200, out)
+}
diff --git a/internal/model/model.go b/internal/model/model.go
index 2038ae7226d6eef75027e1af2c39d35c2cf4fc23..4b8afe5ea09fd71dc24c809b1cfb8a5c4194c86e 100644
--- a/internal/model/model.go
+++ b/internal/model/model.go
@@ -191,4 +191,19 @@ type ModelSettings struct {
 	AgyExecuteEffort string `json:"agy_execute_effort"`
 	AgyTaskModel     string `json:"agy_task_model"`
+	// Explainer tasks run on agy only, so they have no Claude pair.
+	AgyExplainerModel  string `json:"agy_explainer_model"`
+	AgyExplainerEffort string `json:"agy_explainer_effort"`
+}
+
+// ExplainerSettings is GET/PUT /api/settings/explainer. Profile describes the person explainer
+// tasks explain things to; the runner adds it to the launched prompt, never to Task.Prompt.
+type ExplainerSettings struct {
+	Profile string `json:"profile"`
+}
+
+// UpdateExplainerSettingsRequest is the body of PUT /api/settings/explainer; an empty Profile
+// clears it.
+type UpdateExplainerSettingsRequest struct {
+	Profile *string `json:"profile"`
 }
 
@@ -226,4 +241,7 @@ type UpdateModelSettingsRequest struct {
 	AgyExecuteEffort *string `json:"agy_execute_effort,omitempty"`
 	AgyTaskModel     *string `json:"agy_task_model,omitempty"`
+
+	AgyExplainerModel  *string `json:"agy_explainer_model,omitempty"`
+	AgyExplainerEffort *string `json:"agy_explainer_effort,omitempty"`
 }
 
@@ -274,4 +292,7 @@ const (
 	TaskKindExecute = "execute" // carries out the plan at PlanPath
 	TaskKindDeploy  = "deploy"  // the project's final task: integrate, deploy, notify
+	// TaskKindExplainer explains something to the user and changes nothing. It runs on agy, or on
+	// Claude when agy cannot run it.
+	TaskKindExplainer = "explainer"
 
 	ProjectStatusDraft  = "draft"  // nothing approved yet
diff --git a/internal/store/settings.go b/internal/store/settings.go
index 760a11420d64459a64795360bd2fbb5870633eed..b24bb4edb450ee9ac7d538784608d098f7ad573e 100644
--- a/internal/store/settings.go
+++ b/internal/store/settings.go
@@ -62,4 +62,8 @@ func (s *Store) GetSettings() (model.ModelSettings, error) {
 		case "agy_task_model":
 			out.AgyTaskModel = v
+		case "agy_explainer_model":
+			out.AgyExplainerModel = v
+		case "agy_explainer_effort":
+			out.AgyExplainerEffort = v
 		}
 	}
@@ -87,4 +91,6 @@ func (s *Store) SetSettings(req model.UpdateModelSettingsRequest) (model.ModelSe
 		{"agy_execute_effort", req.AgyExecuteEffort, true, ""},
 		{"agy_task_model", req.AgyTaskModel, false, model.AgentAgy},
+		{"agy_explainer_model", req.AgyExplainerModel, false, model.AgentAgy},
+		{"agy_explainer_effort", req.AgyExplainerEffort, true, ""},
 	}
 
@@ -156,4 +162,26 @@ func isValidEffort(v string) bool {
 }
 
+// explainerProfileKey is the settings key holding the reader profile of explainer tasks.
+const explainerProfileKey = "explainer_profile"
+
+// GetExplainerSettings returns the explainer profile, empty when unset.
+func (s *Store) GetExplainerSettings() (model.ExplainerSettings, error) {
+	var out model.ExplainerSettings
+	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, explainerProfileKey).Scan(&out.Profile)
+	if errors.Is(err, sql.ErrNoRows) {
+		return out, nil
+	}
+	return out, err
+}
+
+// SetExplainerProfile stores the explainer profile with its outer blank space trimmed; "" clears it.
+func (s *Store) SetExplainerProfile(profile string) (model.ExplainerSettings, error) {
+	out := model.ExplainerSettings{Profile: strings.TrimSpace(profile)}
+	_, err := s.db.Exec(`INSERT INTO settings(key, value, updated_at) VALUES(?,?,?)
+		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`,
+		explainerProfileKey, out.Profile, s.Now().UnixMilli())
+	return out, err
+}
+
 // maxAgentsKey is the settings key holding the cap on running agents; empty or absent is unset.
 const maxAgentsKey = "max_agents"
diff --git a/internal/store/tasks.go b/internal/store/tasks.go
index bfabe420994e8734577698548c21a31b55fed21e..10eca6ef6ca8803791499a22d8bb595a87ab64f3 100644
--- a/internal/store/tasks.go
+++ b/internal/store/tasks.go
@@ -297,7 +297,7 @@ func (s *Store) insertTaskWithStatus(req model.CreateTaskRequest, needsOrchestra
 	case "":
 		req.Kind = model.TaskKindTask
-	case model.TaskKindTask, model.TaskKindPlan, model.TaskKindExecute, model.TaskKindDeploy:
+	case model.TaskKindTask, model.TaskKindPlan, model.TaskKindExecute, model.TaskKindDeploy, model.TaskKindExplainer:
 	default:
-		return model.Task{}, fmt.Errorf("%w: kind must be task, plan, execute or deploy, got %q", ErrInvalidTask, req.Kind)
+		return model.Task{}, fmt.Errorf("%w: kind must be task, plan, execute, deploy or explainer, got %q", ErrInvalidTask, req.Kind)
 	}
 	if req.Kind == model.TaskKindDeploy && req.ProjectID == nil {
````

- [ ] **Step 4: See them pass**

```bash
go test ./internal/store & go test ./internal/api & wait
```

Expected: `ok` twice (the api package takes about 30 s).

- [ ] **Step 5: Commit**

```bash
git add internal/model internal/store internal/api
git commit -m "Add the explainer task kind and its profile and model settings"
```

### Task 2: The orchestrator detects explainers

**Files:** Modify `internal/runner/orchestrator.go`, `internal/runner/agy.go` (`orchestratorAgentFile`), `docs/orchestrator-prompt.md`. Test: `internal/runner/orchestrator_test.go`.

`docs/orchestrator-prompt.md` holds the prompt verbatim and has no generator, so it is edited together with the constants.

- [ ] **Step 1: Write the failing tests** with `/tmp/plan-patch.sh t2-test`

<!-- patch: t2-test -->
````diff
diff --git a/internal/runner/orchestrator_test.go b/internal/runner/orchestrator_test.go
index 1d86372097516cded31ce59e52a04ac64a0e7097..bb34201be420e389fdc05ab0f9141089136b1910 100644
--- a/internal/runner/orchestrator_test.go
+++ b/internal/runner/orchestrator_test.go
@@ -154,5 +154,5 @@ func TestOrchestratorSchemaAsksForTheContract(t *testing.T) {
 		}
 	}
-	kinds := []string{model.TaskKindTask, model.TaskKindPlan, model.TaskKindExecute, model.TaskKindDeploy}
+	kinds := []string{model.TaskKindTask, model.TaskKindPlan, model.TaskKindExecute, model.TaskKindDeploy, model.TaskKindExplainer}
 	if got := task.Properties["kind"].Enum; !slices.Equal(got, kinds) {
 		t.Errorf("kind enum = %v, want %v", got, kinds)
@@ -256,5 +256,5 @@ func TestCheckSuggestionsAcceptsPlacementsIntoExistingProjects(t *testing.T) {
 // A very simple project, one task of kind task that ships no code, needs no deploy task.
 func TestCheckSuggestionsAcceptsASingleTaskWithoutDeploy(t *testing.T) {
-	for _, kind := range []string{model.TaskKindTask, ""} {
+	for _, kind := range []string{model.TaskKindTask, "", model.TaskKindExplainer} {
 		req := model.SuggestionsRequest{NewTasks: []model.SuggestedTask{
 			{ClientID: "a", Title: "Research", Prompt: "answer by claudio notify", Kind: kind,
@@ -701,5 +701,6 @@ func TestOrchestratorSystemPromptStatesTheRules(t *testing.T) {
 		"If it is done, start a new project linked to it",
 		`exactly one task of kind "deploy"`,
-		"The one exception is a very simple project: a new project with exactly one task of kind task that ships no code.",
+		"The one exception is a very simple project: a new project with exactly one task of kind task or explainer that ships no code.",
+		"Use explainer for a task that only explains something to the user",
 		"Anything that changes Go or iOS code, or anything that needs a deploy, still gets the deploy task, and a spec's project (plan and execute pairs) and a project that implements an approved plan always end with one. When in doubt, keep the deploy task.",
 		"at most 50% of an agent's context window",
````

- [ ] **Step 2: See them fail**

```bash
go test ./internal/runner -run 'Orchestrator|CheckSuggestions' 2>&1 | grep -- '--- FAIL'
```

Expected: `TestOrchestratorSchemaAsksForTheContract`, `TestCheckSuggestionsAcceptsASingleTaskWithoutDeploy` and `TestOrchestratorSystemPromptStatesTheRules`.

- [ ] **Step 3: Implement** with `/tmp/plan-patch.sh t2-impl`

<!-- patch: t2-impl -->
````diff
diff --git a/docs/orchestrator-prompt.md b/docs/orchestrator-prompt.md
index 6d0a6559d6c0bc828299162576b770103373e02e..1e953275d23b2da08ebf184fb95a048451a497f6 100644
--- a/docs/orchestrator-prompt.md
+++ b/docs/orchestrator-prompt.md
@@ -9,5 +9,5 @@ You are Claudio's orchestrator. Each job is one pass over one app. You read the
 
 ### Words
-An app is one repository. A project is a group of interdependent tasks inside an app, such as one feature. The graph lists the app's projects (id, title, status draft|active|done, approved) and every task with its project_id, kind (task|plan|execute|deploy) and status. A project is done once its deploy task can run or has run (a project with no deploy task is done once its one task is done). Everything you create is a draft: nothing runs until the user approves it. The exception is a project with approved: true: the user approved it as a whole, so a task you place in it is queued, and runs, as soon as your pass is applied. A new project that is small (one or two tasks plus its deploy task, or a single task with none) that waits on nothing unfinished outside it (edges from done tasks and answered questions are fine, as are edges between its own tasks) and that nothing outside it waits on is approved the same way, follow-ups of finished work included, unless it is the spec's project, so place a task as a dependency or follow-up only when it really has one.
+An app is one repository. A project is a group of interdependent tasks inside an app, such as one feature. The graph lists the app's projects (id, title, status draft|active|done, approved) and every task with its project_id, kind (task|plan|execute|deploy|explainer) and status. A project is done once its deploy task can run or has run (a project with no deploy task is done once its one task is done). Everything you create is a draft: nothing runs until the user approves it. The exception is a project with approved: true: the user approved it as a whole, so a task you place in it is queued, and runs, as soon as your pass is applied. A new project that is small (one or two tasks plus its deploy task, or a single task with none) that waits on nothing unfinished outside it (edges from done tasks and answered questions are fine, as are edges between its own tasks) and that nothing outside it waits on is approved the same way, follow-ups of finished work included, unless it is the spec's project, so place a task as a dependency or follow-up only when it really has one.
 
 ### When the job attaches an approved spec
@@ -58,5 +58,5 @@ The user files drafts by voice and sometimes under the wrong app. Suspect it whe
 ### Every project ends with one deploy task, unless it is very simple
 - Each new project gets exactly one task of kind "deploy", titled "Integrate, deploy and notify" and placed like the project's other tasks. Add an edge into it from every task of the project that no other task of the project waits on, so it runs last.
-- The one exception is a very simple project: a new project with exactly one task of kind task that ships no code. It answers a question, researches, investigates, writes docs or a spec, or only sends a notification; for example a research question answered by a claudio notify notification, or a docs-only change. A task that only writes a spec is one of these: do not add plan or execute tasks for its spec, because once the user approves the spec's review the server queues a job that attaches it. The same goes for a task that only writes plans for the user to review: do not add tasks that implement them. Emit only that one task and no deploy task; its prompt says how to report the result (for example ~/.local/bin/claudio notify --title "<title>" "<message>", never ntfy) and to call complete_task. Anything that changes Go or iOS code, or anything that needs a deploy, still gets the deploy task, and a spec's project (plan and execute pairs) and a project that implements an approved plan always end with one. When in doubt, keep the deploy task.
+- The one exception is a very simple project: a new project with exactly one task of kind task or explainer that ships no code. It answers a question, researches, investigates, writes docs or a spec, or only sends a notification; for example a research question answered by a claudio notify notification, or a docs-only change. A task that only writes a spec is one of these: do not add plan or execute tasks for its spec, because once the user approves the spec's review the server queues a job that attaches it. The same goes for a task that only writes plans for the user to review: do not add tasks that implement them. Emit only that one task and no deploy task; its prompt says how to report the result (for example ~/.local/bin/claudio notify --title "<title>" "<message>", never ntfy) and to call complete_task (an explainer task's prompt leaves both out, see rule 6). Anything that changes Go or iOS code, or anything that needs a deploy, still gets the deploy task, and a spec's project (plan and execute pairs) and a project that implements an approved plan always end with one. When in doubt, keep the deploy task.
 - When a task joins an existing project, add an edge from it into that project's deploy task, if the deploy task is draft or queued. Add a deploy task to an existing draft or active project only when it has none. When a task joins a very simple project that has no deploy task, the project is no longer very simple: add its deploy task too (the server adds one if you do not).
 - The deploy task's prompt says: run the app's tests on this branch, which starts from main after every other task of the project has merged; deploy the app the way it ships (read its README, CLAUDE.md and scripts: for example the deploy-ios skill or ./deploy for an iOS app, ./activate and ./serve for a server, git-sync for the macmini); start or restart its servers; send one notification with ~/.local/bin/claudio notify (never ntfy) that has a --title, says what is new and how to try it, and carries the install page or URL to open as --link (add --failed if the deploy or a check failed, so it is pushed at once; output saying it is attached to this task's deploy push is success, since it goes out when the task is done, so do not send it again; if the command fails, say so and use no other channel); then call complete_task with a Markdown summary whose bullets list the versions deployed, the check results and the notification sent.
@@ -71,5 +71,5 @@ The user files drafts by voice and sometimes under the wrong app. Suspect it whe
    - An execute task's prompt says: use subagent-driven-development to execute `<plan_path>` task by task, run `<tests>`, then call complete_task with a summary of what changed.
    - Skills named by the user: when the user's draft includes a /skill-name (for example /report or /brainstorming), keep /skill-name in the prompts of the tasks made from it and tell the agent to use that skill.
-6. Kinds: use kind task for ordinary work. Use plan only for a task that writes a plan to its plan_path. Use execute only together with the plan task it runs, in this same output; work that carries out a plan already written is kind task, with the plan's path in its prompt and in plan_path.
+6. Kinds: use kind task for ordinary work. Use plan only for a task that writes a plan to its plan_path. Use execute only together with the plan task it runs, in this same output; work that carries out a plan already written is kind task, with the plan's path in its prompt and in plan_path. Use explainer for a task that only explains something to the user (how code or a system works, why a decision was made, what a document means) and changes nothing; a draft that also asks to build, fix or ship something is not one. It runs on agy. Its prompt says what to explain, where to look and what the user already said about it; the runner adds who the reader is and how to publish the page, notify and finish, so leave those out.
 7. Titles: give short titles to existing draft tasks that have none, in titles.
 8. Ask when there are competing options: you also have the claudio MCP server's ask_question tool. Read the code and graph first, then call ask_question whenever there are two or more reasonable, competing options the user should choose between: which project or app a task belongs to, how to split work, scope or approach alternatives, dependency or ordering choices, or whether to join an existing project or start a new one. State 2-4 options with the recommended one first and a short recommendation, batch related questions in one call, pass a 2-4 sentence summary so the user can answer from their phone, and wait for the answer before returning JSON. Still proceed without asking when one option is clearly best or the choice is trivial or easily reversed, and never ask the same thing twice. Never ask to confirm a step the job already settles, such as turning an attached approved spec into plans or implementing an attached approved plan; never call any other claudio MCP tool yourself.
@@ -104,5 +104,5 @@ The pass must return one JSON object. Required: `summary`, `new_tasks`, `edges`.
 - `project` (optional, spec passes only): `{title, spec_path}`, both required.
 - `replace_task_id` (integer, optional): the user-added draft task being replaced.
-- `new_tasks[]`: required `client_id`, `title`, `prompt`, `kind` (`task` | `plan` | `execute` | `deploy`), `placement`.
+- `new_tasks[]`: required `client_id`, `title`, `prompt`, `kind` (`task` | `plan` | `execute` | `deploy` | `explainer`), `placement`.
   - `placement`: required `mode` (`independent` | `dependency` | `follow_up`) and `reason`; optional `project_id`, `new_project_title`, `linked_project_id`.
   - Optional: `plan_path`, `plan_client_id`, `repo`, `seam`, `estimated_context_pct` (integer), `standalone_value`.
@@ -151,4 +151,5 @@ the notification sent, as Markdown bullets.
 When the user's draft names a skill as /skill-name, keep /skill-name in the prompts of the tasks
 made from it and tell the agent to use that skill.
+Use kind explainer for a task that only explains something to the user and changes nothing.
 Never call any other MCP server or tool.
 ```
diff --git a/internal/runner/agy.go b/internal/runner/agy.go
index 3c3af912e670282d50cf7f3a150df7bbe7759960..c8a7625eb62ad4d3b1cba55a10db7ad51ca39f90 100644
--- a/internal/runner/agy.go
+++ b/internal/runner/agy.go
@@ -81,4 +81,5 @@ the notification sent, as Markdown bullets.
 When the user's draft names a skill as /skill-name, keep /skill-name in the prompts of the tasks
 made from it and tell the agent to use that skill.
+Use kind explainer for a task that only explains something to the user and changes nothing.
 Never call any other MCP server or tool.
 `
diff --git a/internal/runner/orchestrator.go b/internal/runner/orchestrator.go
index defcd7aee82531bad066f085c18ee7e3296baab4..108c8207b529009880316e3055b5518531b2d7c2 100644
--- a/internal/runner/orchestrator.go
+++ b/internal/runner/orchestrator.go
@@ -23,5 +23,5 @@ import (
 const orchestratorSystemPrompt = `You are Claudio's orchestrator. Each job is one pass over one app. You read the app's task graph, and the approved spec, plan or other document when the job attaches one, and return JSON that adds draft tasks, places each of them in a project, and wires the edges between tasks. You change nothing yourself. Your working directory is the app's repository and you have Read, Grep and Glob: look at the code before you decide how big the work is and where it belongs.
 
-Words. An app is one repository. A project is a group of interdependent tasks inside an app, such as one feature. The graph lists the app's projects (id, title, status draft|active|done, approved) and every task with its project_id, kind (task|plan|execute|deploy) and status. A project is done once its deploy task can run or has run (a project with no deploy task is done once its one task is done). Everything you create is a draft: nothing runs until the user approves it. The exception is a project with approved: true: the user approved it as a whole, so a task you place in it is queued, and runs, as soon as your pass is applied. A new project that is small (one or two tasks plus its deploy task, or a single task with none) that waits on nothing unfinished outside it (edges from done tasks and answered questions are fine, as are edges between its own tasks) and that nothing outside it waits on is approved the same way, follow-ups of finished work included, unless it is the spec's project, so place a task as a dependency or follow-up only when it really has one.
+Words. An app is one repository. A project is a group of interdependent tasks inside an app, such as one feature. The graph lists the app's projects (id, title, status draft|active|done, approved) and every task with its project_id, kind (task|plan|execute|deploy|explainer) and status. A project is done once its deploy task can run or has run (a project with no deploy task is done once its one task is done). Everything you create is a draft: nothing runs until the user approves it. The exception is a project with approved: true: the user approved it as a whole, so a task you place in it is queued, and runs, as soon as your pass is applied. A new project that is small (one or two tasks plus its deploy task, or a single task with none) that waits on nothing unfinished outside it (edges from done tasks and answered questions are fine, as are edges between its own tasks) and that nothing outside it waits on is approved the same way, follow-ups of finished work included, unless it is the spec's project, so place a task as a dependency or follow-up only when it really has one.
 
 ## When the job attaches an approved spec
@@ -72,5 +72,5 @@ The user files drafts by voice and sometimes under the wrong app. Suspect it whe
 ## Every project ends with one deploy task, unless it is very simple
 - Each new project gets exactly one task of kind "deploy", titled "Integrate, deploy and notify" and placed like the project's other tasks. Add an edge into it from every task of the project that no other task of the project waits on, so it runs last.
-- The one exception is a very simple project: a new project with exactly one task of kind task that ships no code. It answers a question, researches, investigates, writes docs or a spec, or only sends a notification; for example a research question answered by a claudio notify notification, or a docs-only change. A task that only writes a spec is one of these: do not add plan or execute tasks for its spec, because once the user approves the spec's review the server queues a job that attaches it. The same goes for a task that only writes plans for the user to review: do not add tasks that implement them. Emit only that one task and no deploy task; its prompt says how to report the result (for example ~/.local/bin/claudio notify --title "<title>" "<message>", never ntfy) and to call complete_task. Anything that changes Go or iOS code, or anything that needs a deploy, still gets the deploy task, and a spec's project (plan and execute pairs) and a project that implements an approved plan always end with one. When in doubt, keep the deploy task.
+- The one exception is a very simple project: a new project with exactly one task of kind task or explainer that ships no code. It answers a question, researches, investigates, writes docs or a spec, or only sends a notification; for example a research question answered by a claudio notify notification, or a docs-only change. A task that only writes a spec is one of these: do not add plan or execute tasks for its spec, because once the user approves the spec's review the server queues a job that attaches it. The same goes for a task that only writes plans for the user to review: do not add tasks that implement them. Emit only that one task and no deploy task; its prompt says how to report the result (for example ~/.local/bin/claudio notify --title "<title>" "<message>", never ntfy) and to call complete_task (an explainer task's prompt leaves both out, see rule 6). Anything that changes Go or iOS code, or anything that needs a deploy, still gets the deploy task, and a spec's project (plan and execute pairs) and a project that implements an approved plan always end with one. When in doubt, keep the deploy task.
 - When a task joins an existing project, add an edge from it into that project's deploy task, if the deploy task is draft or queued. Add a deploy task to an existing draft or active project only when it has none. When a task joins a very simple project that has no deploy task, the project is no longer very simple: add its deploy task too (the server adds one if you do not).
 - The deploy task's prompt says: run the app's tests on this branch, which starts from main after every other task of the project has merged; deploy the app the way it ships (read its README, CLAUDE.md and scripts: for example the deploy-ios skill or ./deploy for an iOS app, ./activate and ./serve for a server, git-sync for the macmini); start or restart its servers; send one notification with ~/.local/bin/claudio notify (never ntfy) that has a --title, says what is new and how to try it, and carries the install page or URL to open as --link (add --failed if the deploy or a check failed, so it is pushed at once; output saying it is attached to this task's deploy push is success, since it goes out when the task is done, so do not send it again; if the command fails, say so and use no other channel); then call complete_task with a Markdown summary whose bullets list the versions deployed, the check results and the notification sent.
@@ -85,5 +85,5 @@ The user files drafts by voice and sometimes under the wrong app. Suspect it whe
    - An execute task's prompt says: use subagent-driven-development to execute <plan_path> task by task, run <tests>, then call complete_task with a summary of what changed.
    - Skills named by the user: when the user's draft includes a /skill-name (for example /report or /brainstorming), keep /skill-name in the prompts of the tasks made from it and tell the agent to use that skill.
-6. Kinds: use kind task for ordinary work. Use plan only for a task that writes a plan to its plan_path. Use execute only together with the plan task it runs, in this same output; work that carries out a plan already written is kind task, with the plan's path in its prompt and in plan_path.
+6. Kinds: use kind task for ordinary work. Use plan only for a task that writes a plan to its plan_path. Use execute only together with the plan task it runs, in this same output; work that carries out a plan already written is kind task, with the plan's path in its prompt and in plan_path. Use explainer for a task that only explains something to the user (how code or a system works, why a decision was made, what a document means) and changes nothing; a draft that also asks to build, fix or ship something is not one. It runs on agy. Its prompt says what to explain, where to look and what the user already said about it; the runner adds who the reader is and how to publish the page, notify and finish, so leave those out.
 7. Titles: give short titles to existing draft tasks that have none, in titles.
 8. Ask when there are competing options: you also have the claudio MCP server's ask_question tool. Read the code and graph first, then call ask_question whenever there are two or more reasonable, competing options the user should choose between: which project or app a task belongs to, how to split work, scope or approach alternatives, dependency or ordering choices, or whether to join an existing project or start a new one. State 2-4 options with the recommended one first and a short recommendation, batch related questions in one call, pass a 2-4 sentence summary so the user can answer from their phone, and wait for the answer before returning JSON. Still proceed without asking when one option is clearly best or the choice is trivial or easily reversed, and never ask the same thing twice. Never ask to confirm a step the job already settles, such as turning an attached approved spec into plans or implementing an attached approved plan; never call any other claudio MCP tool yourself.`
@@ -124,5 +124,5 @@ const orchestratorJSONSchema = `{
           "client_id": { "type": "string" },
           "title": { "type": "string" },
-          "kind": { "type": "string", "enum": ["task", "plan", "execute", "deploy"] },
+          "kind": { "type": "string", "enum": ["task", "plan", "execute", "deploy", "explainer"] },
           "plan_path": { "type": "string" },
           "plan_client_id": { "type": "string" },
@@ -499,9 +499,17 @@ func ParseOrchestratorOutput(stdout string, jobID int64) (model.SuggestionsReque
 }
 
-// isVerySimpleProject reports whether a new project's work is a single task of kind task, the only
-// shape the prompt lets skip the deploy task (a research question, a docs-only change). A task
+// isVerySimpleProject reports whether a new project's work is a single task of kind task or
+// explainer, the only shape the prompt lets skip the deploy task (a research question, a docs-only
+// change, an explanation). A task
 // with a plan_path carries out a plan, which ships code.
 func isVerySimpleProject(work []model.SuggestedTask) bool {
-	return len(work) == 1 && (work[0].Kind == "" || work[0].Kind == model.TaskKindTask) && work[0].PlanPath == ""
+	if len(work) != 1 || work[0].PlanPath != "" {
+		return false
+	}
+	switch work[0].Kind {
+	case "", model.TaskKindTask, model.TaskKindExplainer:
+		return true
+	}
+	return false
 }
 
@@ -724,5 +732,5 @@ func checkTask(t model.SuggestedTask, byClientID map[string]model.SuggestedTask,
 
 	switch t.Kind {
-	case "", model.TaskKindTask, model.TaskKindDeploy:
+	case "", model.TaskKindTask, model.TaskKindDeploy, model.TaskKindExplainer:
 	case model.TaskKindPlan:
 		if t.PlanPath == "" {
````

- [ ] **Step 4: See them pass**

```bash
go test ./internal/runner
```

Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/runner docs/orchestrator-prompt.md
git commit -m "Let the orchestrator place explanation requests as explainer tasks"
```

### Task 3: agy model and effort for explainers

**Files:** Modify `internal/runner/agy.go`, `cmd/claudio-runner/main.go`. Test: `internal/runner/agy_test.go`.

- [ ] **Step 1: Write the failing tests** with `/tmp/plan-patch.sh t3-test`

<!-- patch: t3-test -->
````diff
diff --git a/internal/runner/agy_test.go b/internal/runner/agy_test.go
index 649a8616f3841943ea6f52642b01107672dc0423..60799a922004d94841761e3ae529a28a587446c9 100644
--- a/internal/runner/agy_test.go
+++ b/internal/runner/agy_test.go
@@ -275,4 +275,7 @@ func TestAgyConfigForKind(t *testing.T) {
 		ExecuteModel:  "claude-sonnet-5-5",
 		ExecuteEffort: "medium",
+
+		ExplainerModel:  "gemini-4-neon-high",
+		ExplainerEffort: "xhigh",
 	}
 	cases := []struct {
@@ -286,4 +289,6 @@ func TestAgyConfigForKind(t *testing.T) {
 		{"plan uses plan overrides", model.TaskKindPlan, "gemini-4-neon-low", cfg, "claude-opus-4-6", "high"},
 		{"execute uses execute overrides", model.TaskKindExecute, "gemini-4-neon-low", cfg, "claude-sonnet-5-5", "medium"},
+		{"explainer uses explainer overrides", model.TaskKindExplainer, "gemini-4-neon-low", cfg, "gemini-4-neon-high", "xhigh"},
+		{"empty explainer model falls back", model.TaskKindExplainer, "gemini-4-neon-low", AgyTaskModels{}, "gemini-4-neon-low", ""},
 		{"task uses fallback model only", model.TaskKindTask, "gemini-4-neon-low", cfg, "gemini-4-neon-low", ""},
 		{"deploy uses fallback model only", model.TaskKindDeploy, "gemini-4-neon-low", cfg, "gemini-4-neon-low", ""},
@@ -412,4 +417,7 @@ func TestMergeAgyConfig(t *testing.T) {
 		AgyExecuteEffort: "high",
 		AgyTaskModel:     "db-fallback",
+
+		AgyExplainerModel:  "db-explainer",
+		AgyExplainerEffort: "high",
 	})
 	if fb != "db-fallback" {
@@ -421,4 +429,7 @@ func TestMergeAgyConfig(t *testing.T) {
 		ExecuteModel:  "flag-exec",
 		ExecuteEffort: "high",
+
+		ExplainerModel:  "db-explainer",
+		ExplainerEffort: "high",
 	}
 	if got != want {
````

- [ ] **Step 2: See them fail**

```bash
go vet ./internal/runner
```

Expected: `unknown field ExplainerModel in struct literal`.

- [ ] **Step 3: Implement** with `/tmp/plan-patch.sh t3-impl`

<!-- patch: t3-impl -->
````diff
diff --git a/cmd/claudio-runner/main.go b/cmd/claudio-runner/main.go
index bc705be9fe9d7dffb4caa3b254c6327d36fbd503..70769a8ef70c3a84b47a2be6d915639fc652d3d2 100644
--- a/cmd/claudio-runner/main.go
+++ b/cmd/claudio-runner/main.go
@@ -57,4 +57,6 @@ func main() {
 	agyExecuteModel := flag.String("agy-execute-model", envDefault("CLAUDIO_AGY_EXECUTE_MODEL", ""), "agy --model for execute tasks and tasks that carry out a plan (empty falls back to -agy-task-model); env CLAUDIO_AGY_EXECUTE_MODEL")
 	agyExecuteEffort := flag.String("agy-execute-effort", envDefault("CLAUDIO_AGY_EXECUTE_EFFORT", ""), "agy --effort for execute tasks and tasks that carry out a plan (none|low|medium|high|xhigh|max; empty omits --effort); env CLAUDIO_AGY_EXECUTE_EFFORT")
+	agyExplainerModel := flag.String("agy-explainer-model", envDefault("CLAUDIO_AGY_EXPLAINER_MODEL", ""), "agy --model for explainer tasks, which run on agy whatever -agent-cmd says (empty falls back to -agy-task-model); env CLAUDIO_AGY_EXPLAINER_MODEL")
+	agyExplainerEffort := flag.String("agy-explainer-effort", envDefault("CLAUDIO_AGY_EXPLAINER_EFFORT", ""), "agy --effort for explainer tasks (none|low|medium|high|xhigh|max; empty omits --effort); env CLAUDIO_AGY_EXPLAINER_EFFORT")
 	pickerBin := flag.String("agent-picker", filepath.Join(home, "c", "claude-menu", "claude-menu"), "claude-menu picker that -agent-cmd agent asks for the agent with the most headroom")
 	geminiConfig := flag.String("agy-config", filepath.Join(home, ".gemini", "config"), "agy's global config dir, where the runner installs its orchestrator agent")
@@ -117,8 +119,10 @@ func main() {
 		AgyTaskModel: *agyTaskModel,
 		AgyTaskModels: runner.AgyTaskModels{
-			PlanModel:     *agyPlanModel,
-			PlanEffort:    *agyPlanEffort,
-			ExecuteModel:  *agyExecuteModel,
-			ExecuteEffort: *agyExecuteEffort,
+			PlanModel:       *agyPlanModel,
+			PlanEffort:      *agyPlanEffort,
+			ExecuteModel:    *agyExecuteModel,
+			ExecuteEffort:   *agyExecuteEffort,
+			ExplainerModel:  *agyExplainerModel,
+			ExplainerEffort: *agyExplainerEffort,
 		},
 		PickerBin:  *pickerBin,
diff --git a/internal/runner/agy.go b/internal/runner/agy.go
index c8a7625eb62ad4d3b1cba55a10db7ad51ca39f90..22b0f551056fe952c8a514ca5e33f4d068569aea 100644
--- a/internal/runner/agy.go
+++ b/internal/runner/agy.go
@@ -213,8 +213,10 @@ func agySessionBase(worktreePath, branch string) string {
 // an empty effort omits --effort.
 type AgyTaskModels struct {
-	PlanModel     string
-	PlanEffort    string
-	ExecuteModel  string
-	ExecuteEffort string
+	PlanModel       string
+	PlanEffort      string
+	ExecuteModel    string
+	ExecuteEffort   string
+	ExplainerModel  string
+	ExplainerEffort string
 }
 
@@ -222,13 +224,15 @@ type AgyTaskModels struct {
 func mergeAgyConfig(baseFallback string, base AgyTaskModels, overrides model.ModelSettings) (string, AgyTaskModels) {
 	return cmp.Or(overrides.AgyTaskModel, baseFallback), AgyTaskModels{
-		PlanModel:     cmp.Or(overrides.AgyPlanModel, base.PlanModel),
-		PlanEffort:    cmp.Or(overrides.AgyPlanEffort, base.PlanEffort),
-		ExecuteModel:  cmp.Or(overrides.AgyExecuteModel, base.ExecuteModel),
-		ExecuteEffort: cmp.Or(overrides.AgyExecuteEffort, base.ExecuteEffort),
+		PlanModel:       cmp.Or(overrides.AgyPlanModel, base.PlanModel),
+		PlanEffort:      cmp.Or(overrides.AgyPlanEffort, base.PlanEffort),
+		ExecuteModel:    cmp.Or(overrides.AgyExecuteModel, base.ExecuteModel),
+		ExecuteEffort:   cmp.Or(overrides.AgyExecuteEffort, base.ExecuteEffort),
+		ExplainerModel:  cmp.Or(overrides.AgyExplainerModel, base.ExplainerModel),
+		ExplainerEffort: cmp.Or(overrides.AgyExplainerEffort, base.ExplainerEffort),
 	}
 }
 
 // agyConfigForKind returns the agy --model and --effort values for a task of the given kind.
-// Plan and execute tasks use their configured model (falling back to fallbackModel when empty)
+// Plan, execute and explainer tasks use their configured model (falling back to fallbackModel when empty)
 // and effort; other kinds (task, deploy) use fallbackModel and no effort override.
 func agyConfigForKind(kind, fallbackModel string, cfg AgyTaskModels) (mdl, effort string) {
@@ -238,4 +242,6 @@ func agyConfigForKind(kind, fallbackModel string, cfg AgyTaskModels) (mdl, effor
 	case model.TaskKindExecute:
 		return cmp.Or(cfg.ExecuteModel, fallbackModel), cfg.ExecuteEffort
+	case model.TaskKindExplainer:
+		return cmp.Or(cfg.ExplainerModel, fallbackModel), cfg.ExplainerEffort
 	default:
 		return fallbackModel, ""
````

- [ ] **Step 4: See them pass**

```bash
go test ./internal/runner ./cmd/claudio-runner
```

Expected: `ok` twice.

- [ ] **Step 5: Commit**

```bash
git add internal/runner cmd/claudio-runner
git commit -m "Give explainer tasks their own agy model and effort"
```

### Task 4: Read tmux panes with a target tmux accepts

**Files:** Modify `internal/runner/reaper.go`. Test: `internal/runner/models_test.go`.

- [ ] **Step 1: Make the fake tmux as strict as the real one** with `/tmp/plan-patch.sh t4-test`

<!-- patch: t4-test -->
````diff
diff --git a/internal/runner/models_test.go b/internal/runner/models_test.go
index c5160df2b2759d86ad1e41170afa12d8b03acd86..1a328228cdd0b07f84ee7d92f4e680d24e555c1e 100644
--- a/internal/runner/models_test.go
+++ b/internal/runner/models_test.go
@@ -482,5 +482,5 @@ func TestReaperNamesAModelRejectionInThePane(t *testing.T) {
 	tmux := writeScript(t, filepath.Join(bin, "tmux"), `case "$1" in
 list-windows) echo "1000 1000" ;;
-capture-pane) cat "$(dirname "$0")/pane" ;;
+capture-pane) [ "$4" = "=agy-task-5-claudio-task-5:" ] && cat "$(dirname "$0")/pane" ;;
 *) exit 1 ;;
 esac
````

- [ ] **Step 2: See it fail**

```bash
go test ./internal/runner -run TestReaperNamesAModelRejectionInThePane
```

Expected: FAIL, `task = needs_review / "… idle for …"` without the model rejection.

- [ ] **Step 3: Implement** with `/tmp/plan-patch.sh t4-impl`

<!-- patch: t4-impl -->
````diff
diff --git a/internal/runner/reaper.go b/internal/runner/reaper.go
index fef290fc98f168cd74b9f54ba5b535ff34b4621d..c53301afb51360afc0128b41623468ad8d72a7d4 100644
--- a/internal/runner/reaper.go
+++ b/internal/runner/reaper.go
@@ -108,9 +108,19 @@ func (r *Runner) stuckReason(ctx context.Context, t model.Task) (string, error)
 // its model sits idle (agy's pane is kept open on exit), so the reaper finds it here.
 func (r *Runner) paneModelRejection(ctx context.Context, session string) string {
-	out, err := exec.CommandContext(ctx, r.TmuxBin, "capture-pane", "-p", "-t", "="+session, "-S", "-200").Output()
-	if err != nil || !IsModelRejection(string(out)) {
+	out := r.capturePane(ctx, session)
+	if !IsModelRejection(out) {
 		return ""
 	}
-	return firstRejectionLine(string(out))
+	return firstRejectionLine(out)
+}
+
+// capturePane returns the last lines of the session's pane, or "" when it cannot be read. The
+// colon matters: capture-pane takes a pane, and tmux finds none for a bare "=session".
+func (r *Runner) capturePane(ctx context.Context, session string) string {
+	out, err := exec.CommandContext(ctx, r.TmuxBin, "capture-pane", "-p", "-t", "="+session+":", "-S", "-200").Output()
+	if err != nil {
+		return ""
+	}
+	return string(out)
 }
 
````

- [ ] **Step 4: See it pass**

```bash
go test ./internal/runner
```

Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/runner
git commit -m "Fix the reaper's pane capture, which tmux refused for a bare session target"
```

### Task 5: Launch explainers

**Files:** Create `internal/runner/explainer.go`. Modify `internal/runner/runner.go`, `internal/runner/client.go`, `internal/runner/reaper.go`, `cmd/claudio-runner/main.go`. Test: create `internal/runner/explainer_test.go`.

- [ ] **Step 1: Write the failing tests** with `/tmp/plan-patch.sh t5-test`

<!-- patch: t5-test -->
````diff
diff --git a/internal/runner/explainer_test.go b/internal/runner/explainer_test.go
new file mode 100644
index 0000000000000000000000000000000000000000..a2b453a66ed194e275376814f87715cfbe23cd6d
--- /dev/null
+++ b/internal/runner/explainer_test.go
@@ -0,0 +1,217 @@
+package runner
+
+import (
+	"context"
+	"os"
+	"path/filepath"
+	"slices"
+	"strings"
+	"testing"
+
+	"claudio/internal/model"
+	"claudio/internal/store"
+)
+
+const agyUsageOK = "Gemini Models\tWeekly Limit Remaining\t66%\t2027-01-01T18:23:43Z\n" +
+	"Gemini Models\tFive Hour Limit Remaining\t57%\t2026-12-26T08:14:54Z\n" +
+	"Claude and GPT models\tWeekly Limit Remaining\t50%\t2026-12-29T20:02:44Z\n" +
+	"Claude and GPT models\tFive Hour Limit Remaining\t100%\t\n"
+
+func TestExplainerPrompt(t *testing.T) {
+	p := explainerPrompt(7, "Explain the reaper.", " Knows Rails. ")
+	for _, want := range []string{
+		"## About the person you're explaining this to\nKnows Rails.\n",
+		"## What to explain\nExplain the reaper.\n",
+		"upload_file", "explainer-7-", "ensure_unique_name",
+		"~/.local/bin/claudio notify --title", "--link", "complete_task",
+	} {
+		if !strings.Contains(p, want) {
+			t.Errorf("prompt lacks %q:\n%s", want, p)
+		}
+	}
+	if p := explainerPrompt(7, "Explain it.", " "); strings.Contains(p, "About the person") {
+		t.Errorf("an empty profile left its section:\n%s", p)
+	}
+}
+
+func TestAgyQuotaSpent(t *testing.T) {
+	claudeSpent := strings.Replace(agyUsageOK, "\t100%", "\t0%", 1)
+	allSpent := strings.Replace(claudeSpent, "\t57%", "\t0%", 1)
+	for _, c := range []struct {
+		name, usage, mdl string
+		spent            bool
+	}{
+		{"room", agyUsageOK, "claude-sonnet-5-5-medium", false},
+		{"claude spent", claudeSpent, "claude-sonnet-5-5-medium", true},
+		{"display name", claudeSpent, "Claude Sonnet 5.5 (Medium)", true},
+		{"other group spent", claudeSpent, "gemini-4-neon-low", false},
+		{"unknown model, one group left", claudeSpent, "", false},
+		{"unknown model, all spent", allSpent, "", true},
+		{"unreadable", "surprise", "gemini-4-neon-low", false},
+	} {
+		if got := agyQuotaSpent(c.usage, c.mdl); (got != "") != c.spent {
+			t.Errorf("%s: agyQuotaSpent = %q, want spent=%v", c.name, got, c.spent)
+		}
+	}
+}
+
+func TestAgyPaneFailure(t *testing.T) {
+	for _, c := range []struct{ name, pane, want string }{
+		{"healthy", "> Explain why the quota reached zero\n● Explored 2 files", ""},
+		{"signed out", "Welcome to the Antigravity CLI. You are currently not signed in.\n Select login method:\n > 1. Continue with Google", "not signed in"},
+		{"exited", "error: bad flag\n\n[agy exited with status 2 - press any key to close]", "error: bad flag"},
+		{"third-party limit, wrapped", "5-hour third-party usage limit\n  reached. Switch to Gemini models or wait for your limit to reset. Resets in\n  4h50m10s.", "out of quota: 5-hour third-party usage limit reached."},
+		{"individual quota", "Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 28h32m35s.", "out of quota: Individual quota reached."},
+	} {
+		got := agyPaneFailure(c.pane)
+		if (got == "") != (c.want == "") || !strings.Contains(got, c.want) {
+			t.Errorf("%s: agyPaneFailure = %q, want %q", c.name, got, c.want)
+		}
+	}
+}
+
+// explainerRunner is a clauto-only runner with a server that holds a profile, a fake clauton that
+// records its arguments in <bin>/args, a fake agy whose `usage` runs usage, and a fake tmux that
+// shows pane. Only a kill-session leaves <bin>/killed.
+func explainerRunner(t *testing.T, usage, pane string) (r *Runner, st *store.Store, bin, wt string) {
+	t.Helper()
+	st, ts := newTestAPI(t)
+	if _, err := st.SetExplainerProfile("Knows Rails."); err != nil {
+		t.Fatal(err)
+	}
+	mdl, effort := "gemini-4-neon-high", "high"
+	if _, err := st.SetSettings(model.UpdateModelSettingsRequest{AgyExplainerModel: &mdl, AgyExplainerEffort: &effort}); err != nil {
+		t.Fatal(err)
+	}
+	bin = t.TempDir()
+	wt = filepath.Join(t.TempDir(), "task-7")
+	if err := os.MkdirAll(wt, 0o755); err != nil {
+		t.Fatal(err)
+	}
+	for name, text := range map[string]string{"usage-ok": agyUsageOK, "pane": pane, "mcp_config.json": `{"mcpServers":{"claudio":{"command":"claudio-proxy"}}}`} {
+		if err := os.WriteFile(filepath.Join(bin, name), []byte(text), 0o644); err != nil {
+			t.Fatal(err)
+		}
+	}
+	r = &Runner{
+		Client:       NewClient(ts.URL, ts.Client()),
+		AgentCmd:     AgentCmdClauto,
+		ClautonBin:   writeScript(t, filepath.Join(bin, "clauton"), `printf '%s\0' "$@" > "$(dirname "$0")/args"; echo claude-task-7`+"\n"),
+		AgyBin:       writeScript(t, filepath.Join(bin, "agy"), `dir=$(dirname "$0"); [ "$1" = usage ] || exit 0; `+usage+"\n"),
+		AgyConfigDir: bin,
+		AgyStartWait: -1,
+		TmuxBin: writeScript(t, filepath.Join(bin, "tmux"), `dir=$(dirname "$0")
+case "$1" in
+has-session) exit 1 ;;
+new-session) printf '%s\0' "$@" > "$dir/new-session" ;;
+capture-pane) cat "$dir/pane" ;;
+kill-session) touch "$dir/killed" ;;
+esac
+`),
+	}
+	r.init()
+	return r, st, bin, wt
+}
+
+func TestExplainerRunsOnAgyWhateverAgentCmdSays(t *testing.T) {
+	for _, agentCmd := range []string{AgentCmdClauto, AgentCmdAgent, AgentCmdAgy} {
+		r, _, bin, wt := explainerRunner(t, `cat "$dir/usage-ok"`, "● Explored 2 files")
+		r.AgentCmd = agentCmd
+		r.PickerBin = writeScript(t, filepath.Join(bin, "picker"), "echo someone@example.com\n")
+		l, err := r.launchTaskInfo(context.Background(), wt, "claudio/task-7", 7, model.TaskKindExplainer, "p")
+		if err != nil {
+			t.Fatal(err)
+		}
+		if l.Agent != model.AgentAgy || l.Model != "gemini-4-neon-high" || l.Effort != "high" {
+			t.Errorf("%s: launched %+v, want agy with the explainer model and effort", agentCmd, l)
+		}
+		if _, err := os.Stat(filepath.Join(bin, "args")); err == nil {
+			t.Errorf("%s: clauton ran too", agentCmd)
+		}
+	}
+}
+
+func TestExplainerFallsBackToClaudeWithAWarning(t *testing.T) {
+	const ok = `cat "$dir/usage-ok"`
+	for _, c := range []struct {
+		name, usage, pane string
+		breakIt           func(r *Runner, bin string)
+		want              string
+		started           bool // agy's session was started, so it must be killed
+	}{
+		{name: "missing binary", usage: ok, breakIt: func(r *Runner, bin string) { r.AgyBin = filepath.Join(bin, "nope") }, want: "agy not found"},
+		{name: "no claudio MCP server", usage: ok, breakIt: func(r *Runner, bin string) {
+			os.WriteFile(filepath.Join(bin, "mcp_config.json"), []byte(`{"mcpServers":{}}`), 0o644)
+		}, want: "agy mcp add claudio"},
+		{name: "signed out", usage: `echo "Error: Please sign in to view account usage."; exit 1`, want: "not signed in"},
+		{name: "quota spent", usage: `sed 's/57%/0%/' "$dir/usage-ok"`, want: "Five Hour Limit Remaining: 0%"},
+		{name: "quota error in the session", usage: ok, pane: "Individual quota reached. Please upgrade. Resets in 28h32m35s.", want: "Individual quota reached", started: true},
+		{name: "exits at start", usage: ok, pane: "error: boom\n[agy exited with status 1 - press any key to close]", want: "error: boom", started: true},
+	} {
+		t.Run(c.name, func(t *testing.T) {
+			r, st, bin, wt := explainerRunner(t, c.usage, c.pane)
+			if c.breakIt != nil {
+				c.breakIt(r, bin)
+			}
+			ctx := context.Background()
+			prompt := r.composeExplainer(ctx, 7, "Explain the reaper.")
+			l, err := r.launchTaskInfo(ctx, wt, "claudio/task-7", 7, model.TaskKindExplainer, prompt)
+			if err != nil {
+				t.Fatal(err)
+			}
+			if l.Agent != model.AgentClaude || l.Session != "claude-task-7" {
+				t.Errorf("launched %+v, want Claude", l)
+			}
+			args := readNUL(t, filepath.Join(bin, "args"))
+			if got := args[len(args)-1]; got != prompt || !strings.Contains(got, "Knows Rails.") || !strings.Contains(got, "upload_file") {
+				t.Errorf("Claude's prompt = %q", got)
+			}
+			if slices.Contains(args, "gemini-4-neon-high") {
+				t.Errorf("Claude got agy's model: %q", args)
+			}
+			if _, err := os.Stat(filepath.Join(bin, "killed")); (err == nil) != c.started {
+				t.Errorf("agy session killed = %v, want %v", err == nil, c.started)
+			}
+			av, err := st.GetAvailableModels()
+			if err != nil {
+				t.Fatal(err)
+			}
+			if w := av.ModelWarning; w == nil || w.Agent != "agy" || w.TaskID != 7 || !strings.Contains(w.Message, "ran on Claude") || !strings.Contains(w.Message, c.want) {
+				t.Errorf("model warning = %+v, want one about %q", w, c.want)
+			}
+		})
+	}
+}
+
+// `agy usage` failing for a reason that says nothing about the account must not cost agy the task.
+func TestExplainerTriesAgyWhenUsageCannotBeRead(t *testing.T) {
+	r, _, _, wt := explainerRunner(t, "echo 'network is unreachable' >&2; exit 1", "")
+	l, err := r.launchTaskInfo(context.Background(), wt, "b", 7, model.TaskKindExplainer, "p")
+	if err != nil || l.Agent != model.AgentAgy {
+		t.Fatalf("launched %+v, %v; want agy", l, err)
+	}
+}
+
+func TestHandleRunGivesOnlyExplainersTheProfile(t *testing.T) {
+	for kind, want := range map[string]bool{model.TaskKindExplainer: true, model.TaskKindTask: false} {
+		r, st, bin, _ := explainerRunner(t, "exit 1", "")
+		r.AgyBin = filepath.Join(bin, "nope") // both kinds run on Claude, so both prompts are in args
+		repo := initTestRepo(t)
+		r.AppsDir, r.Machine = filepath.Dir(repo), "pc"
+		task, err := st.CreateTask(model.CreateTaskRequest{App: filepath.Base(repo), Prompt: "Explain the reaper.", Kind: kind})
+		if err != nil {
+			t.Fatal(err)
+		}
+		if err := r.handleRun(context.Background(), task, nil, nil); err != nil {
+			t.Logf("claim: %v", err)
+		}
+		args := readNUL(t, filepath.Join(bin, "args"))
+		if got := strings.Contains(args[len(args)-1], "Knows Rails."); got != want {
+			t.Errorf("kind %s: profile in the prompt = %v, want %v", kind, got, want)
+		}
+		stored, err := r.Client.Task(context.Background(), task.ID)
+		if err != nil || strings.Contains(stored.Prompt, "Knows Rails.") {
+			t.Errorf("kind %s: stored prompt = %q, %v", kind, stored.Prompt, err)
+		}
+	}
+}
````

- [ ] **Step 2: See them fail**

```bash
go vet ./internal/runner
```

Expected: `undefined: explainerPrompt` and similar.

- [ ] **Step 3: Implement** with `/tmp/plan-patch.sh t5-impl`

<!-- patch: t5-impl -->
````diff
diff --git a/cmd/claudio-runner/main.go b/cmd/claudio-runner/main.go
index 70769a8ef70c3a84b47a2be6d915639fc652d3d2..d6481caa310a3711ddfdb5a7b6d4b8ca638421bd 100644
--- a/cmd/claudio-runner/main.go
+++ b/cmd/claudio-runner/main.go
@@ -37,5 +37,5 @@ func main() {
 	machine := flag.String("machine", host, "runner machine name")
 	agentCmd := flag.String("agent-cmd", cmp.Or(os.Getenv("CLAUDIO_AGENT_CMD"), runner.AgentCmdAgent),
-		"agent to run: agent (each task on Claude or agy by headroom, orchestrator on Claude), agy (everything on agy) or clauto (everything on Claude); env CLAUDIO_AGENT_CMD")
+		"agent to run: agent (each task on Claude or agy by headroom, orchestrator on Claude), agy (everything on agy) or clauto (everything on Claude); explainer tasks always try agy first; env CLAUDIO_AGENT_CMD")
 	clautoBin := flag.String("clauto", "clauto", "path to clauto executable")
 	clautonBin := flag.String("clauton", "clauton", "path to clauton executable")
@@ -82,5 +82,5 @@ func main() {
 				log.Fatalf("claudio-runner: agy is not ready: %v", err)
 			}
-			log.Printf("agy is not ready, so every task runs on Claude: %v", err)
+			log.Printf("agy is not ready, so every task but explainers, which check again, runs on Claude: %v", err)
 			agent = runner.AgentCmdClauto
 		}
@@ -143,4 +143,5 @@ func main() {
 		ClaudeConfigDirs: claudeDirs,
 		AgyDir:           *agyDir,
+		AgyConfigDir:     *geminiConfig,
 	}
 	// Re-exec a rebuilt binary on its own (./activate replaces it), so a deploy of the
diff --git a/internal/runner/client.go b/internal/runner/client.go
index 638b8fd4fbe64658eec2c75dd319491574e7ef0c..394e2db65bfb10a97cadac95668b82a59bed79a7 100644
--- a/internal/runner/client.go
+++ b/internal/runner/client.go
@@ -122,4 +122,13 @@ func (c *Client) ModelSettings(ctx context.Context) (model.ModelSettings, error)
 }
 
+// ExplainerSettings fetches the profile explainer tasks are tailored to.
+func (c *Client) ExplainerSettings(ctx context.Context) (model.ExplainerSettings, error) {
+	sctx, cancel := context.WithTimeout(ctx, settingsFetchTimeout)
+	defer cancel()
+	var out model.ExplainerSettings
+	err := c.doJSON(sctx, http.MethodGet, "/api/settings/explainer", nil, &out)
+	return out, err
+}
+
 // PostAvailableModels publishes the model lists the runner discovered on this machine.
 func (c *Client) PostAvailableModels(ctx context.Context, lists model.AvailableModels) error {
diff --git a/internal/runner/explainer.go b/internal/runner/explainer.go
new file mode 100644
index 0000000000000000000000000000000000000000..0e1e0a47d01ee147ac2d87689bdfdc57c69c0259
--- /dev/null
+++ b/internal/runner/explainer.go
@@ -0,0 +1,217 @@
+package runner
+
+import (
+	"cmp"
+	"context"
+	"encoding/json"
+	"fmt"
+	"log"
+	"os"
+	"os/exec"
+	"path/filepath"
+	"regexp"
+	"strings"
+	"time"
+
+	"claudio/internal/model"
+)
+
+// explainerPrompt wraps an explainer task's composed prompt with the reader's profile and the
+// steps that deliver the explanation as a web page. It is built for one launch and never stored,
+// so the profile stays out of Task.Prompt. The steps name only tools both agents have: agy
+// loads none of the user's skills, and a Claude fallback gets the same text.
+func explainerPrompt(taskID int64, prompt, profile string) string {
+	var b strings.Builder
+	if profile = strings.TrimSpace(profile); profile != "" {
+		b.WriteString("## About the person you're explaining this to\n")
+		b.WriteString(profile)
+		b.WriteString("\n\nUse this to choose the depth, the vocabulary and the comparisons. It is private: never quote or mention it in the page, the notification or the summary.\n\n")
+	}
+	b.WriteString("## What to explain\n")
+	b.WriteString(strings.TrimSpace(prompt))
+	fmt.Fprintf(&b, `
+
+## How to deliver the explanation
+Your only job is to explain. Do not change anything in the repository: there is nothing to commit, merge or deploy, whatever the other sections say. Read whatever code, documents and history you need, check your claims against them, and then:
+1. Make a directory outside the repository with `+"`mktemp -d`"+` and write the explanation there as one self-contained HTML page: inline CSS, no external assets, a viewport meta tag, a comfortable line length, clear headings, styled tables and code blocks, readable on a phone, in light and dark mode. Start with the short answer, then build it up. Use inline SVG for a diagram where one helps.
+2. Publish the page with the file_server MCP server's upload_file tool: path is the page's absolute path, name is explainer-%d-<two or three words>.html, ensure_unique_name is true. Leave public out. The tool returns the page's https URL.
+3. Send that URL to the user's phone, once, with this shell command: `+"`~/.local/bin/claudio notify --title \"<title>\" --link \"<url>\" --label \"Open\" \"<one line on what it explains>\"`"+`
+4. Call the claudio MCP server's complete_task tool with a Markdown summary: the page as a Markdown link on the first line, then the explanation's main points as a short bullet list, then a Tests line that says none were needed.
+Do these steps yourself, without the report or overexplain skill, which would send a second notification. If the upload fails, put the whole explanation in the complete_task summary, with the error, and send no link. If only the notification fails, say so in the summary with its error.
+`, taskID)
+	return b.String()
+}
+
+// composeExplainer fetches the profile and builds an explainer task's launch prompt. Without a
+// reachable server the task still runs, untailored.
+func (r *Runner) composeExplainer(ctx context.Context, taskID int64, prompt string) string {
+	var profile string
+	if r.Client != nil {
+		s, err := r.Client.ExplainerSettings(ctx)
+		if err != nil {
+			log.Printf("task #%d: fetch the explainer profile failed (explaining without it): %v", taskID, err)
+		}
+		profile = s.Profile
+	}
+	return explainerPrompt(taskID, prompt, profile)
+}
+
+const (
+	// agyUsageTimeout bounds the `agy usage` check before an explainer launch (it takes about 2 s).
+	agyUsageTimeout = 10 * time.Second
+	// defaultAgyStartWait is how long an explainer launch watches agy's pane for a failed start.
+	defaultAgyStartWait = 20 * time.Second
+	agyStartPoll        = time.Second
+)
+
+// launchExplainer starts an explainer task on agy whatever -agent-cmd says. When agy cannot run
+// it (not installed, not set up, signed out, out of quota, or failing as it starts), the task
+// runs on Claude instead and the reason is recorded as a model warning.
+func (r *Runner) launchExplainer(ctx context.Context, worktreePath, branch string, taskID int64, prompt string, overrides model.ModelSettings) (launched, error) {
+	fallback, cfg := mergeAgyConfig(r.AgyTaskModel, r.AgyTaskModels, overrides)
+	mdl, _ := agyConfigForKind(model.TaskKindExplainer, fallback, cfg)
+
+	why := r.agyUnavailable(ctx, mdl)
+	if why == "" {
+		log.Printf("task #%d: launching on agy (explainer)", taskID)
+		l, err := r.launchAgyWithSettings(ctx, worktreePath, branch, taskID, model.TaskKindExplainer, prompt, overrides)
+		if err != nil {
+			why = err.Error()
+		} else if why = r.agyStartFailure(ctx, l.Session); why == "" {
+			return l, nil
+		} else {
+			r.tmuxKillSession(ctx, l.Session)
+		}
+	}
+	if err := ctx.Err(); err != nil {
+		return launched{}, err // the runner is stopping: agy is not to blame
+	}
+	msg := fmt.Sprintf("Explainer task #%d ran on Claude because agy could not run it: %s.", taskID, strings.TrimRight(why, "."))
+	log.Print(msg)
+	r.recordModelWarning(ctx, model.ModelWarning{
+		Agent: model.AgentAgy, Model: cmp.Or(mdl, "default"), Fallback: "Claude", TaskID: taskID, Message: msg,
+	})
+	return r.launchClautonWithSettings(ctx, worktreePath, taskID, model.TaskKindExplainer, prompt, overrides)
+}
+
+// agyUnavailable says why agy cannot run a task on model mdl now, or returns "". Only a definite
+// no counts: when `agy usage` fails for another reason (network, a timeout), agy gets its chance.
+func (r *Runner) agyUnavailable(ctx context.Context, mdl string) string {
+	bin, err := exec.LookPath(r.AgyBin)
+	if err != nil {
+		return fmt.Sprintf("agy not found (%s)", r.AgyBin)
+	}
+	if r.AgyConfigDir != "" {
+		if err := EnsureAgySetup(r.AgyConfigDir); err != nil {
+			return "agy is not set up: " + err.Error()
+		}
+	}
+	uctx, cancel := context.WithTimeout(ctx, agyUsageTimeout)
+	defer cancel()
+	cmd := exec.CommandContext(uctx, bin, "usage")
+	cmd.Dir = os.TempDir()
+	cmd.WaitDelay = time.Second
+	out, err := cmd.CombinedOutput()
+	if err != nil {
+		if strings.Contains(strings.ToLower(string(out)), "sign in") {
+			return "agy is not signed in"
+		}
+		log.Printf("agy usage failed (%v), trying agy anyway: %s", err, tail(out, 200))
+		return ""
+	}
+	if mdl == "" {
+		mdl = r.agyDefaultModel()
+	}
+	return agyQuotaSpent(string(out), mdl)
+}
+
+// agyDefaultModel is the model agy starts with when it gets no --model, by its display name
+// ("Claude Sonnet 5.5 (Medium)"), or "" when unknown.
+func (r *Runner) agyDefaultModel() string {
+	var s struct {
+		Model string `json:"model"`
+	}
+	if data, err := os.ReadFile(filepath.Join(r.AgyDir, "settings.json")); err == nil {
+		_ = json.Unmarshal(data, &s)
+	}
+	return s.Model
+}
+
+// agyQuotaSpent reads `agy usage`, one tab-separated line per limit ("Gemini Models", "Five Hour
+// Limit Remaining", "57%", reset time), and says which limit of mdl's group is at 0%, or "".
+// When mdl's group is unknown, every group must have a spent limit.
+func agyQuotaSpent(usage, mdl string) string {
+	group := ""
+	switch m := strings.ToLower(mdl); {
+	case strings.HasPrefix(m, "gemini"):
+		group = "gemini"
+	case strings.HasPrefix(m, "claude"), strings.HasPrefix(m, "gpt"):
+		group = "claude"
+	}
+	groups, spent := map[string]bool{}, map[string]bool{}
+	first := ""
+	for _, line := range strings.Split(usage, "\n") {
+		f := strings.Split(line, "\t")
+		if len(f) < 3 || !strings.Contains(strings.ToLower(f[0]), group) {
+			continue
+		}
+		groups[f[0]] = true
+		if strings.TrimSpace(f[2]) == "0%" {
+			spent[f[0]] = true
+			first = cmp.Or(first, fmt.Sprintf("agy is out of quota (%s, %s: 0%%)", f[0], f[1]))
+		}
+	}
+	if len(groups) == 0 || len(spent) < len(groups) {
+		return ""
+	}
+	return first
+}
+
+// agyStartFailure watches a session just started for up to AgyStartWait and says why agy failed
+// in it, or returns "" when nothing went wrong in that time.
+func (r *Runner) agyStartFailure(ctx context.Context, session string) string {
+	wait := r.AgyStartWait
+	if wait == 0 {
+		wait = defaultAgyStartWait
+	}
+	deadline := time.Now().Add(wait)
+	for {
+		if why := agyPaneFailure(r.capturePane(ctx, session)); why != "" {
+			return why
+		}
+		if !time.Now().Add(agyStartPoll).Before(deadline) {
+			return ""
+		}
+		select {
+		case <-ctx.Done():
+			return ""
+		case <-time.After(agyStartPoll):
+		}
+	}
+}
+
+var (
+	agyExited = regexp.MustCompile(`\[agy exited with status \d+`)
+	// agyQuotaError matches agy's 429 messages: "5-hour third-party usage limit reached. Switch
+	// to Gemini models or wait for your limit to reset. Resets in 4h50m10s." and "Individual
+	// quota reached. Please upgrade your subscription … Resets in 28h32m35s."
+	agyQuotaError = regexp.MustCompile(`(?:[\w-]+ ){0,3}(?:usage limit|quota) reached\. .{0,160}?Resets in \d\w*`)
+)
+
+// agyPaneFailure says why the agy session showing pane cannot go on, or returns "": it waits at
+// the sign-in menu, it exited, or its quota ran out. The text is matched with its line breaks
+// removed, because agy wraps long lines itself.
+func agyPaneFailure(pane string) string {
+	text := strings.Join(strings.Fields(pane), " ")
+	switch {
+	case strings.Contains(text, "You are currently not signed in") && strings.Contains(text, "Select login method"):
+		return "agy is not signed in"
+	case agyExited.MatchString(text):
+		at := agyExited.FindStringIndex(text)
+		return "agy exited as it started: " + tailString(strings.TrimSpace(text[:at[0]]), 300)
+	}
+	if m := agyQuotaError.FindString(text); m != "" {
+		return "agy is out of quota: " + m
+	}
+	return ""
+}
diff --git a/internal/runner/reaper.go b/internal/runner/reaper.go
index c53301afb51360afc0128b41623468ad8d72a7d4..2aec33114b23736c55ba5ee1ec3a39d993ddc290 100644
--- a/internal/runner/reaper.go
+++ b/internal/runner/reaper.go
@@ -98,4 +98,8 @@ func (r *Runner) stuckReason(ctx context.Context, t model.Task) (string, error)
 				Message: fmt.Sprintf("Task #%d stopped because %s rejected its model: %s. Pick another model in Settings.", t.ID, agent, line),
 			})
+		} else if strings.HasPrefix(t.TmuxSession, "agy-") {
+			if why := agyPaneFailure(r.capturePane(ctx, t.TmuxSession)); why != "" {
+				reason += ": " + why
+			}
 		}
 		return reason, nil
diff --git a/internal/runner/runner.go b/internal/runner/runner.go
index beea48a6234b10ccd09e8e737f10d9274204c99b..55ba0c5ae12116135f20b0cf8eedf677667b0be4 100644
--- a/internal/runner/runner.go
+++ b/internal/runner/runner.go
@@ -104,4 +104,10 @@ type Runner struct {
 	// sweep; empty skips agy statistics.
 	AgyDir string
+	// AgyConfigDir is agy's global config dir (~/.gemini/config), checked by EnsureAgySetup before
+	// each explainer launch; empty skips the check.
+	AgyConfigDir string
+	// AgyStartWait is how long an explainer launch watches agy's pane for a failed start before
+	// the task is claimed (0 = 20 s, negative = look once).
+	AgyStartWait time.Duration
 	// StatsInterval is how often statsLoop sweeps for tasks without statistics; <= 0 means 10
 	// minutes. The loop runs only when AgyDir or ClaudeConfigDirs is set.
@@ -330,4 +336,7 @@ func (r *Runner) handleRun(ctx context.Context, task model.Task, upTasks []model
 	}
 	prompt := ComposeTaskPrompt(task, upTasks, upQs)
+	if task.Kind == model.TaskKindExplainer {
+		prompt = r.composeExplainer(ctx, task.ID, prompt)
+	}
 	l, err := r.launchTaskInfo(ctx, wtPath, branch, task.ID, modelKind(task), prompt)
 	if err != nil {
@@ -514,5 +523,6 @@ func (r *Runner) launchTask(ctx context.Context, worktreePath, branch string, ta
 
 // launchTaskInfo is launchTask plus the agent, model and effort the task was launched with.
-// taskKind only picks the model and effort; handleRun passes modelKind(task).
+// taskKind picks the model and effort, and sends an explainer to agy past the picker; handleRun
+// passes modelKind(task).
 func (r *Runner) launchTaskInfo(ctx context.Context, worktreePath, branch string, taskID int64, taskKind, prompt string) (launched, error) {
 	var overrides model.ModelSettings
@@ -525,4 +535,7 @@ func (r *Runner) launchTaskInfo(ctx context.Context, worktreePath, branch string
 		}
 	}
+	if taskKind == model.TaskKindExplainer {
+		return r.launchExplainer(ctx, worktreePath, branch, taskID, prompt, overrides)
+	}
 	agent := r.pickAgent(ctx)
 	log.Printf("task #%d: launching on %s", taskID, agent)
````

- [ ] **Step 4: See them pass**

```bash
go vet ./internal/runner ./cmd/claudio-runner && go test ./internal/runner ./cmd/claudio-runner
```

Expected: `ok` twice.

- [ ] **Step 5: Commit**

```bash
git add internal/runner cmd/claudio-runner
git commit -m "Run explainer tasks on agy, with Claude as the fallback"
```

### Task 6: README and compatibility notes, then the full check

**Files:** Modify `README.md`, `docs/agy-orchestrator-compat.md`.

- [ ] **Step 1: Apply** with `/tmp/plan-patch.sh t6-impl`

<!-- patch: t6-impl -->
````diff
diff --git a/README.md b/README.md
index 507edeeabc5eca1573d76716d1190f5db4dc9cbf..12706b5b4c45d8048a6ad11205fcb5e7bb63de60 100644
--- a/README.md
+++ b/README.md
@@ -150,5 +150,8 @@ any Mac (`--download` installs the published release instead). See the
   upstream tasks' summaries and answers added to the prompt.
 - **Claude Code or agy** for each task: `-agent-cmd agent` picks the one with the most
-  headroom, or you pin everything to one of them.
+  headroom, or you pin everything to one of them. **Explainer tasks** (kind `explainer`) always
+  try agy first and run on Claude, with a warning in Settings, when agy cannot run them. They
+  publish the explanation as a web page, tailored to the profile in
+  `PUT /api/settings/explainer`, and send its link to the phone.
 - **Per-kind models and effort**: plan tasks on Opus and execute tasks on Sonnet by default
   (Claude Code aliases; `sonnet` is Sonnet 5.6 from Claude Code 2.1.357). A plain task also
@@ -442,9 +445,9 @@ the tools with their arguments, example prompts and troubleshooting are in
 | `APNS_KEY_PATH`, `APNS_KEY_ID`, `APNS_TEAM_ID`, `APNS_TOPIC` | server | Push notifications (off without the first three; set the topic to your bundle id) |
 | `CLAUDIO_SLOTS` | runner | Per-runner cap on running tasks (0 leaves it to the server) |
-| `CLAUDIO_AGENT_CMD` | runner | `agent`, `agy` or `clauto` |
+| `CLAUDIO_AGENT_CMD` | runner | `agent`, `agy` or `clauto`; explainer tasks try agy with any of them |
 | `CLAUDIO_PLAN_MODEL`, `CLAUDIO_EXECUTE_MODEL` | runner | Claude model per task kind (defaults `opus`, `sonnet`); the execute one also covers plain tasks that carry out a plan |
 | `CLAUDIO_PLAN_EFFORT`, `CLAUDIO_EXECUTE_EFFORT` | runner | Claude effort per task kind |
-| `CLAUDIO_AGY_TASK_MODEL`, `CLAUDIO_AGY_PLAN_MODEL`, `CLAUDIO_AGY_EXECUTE_MODEL` | runner | agy models |
-| `CLAUDIO_AGY_PLAN_EFFORT`, `CLAUDIO_AGY_EXECUTE_EFFORT` | runner | agy effort per task kind |
+| `CLAUDIO_AGY_TASK_MODEL`, `CLAUDIO_AGY_PLAN_MODEL`, `CLAUDIO_AGY_EXECUTE_MODEL`, `CLAUDIO_AGY_EXPLAINER_MODEL` | runner | agy models (`-agy-task-model`, `-agy-plan-model`, `-agy-execute-model`, `-agy-explainer-model`); an empty one falls back to the task model |
+| `CLAUDIO_AGY_PLAN_EFFORT`, `CLAUDIO_AGY_EXECUTE_EFFORT`, `CLAUDIO_AGY_EXPLAINER_EFFORT` | runner | agy effort per task kind (`-agy-plan-effort`, `-agy-execute-effort`, `-agy-explainer-effort`) |
 | `CLAUDIO_MACHINE` | proxy, `claudio` CLI | Machine name shown on Inbox cards and notifications (default: hostname) |
 | `CLAUDIO_TASK_ID` | proxy, `claudio` CLI | Set by the runner in each task session |
diff --git a/docs/agy-orchestrator-compat.md b/docs/agy-orchestrator-compat.md
index a2c4f02e76bf031b6d86cdecd371bf203363b8d4..1db97d0a380d64eace3764170e0eab7ad7e06b1a 100644
--- a/docs/agy-orchestrator-compat.md
+++ b/docs/agy-orchestrator-compat.md
@@ -80,4 +80,5 @@ marked *untested*.
 | 18 | Shared CLI server | n/a | agy can attach to a shared `agy server`. It was `inactive` in every test, so MCP children were started by the CLI process and inherited its env. If a shared server is running, MCP servers may start with the *server's* env, without `CLAUDIO_TASK_ID`. *Untested with a running server.* | partial | Pass `--no-server` on every Claudio launch so each run uses its own embedded server. |
 | 19 | Instructions and skills given to task agents | Claude loads `~/.claude/CLAUDE.md` rules (auto-commit, Claudio inbox…) and skills (`finishing-a-development-branch`, which calls `complete_task` inside Claudio) | agy reads `GEMINI.md` / `AGENTS.md` / `.agents/rules/`, `~/.gemini/config` plugins and `~/.agents/skills`. This machine has no `~/.gemini/GEMINI.md` and `~/.agents/skills` is empty, so an agy task agent sees **none** of the user's rules or skills. | partial | Make the task prompt self-contained for agy: commit the work, leave a clean tree, then call `complete_task` (or `claudio done`). Or add a `~/.gemini/GEMINI.md` that imports the shared rules. |
+| 20 | `file_server` and shell commands from a plain task launch | `file_server` MCP server, Bash | Verified on 1.6.4 (task #963) with the runner's own launch (tmux, `--no-server --dangerously-skip-permissions --settings … -i`): the task wrote an HTML page, `upload_file` returned its URL, and `~/.local/bin/claudio notify --link` exited 0. Also seen on 1.6.4: signed out, the TUI waits at "Select login method" while `agy usage` exits 1; an unknown `--model` with `-i` is ignored without an error, unlike with `-p`. | yes | Explainer tasks rely on it (`internal/runner/explainer.go`). |
 
 ## The orchestrator agent file the runner must install
````

- [ ] **Step 2: Run everything**

```bash
gofmt -l internal/runner internal/store internal/model cmd/claudio-runner
go vet ./cmd/... ./internal/...
go test ./internal/api & go test $(go list ./cmd/... ./internal/... | grep -v /internal/api$) & wait
```

Expected: no `gofmt` or `vet` output, and no `FAIL`.

- [ ] **Step 3: Commit**

```bash
git add README.md docs/agy-orchestrator-compat.md
git commit -m "Document explainer tasks, their flags and what agy was seen to do"
git status --short
```

Expected: a clean tree.

---

## After the deploy (for the project's deploy task)

Copy this section's two items into the `complete_task` summary, so the deploy task sees them. Neither can run before the new server and runner are live.

1. **Store the approved profile.** It starts empty. This reads section 1 of the spec and writes it only when no profile is set:

```bash
URL=${CLAUDIO_URL:-http://192.168.1.3:4610}/api/settings/explainer
[ "$(curl -fsS "$URL" | jq -r .profile)" = "" ] &&
  sed -n '/^> Guillermo/,/^Left out/p' docs/superpowers/specs/2026-12-25-explainer-task-design.md |
  grep '^>' | sed 's/^> \{0,1\}//' | jq -Rs '{profile: .}' |
  curl -fsS -X PUT -H 'Content-Type: application/json' --data-binary @- "$URL" | jq -r .profile | wc -w
```

Expected: `405`.

2. **Run one real explainer** (say, "Explain how the deploy task decides what to run") and check that its session is named `agy-task-…`, the page link reaches the phone, the summary starts with the link, and `GET /api/tasks/{id}` shows a `prompt` without the profile.
