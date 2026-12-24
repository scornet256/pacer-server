package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"git.simoncor.net/golang/pacer-server/internal/weather"
)

// WithoutWeather lists the runs whose weather was not looked up yet, newest first.
func (s *Store) WithoutWeather(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT id FROM runs WHERE NOT EXISTS (SELECT 1 FROM weather WHERE run = runs.id) ORDER BY start DESC")
	return collect(rows, err, func(id *string) []any { return []any{id} })
}

// SetWeather keeps the weather of a run; nil when there is none to be had.
func (s *Store) SetWeather(ctx context.Context, id string, w *weather.Weather) error {
	var text sql.NullString
	if w != nil {
		raw, err := json.Marshal(w)
		if err != nil {
			return err
		}
		text = sql.NullString{String: string(raw), Valid: true}
	}
	// The run may have been deleted in the meantime.
	_, err := s.db.ExecContext(ctx,
		"INSERT OR REPLACE INTO weather (run, weather) SELECT id, ? FROM runs WHERE id = ?", text, id)
	return err
}

// Weather of a run; nil when it is not known.
func (s *Store) Weather(ctx context.Context, id string) (*weather.Weather, error) {
	var text sql.NullString
	err := s.db.QueryRowContext(ctx, "SELECT weather FROM weather WHERE run = ?", id).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !text.Valid {
		return nil, nil //nolint:nilnil // not knowing the weather is no error
	} else if err != nil {
		return nil, err
	}
	var w weather.Weather
	return &w, json.Unmarshal([]byte(text.String), &w)
}
