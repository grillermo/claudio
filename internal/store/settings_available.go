package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"claudio/internal/model"
)

// Settings-table keys that hold JSON blobs rather than model/effort overrides.
const (
	availableModelsKey = "available_models"
	lastModelErrorKey  = "last_model_error"
)

func (s *Store) getJSONSetting(key string, out any) (bool, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && v == "") {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(v), out)
}

func (s *Store) setJSONSetting(key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO settings(key, value, updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`,
		key, string(b), s.Now().UnixMilli())
	return err
}

// GetAvailableModels returns the model lists the runner last published, with empty lists
// when it never has, and the last model warning (nil when none).
func (s *Store) GetAvailableModels() (model.AvailableModels, error) {
	var out model.AvailableModels
	if _, err := s.getJSONSetting(availableModelsKey, &out); err != nil {
		return model.AvailableModels{}, err
	}
	out.ModelWarning = nil
	var w model.ModelWarning
	ok, err := s.getJSONSetting(lastModelErrorKey, &w)
	if err != nil {
		return model.AvailableModels{}, err
	}
	if ok {
		out.ModelWarning = &w
	}
	out.Normalize()
	return out, nil
}

// SetAvailableModels stores the runner's lists and returns the stored value and whether
// any list or source changed (fetched_at alone does not count).
func (s *Store) SetAvailableModels(in model.AvailableModels) (model.AvailableModels, bool, error) {
	in.ModelWarning = nil
	in.Normalize()
	var changed bool
	var out model.AvailableModels
	err := s.inTx(func(tx *Store) error {
		prev, err := tx.GetAvailableModels()
		if err != nil {
			return err
		}
		changed = !sameLists(prev, in)
		if err := tx.setJSONSetting(availableModelsKey, in); err != nil {
			return err
		}
		out, err = tx.GetAvailableModels()
		return err
	})
	return out, changed, err
}

func sameLists(a, b model.AvailableModels) bool {
	if len(a.Sources) != len(b.Sources) {
		return false
	}
	for k, v := range a.Sources {
		if b.Sources[k] != v {
			return false
		}
	}
	return slices.Equal(a.Claude, b.Claude) && slices.Equal(a.Agy, b.Agy) &&
		slices.Equal(a.Efforts.Claude, b.Efforts.Claude) && slices.Equal(a.Efforts.Agy, b.Efforts.Agy)
}

// SetModelWarning records w as the last model error (stamping At when zero) and returns the
// available models with it.
func (s *Store) SetModelWarning(w model.ModelWarning) (model.AvailableModels, error) {
	if w.At.IsZero() {
		w.At = s.Now()
	}
	var out model.AvailableModels
	err := s.inTx(func(tx *Store) error {
		if err := tx.setJSONSetting(lastModelErrorKey, w); err != nil {
			return err
		}
		var err error
		out, err = tx.GetAvailableModels()
		return err
	})
	return out, err
}
