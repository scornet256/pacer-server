package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"git.simoncor.net/golang/pacer-server/internal/run"
)

const exportSchema = "pacer.export/v1"

// ErrNotPacer is for a file that is not an export or a run.
var ErrNotPacer = errors.New("not a Pacer export")

// Imported counts what an import did.
type Imported struct {
	Added   int
	Known   int  // already here, left as they are
	Refused int  // damaged
	Units   bool // the way numbers are written changed too
}

// Import adds the runs of an export of the app or of this server, or a single run. Who picks a file wants what is in
// it, so runs that were deleted here come back. Demo runs are left out.
func (s *Store) Import(ctx context.Context, from io.Reader) (Imported, error) {
	var done Imported
	data, err := io.ReadAll(from)
	if err != nil {
		return done, err
	}
	var file struct {
		Schema string            `json:"schema"`
		Units  json.RawMessage   `json:"units"`
		Runs   []json.RawMessage `json:"runs"`
	}
	if json.Unmarshal(data, &file) != nil {
		return done, ErrNotPacer
	}
	switch file.Schema {
	case exportSchema:
	case run.Schema:
		file.Runs = []json.RawMessage{data}
	default:
		return done, ErrNotPacer
	}
	for _, raw := range file.Runs {
		doc, err := run.Parse(raw)
		if err != nil {
			done.Refused++
			continue
		}
		if doc.Demo {
			continue
		}
		if known, err := s.has(ctx, doc.ID); err != nil {
			return done, err
		} else if known {
			done.Known++
			continue
		}
		if _, err := s.db.ExecContext(ctx, "DELETE FROM deleted_runs WHERE id = ?", doc.ID); err != nil {
			return done, err
		}
		if err := s.SaveRun(ctx, doc, raw); err != nil {
			return done, err
		}
		done.Added++
	}
	done.Units, err = s.importUnits(ctx, file.Units)
	return done, err
}

// Export writes all runs in the format of the app, which can import it too.
func (s *Store) Export(ctx context.Context, to io.Writer, version string) error {
	rows, err := s.Runs(ctx)
	if err != nil {
		return err
	}
	units, err := s.Units(ctx)
	if err != nil {
		return err
	}
	choices, err := json.Marshal(units)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := fmt.Fprintf(to, `{"schema":%q,"exportedAt":%q,"deviceId":"pacer-server","appVersion":%q,"units":%s,"runs":[`,
		exportSchema, now, version, choices); err != nil {
		return err
	}
	comma := ""
	for i := len(rows) - 1; i >= 0; i-- { // oldest first, like the app
		raw, err := s.Document(ctx, rows[i].ID)
		if errors.Is(err, ErrNotFound) {
			continue // deleted since the list was made
		} else if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(to, "%s\n%s", comma, raw); err != nil {
			return err
		}
		comma = ","
	}
	_, err = io.WriteString(to, "\n]}\n")
	return err
}

func (s *Store) has(ctx context.Context, id string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM runs WHERE id = ?", id).Scan(&n)
	return n > 0, err
}
