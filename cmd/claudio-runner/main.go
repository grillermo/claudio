// claudio-runner polls claudio-server for orchestrator, task-launch, and auto-merge jobs.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"

	"claudio/internal/runner"
)

func main() {
	defaultURL := os.Getenv("CLAUDIO_URL")
	if defaultURL == "" {
		defaultURL = "http://192.168.1.1:4610"
	}
	defaultSlots := 3
	if s := os.Getenv("CLAUDIO_SLOTS"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 {
			defaultSlots = n
		}
	}
	defaultProjects := os.Getenv("CLAUDIO_PROJECTS_DIR")
	if defaultProjects == "" {
		home, _ := os.UserHomeDir()
		defaultProjects = filepath.Join(home, "c")
	}
	host, _ := os.Hostname()

	serverURL := flag.String("url", defaultURL, "claudio-server base URL")
	slots := flag.Int("slots", defaultSlots, "maximum concurrent running tasks")
	projectsDir := flag.String("projects-dir", defaultProjects, "directory containing <project> repos")
	machine := flag.String("machine", host, "runner machine name")
	clautoBin := flag.String("clauto", "clauto", "path to clauto executable")
	clautonBin := flag.String("clauton", "clauton", "path to clauton executable")
	modelName := flag.String("orchestrator-model", "sonnet", "model passed to clauto -p")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	r := &runner.Runner{
		Client:       runner.NewClient(*serverURL, nil),
		Orchestrator: &runner.Orchestrator{ClautoBin: *clautoBin, Model: *modelName},
		ProjectsDir:  *projectsDir,
		Machine:      *machine,
		Slots:        *slots,
		ClautonBin:   *clautonBin,
	}
	log.Printf("claudio-runner starting: machine=%s slots=%d projects=%s server=%s", *machine, *slots, *projectsDir, *serverURL)
	if err := r.Run(ctx); err != nil && ctx.Err() == nil {
		log.Fatalf("claudio-runner exited: %v", err)
	}
}
