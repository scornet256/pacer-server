// Package store keeps everything in one SQLite file: the runs exactly as the phone sent them, a row per run for the
// lists, the phones, and the browsers that are logged in.
package store

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"git.simoncor.net/golang/pacer-server/internal/run"

	_ "modernc.org/sqlite" // the driver
)

// Errors callers look for.
var (
	ErrNotFound = errors.New("not found")
	ErrDeleted  = errors.New("this run was deleted on the server")
)

// SessionTTL is how long a browser stays logged in without a visit.
const SessionTTL = 90 * 24 * time.Hour

// Each entry is one version; never change one that was released, add the next.
var migrations = []string{`
CREATE TABLE runs (
	id TEXT PRIMARY KEY, start INTEGER NOT NULL, name TEXT NOT NULL, schedule TEXT NOT NULL,
	distance_m REAL NOT NULL, run_distance_m REAL NOT NULL, duration_s REAL NOT NULL, moving_s REAL NOT NULL,
	breaks INTEGER NOT NULL, outline TEXT NOT NULL, uploaded INTEGER NOT NULL, document BLOB NOT NULL
) STRICT;
CREATE INDEX runs_start ON runs (start);
CREATE TABLE deleted_runs (id TEXT PRIMARY KEY, deleted INTEGER NOT NULL) STRICT;
CREATE TABLE devices (
	id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, token TEXT NOT NULL UNIQUE,
	created INTEGER NOT NULL, seen INTEGER NOT NULL
) STRICT;
CREATE TABLE sessions (
	id INTEGER PRIMARY KEY AUTOINCREMENT, token TEXT NOT NULL UNIQUE, agent TEXT NOT NULL,
	device INTEGER REFERENCES devices (id) ON DELETE CASCADE, created INTEGER NOT NULL, seen INTEGER NOT NULL
) STRICT;
CREATE TABLE settings (key TEXT PRIMARY KEY, value BLOB NOT NULL, updated INTEGER NOT NULL) STRICT;
`, `
-- NULL: there is no weather to be had for this run
CREATE TABLE weather (run TEXT PRIMARY KEY REFERENCES runs (id) ON DELETE CASCADE, weather TEXT) STRICT;
`}

// Store is the database.
type Store struct{ db *sql.DB }

// Open opens or creates the database file.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+
		"?_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	s := &Store{db}
	if err := s.migrate(); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	return s.tx(context.Background(), func(tx *sql.Tx) error {
		var version int
		if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
			return err
		}
		if version > len(migrations) {
			return errors.New("the database is from a newer pacer-server")
		}
		for ; version < len(migrations); version++ {
			if _, err := tx.Exec(migrations[version]); err != nil {
				return err
			}
		}
		_, err := tx.Exec("PRAGMA user_version = " + strconv.Itoa(version))
		return err
	})
}

func (s *Store) tx(ctx context.Context, work func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := work(tx); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	return tx.Commit()
}

// Row is what the lists show of a run.
type Row struct {
	ID           string
	Start        time.Time
	Name         string
	Schedule     string
	DistanceM    float64
	RunDistanceM float64
	DurationS    float64
	MovingS      float64
	Breaks       int
	Outline      string
}

// PaceS is the average running pace in seconds per kilometre.
func (r Row) PaceS() float64 { return run.Pace(r.RunDistanceM, r.MovingS) }

// SaveRun stores a run with the document it came from; the same run again replaces it.
func (s *Store) SaveRun(ctx context.Context, d *run.Document, raw []byte) error {
	var packed bytes.Buffer
	zip := gzip.NewWriter(&packed)
	if _, err := zip.Write(raw); err != nil {
		return err
	}
	if err := zip.Close(); err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		var gone int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM deleted_runs WHERE id = ?", d.ID).Scan(&gone); err != nil {
			return err
		}
		if gone > 0 {
			return ErrDeleted
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO runs (id, start, name, schedule, distance_m, run_distance_m,
			duration_s, moving_s, breaks, outline, uploaded, document) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET start = excluded.start, name = excluded.name, schedule = excluded.schedule,
			distance_m = excluded.distance_m, run_distance_m = excluded.run_distance_m, duration_s = excluded.duration_s,
			moving_s = excluded.moving_s, breaks = excluded.breaks, outline = excluded.outline,
			uploaded = excluded.uploaded, document = excluded.document`,
			d.ID, d.StartTime.UnixMilli(), d.Name, d.Schedule, d.Summary.DistanceM, d.Summary.RunDistanceM,
			d.Summary.DurationS, d.Summary.MovingS, d.Summary.Breaks, d.Outline(), time.Now().UnixMilli(), packed.Bytes())
		return err
	})
}

// Runs lists all runs, newest first.
func (s *Store) Runs(ctx context.Context) ([]Row, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, start, name, schedule, distance_m, run_distance_m, duration_s,
		moving_s, breaks, outline FROM runs ORDER BY start DESC`)
	return collect(rows, err, func(r *Row) []any {
		return []any{
			&r.ID, millis{&r.Start}, &r.Name, &r.Schedule, &r.DistanceM, &r.RunDistanceM, &r.DurationS,
			&r.MovingS, &r.Breaks, &r.Outline,
		}
	})
}

// DistanceM adds up the distance of all runs.
func (s *Store) DistanceM(ctx context.Context) (float64, error) {
	var sum float64
	err := s.db.QueryRowContext(ctx, "SELECT total(distance_m) FROM runs").Scan(&sum)
	return sum, err
}

