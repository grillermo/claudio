// claudio-server holds the inbox: questions from Claude Code sessions, answered from the app.
package main

import (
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
	if picker.APIKey == "" {
		log.Printf("app picker disabled (JEV_API_KEY not set); apps from %s", picker.Root)
	}
	srv := &api.Server{Store: st, Hub: hub.New(), Notifier: notifier, MaxWait: 60 * time.Second, MaxAgents: maxAgents, Picker: picker,
		ReviewBaseURL: strings.TrimRight(os.Getenv("CLAUDIO_PUBLIC_URL"), "/")}
	envCap := "unset"
	if maxAgents > 0 {
		envCap = strconv.Itoa(maxAgents)
	}
	log.Printf("claudio-server listening on %s (agent cap: the max_agents setting, else CLAUDIO_MAX_AGENTS=%s, else %d; the orchestrator counts as one)", *addr, envCap, api.DefaultMaxAgents)
	go pruneEvery(24*time.Hour, nil, st.PruneReviews)
	log.Fatal(http.ListenAndServe(*addr, srv.Handler()))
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
