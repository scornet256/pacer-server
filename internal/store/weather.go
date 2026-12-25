package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"git.simoncor.net/golang/pacer-server/internal/weather"
)

// WithoutWeather lists the runs whose weather was not looked up yet, newest first. A demo is not worth a question to
// someone else's server.
func (s *Store) WithoutWeather(ctx context.Context) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT n FROM runs WHERE trashed IS NULL AND NOT EXISTS (SELECT 1 FROM weather WHERE run = runs.n)
			AND NOT EXISTS (SELECT 1 FROM spaces WHERE id = space AND demo = 1) ORDER BY start DESC`)
	return collect(rows, err, func(n *int64) []any { return []any{n} })
}

// DocumentOf is the document of a run from WithoutWeather.
func (s *Store) DocumentOf(ctx context.Context, n int64) ([]byte, error) {
	return document(s.db.QueryRowContext(ctx, "SELECT id, document, name, named FROM runs WHERE n = ?", n))
}

// SetWeather keeps the weather of a run; nil when there is none to be had.
func (s *Store) SetWeather(ctx context.Context, n int64, w *weather.Weather) error {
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
		"INSERT OR REPLACE INTO weather (run, weather) SELECT n, ? FROM runs WHERE n = ?", text, n)
	return err
}

// Weather of a run; nil when it is not known.
func (s *Space) Weather(ctx context.Context, id string) (*weather.Weather, error) {
	var text sql.NullString
	err := s.db.QueryRowContext(ctx,
		"SELECT weather FROM weather JOIN runs ON n = run WHERE space = ? AND id = ?", s.ID, id).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !text.Valid {
		return nil, nil //nolint:nilnil // not knowing the weather is no error
	} else if err != nil {
		return nil, err
	}
	var w weather.Weather
	return &w, json.Unmarshal([]byte(text.String), &w)
}
