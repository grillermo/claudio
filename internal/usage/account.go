package usage

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// swapFolder matches a claude-swap session folder: "<n>-<email with @ written as _>".
// The last "_" is the "@", because a domain cannot hold one.
var swapFolder = regexp.MustCompile(`^\d+-(.+)_([^_]+)$`)

// ClaudeAccount returns the email of the account a Claude config dir is signed in to, or ""
// when it is not known. It comes from the dir's .claude.json, and from the folder name of a
// claude-swap session when that file does not say. Only the email is decoded: the file holds
// other private data, which must not be logged or kept. The error is for logging; it is nil
// when the file does not exist.
func ClaudeAccount(configDir string) (string, error) {
	email, err := accountEmail(claudeStateFile(configDir))
	if email != "" {
		return email, nil
	}
	if m := swapFolder.FindStringSubmatch(filepath.Base(configDir)); m != nil {
		if email := cleanEmail(m[1] + "@" + m[2]); email != "" {
			return email, nil
		}
	}
	return "", err
}

// claudeStateFile is where Claude Code keeps a config dir's .claude.json: inside it, except
// for the default ~/.claude, whose file is ~/.claude.json next to it.
func claudeStateFile(configDir string) string {
	if configDir = filepath.Clean(configDir); filepath.Base(configDir) == ".claude" {
		return configDir + ".json"
	}
	return filepath.Join(configDir, ".claude.json")
}

func accountEmail(path string) (string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var state struct {
		OAuthAccount struct {
			EmailAddress string `json:"emailAddress"`
		} `json:"oauthAccount"`
	}
	if json.Unmarshal(b, &state) != nil {
		// Not the decoder's own error, which could quote the file.
		return "", errors.New(path + " is not valid JSON")
	}
	return cleanEmail(state.OAuthAccount.EmailAddress), nil
}

// cleanEmail trims an email and returns "" for text that is not one.
func cleanEmail(s string) string {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "@") || len(strings.Fields(s)) != 1 {
		return ""
	}
	return s
}
