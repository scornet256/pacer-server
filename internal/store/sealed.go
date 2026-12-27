package store

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"git.simoncor.net/golang/pacer-server/internal/demo"
	"git.simoncor.net/golang/pacer-server/internal/run"
	"git.simoncor.net/golang/pacer-server/internal/seal"
)

const sealedSchema = "pacer.sealed/v1"

const (
	maxPlace = 4 << 10 // a long name with a full outline is about 2 KB, and lists have the box of every run
	maxRuns  = 10_000  // of a profile, a run every day for 27 years
)

// ErrNotSealed is for a run that says more than it should.
var ErrNotSealed = errors.New("this run is not sealed")

// Sealed is a run as it travels: what the server may read, and two boxes it cannot open. Place has what lists show, such
// as the name and the country, and Route has the positions.
type Sealed struct {
	Schema string          `json:"schema"`
	Open   json.RawMessage `json:"open"`
	Place  []byte          `json:"place"`
	Route  []byte          `json:"route"`
}

// Check tells whether everything is sealed that has to be, and reads the open part.
func (x *Sealed) Check() (*run.Document, error) {
	if x.Schema != sealedSchema || !isPlace(x.Place) || !seal.Valid(x.Route) {
		return nil, ErrNotSealed
	}
	return run.ParseOpen(x.Open)
}

func isPlace(box []byte) bool { return len(box) < maxPlace && seal.Valid(box) }

