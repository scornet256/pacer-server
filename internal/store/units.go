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

	Date string `json:"date"` // one of the three below
}

// How a date is written: 21 December, December 21 or 2026-12-21.
const (
	DayFirst   = "day"
	MonthFirst = "month"
	ISODate    = "iso"
)

// known makes everything that is not one of the choices the usual one.
func (u Units) known() Units {
	if u.Date != MonthFirst && u.Date != ISODate {
		u.Date = DayFirst
	}
	return u
}

// Units reads the choices.
func (s *Space) Units(ctx context.Context) (Units, error) {
	var u Units
	raw, err := s.Setting(ctx, unitsKey)
	if errors.Is(err, ErrNotFound) {
		return u.known(), nil
	} else if err != nil {
		return u.known(), err
	}
	err = json.Unmarshal(raw, &u)
	return u.known(), err
}

// SaveUnits keeps the choices.
func (s *Space) SaveUnits(ctx context.Context, u Units) error {
	raw, err := json.Marshal(u.known())
	if err != nil {
		return err
	}
	return s.PutSetting(ctx, unitsKey, raw)
}

// importUnits takes over the choices in a file. What it does not mention stays as it is: the app has no temperature.
func (s *Space) importUnits(ctx context.Context, raw json.RawMessage) (changed bool, err error) {
	if len(raw) == 0 {
		return false, nil
	}
	now, err := s.Units(ctx)
	if err != nil {
		return false, err
	}
	next := now
	if json.Unmarshal(raw, &next) != nil || next.known() == now {
		return false, nil // damaged units are no reason to refuse the runs
	}
	return true, s.SaveUnits(ctx, next)
}
