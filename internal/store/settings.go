package store

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"claudio/internal/model"
)

// ErrInvalidSetting is returned by SetSettings when a setting value fails validation.
var ErrInvalidSetting = errors.New("invalid setting")

const settingsSchema = `
CREATE TABLE IF NOT EXISTS settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
`

func (s *Store) migrateSettings() error {
	if _, err := s.db.Exec(settingsSchema); err != nil {
		return fmt.Errorf("settings schema: %w", err)
	}
	return nil
}

// GetSettings returns all configurable model/effort settings. Unset keys are empty strings.
func (s *Store) GetSettings() (model.ModelSettings, error) {
	rows, err := s.db.Query(`SELECT key, value FROM settings`)
	if err != nil {
		return model.ModelSettings{}, err
	}
	defer rows.Close()
	var out model.ModelSettings
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return model.ModelSettings{}, err
		}
		switch k {
		case "plan_model":
			out.PlanModel = v
		case "plan_effort":
			out.PlanEffort = v
		case "execute_model":
			out.ExecuteModel = v
		case "execute_effort":
			out.ExecuteEffort = v
		case "agy_plan_model":
			out.AgyPlanModel = v
		case "agy_plan_effort":
			out.AgyPlanEffort = v
		case "agy_execute_model":
			out.AgyExecuteModel = v
		case "agy_execute_effort":
			out.AgyExecuteEffort = v
		case "agy_task_model":
			out.AgyTaskModel = v
		}
	}
	return out, rows.Err()
}

// SetSettings updates the non-nil keys in req inside a single transaction and returns the
// full updated ModelSettings. Effort keys are validated against "", "none", "low", "medium",
// "high", "xhigh", "max".
func (s *Store) SetSettings(req model.UpdateModelSettingsRequest) (model.ModelSettings, error) {
	type kv struct {
		key      string
		val      *string
		isEffort bool
		agent    string // the agent whose model list a model key is checked against; "" for efforts
	}
	fields := []kv{
		{"plan_model", req.PlanModel, false, model.AgentClaude},
		{"plan_effort", req.PlanEffort, true, ""},
		{"execute_model", req.ExecuteModel, false, model.AgentClaude},
		{"execute_effort", req.ExecuteEffort, true, ""},
		{"agy_plan_model", req.AgyPlanModel, false, model.AgentAgy},
		{"agy_plan_effort", req.AgyPlanEffort, true, ""},
		{"agy_execute_model", req.AgyExecuteModel, false, model.AgentAgy},
		{"agy_execute_effort", req.AgyExecuteEffort, true, ""},
		{"agy_task_model", req.AgyTaskModel, false, model.AgentAgy},
	}

	updates := make([]struct{ key, val string }, 0, len(fields))
	var available *model.AvailableModels
	modelChanged := false
	for _, f := range fields {
		if f.val == nil {
			continue
		}
		v := strings.TrimSpace(*f.val)
		if f.isEffort && !isValidEffort(v) {
			return model.ModelSettings{}, fmt.Errorf("%w: %s must be empty or one of none, low, medium, high, xhigh, max (got %q)", ErrInvalidSetting, f.key, v)
		}
		if !f.isEffort {
			modelChanged = true
			if available == nil {
				a, err := s.GetAvailableModels()
				if err != nil {
					return model.ModelSettings{}, err
				}
				available = &a
			}
			if !available.Allows(f.agent, v) {
				return model.ModelSettings{}, fmt.Errorf("%w: %s %q is not a model %s offers on the runner; pick one of %s from GET /api/settings/models/available, or leave it empty for the default",
					ErrInvalidSetting, f.key, v, f.agent, strings.Join(modelChoices(*available, f.agent), ", "))
			}
		}
		updates = append(updates, struct{ key, val string }{f.key, v})
	}

	var out model.ModelSettings
	err := s.inTx(func(tx *Store) error {
		now := tx.Now().UnixMilli()
		if modelChanged {
			// A new model choice answers the last "model rejected" warning.
			if _, err := tx.db.Exec(`DELETE FROM settings WHERE key = ?`, lastModelErrorKey); err != nil {
				return err
			}
		}
		for _, u := range updates {
			if _, err := tx.db.Exec(`INSERT INTO settings(key, value, updated_at) VALUES(?,?,?)
				ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`,
				u.key, u.val, now); err != nil {
				return err
			}
		}
		var err error
		out, err = tx.GetSettings()
		return err
	})
	return out, err
}

func modelChoices(a model.AvailableModels, agent string) []string {
	if agent == model.AgentClaude {
		return append(slices.Clone(a.Claude), "a full model name (claude-…)")
	}
	return a.Agy
}

func isValidEffort(v string) bool {
	switch v {
	case "", "none", "low", "medium", "high", "xhigh", "max":
		return true
	default:
		return false
	}
}
