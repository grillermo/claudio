package store

import (
	"errors"
	"path/filepath"
	"testing"

	"claudio/internal/model"
)

func strPtr(s string) *string { return &s }

func TestSettingsGetSetAndValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Re-open to verify idempotent migration.
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	got, err := st.GetSettings()
	if err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	if got != (model.ModelSettings{}) {
		t.Fatalf("initial settings = %+v, want all empty", got)
	}

	// Partial update sets only the given keys.
	updated, err := st.SetSettings(model.UpdateModelSettingsRequest{
		PlanModel:     strPtr(" claude-opus-4-6 "),
		PlanEffort:    strPtr("high"),
		AgyTaskModel:  strPtr("gemini-4-neon-low"),
		AgyPlanEffort: strPtr("xhigh"),
	})
	if err != nil {
		t.Fatalf("SetSettings: %v", err)
	}
	want := model.ModelSettings{
		PlanModel:     "claude-opus-4-6",
		PlanEffort:    "high",
		AgyTaskModel:  "gemini-4-neon-low",
		AgyPlanEffort: "xhigh",
	}
	if updated != want {
		t.Fatalf("after first update = %+v, want %+v", updated, want)
	}

	// Second partial update leaves earlier keys intact and can clear a key to "".
	updated, err = st.SetSettings(model.UpdateModelSettingsRequest{
		PlanModel:        strPtr(""),
		ExecuteModel:     strPtr("sonnet"),
		ExecuteEffort:    strPtr("medium"),
		AgyPlanModel:     strPtr("claude-opus-4-6"),
		AgyExecuteModel:  strPtr("claude-sonnet-5-5"),
		AgyExecuteEffort: strPtr("none"),
	})
	if err != nil {
		t.Fatalf("SetSettings 2: %v", err)
	}
	want = model.ModelSettings{
		PlanModel:        "",
		PlanEffort:       "high",
		ExecuteModel:     "sonnet",
		ExecuteEffort:    "medium",
		AgyPlanModel:     "claude-opus-4-6",
		AgyPlanEffort:    "xhigh",
		AgyExecuteModel:  "claude-sonnet-5-5",
		AgyExecuteEffort: "none",
		AgyTaskModel:     "gemini-4-neon-low",
	}
	if updated != want {
		t.Fatalf("after second update = %+v, want %+v", updated, want)
	}

	// Every valid effort value is accepted.
	for _, eff := range []string{"", "none", "low", "medium", "high", "xhigh", "max"} {
		if _, err := st.SetSettings(model.UpdateModelSettingsRequest{PlanEffort: strPtr(eff)}); err != nil {
			t.Fatalf("valid effort %q rejected: %v", eff, err)
		}
	}

	// Invalid effort is rejected atomically (no other key in the same request is written).
	before, _ := st.GetSettings()
	_, err = st.SetSettings(model.UpdateModelSettingsRequest{
		PlanModel:        strPtr("should-not-stick"),
		AgyExecuteEffort: strPtr("turbo"),
	})
	if !errors.Is(err, ErrInvalidSetting) {
		t.Fatalf("invalid effort err = %v, want ErrInvalidSetting", err)
	}
	after, _ := st.GetSettings()
	if after != before {
		t.Fatalf("failed SetSettings modified DB: got %+v, want %+v", after, before)
	}
}

func TestMaxAgentsSettingValidation(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if n, err := st.GetMaxAgents(); n != 0 || err != nil {
		t.Fatalf("unset max_agents = %d, %v; want 0", n, err)
	}
	for _, v := range []string{"0", "33", "-1", "four", "2.5"} {
		if _, err := st.SetMaxAgents(v); !errors.Is(err, ErrInvalidSetting) {
			t.Errorf("SetMaxAgents(%q) err = %v, want ErrInvalidSetting", v, err)
		}
	}
	for _, tc := range []struct {
		in   string
		want int
	}{{"1", 1}, {" 32 ", 32}, {"6", 6}, {"", 0}, {"3", 3}} {
		got, err := st.SetMaxAgents(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("SetMaxAgents(%q) = %d, %v; want %d", tc.in, got, err, tc.want)
		}
		if n, _ := st.GetMaxAgents(); n != tc.want {
			t.Fatalf("after SetMaxAgents(%q) GetMaxAgents = %d, want %d", tc.in, n, tc.want)
		}
	}
	// max_agents is not a model setting: the model keys stay untouched.
	if got, _ := st.GetSettings(); got != (model.ModelSettings{}) {
		t.Fatalf("model settings = %+v, want all empty", got)
	}
	// A bad row written behind the store's back reads as unset.
	if _, err := st.db.Exec(`UPDATE settings SET value = 'lots' WHERE key = 'max_agents'`); err != nil {
		t.Fatal(err)
	}
	if n, err := st.GetMaxAgents(); n != 0 || err != nil {
		t.Fatalf("bad stored max_agents = %d, %v; want 0", n, err)
	}
}

func TestExplainerSettings(t *testing.T) {
	s, _ := newStore(t)
	if _, err := s.SetExplainerProfile(" Knows Rails.\n"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetExplainerSettings(); err != nil || got.Profile != "Knows Rails." {
		t.Fatalf("profile = %q, %v", got.Profile, err)
	}
	got, err := s.SetSettings(model.UpdateModelSettingsRequest{AgyExplainerModel: strPtr("gemini-4-neon-high"), AgyExplainerEffort: strPtr("high")})
	if err != nil || got != (model.ModelSettings{AgyExplainerModel: "gemini-4-neon-high", AgyExplainerEffort: "high"}) {
		t.Fatalf("model settings = %+v, %v", got, err)
	}
	if _, err := s.SetSettings(model.UpdateModelSettingsRequest{AgyExplainerEffort: strPtr("extreme")}); !errors.Is(err, ErrInvalidSetting) {
		t.Fatalf("bad effort: err = %v, want ErrInvalidSetting", err)
	}
	if _, _, err := s.SetAvailableModels(model.AvailableModels{Agy: []string{"gemini-4-neon-high"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetSettings(model.UpdateModelSettingsRequest{AgyExplainerModel: strPtr("gemini-9")}); !errors.Is(err, ErrInvalidSetting) {
		t.Fatalf("unlisted model: err = %v, want ErrInvalidSetting", err)
	}
}
