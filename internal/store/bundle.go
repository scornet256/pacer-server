package store

import (
	"bufio"
	"compress/flate"
	"compress/gzip"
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

// ErrOnlyDemo is for an export with nothing but made-up runs.
var ErrOnlyDemo = errors.New("only demo runs")

// ErrDamaged is for a compressed file that does not unpack, or not to a size this server takes.
var ErrDamaged = errors.New("the file is damaged or too large")

// Imported counts what an import did.
type Imported struct {
	Added   int
	Known   int  // already here, left as they are
	Refused int  // damaged
	Demo    int  // made up, and only kept in a demo
	Units   bool // the way numbers are written changed too
}

// Bundle is an export of the app or of this server that was read, or a single run.
type Bundle struct {
	Schema string            `json:"schema"`
	Units  json.RawMessage   `json:"units"`
	Runs   []json.RawMessage `json:"runs"`
}

// ReadBundle reads a file, compressed with gzip or not, without storing anything. It takes no more than most bytes, also
// after unpacking: a small file can hold a lot.
func ReadBundle(from io.Reader, most int64) (*Bundle, error) {
	data, err := readAll(from, most)
	if err != nil {
		return nil, err
	}
	var file Bundle
	if json.Unmarshal(data, &file) != nil {
		return nil, ErrNotPacer
	}
	switch file.Schema {
	case exportSchema:
	case run.Schema:
		file.Runs = []json.RawMessage{data}
	default:
		return nil, ErrNotPacer
	}
	return &file, nil
}

func readAll(from io.Reader, most int64) ([]byte, error) {
	in := bufio.NewReader(from)
	from = in
	// Anything too short for this is not a Pacer file either.
	if magic, err := in.Peek(2); err == nil && magic[0] == 0x1f && magic[1] == 0x8b {
		unzipped, err := gzip.NewReader(in)
		if err != nil {
			return nil, ErrDamaged
		}
		defer func() { _ = unzipped.Close() }()
		from = unzipped
	}
	data, err := io.ReadAll(io.LimitReader(from, most+1))
	var corrupt flate.CorruptInputError
	switch {
	case errors.Is(err, gzip.ErrChecksum), errors.Is(err, gzip.ErrHeader), errors.As(err, &corrupt):
		return nil, ErrDamaged
	case err != nil:
		return nil, err
	case int64(len(data)) > most:
		return nil, ErrDamaged
	}
	return data, nil
}

// HasRuns fails when there is no run in it that can be read, or only demo runs.
func (b *Bundle) HasRuns() error {
	err := ErrNotPacer
	for _, raw := range b.Runs {
		if doc, bad := run.Parse(raw); bad == nil && !doc.Demo {
			return nil
		} else if bad == nil {
			err = ErrOnlyDemo
		}
	}
	return err
}

// Import adds the runs of a file. Who picks a file wants what is in it, so runs that were deleted here, or are in
// the trash, come back. Demo runs are left out, except in a demo.
func (s *Space) Import(ctx context.Context, file *Bundle) (Imported, error) {
	var done Imported
	isDemo, err := s.isDemo(ctx)
	if err != nil {
		return done, err
	}
	for _, raw := range file.Runs {
		doc, err := run.Parse(raw)
		if err != nil {
			done.Refused++
			continue
		}
		if doc.Demo && !isDemo {
			done.Demo++
			continue
		}
		if back, err := s.FromTrash(ctx, doc.ID); err != nil {
			return done, err
		} else if back > 0 {
			done.Added++
			continue
		}
		if known, err := s.has(ctx, doc.ID); err != nil {
			return done, err
		} else if known {
			done.Known++
			continue
		}
		if _, err := s.db.ExecContext(ctx, "DELETE FROM deleted_runs WHERE space = ? AND id = ?", s.ID, doc.ID); err != nil {
			return done, err
		}
		var ours bool
		if doc.Demo {
			if ours, err = s.importDemo(ctx, doc.ID); err != nil {
				return done, err
			}
		}
		if !ours {
			if err := s.SaveRun(ctx, doc, raw); err != nil {
				return done, err
			}
		}
		done.Added++
	}
	done.Units, err = s.importUnits(ctx, file.Units)
	return done, err
}

// Export writes all runs in the format of the app, which can import it too.
func (s *Space) Export(ctx context.Context, to io.Writer, version string) error {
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

func (s *Space) has(ctx context.Context, id string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM runs WHERE space = ? AND id = ?", s.ID, id).Scan(&n)
	return n > 0, err
}
