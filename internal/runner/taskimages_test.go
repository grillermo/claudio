package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"claudio/internal/model"
	"claudio/internal/store"
)

// storePNG puts a PNG of the given width in the server's store.
func storePNG(t *testing.T, st *store.Store, width int) (string, []byte) {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, width, 2))); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b.Bytes())
	hash := hex.EncodeToString(sum[:])
	if err := st.PutImage(hash, b.Bytes()); err != nil {
		t.Fatal(err)
	}
	return hash, b.Bytes()
}

var imagePathRe = regexp.MustCompile(`(?m)^\d+\. (/\S+) \(\d+x\d+\)$`)

// imagePaths are the local files a prompt names.
func imagePaths(prompt string) []string {
	var out []string
	for _, m := range imagePathRe.FindAllStringSubmatch(prompt, -1) {
		out = append(out, m[1])
	}
	return out
}

// Every kind of launch: Claude, agy, and an explainer on agy and on its Claude fallback.
func TestLaunchedAgentsGetTheTasksImages(t *testing.T) {
	for name, c := range map[string]struct {
		kind, agentCmd string
		noAgy          bool
	}{
		"claude":             {model.TaskKindTask, AgentCmdClauto, false},
		"agy":                {model.TaskKindTask, AgentCmdAgy, false},
		"explainer":          {model.TaskKindExplainer, AgentCmdClauto, false},
		"explainer fallback": {model.TaskKindExplainer, AgentCmdClauto, true},
	} {
		t.Run(name, func(t *testing.T) {
			r, st, bin, _ := explainerRunner(t, "exit 0", "")
			r.AgentCmd, r.Machine = c.agentCmd, "pc"
			if c.noAgy {
				r.AgyBin = filepath.Join(bin, "nope")
			}
			// Whatever the agent gets as its prompt, from either launcher.
			got := filepath.Join(bin, "prompt")
			record := "for a; do :; done\nprintf '%s' \"$a\" > '" + got + "'\n"
			r.ClautonBin = writeScript(t, filepath.Join(bin, "clauton-images"), record+"echo claude-images\n")
			tmux := r.TmuxBin
			r.TmuxBin = writeScript(t, filepath.Join(bin, "tmux-images"),
				"if [ \"$1\" = new-session ]; then\n"+record+"fi\nexec '"+tmux+"' \"$@\"\n")
			repo := initTestRepo(t)
			r.AppsDir = filepath.Dir(repo)
			_, first := storePNG(t, st, 5)
			h1, _ := storePNG(t, st, 5)
			h2, second := storePNG(t, st, 3)
			task, err := st.CreateTask(model.CreateTaskRequest{App: filepath.Base(repo), Prompt: "Make it look like this.", Kind: c.kind, Images: []string{h1, h2}})
			if err != nil {
				t.Fatal(err)
			}
			if err := r.handleRun(context.Background(), task, nil, nil); err != nil {
				t.Logf("claim: %v", err)
			}
			if onAgy := fileExists(filepath.Join(bin, "new-session")); onAgy != (name == "agy" || name == "explainer") {
				t.Fatalf("launched on agy = %v", onAgy)
			}
			raw, err := os.ReadFile(got)
			if err != nil {
				t.Fatal(err)
			}
			prompt := string(raw)
			if !strings.Contains(prompt, "## Attached images\n") || !strings.Contains(prompt, "read every one before you start") {
				t.Fatalf("no images section:\n%s", prompt)
			}
			paths := imagePaths(prompt)
			if len(paths) != 2 {
				t.Fatalf("paths %v in:\n%s", paths, prompt)
			}
			for i, want := range [][]byte{first, second} {
				if data, err := os.ReadFile(paths[i]); err != nil || !bytes.Equal(data, want) {
					t.Errorf("%s: %v, %d bytes", paths[i], err, len(data))
				}
			}
			wt := filepath.Join(repo, ".worktrees", "task-1")
			if out, err := gitCmd(context.Background(), wt, "status", "--porcelain"); err != nil || strings.TrimSpace(out) != "" {
				t.Errorf("the worktree is not clean: %q %v", out, err)
			}
			// They go with the worktree.
			if out, err := gitCmd(context.Background(), repo, "worktree", "remove", wt); err != nil {
				t.Fatalf("%v %s", err, out)
			}
			if fileExists(paths[0]) {
				t.Error("the images outlive the worktree")
			}
		})
	}
}

