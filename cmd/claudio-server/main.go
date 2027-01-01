// claudio-server holds the inbox: questions from Claude Code sessions, answered from the app.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"claudio/internal/api"
	"claudio/internal/apppicker"
	"claudio/internal/hub"
	"claudio/internal/iosversion"
	"claudio/internal/push"
	"claudio/internal/store"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:4610", "listen address")
	dbPath := flag.String("db", "data/claudio.db", "SQLite database path")
	flag.Parse()

	st, err := store.Open(*dbPath)
	if err != nil {
		log.Fatalf("open %s: %v", *dbPath, err)
	}
	defer st.Close()
	backfillConflictFixes(st)
	pruneOrphanedTaskQuestions(st)
	backfillOrphanProjects(st)

	var notifier api.Notifier
	keyPath := os.Getenv("APNS_KEY_PATH")
	keyID := os.Getenv("APNS_KEY_ID")
	teamID := os.Getenv("APNS_TEAM_ID")
	topic := os.Getenv("APNS_TOPIC")
	if topic == "" {
		topic = "com.grillermo.claudio"
	}
	if keyPath != "" && keyID != "" && teamID != "" {
		sender, err := push.NewAPNsSender(keyPath, keyID, teamID)
		if err != nil {
			log.Fatalf("apns init: %v", err)
		}
		notifier = &push.Service{Store: st, Sender: sender, Topic: topic}
		log.Printf("apns enabled (topic=%s, key=%s)", topic, keyID)
	} else {
		log.Printf("apns disabled (APNS_KEY_PATH / APNS_KEY_ID / APNS_TEAM_ID not set)")
	}
	maxAgents, err := maxAgentsFromEnv(os.Getenv)
	if err != nil {
		log.Printf("%v; ignoring it", err)
	}
	home, _ := os.UserHomeDir()
	picker := apppicker.FromEnv(os.Getenv, home)
	st.AppFolders = picker.Folders
	if picker.APIKey == "" {
		log.Printf("app picker disabled (JEV_API_KEY not set); apps from %s", picker.Root)
	}
	st.PublicURL = strings.TrimRight(os.Getenv("CLAUDIO_PUBLIC_URL"), "/")
	srv := &api.Server{Store: st, Hub: hub.New(), Notifier: notifier, MaxWait: 60 * time.Second, MaxAgents: maxAgents, Picker: picker,
		ReviewBaseURL: st.PublicURL}
	if manifestURL := strings.TrimSpace(os.Getenv("CLAUDIO_IOS_MANIFEST_URL")); manifestURL != "" {
		versions := &iosversion.Poller{URL: manifestURL, OnChange: func(v string) { srv.Hub.Publish(api.AppVersionEvent(v)) }}
		srv.IOSVersion = versions.Latest
		go versions.Run(context.Background())
	} else {
		log.Printf("ios version events disabled (CLAUDIO_IOS_MANIFEST_URL not set)")
	}
	envCap := "unset"
	if maxAgents > 0 {
		envCap = strconv.Itoa(maxAgents)
	}
	log.Printf("claudio-server listening on %s (agent cap: the max_agents setting, else CLAUDIO_MAX_AGENTS=%s, else %d; the orchestrator counts as one)", *addr, envCap, api.DefaultMaxAgents)
	handler := api.PrivateOnly(srv.Handler()) // before the background loops: it wires the store's events
	go srv.ReleaseHolds(context.Background())
	go srv.RunLoops(context.Background())
	go pruneEvery(24*time.Hour, nil, pruneReviews(st))
	log.Fatal(http.ListenAndServe(*addr, handler))
}

// backfillConflictFixes queues a fix task for each task stuck in needs_review on a merge
// conflict from before the solver existed, and logs what it did. It is idempotent, so it runs
// on every start; an error is logged and the server starts anyway. No client is connected
// yet, so there is no event to publish: the app sees the tasks on its next fetch.
func backfillConflictFixes(st *store.Store) {
	res, err := st.BackfillConflictFixes()
	for _, r := range res {
		if r.Fix != nil {
			log.Printf("backfill: task %d is stuck on a merge conflict; queued fix task %d", r.TaskID, r.Fix.ID)
		} else {
			log.Printf("backfill: task %d is stuck on a merge conflict; no fix task: %s", r.TaskID, r.Skipped)
		}
	}
	if err != nil {
		log.Printf("backfill merge-conflict fixes: %v", err)
	}
}

// backfillOrphanProjects gives a done task with no project the project of the tasks it is
// wired to, for orphans from before that rule existed. Idempotent, so it runs on every start;
// an error is logged and the server starts anyway.
func backfillOrphanProjects(st *store.Store) {
	moved, err := st.BackfillOrphanProjects()
	for taskID, projectID := range moved {
		log.Printf("backfill: task %d had no project; joined project %d", taskID, projectID)
	}
	if err != nil {
		log.Printf("backfill orphan projects: %v", err)
	}
}

// pruneOrphanedTaskQuestions hides questions left behind by earlier task deletes (before
// deleteTask hid them). Idempotent, so it runs on every start; an error is logged and the
// server starts anyway.
func pruneOrphanedTaskQuestions(st *store.Store) {
	n, err := st.PruneOrphanedTaskQuestions()
	if err != nil {
		log.Printf("prune orphaned task questions: %v", err)
		return
	}
	if n > 0 {
		log.Printf("pruned %d orphaned question(s) from deleted tasks", n)
	}
}

// maxAgentsFromEnv reads CLAUDIO_MAX_AGENTS, the cap on running agents (task sessions plus
// the orchestrator) when the max_agents setting is unset. Unset gives 0, which the server
// reads as api.DefaultMaxAgents. A value that is not a whole number of at least 1 also gives
// 0, with an error to log, so a typo can't stop the server.
func maxAgentsFromEnv(getenv func(string) string) (int, error) {
	v := strings.TrimSpace(getenv("CLAUDIO_MAX_AGENTS"))
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("CLAUDIO_MAX_AGENTS=%q is not a whole number of at least 1", v)
	}
	return n, nil
}

// pruneReviews is the daily job: old reviews go, then the image files nothing uses any more.
func pruneReviews(st *store.Store) func() (int, error) {
	return func() (int, error) {
		n, err := st.PruneReviews()
		if err != nil {
			return n, err
		}
		files, err := st.SweepImages()
		if files > 0 {
			log.Printf("deleted %d unused review image(s)", files)
		}
		if err != nil { // the prune worked: say so, and name what did not
			err = fmt.Errorf("pruned %d old reviews, then sweeping review images: %w", n, err)
		}
		return n, err
	}
}

// pruneEvery runs prune now and then every interval until stop is closed, logging what it removed.
func pruneEvery(interval time.Duration, stop <-chan struct{}, prune func() (int, error)) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if n, err := prune(); err != nil {
			log.Printf("prune reviews: %v", err)
		} else if n > 0 {
			log.Printf("pruned %d old reviews", n)
		}
		select {
		case <-stop:
			return
		case <-t.C:
		}
	}
}
