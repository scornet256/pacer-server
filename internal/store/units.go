package store

import (
	"context"
	"encoding/json"
	"errors"
)

const unitsKey = "units"

// Units is how numbers are written; the same choices as in the app, and also part of an export.
type Units struct {
	Imperial bool `json:"imperial"`
	Speed    bool `json:"speed"` // instead of pace
	H12      bool `json:"h12"`
	F        bool `json:"fahrenheit"`
}

// Units reads the choices.
func (s *Store) Units(ctx context.Context) (Units, error) {
	var u Units
	raw, err := s.Setting(ctx, unitsKey)
	if errors.Is(err, ErrNotFound) {
		return u, nil
	} else if err != nil {
		return u, err
	}
	return u, json.Unmarshal(raw, &u)
}

// SaveUnits keeps the choices.
func (s *Store) SaveUnits(ctx context.Context, u Units) error {
	raw, err := json.Marshal(u)
	if err != nil {
		return err
	}
	return s.PutSetting(ctx, unitsKey, raw)
}

// importUnits takes over the choices in a file. What it does not mention stays as it is: the app has no temperature.
func (s *Store) importUnits(ctx context.Context, raw json.RawMessage) (changed bool, err error) {
	if len(raw) == 0 {
		return false, nil
	}
	now, err := s.Units(ctx)
	if err != nil {
		return false, err
	}
	next := now
	if json.Unmarshal(raw, &next) != nil || next == now {
		return false, nil // damaged units are no reason to refuse the runs
	}
	return true, s.SaveUnits(ctx, next)
}
