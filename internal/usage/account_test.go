package usage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestClaudeAccount(t *testing.T) {
	const signedIn = `{"oauthAccount":{"emailAddress":"ana@example.com","accountUuid":"x"},"projects":{}}`
	for _, c := range []struct {
		name, dir, file, body, want string
		wantErr                     bool
	}{
		{name: "swap session", dir: "1-old_example.com", file: "1-old_example.com/.claude.json", body: signedIn, want: "ana@example.com"},
		{name: "default dir reads the file next to it", dir: ".claude", file: ".claude.json", body: signedIn, want: "ana@example.com"},
		{name: "other config dir", dir: "work", file: "work/.claude.json", body: signedIn, want: "ana@example.com"},
		{name: "folder name without a file", dir: "2-bob_b_example.com", want: "bob_b@example.com"},
		{name: "folder name when signed out", dir: "2-bob_example.com", file: "2-bob_example.com/.claude.json", body: `{}`, want: "bob@example.com"},
		{name: "folder name when unreadable", dir: "2-bob_example.com", file: "2-bob_example.com/.claude.json", body: `{"oauth`, want: "bob@example.com"},
		{name: "signed out", dir: ".claude", file: ".claude.json", body: `{}`},
		{name: "no file", dir: ".claude"},
		{name: "not an email", dir: "work", file: "work/.claude.json", body: `{"oauthAccount":{"emailAddress":"two words"}}`},
		{name: "broken file", dir: "work", file: "work/.claude.json", body: `{"oauth`, wantErr: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			if err := os.MkdirAll(filepath.Join(home, c.dir), 0o755); err != nil {
				t.Fatal(err)
			}
			if c.file != "" {
				if err := os.WriteFile(filepath.Join(home, c.file), []byte(c.body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := ClaudeAccount(filepath.Join(home, c.dir))
			if got != c.want || (err != nil) != c.wantErr {
				t.Fatalf("ClaudeAccount = %q, %v; want %q, error %v", got, err, c.want, c.wantErr)
			}
		})
	}
}
