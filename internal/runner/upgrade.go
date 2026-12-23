package runner

import (
	"errors"
	"os"
	"time"
)

// ErrBinaryReplaced is what Run returns when Runner.BinaryReplaced reports a new build of the
// runner on disk. The caller re-executes the new binary: the orchestrator prompt and the rules
// CheckSuggestions enforces are compiled in, so a runner that keeps its old binary after a
// deploy rejects output the new prompt allows (a one-task project with no deploy task was
// failed as "has 0 deploy tasks, want exactly 1" by a runner rebuilt but never restarted).
var ErrBinaryReplaced = errors.New("claudio-runner binary was replaced on disk")

// WatchBinary returns a func that reports whether the file at path is no longer the one it was
// when WatchBinary ran (a rebuild that replaced or rewrote it), once the new file has stayed
// unchanged for settle, so a build still writing it is not executed half done.
func WatchBinary(path string, settle time.Duration) (func() bool, error) {
	start, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	return func() bool {
		now, err := os.Stat(path)
		if err != nil || now.Mode()&0o111 == 0 {
			return false // mid-install, or not runnable: keep the running binary
		}
		if os.SameFile(start, now) && now.ModTime().Equal(start.ModTime()) && now.Size() == start.Size() {
			return false
		}
		return time.Since(now.ModTime()) >= settle
	}, nil
}
