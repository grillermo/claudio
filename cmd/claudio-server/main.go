// claudio-server holds the inbox: questions from Claude Code sessions, answered from the app.
package main

import (
	"flag"
	"log"
	"net/http"
	"os"
	"time"

	"claudio/internal/api"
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
	srv := &api.Server{Store: st, Hub: hub.New(), Notifier: notifier, MaxWait: 60 * time.Second}
	log.Printf("claudio-server listening on %s", *addr)
	log.Fatal(http.ListenAndServe(*addr, srv.Handler()))
}
