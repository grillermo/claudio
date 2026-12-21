// claudio-runner polls claudio-server for orchestrator, task-launch, and auto-merge jobs.
package main

import (
	"cmp"
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"claudio/internal/runner"
)

func main() {
	defaultURL := os.Getenv("CLAUDIO_URL")
	if defaultURL == "" {
		defaultURL = "http://192.168.1.1:4610"
	}
	defaultSlots := 0 // the server caps running agents (CLAUDIO_MAX_AGENTS)
	if s := os.Getenv("CLAUDIO_SLOTS"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 {
			defaultSlots = n
		}
	}
	home, _ := os.UserHomeDir()
	host, _ := os.Hostname()

	serverURL := flag.String("url", defaultURL, "claudio-server base URL")
	slots := flag.Int("slots", defaultSlots, "soft cap on this runner's running tasks (0 = only the server's CLAUDIO_MAX_AGENTS)")
	appsDir := appsDirFlag(flag.CommandLine, os.Getenv, home)
	machine := flag.String("machine", host, "runner machine name")
	clautoBin := flag.String("clauto", "clauto", "path to clauto executable")
	clautonBin := flag.String("clauton", "clauton", "path to clauton executable")
	modelName := flag.String("orchestrator-model", "sonnet", "model passed to clauto -p")
	checkTimeout := flag.Duration("check-timeout", 10*time.Minute, "limit for an app's .claudio/check before a merge")
	reapInterval := flag.Duration("reap-interval", 5*time.Minute, "how often to look for stuck task sessions (0 = never)")
	idleTimeout := flag.Duration("idle-timeout", 45*time.Minute, "flag a task needs_review after its tmux session is idle this long (0 = only when it is gone)")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	r := &runner.Runner{
		Client:       runner.NewClient(*serverURL, nil),
		Orchestrator: &runner.Orchestrator{ClautoBin: *clautoBin, Model: *modelName},
		AppsDir:      *appsDir,
		Machine:      *machine,
		Slots:        *slots,
		ClautonBin:   *clautonBin,
		CheckTimeout: *checkTimeout,
		ReapInterval: *reapInterval,
		IdleTimeout:  *idleTimeout,
	}
	log.Printf("claudio-runner starting: machine=%s slots=%d apps=%s server=%s check-timeout=%s reap-interval=%s idle-timeout=%s",
		*machine, *slots, *appsDir, *serverURL, *checkTimeout, *reapInterval, *idleTimeout)
	if err := r.Run(ctx); err != nil && ctx.Err() == nil {
		log.Fatalf("claudio-runner exited: %v", err)
	}
}

// appsDirFlag defines -apps-dir and its old name -projects-dir on fs, both setting the
// returned value. The default is $CLAUDIO_APPS_DIR, then its old name, then <home>/c.
func appsDirFlag(fs *flag.FlagSet, getenv func(string) string, home string) *string {
	def := cmp.Or(getenv("CLAUDIO_APPS_DIR"), getenv("CLAUDIO_PROJECTS_DIR"), filepath.Join(home, "c"))
	dir := fs.String("apps-dir", def, "directory containing <app> repos")
	fs.StringVar(dir, "projects-dir", def, "deprecated: old name of -apps-dir")
	return dir
}
