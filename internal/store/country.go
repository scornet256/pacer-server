package store

import (
	"context"

	"git.simoncor.net/golang/pacer-server/internal/run"
)

// FindCountries looks up where runs were that came in before the server did that. It tells how many there were.
func (s *Store) FindCountries(ctx context.Context) (int, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT n FROM runs WHERE country IS NULL")
	todo, err := collect(rows, err, func(n *int64) []any { return []any{n} })
	if err != nil {
		return 0, err
	}
	for i, n := range todo {
		raw, err := s.DocumentOf(ctx, n)
		if err != nil {
			return i, err
		}
		where := ""
		if d, bad := run.Parse(raw); bad == nil {
			if where, err = d.Country(); err != nil {
				return i, err
			}
		}
		if _, err := s.db.ExecContext(ctx, "UPDATE runs SET country = ? WHERE n = ?", where, n); err != nil {
			return i, err
		}
	}
	return len(todo), nil
}
