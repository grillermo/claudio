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
