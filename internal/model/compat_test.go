package model

import (
	"encoding/json"
	"testing"
)

// The old claudio-runner reads task.project and the proxies in open sessions read
// job.project, so every type that names an app writes both keys and accepts either.
func TestAppJSONKeepsLegacyProjectField(t *testing.T) {
	cases := []struct {
		name string
		in   any
		app  func([]byte) (string, string, error) // decodes, returns App and LegacyProject
	}{
		{"Question", Question{App: "claudio"}, func(b []byte) (string, string, error) {
			var v Question
			err := json.Unmarshal(b, &v)
			return v.App, v.LegacyProject, err
		}},
		{"Task", Task{App: "claudio"}, func(b []byte) (string, string, error) {
			var v Task
			err := json.Unmarshal(b, &v)
			return v.App, v.LegacyProject, err
		}},
		{"AppGraph", AppGraph{App: "claudio"}, func(b []byte) (string, string, error) {
			var v AppGraph
			err := json.Unmarshal(b, &v)
			return v.App, v.LegacyProject, err
		}},
		{"CreateTaskRequest", CreateTaskRequest{App: "claudio"}, func(b []byte) (string, string, error) {
			var v CreateTaskRequest
			err := json.Unmarshal(b, &v)
			return v.App, v.LegacyProject, err
		}},
		{"OrchestrateJob", OrchestrateJob{App: "claudio"}, func(b []byte) (string, string, error) {
			var v OrchestrateJob
			err := json.Unmarshal(b, &v)
			return v.App, v.LegacyProject, err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := json.Marshal(tc.in)
			if err != nil {
				t.Fatal(err)
			}
			var raw map[string]any
			if err := json.Unmarshal(b, &raw); err != nil {
				t.Fatal(err)
			}
			if raw["app"] != "claudio" || raw["project"] != "claudio" {
				t.Fatalf("want app and project both claudio, got %s", b)
			}
			for body, want := range map[string]string{
				`{"app":"claudio"}`:                   "claudio",
				`{"project":"claudio"}`:               "claudio",
				`{"app":"claudio","project":"other"}`: "claudio",
			} {
				app, legacy, err := tc.app([]byte(body))
				if err != nil || app != want || legacy != "" {
					t.Fatalf("%s: app=%q legacy=%q err=%v", body, app, legacy, err)
				}
			}
		})
	}
}

// RunnerWork is what the old runner polls: the names must survive nesting behind pointers.
func TestRunnerWorkCarriesLegacyProject(t *testing.T) {
	b, err := json.Marshal(RunnerWork{
		Kind:           "run",
		Task:           &Task{ID: 1, App: "claudio"},
		OrchestrateJob: &OrchestrateJob{ID: 2, App: "claudio"},
		UpstreamTasks:  []Task{{ID: 3, App: "claudio"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	type legacy struct {
		Project string `json:"project"`
	}
	var old struct {
		Task           legacy   `json:"task"`
		OrchestrateJob legacy   `json:"orchestrate_job"`
		UpstreamTasks  []legacy `json:"upstream_tasks"`
	}
	if err := json.Unmarshal(b, &old); err != nil {
		t.Fatal(err)
	}
	if old.Task.Project != "claudio" || old.OrchestrateJob.Project != "claudio" || old.UpstreamTasks[0].Project != "claudio" {
		t.Fatalf("legacy project missing in %s", b)
	}
}
