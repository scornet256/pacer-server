package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"

	"git.simoncor.net/golang/pacer-server/internal/run"
)

// Runs from before routes were sealed are readable. A phone of the profile takes them and brings them back sealed. This
// file can go when no server has any left.

// CountReadable tells how many there are, also in the trash.
func (s *Space) CountReadable(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM readable JOIN runs ON n = run WHERE space = ?", s.ID).Scan(&n)
	return n, err
}

// ReadableIDs lists them.
func (s *Space) ReadableIDs(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id FROM readable JOIN runs ON n = run WHERE space = ? ORDER BY start", s.ID)
	return collect(rows, err, func(id *string) []any { return []any{id} })
}

// Readable gives the whole run, with the name and the weather that belong to it, and the code of the country it was in.
func (s *Space) Readable(ctx context.Context, id string) (raw json.RawMessage, country string, err error) {
	var document []byte
	var name string
	var weather sql.NullString
	var named int64
	if err := s.db.QueryRowContext(ctx, `SELECT document, name, country, weather, named FROM readable JOIN runs ON n = readable.run
		JOIN documents ON documents.run = n WHERE space = ? AND id = ?`, s.ID, id).
		Scan(&document, &name, &country, &weather, &named); err != nil {
		return nil, "", known(err)
	}
	if raw, err = unpacked(document); err != nil {
		return nil, "", err
	}
	fields := map[string]any{}
	if named > 0 {
		fields["name"], fields["namedAt"] = name, run.At(named)
		if name == "" {
			fields["name"] = nil
		}
	}
	if weather.Valid {
		fields["weather"] = json.RawMessage(weather.String)
	}
	raw, err = run.Put(raw, fields)
	return raw, country, err
}

// SealReadable puts the sealed run in the place of the readable one, wherever that is.
func (s *Space) SealReadable(ctx context.Context, x *Sealed) error {
	d, err := x.Check()
	if err != nil {
		return err
	}
	open, err := packed(x.Open)
	if err != nil {
		return err
	}
	if err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := s.fits(ctx, tx, d.ID, len(open)+len(x.Place)+len(x.Route)+len(d.Schedule)); err != nil {
			return err
		}
		var n int64
		if err := tx.QueryRowContext(ctx, `UPDATE runs SET place = ? WHERE space = ? AND id = ? AND n IN (SELECT run FROM readable)
			RETURNING n`, x.Place, s.ID, d.ID).Scan(&n); err != nil {
			return known(err)
		}
		return keep(ctx, tx, n, open, x.Route)
	}); err != nil {
		return err
	}
	if left, err := s.CountReadable(ctx); err != nil || left > 0 {
		return err
	}
	// What was deleted is still in the log that SQLite writes first.
	if _, err := s.db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		slog.Error("emptying the log of the database failed", "error", err)
	}
	return nil
}
