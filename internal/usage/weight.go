package usage

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"time"
)

// ClaudeAccountWeight sums the API-cost weight (USD) of every Claude API call recorded on
// disk for account across configDirs whose first transcript line falls in (since, until].
// It reads every project and subagents/ folder of each matching config dir, including
// interactive sessions outside Claudio. A call counts once however many lines and files
// carry it (a resumed session copies earlier calls). Files last written before since are
// skipped. Calls on a model with no price add nothing.
//
// A transcript does not name its account, so a config dir's whole history is credited to
// whoever is signed in to it now; this matters for ~/.claude when its login is switched.
//
// A partial sum is never returned: anything that cannot be read is an error, except a
// missing projects dir or a file that vanished.
func ClaudeAccountWeight(configDirs []string, account string, since, until time.Time) (float64, error) {
	account = strings.TrimSpace(account)
	if account == "" || !until.After(since) {
		return 0, nil
	}
	seenDirs := map[string]bool{}
	byID := map[string]claudeCall{}
	var calls []claudeCall // the calls with no message id
	for _, dir := range configDirs {
		acc, accErr := ClaudeAccount(dir)
		// With a lookup error the dir may be this account's, so it cannot be passed over.
		if accErr == nil && !strings.EqualFold(acc, account) {
			continue
		}
		// WalkDir does not follow a symlinked root, so resolve it first.
		projects, err := filepath.EvalSymlinks(filepath.Join(dir, "projects"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return 0, err
		}
		if accErr != nil {
			return 0, accErr
		}
		if seenDirs[projects] {
			continue
		}
		seenDirs[projects] = true
		err = filepath.WalkDir(projects, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return ignoreVanished(err)
			}
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return ignoreVanished(err)
			}
			if info.ModTime().Before(since) {
				return nil
			}
			f, err := readClaudeFile(path, false)
			if err != nil {
				return ignoreVanished(err)
			}
			for _, c := range f.calls {
				if c.id == "" {
					calls = append(calls, c)
					continue
				}
				if prev, seen := byID[c.id]; seen {
					c = mergeChunks(prev, c)
				}
				byID[c.id] = c
			}
			return nil
		})
		if err != nil {
			return 0, err
		}
	}
	for _, id := range sortedKeys(byID) {
		calls = append(calls, byID[id])
	}

	var total float64
	for _, c := range calls {
		if !c.at.After(since) || c.at.After(until) {
			continue
		}
		w5, w1 := c.usage.cacheWrites()
		if usd, ok := Cost(c.model, Tokens{
			Input:        c.usage.InputTokens,
			Output:       c.usage.OutputTokens,
			CacheRead:    c.usage.CacheRead,
			CacheWrite5m: w5,
			CacheWrite1h: w1,
		}); ok {
			total += usd
		}
	}
	return total, nil
}

// ignoreVanished drops the error of a file deleted while the scan ran.
func ignoreVanished(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