// Document gives a run back exactly as it was sent.
func (s *Store) Document(ctx context.Context, id string) ([]byte, error) {
	var packed []byte
	err := s.db.QueryRowContext(ctx, "SELECT document FROM runs WHERE id = ?", id).Scan(&packed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	zip, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(zip)
}

// DeleteRun removes a run and remembers that, so a phone that still has it does not bring it back.
func (s *Store) DeleteRun(ctx context.Context, id string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := changed(tx.ExecContext(ctx, "DELETE FROM runs WHERE id = ?", id)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO deleted_runs VALUES (?, ?)", id, time.Now().UnixMilli())
		return err
	})
}

// Device is a paired phone.
type Device struct {
	ID      int64
	Name    string
	Created time.Time
	Seen    time.Time
}

// AddDevice pairs a phone and returns its key, which is only stored as a hash.
func (s *Store) AddDevice(ctx context.Context, name string) (id int64, token string, err error) {
	token = newToken()
	now := time.Now().UnixMilli()
	res, err := s.db.ExecContext(ctx, "INSERT INTO devices (name, token, created, seen) VALUES (?, ?, ?, ?)",
		name, hash(token), now, now)
	if err != nil {
		return 0, "", err
	}
	id, err = res.LastInsertId()
	return id, token, err
}

// DeviceByToken finds the phone a key belongs to.
func (s *Store) DeviceByToken(ctx context.Context, token string) (int64, error) {
	return s.seen(ctx, "UPDATE devices SET seen = ? WHERE token = ? RETURNING id", time.Now().UnixMilli(), hash(token))
}

// Devices lists the paired phones.
func (s *Store) Devices(ctx context.Context) ([]Device, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, name, created, seen FROM devices ORDER BY created")
	return collect(rows, err, func(d *Device) []any { return []any{&d.ID, &d.Name, millis{&d.Created}, millis{&d.Seen}} })
}

// RemoveDevice unpairs a phone and logs out the browsers it logged in.
func (s *Store) RemoveDevice(ctx context.Context, id int64) error {
	return changed(s.db.ExecContext(ctx, "DELETE FROM devices WHERE id = ?", id))
}

// Session is a browser that is logged in.
type Session struct {
	ID      int64
	Agent   string
	Created time.Time
	Seen    time.Time
}

// AddSession logs a browser in; device is 0 for one that used the setup code.
func (s *Store) AddSession(ctx context.Context, agent string, device int64) (string, error) {
	token := newToken()
	now := time.Now().UnixMilli()
	_, err := s.db.ExecContext(ctx, "INSERT INTO sessions (token, agent, device, created, seen) VALUES (?, ?, ?, ?, ?)",
		hash(token), agent, sql.NullInt64{Int64: device, Valid: device != 0}, now, now)
	return token, err
}

// SessionByToken finds a login that is still good.
func (s *Store) SessionByToken(ctx context.Context, token string) (int64, error) {
	now := time.Now()
	return s.seen(ctx, "UPDATE sessions SET seen = ? WHERE token = ? AND seen > ? RETURNING id",
		now.UnixMilli(), hash(token), now.Add(-SessionTTL).UnixMilli())
}

// Sessions lists the browsers that are logged in, and clears out the old ones.
func (s *Store) Sessions(ctx context.Context) ([]Session, error) {
	old := time.Now().Add(-SessionTTL).UnixMilli()
	if _, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE seen <= ?", old); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id, agent, created, seen FROM sessions ORDER BY seen DESC")
	return collect(rows, err, func(x *Session) []any { return []any{&x.ID, &x.Agent, millis{&x.Created}, millis{&x.Seen}} })
}

// RemoveSession logs a browser out.
func (s *Store) RemoveSession(ctx context.Context, id int64) error {
	return changed(s.db.ExecContext(ctx, "DELETE FROM sessions WHERE id = ?", id))
}

const setupKey = "setup-code"

// NewSetupCode replaces the one-time code that logs in without a phone.
func (s *Store) NewSetupCode(ctx context.Context) (string, error) {
	text := rand.Text()
	code := text[:4] + "-" + text[4:8] + "-" + text[8:12] + "-" + text[12:16]
	return code, s.PutSetting(ctx, setupKey, []byte(hash(normal(code))))
}

// UseSetupCode checks the code; the right one stops working.
func (s *Store) UseSetupCode(ctx context.Context, code string) error {
	return changed(s.db.ExecContext(ctx, "DELETE FROM settings WHERE key = ? AND value = ?",
		setupKey, []byte(hash(normal(code)))))
}

func normal(code string) string {
	return strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(code))
}

// PutSetting stores a value.
func (s *Store) PutSetting(ctx context.Context, key string, value []byte) error {
	_, err := s.db.ExecContext(ctx, "INSERT OR REPLACE INTO settings VALUES (?, ?, ?)", key, value, time.Now().UnixMilli())
	return err
}

// Setting reads a value.
func (s *Store) Setting(ctx context.Context, key string) ([]byte, error) {
	var value []byte
	err := s.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return value, err
}

func (s *Store) seen(ctx context.Context, query string, args ...any) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, query, args...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

func newToken() string { return rand.Text() + rand.Text() }

func hash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func changed(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}

func collect[T any](rows *sql.Rows, err error, fields func(*T) []any) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var all []T
	for rows.Next() {
		var item T
		if err := rows.Scan(fields(&item)...); err != nil {
			return nil, err
		}
		all = append(all, item)
	}
	return all, rows.Err()
}

// millis scans unix milliseconds into a time.
type millis struct{ to *time.Time }

func (m millis) Scan(value any) error {
	ms, ok := value.(int64)
	if !ok {
		return errors.New("not a time")
	}
	*m.to = time.UnixMilli(ms)
	return nil
}
