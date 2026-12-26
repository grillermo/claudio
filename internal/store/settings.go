package store

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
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
		case "agy_explainer_model":
			out.AgyExplainerModel = v
		case "agy_explainer_effort":
			out.AgyExplainerEffort = v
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
		{"agy_explainer_model", req.AgyExplainerModel, false, model.AgentAgy},
		{"agy_explainer_effort", req.AgyExplainerEffort, true, ""},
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

// explainerProfileKey is the settings key holding the reader profile of explainer tasks.
const explainerProfileKey = "explainer_profile"

// GetExplainerSettings returns the explainer profile, empty when unset.
func (s *Store) GetExplainerSettings() (model.ExplainerSettings, error) {
	var out model.ExplainerSettings
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, explainerProfileKey).Scan(&out.Profile)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	return out, err
}

// SetExplainerProfile stores the explainer profile with its outer blank space trimmed; "" clears it.
func (s *Store) SetExplainerProfile(profile string) (model.ExplainerSettings, error) {
	out := model.ExplainerSettings{Profile: strings.TrimSpace(profile)}
	_, err := s.db.Exec(`INSERT INTO settings(key, value, updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`,
		explainerProfileKey, out.Profile, s.Now().UnixMilli())
	return out, err
}

// maxAgentsKey is the settings key holding the cap on running agents; empty or absent is unset.
const maxAgentsKey = "max_agents"

// MaxAgentsLimit is the highest max_agents setting accepted.
const MaxAgentsLimit = 32

// validateMaxAgents checks a stored max_agents value: empty (unset) or a whole number in
// 1..MaxAgentsLimit. It returns the number, 0 for unset.
func validateMaxAgents(v string) (int, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > MaxAgentsLimit {
		return 0, fmt.Errorf("%w: max_agents must be empty or a whole number from 1 to %d (got %q)", ErrInvalidSetting, MaxAgentsLimit, v)
	}
	return n, nil
}

// GetMaxAgents returns the max_agents setting, 0 when unset. A stored value that no longer
// validates also reads as unset, so a bad row can't take the cap away.
func (s *Store) GetMaxAgents() (int, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, maxAgentsKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n, err := validateMaxAgents(v)
	if err != nil {
		return 0, nil
	}
	return n, nil
}

// SetMaxAgents stores the max_agents setting: "" clears it, otherwise a whole number in
// 1..MaxAgentsLimit, else ErrInvalidSetting. It returns the stored number, 0 when cleared.
func (s *Store) SetMaxAgents(v string) (int, error) {
	n, err := validateMaxAgents(v)
	if err != nil {
		return 0, err
	}
	if n == 0 {
		_, err = s.db.Exec(`DELETE FROM settings WHERE key = ?`, maxAgentsKey)
		return 0, err
	}
	_, err = s.db.Exec(`INSERT INTO settings(key, value, updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`,
		maxAgentsKey, strconv.Itoa(n), s.Now().UnixMilli())
	return n, err
}
