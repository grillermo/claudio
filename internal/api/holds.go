package api

import (
	"context"
	"log"
	"time"
)

const (
	// maxHoldWait caps one sleep of ReleaseHolds, so a changed system clock or a suspended machine
	// delays a release by no more than this.
	maxHoldWait = time.Minute
	// holdRetry is how long ReleaseHolds waits after a database error.
	holdRetry = time.Second
)

// ReleaseHolds releases each hold when its lease runs out, until ctx is done, so that a task just
// added reaches the orchestrator without waiting for a read or for the runner's long poll to time
// out: the release publishes task.updated, which wakes that poll. The leases are in the database,
// so it picks up the ones from before a restart. Every new or changed hold publishes an event,
// which makes it look again.
func (s *Server) ReleaseHolds(ctx context.Context) {
	for {
		changed := s.Hub.Changed() // before reading, so no change is missed
		wait := maxHoldWait
		if err := s.releaseExpiredHolds(); err != nil {
			log.Printf("release expired holds: %v", err)
			wait = holdRetry
		} else if until, err := s.Store.NextHoldExpiry(); err != nil {
			log.Printf("next hold expiry: %v", err)
			wait = holdRetry
		} else if until != nil {
			wait = min(max(until.Sub(s.Store.Now()), time.Millisecond), maxHoldWait)
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-changed:
			timer.Stop()
		case <-timer.C:
		}
	}
}