// SaveRun stores a run; the same run again replaces it. A name that was chosen later than the one in it stays.
func (s *Space) SaveRun(ctx context.Context, x *Sealed) error {
	d, err := x.Check()
	if err != nil {
		return err
	}
	packed, err := packed(x.Open)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		var gone, isDemo bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM deleted_runs WHERE space = ?1 AND id = ?2)
			OR EXISTS (SELECT 1 FROM runs WHERE space = ?1 AND id = ?2 AND trashed IS NOT NULL),
			(SELECT demo FROM spaces WHERE id = ?1)`, s.ID, d.ID).Scan(&gone, &isDemo); err != nil {
			return err
		}
		if gone {
			return ErrDeleted
		}
		if d.Demo && !isDemo {
			return ErrOnlyDemo
		}
		if err := s.fits(ctx, tx, d.ID, len(packed)+len(x.Place)+len(x.Route)+len(d.Schedule)); err != nil {
			return err
		}
		var n int64
		if err := tx.QueryRowContext(ctx, `INSERT INTO runs (space, id, start, schedule, distance_m, run_distance_m,
			duration_s, moving_s, breaks, uploaded, demo, named, place) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (space, id) DO UPDATE SET start = excluded.start, schedule = excluded.schedule,
			distance_m = excluded.distance_m, run_distance_m = excluded.run_distance_m, duration_s = excluded.duration_s,
			moving_s = excluded.moving_s, breaks = excluded.breaks, uploaded = excluded.uploaded,
			place = iif(excluded.named >= named OR place IS NULL, excluded.place, place), named = max(excluded.named, named)
			RETURNING n`,
			s.ID, d.ID, d.StartTime.UnixMilli(), d.Schedule, d.Summary.DistanceM, d.Summary.RunDistanceM, d.Summary.DurationS,
			d.Summary.MovingS, d.Summary.Breaks, time.Now().UnixMilli(), d.Demo, d.Named(), x.Place).Scan(&n); err != nil {
			return err
		}
		return keep(ctx, tx, n, packed, x.Route)
	})
}

// keep stores the large parts of a run, in place of a readable one if there was any.
func keep(ctx context.Context, tx *sql.Tx, n int64, open, route []byte) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM readable WHERE run = ?", n); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO documents (run, document, route) VALUES (?, ?, ?)", n, open, route)
	return err
}

const sizeOf = "coalesce(length(document), 0) + coalesce(length(route), 0) + coalesce(length(place), 0) + length(CAST(schedule AS BLOB))"

// fits tells whether there is room for a run of this size, that may take the place of the one that is there.
func (s *Space) fits(ctx context.Context, tx *sql.Tx, id string, size int) error {
	var old, runs int
	if err := tx.QueryRowContext(ctx, "SELECT coalesce((SELECT "+sizeOf+` FROM runs LEFT JOIN documents ON run = n
		WHERE space = ?1 AND id = ?2), 0), (SELECT count(*) FROM runs WHERE space = ?1 AND id <> ?2)`, s.ID, id).Scan(&old, &runs); err != nil {
		return err
	}
	if runs >= maxRuns {
		return ErrFull
	}
	return s.grow(ctx, tx, size-old)
}

// grow tells whether the space may get this much larger. Everything that stores something for a run asks it.
func (s *Space) grow(ctx context.Context, tx *sql.Tx, by int) error {
	if by <= 0 {
		return nil
	}
	var size int64
	if err := tx.QueryRowContext(ctx, "SELECT coalesce(sum("+sizeOf+"), 0) FROM runs LEFT JOIN documents ON run = n WHERE space = ?",
		s.ID).Scan(&size); err != nil {
		return err
	}
	most, err := s.most(ctx, tx)
	if err != nil {
		return err
	}
	used, err := s.used(ctx, tx)
	if err == nil && (size+int64(by) > most || used+int64(by) > s.Store.most) {
		err = ErrFull
	}
	return err
}

// Weight is how many runs there are, also in the trash, and how large the boxes for lists are together.
func (s *Space) Weight(ctx context.Context) (runs, boxes int, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT count(*), coalesce(sum(length(place)), 0) FROM runs WHERE space = ?", s.ID).Scan(&runs, &boxes)
	return runs, boxes, err
}

// RunWeight is how large the open part of a run is when it is unpacked, and how large its route is. Both are 0 when there
// is no such run, or it is one of the demo.
func (s *Space) RunWeight(ctx context.Context, id string) (open, route int, err error) {
	var tail []byte
	err = s.db.QueryRowContext(ctx, `SELECT substr(document, -4), coalesce(length(route), 0) FROM documents JOIN runs ON n = run
		WHERE space = ? AND id = ?`, s.ID, id).Scan(&tail, &route)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, nil
	}
	if len(tail) == 4 { // gzip ends with the size
		open = int(binary.LittleEndian.Uint32(tail))
	}
	return open, route, err
}

// SetPlace takes the box with another name in it. A phone may have a clock that is ahead, and still the last choice wins.
func (s *Space) SetPlace(ctx context.Context, id string, place []byte) error {
	if !isPlace(place) {
		return ErrNotSealed
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		var old int
		if err := tx.QueryRowContext(ctx,
			"SELECT length(place) FROM runs WHERE space = ? AND id = ? AND trashed IS NULL AND place IS NOT NULL", s.ID, id).Scan(&old); err != nil {
			return known(err)
		}
		if err := s.grow(ctx, tx, len(place)-old); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE runs SET place = ?, named = max(?, named + 1) WHERE space = ? AND id = ?",
			place, time.Now().UnixMilli(), s.ID, id)
		return err
	})
}

// Run gives a run back. One that is still readable has no boxes, and is whole.
func (s *Space) Run(ctx context.Context, id string) (*Sealed, error) {
	x := &Sealed{Schema: sealedSchema}
	var document []byte
	var named int64
	err := s.db.QueryRowContext(ctx, `SELECT document, route, place, named FROM runs LEFT JOIN documents ON run = n
		WHERE space = ? AND id = ? AND trashed IS NULL`, s.ID, id).Scan(&document, &x.Route, &x.Place, &named)
	if err != nil {
		return nil, known(err)
	}
	switch {
	case document == nil:
		x.Open, x.Route, err = demo.Sealed(id)
	case x.Place == nil:
		x.Open, _, err = s.Readable(ctx, id)
		return x, err
	default:
		x.Open, err = unpacked(document)
	}
	if err != nil || named == 0 {
		return x, err
	}
	x.Open, err = run.Put(x.Open, map[string]any{"namedAt": run.At(named)})
	return x, err
}

// Export writes all runs, sealed; the browser makes the file of it that the app and other servers can read.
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
		"pacer.export/v1", now, version, choices); err != nil {
		return err
	}
	comma := ""
	for i := len(rows) - 1; i >= 0; i-- { // oldest first, like the app
		var one any
		if rows[i].Place == nil {
			one, _, err = s.Readable(ctx, rows[i].ID)
		} else {
			one, err = s.Run(ctx, rows[i].ID)
		}
		if errors.Is(err, ErrNotFound) {
			continue // deleted since the list was made
		} else if err != nil {
			return err
		}
		raw, err := json.Marshal(one)
		if err != nil {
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

// Wanted is what an import has to bring, and what it did already.
type Wanted struct {
	New   []string `json:"new"`   // these are not here yet
	Back  int      `json:"back"`  // came back from the trash
	Known int      `json:"known"` // were here, and stay as they are
	Units bool     `json:"units"` // the way numbers are written changed
}

// Import prepares for the runs of a file. Who picks a file wants what is in it, so runs that were deleted here, or are in
// the trash, come back.
func (s *Space) Import(ctx context.Context, ids []string, units json.RawMessage) (Wanted, error) {
	want := Wanted{New: []string{}}
	isDemo, err := s.isDemo(ctx)
	if err != nil {
		return want, err
	}
	for _, id := range ids {
		if back, err := s.FromTrash(ctx, id); err != nil {
			return want, err
		} else if back > 0 {
			want.Back++
			continue
		}
		if known, err := s.has(ctx, id); err != nil {
			return want, err
		} else if known {
			want.Known++
			continue
		}
		if _, err := s.db.ExecContext(ctx, "DELETE FROM deleted_runs WHERE space = ? AND id = ?", s.ID, id); err != nil {
			return want, err
		}
		if isDemo {
			if ours, err := s.importDemo(ctx, id); err != nil {
				return want, err
			} else if ours {
				want.Back++
				continue
			}
		}
		want.New = append(want.New, id)
	}
	want.Units, err = s.importUnits(ctx, units)
	return want, err
}

func (s *Space) has(ctx context.Context, id string) (bool, error) {
	var found bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM runs WHERE space = ? AND id = ?)", s.ID, id).Scan(&found)
	return found, err
}

func packed(raw []byte) ([]byte, error) {
	var out bytes.Buffer
	zip := gzip.NewWriter(&out)
	if _, err := zip.Write(raw); err != nil {
		return nil, err
	}
	err := zip.Close()
	return out.Bytes(), err
}

func unpacked(packed []byte) ([]byte, error) {
	zip, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(zip)
}
