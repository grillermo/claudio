// claudio-server holds the inbox: questions from Claude Code sessions, answered from the app.
package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"claudio/internal/api"
	"claudio/internal/hub"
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
	srv := &api.Server{Store: st, Hub: hub.New(), MaxWait: 60 * time.Second}
	log.Printf("claudio-server listening on %s", *addr)
	log.Fatal(http.ListenAndServe(*addr, srv.Handler()))
}