func TestAMissingImageIsNamedAndDoesNotFailTheTask(t *testing.T) {
	st, ts := newTestAPI(t)
	repo := initTestRepo(t)
	good, _ := storePNG(t, st, 5)
	gone, _ := storePNG(t, st, 3)
	bad, _ := storePNG(t, st, 4)
	task, err := st.CreateTask(model.CreateTaskRequest{App: "demo", Prompt: "p", Images: []string{gone, good, bad}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(st.ImageDir, gone)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(st.ImageDir, bad), []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &Runner{Client: NewClient(ts.URL, ts.Client())}
	prompt := ComposeTaskPrompt(task, r.attachTaskImages(context.Background(), repo, task), nil, nil)
	for _, hash := range []string{gone, bad} {
		if !strings.Contains(prompt, "could not be downloaded. Try to fetch it yourself from "+ts.URL+"/api/review-images/"+hash) {
			t.Errorf("image %s is not named:\n%s", hash, prompt)
		}
	}
	if paths := imagePaths(prompt); len(paths) != 1 || filepath.Base(paths[0]) != "image-2.png" {
		t.Errorf("paths = %v", paths)
	}
	// No git dir at all: still a prompt, with every URL.
	if got := imageLines(r.attachTaskImages(context.Background(), t.TempDir(), task)); strings.Count(got, ts.URL+"/api/review-images/") != 3 {
		t.Errorf("without a git dir:\n%s", got)
	}
	if got := ComposeTaskPrompt(model.Task{ID: 1, Prompt: "p"}, nil, nil, nil); strings.Contains(got, "Attached images") {
		t.Errorf("a task without images has a section:\n%s", got)
	}
}

func TestTheOrchestratorSeesTheImagesOfTheDraftItPlaces(t *testing.T) {
	st, ts := newTestAPI(t)
	hash, data := storePNG(t, st, 5)
	other, _ := storePNG(t, st, 3)
	for _, img := range []string{hash, other} { // the second draft waits for a later pass
		if _, err := st.CreateTask(model.CreateTaskRequest{App: "demo", Prompt: "p", Images: []string{img}}); err != nil {
			t.Fatal(err)
		}
	}
	client := NewClient(ts.URL, ts.Client())
	graph, err := client.AppGraph(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	for name, repo := range map[string]string{"app": initTestRepo(t), "no repo yet": t.TempDir()} {
		t.Run(name, func(t *testing.T) {
			bin := t.TempDir()
			// Like the agent, it can read the file only while the pass runs.
			fake := writeScript(t, filepath.Join(bin, "clauto"), "cat > '"+bin+"/stdin'\n"+
				"cp \"$(sed -n 's/^1\\. \\(\\/.*\\) (5x2)$/\\1/p' '"+bin+"/stdin')\" '"+bin+"/seen'\n"+
				`echo '{"structured_output":{"summary":"ok",`+nothing+`}}'`+"\n")
			o := &Orchestrator{ClautoBin: fake, SaveImages: client.saveImages}
			if _, err := o.Run(context.Background(), repo, graph, model.OrchestrateJob{ID: 9, App: "demo"}); err != nil {
				t.Fatal(err)
			}
			raw, _ := os.ReadFile(filepath.Join(bin, "stdin"))
			prompt := string(raw)
			if !strings.Contains(prompt, "## Images of Draft Task 1\n") {
				t.Fatalf("no section in:\n%s", tailString(prompt, 1500))
			}
			if seen, err := os.ReadFile(filepath.Join(bin, "seen")); err != nil || !bytes.Equal(seen, data) {
				t.Fatalf("the agent could not read the image: %v", err)
			}
			paths := imagePaths(prompt)
			if len(paths) != 1 || !strings.HasPrefix(paths[0], repo) {
				t.Fatalf("paths %v, want one inside %s", paths, repo)
			}
			if fileExists(filepath.Dir(filepath.Dir(paths[0]))) {
				t.Error("the images were not deleted after the pass")
			}
		})
	}
}

func TestPlacedDraftFollowsTheJob(t *testing.T) {
	draft := model.Task{ID: 4, Status: model.TaskStatusDraft, OrchestratorNeeded: true}
	graph := model.AppGraph{Nodes: []model.GraphNode{{Kind: "task", ID: 4, Task: &draft}}}
	for name, c := range map[string]struct {
		job     model.OrchestrateJob
		decides *followUp
		want    int64
	}{
		"place":            {want: 4},
		"with a document":  {job: model.OrchestrateJob{DocumentPath: "docs/a.md"}, want: 4},
		"follow-up":        {decides: &followUp{info: model.Task{ID: 7}}, want: 7},
		"project feedback": {job: model.OrchestrateJob{ProjectID: 2}, decides: &followUp{projectFeedback: true}},
		"info task gone":   {job: model.OrchestrateJob{InfoTaskID: 8}},
	} {
		var got int64
		if d := placedDraft(graph, c.job, c.decides); d != nil {
			got = d.ID
		}
		if got != c.want {
			t.Errorf("%s: draft %d, want %d", name, got, c.want)
		}
	}
}
