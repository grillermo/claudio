package runner

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"claudio/internal/model"
)

func TestModelKind(t *testing.T) {
	const plan = "docs/superpowers/plans/2026-12-24-concurrent-edits-1.md"
	task, execute := model.TaskKindTask, model.TaskKindExecute
	cases := []struct {
		name, kind, planPath, prompt, want string
	}{
		{"plan_path", task, plan, "do the thing", execute},
		{"empty kind with plan_path", "", plan, "do the thing", execute},
		{"blank plan_path", task, "  ", "do the thing", task},

		{"implement in backticks", task, "", "Implement `" + plan + "` (task revisions) task by task with subagent-driven-development.", execute},
		{"execute, bare path", task, "", "Execute " + plan + " in the claudio repo using the subagent-driven-development skill.", execute},
		{"use subagent-driven-development", task, "", "Use subagent-driven-development to execute " + plan + " task by task, run `go test ./...`.", execute},
		{"use the skill", task, "", "Use the superpowers:subagent-driven-development skill to implement the plan at `" + plan + "`.", execute},
		{"the approved plan in", task, "", "implement the approved plan in " + plan, execute},
		{"numbered plan", task, "", "Execute plan 5: " + plan, execute},
		{"some of its tasks", task, "", "Execute tasks 1-3 and 5 of " + plan, execute},
		{"under a heading", task, "", "\n## Goal\n\nImplement `" + plan + "`.", execute},
		{"absolute path", task, "", "Implement ~/c/claudio/" + plan, execute},

		{"ordinary work", task, "", "Implement dark mode", task},
		{"empty prompt", task, "", "", task},
		{"mention later on", task, "", "Fix the merge of task #5. It was told to: Implement `" + plan + "`", task},
		{"mention in the first sentence", task, "", "Implement the review comments on `" + plan + "`", task},
		{"second line implements", task, "", "The user asked a question.\nImplement `" + plan + "`", task},
		{"a feature about the folder", task, "", "Implement a list of the files in docs/superpowers/plans/", task},
		{"a spec", task, "", "Implement docs/superpowers/specs/2026-12-24-x-design.md", task},
		{"writes a plan", task, "", "Write implementation plan 2 and save it to " + plan, task},
		{"writes a plan with a skill", task, "", "Use the writing-plans skill on section 2, save the plan to " + plan + ", do not execute it", task},
		{"writes plans under a heading", task, "", "## Goal\nWrite implementation plans in `" + plan + "`", task},
		{"revises a plan", task, "", "Revise `" + plan + "` from the review feedback", task},

		{"execute stays execute", execute, plan, "x", execute},
		{"plan keeps its kind", model.TaskKindPlan, plan, "Implement `" + plan + "`", model.TaskKindPlan},
		{"deploy keeps its kind", model.TaskKindDeploy, plan, "Implement `" + plan + "`", model.TaskKindDeploy},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := modelKind(model.Task{Kind: c.kind, PlanPath: c.planPath, Prompt: c.prompt})
			if got != c.want {
				t.Errorf("modelKind(%q, %q, %q) = %q, want %q", c.kind, c.planPath, c.prompt, got, c.want)
			}
		})
	}
}

// A kind task that carries out a plan launches, and is claimed, with the execution model.
func TestHandleRunUsesTheExecuteModelForPlanWork(t *testing.T) {
	const plan = "docs/superpowers/plans/2026-12-24-x-1.md"
	tasks := []struct {
		name    string
		task    model.Task
		execute bool
	}{
		{"plan_path", model.Task{PlanPath: plan, Prompt: "Do it"}, true},
		{"prompt opening", model.Task{Prompt: "Implement `" + plan + "` task by task"}, true},
		{"mere mention", model.Task{Prompt: "Look at `" + plan + "`"}, false},
	}
	agents := []struct {
		agent, claimed string
		argsFile       string
		execute, plain []string // the model flags
	}{
		{AgentCmdClauto, model.AgentClaude, "args", []string{"--model", "sonnet", "--effort", "medium"}, nil},
		{AgentCmdAgy, model.AgentAgy, "new-session", []string{"--model", "agy-exec", "--effort", "low"}, []string{"--model", "agy-task"}},
	}
	for _, a := range agents {
		for _, c := range tasks {
			t.Run(a.agent+"/"+c.name, func(t *testing.T) {
				bin, repo := t.TempDir(), initTestRepo(t)
				srv := newStubServer(t, nil, nil)
				r := &Runner{
					Client:   NewClient(srv.URL, srv.Client()),
					Machine:  "pc",
					AppsDir:  filepath.Dir(repo),
					AgentCmd: a.agent,
					ClautonBin: writeScript(t, filepath.Join(bin, "clauton"), `printf '%s\0' "$@" > "$(dirname "$0")/args"
echo claude-task-5
`),
					AgyBin:        writeScript(t, filepath.Join(bin, "agy"), "exit 0\n"),
					TmuxBin:       fakeAgyTmux(t, bin, "none"),
					TaskModels:    TaskModels{Plan: "opus", PlanEffort: "high", Execute: "sonnet", ExecuteEffort: "medium"},
					AgyTaskModel:  "agy-task",
					AgyTaskModels: AgyTaskModels{PlanModel: "agy-plan", ExecuteModel: "agy-exec", ExecuteEffort: "low"},
				}
				r.init()
				task := c.task
				task.ID, task.App, task.Kind = 5, filepath.Base(repo), model.TaskKindTask
				if err := r.handleRun(context.Background(), task, nil, nil); err != nil {
					t.Fatal(err)
				}

				want := a.plain
				if c.execute {
					want = a.execute
				}
				if _, err := os.Stat(filepath.Join(bin, a.argsFile)); err != nil {
					t.Fatalf("%s was not launched: %v", a.agent, err)
				}
				var got []string
				args := readNUL(t, filepath.Join(bin, a.argsFile))
				for i, arg := range args[:len(args)-1] {
					if arg == "--model" || arg == "--effort" {
						got = append(got, arg, args[i+1])
					}
				}
				if !slices.Equal(got, want) {
					t.Errorf("model flags = %q, want %q (args %q)", got, want, args)
				}

				var wantModel, wantEffort string
				if len(want) > 0 {
					wantModel = want[1]
				}
				if len(want) > 2 {
					wantEffort = want[3]
				}
				reqs := srv.requests()
				claim := reqs[len(reqs)-1]
				if claim.Path != "/api/tasks/5/transitions/claim" || claim.Body.Agent != a.claimed ||
					claim.Body.Model != wantModel || claim.Body.Effort != wantEffort {
					t.Errorf("claim = %+v, want agent %q, model %q, effort %q", claim, a.claimed, wantModel, wantEffort)
				}
			})
		}
	}
}
