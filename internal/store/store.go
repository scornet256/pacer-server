// Package store keeps everything in one SQLite file: the runs exactly as the phone sent them, a row per run for the
// lists, the phones, and the browsers that are logged in. All of that belongs to a space: the first phone of a person
// makes one, and nobody sees anything of another space.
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
	"time"

	"git.simoncor.net/golang/pacer-server/internal/demo"
	"git.simoncor.net/golang/pacer-server/internal/run"

	_ "modernc.org/sqlite" // the driver
)

// Errors callers look for.
var (
	ErrNotFound = errors.New("not found")
	ErrDeleted  = errors.New("this run was deleted on the server")
	ErrFull     = errors.New("there is no room for more runs")
	ErrBusy     = errors.New("too many newcomers today, try again tomorrow")
)

// Anyone who can reach the server can get a space, so these keep a stranger from filling the disk.
const (
	maxSpace     = 250 << 20 // packed; a run of an hour is less than 0.1 MB
	maxNewSpaces = 20        // in a day
)

// codeTTL is how long a login link works.
const codeTTL = 24 * time.Hour

// SessionTTL is how long a browser stays logged in without a visit.
const SessionTTL = 90 * 24 * time.Hour

// seenEvery is how precise the last visit is, so that not every request writes to the disk.
const seenEvery = time.Minute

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
`, `
-- everything gets a space; what was here goes to the first one
CREATE TABLE spaces (id INTEGER PRIMARY KEY AUTOINCREMENT, created INTEGER NOT NULL) STRICT;
INSERT INTO spaces SELECT 1, unixepoch() * 1000 WHERE EXISTS (SELECT 1 FROM runs) OR EXISTS (SELECT 1 FROM devices)
	OR EXISTS (SELECT 1 FROM sessions) OR EXISTS (SELECT 1 FROM deleted_runs);

ALTER TABLE runs RENAME TO old_runs;
ALTER TABLE weather RENAME TO old_weather;
ALTER TABLE deleted_runs RENAME TO old_deleted_runs;
ALTER TABLE devices RENAME TO old_devices;
ALTER TABLE sessions RENAME TO old_sessions;
ALTER TABLE settings RENAME TO old_settings;

CREATE TABLE runs (
	n INTEGER PRIMARY KEY, space INTEGER NOT NULL REFERENCES spaces (id) ON DELETE CASCADE,
	id TEXT NOT NULL, start INTEGER NOT NULL, name TEXT NOT NULL, schedule TEXT NOT NULL,
	distance_m REAL NOT NULL, run_distance_m REAL NOT NULL, duration_s REAL NOT NULL, moving_s REAL NOT NULL,
	breaks INTEGER NOT NULL, outline TEXT NOT NULL, uploaded INTEGER NOT NULL, document BLOB NOT NULL,
	UNIQUE (space, id)
) STRICT;
CREATE TABLE weather (run INTEGER PRIMARY KEY REFERENCES runs (n) ON DELETE CASCADE, weather TEXT) STRICT;
CREATE TABLE deleted_runs (
	space INTEGER NOT NULL REFERENCES spaces (id) ON DELETE CASCADE, id TEXT NOT NULL, deleted INTEGER NOT NULL,
	PRIMARY KEY (space, id)
) STRICT;
-- away: the phone disconnected itself, and may come back with its old key
CREATE TABLE devices (
	id INTEGER PRIMARY KEY AUTOINCREMENT, space INTEGER NOT NULL REFERENCES spaces (id) ON DELETE CASCADE,
	name TEXT NOT NULL, token TEXT NOT NULL UNIQUE, created INTEGER NOT NULL, seen INTEGER NOT NULL,
	away INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE TABLE sessions (
	id INTEGER PRIMARY KEY AUTOINCREMENT, space INTEGER NOT NULL REFERENCES spaces (id) ON DELETE CASCADE,
	token TEXT NOT NULL UNIQUE, agent TEXT NOT NULL,
	device INTEGER REFERENCES devices (id) ON DELETE CASCADE, created INTEGER NOT NULL, seen INTEGER NOT NULL
) STRICT;
CREATE TABLE settings (
	space INTEGER NOT NULL REFERENCES spaces (id) ON DELETE CASCADE,
	key TEXT NOT NULL, value BLOB NOT NULL, updated INTEGER NOT NULL, PRIMARY KEY (space, key)
) STRICT;
CREATE TABLE codes (
	code TEXT PRIMARY KEY, space INTEGER NOT NULL REFERENCES spaces (id) ON DELETE CASCADE, created INTEGER NOT NULL
) STRICT;

INSERT INTO runs (space, id, start, name, schedule, distance_m, run_distance_m, duration_s, moving_s, breaks, outline,
	uploaded, document) SELECT 1, id, start, name, schedule, distance_m, run_distance_m, duration_s, moving_s, breaks,
	outline, uploaded, document FROM old_runs;
INSERT INTO weather SELECT runs.n, old_weather.weather FROM old_weather JOIN runs ON runs.id = old_weather.run;
INSERT INTO deleted_runs SELECT 1, id, deleted FROM old_deleted_runs;
INSERT INTO devices SELECT id, 1, name, token, created, seen, 0 FROM old_devices;
INSERT INTO sessions SELECT id, 1, token, agent, device, created, seen FROM old_sessions;
INSERT INTO settings SELECT 1, key, value, updated FROM old_settings
	WHERE key <> 'setup-code' AND EXISTS (SELECT 1 FROM spaces);

DROP TABLE old_weather;
DROP TABLE old_runs;
DROP TABLE old_deleted_runs;
DROP TABLE old_sessions;
DROP TABLE old_devices;
DROP TABLE old_settings;
CREATE INDEX runs_start ON runs (space, start);
`, `
-- when it went to the trash, NULL for a run that is not in there
ALTER TABLE runs ADD COLUMN trashed INTEGER;
`, `
-- a demo space is of someone who looks around; a demo run is made up, and an empty document means it is in the package demo
ALTER TABLE spaces ADD COLUMN demo INTEGER NOT NULL DEFAULT 0;
ALTER TABLE runs ADD COLUMN demo INTEGER NOT NULL DEFAULT 0;
-- when the user chose the name, 0 for never; the name here is the one that counts, not the one in the document
ALTER TABLE runs ADD COLUMN named INTEGER NOT NULL DEFAULT 0;
-- the code of the country it was in, empty when it was nowhere, NULL when nobody looked yet
ALTER TABLE runs ADD COLUMN country TEXT;
`, `
-- on their own, so that a list does not have to read past them; a demo run has none, it is in the package demo
CREATE TABLE documents (run INTEGER PRIMARY KEY REFERENCES runs (n) ON DELETE CASCADE, document BLOB NOT NULL) STRICT;
INSERT INTO documents SELECT n, document FROM runs WHERE length(document) > 0;
ALTER TABLE runs DROP COLUMN document;
`}

// Store is the database.
type Store struct{ db *sql.DB }

// Open opens or creates the database file.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+
		"?_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=secure_delete(1)&_txlock=immediate")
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
	Name         string // empty when it has none
	Named        int64  // when the user chose it, in milliseconds
	Schedule     string
	DistanceM    float64
	RunDistanceM float64
	DurationS    float64
	MovingS      float64
	Breaks       int
	Outline      string
	Demo         bool
	Country      string // its code, such as NL
}

// PaceS is the average running pace in seconds per kilometre.
func (r Row) PaceS() float64 { return run.Pace(r.RunDistanceM, r.MovingS) }

// SaveRun stores a run with the document it came from; the same run again replaces it.
func (s *Space) SaveRun(ctx context.Context, d *run.Document, raw []byte) error {
	var packed bytes.Buffer
	zip := gzip.NewWriter(&packed)
	if _, err := zip.Write(raw); err != nil {
		return err
	}
	if err := zip.Close(); err != nil {
		return err
	}
	where, err := d.Country()
	if err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		var gone int
		if err := tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM deleted_runs WHERE space = ?1 AND id = ?2)
			+ (SELECT count(*) FROM runs WHERE space = ?1 AND id = ?2 AND trashed IS NOT NULL)`, s.ID, d.ID).Scan(&gone); err != nil {
			return err
		}
		if gone > 0 {
			return ErrDeleted
		}
		var size int64
		if err := tx.QueryRowContext(ctx, `SELECT coalesce(sum(length(document)), 0) FROM documents JOIN runs ON n = run
			WHERE space = ? AND id <> ?`, s.ID, d.ID).Scan(&size); err != nil {
			return err
		}
		most, err := s.most(ctx, tx)
		if err != nil {
			return err
		}
		if size+int64(packed.Len()) > most {
			return ErrFull
		}
		var n int64
		if err := tx.QueryRowContext(ctx, `INSERT INTO runs (space, id, start, name, schedule, distance_m, run_distance_m,
			duration_s, moving_s, breaks, outline, uploaded, demo, named, country)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (space, id) DO UPDATE SET start = excluded.start,
			name = iif(excluded.named >= named, excluded.name, name), named = max(excluded.named, named), schedule = excluded.schedule,
			distance_m = excluded.distance_m, run_distance_m = excluded.run_distance_m, duration_s = excluded.duration_s,
			moving_s = excluded.moving_s, breaks = excluded.breaks, outline = excluded.outline,
			uploaded = excluded.uploaded, country = excluded.country RETURNING n`,
			s.ID, d.ID, d.StartTime.UnixMilli(), run.CleanName(d.Name), d.Schedule, d.Summary.DistanceM, d.Summary.RunDistanceM,
			d.Summary.DurationS, d.Summary.MovingS, d.Summary.Breaks, d.Outline(), time.Now().UnixMilli(), d.Demo, d.Named(), where).Scan(&n); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO documents (run, document) VALUES (?, ?)", n, packed.Bytes())
		return err
	})
}

// Runs lists all runs that are not in the trash, newest first.
func (s *Space) Runs(ctx context.Context) ([]Row, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, start, name, schedule, distance_m, run_distance_m, duration_s,
		moving_s, breaks, outline, demo, named, coalesce(country, '') FROM runs WHERE space = ? AND trashed IS NULL ORDER BY start DESC`, s.ID)
	return collect(rows, err, func(r *Row) []any {
		return []any{
			&r.ID, millis{&r.Start}, &r.Name, &r.Schedule, &r.DistanceM, &r.RunDistanceM, &r.DurationS,
			&r.MovingS, &r.Breaks, &r.Outline, &r.Demo, &r.Named, &r.Country,
		}
	})
}

// Count tells how many runs are not in the trash.
func (s *Space) Count(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM runs WHERE space = ? AND trashed IS NULL", s.ID).Scan(&n)
	return n, err
}

// DistanceM adds up the distance of all runs.
func (s *Space) DistanceM(ctx context.Context) (float64, error) {
	var sum float64
	err := s.db.QueryRowContext(ctx, "SELECT total(distance_m) FROM runs WHERE space = ? AND trashed IS NULL", s.ID).Scan(&sum)
	return sum, err
}

// Rename gives a run another name, or none. A phone may have a clock that is ahead, and still the last choice wins.
func (s *Space) Rename(ctx context.Context, id, name string) error {
	return changed(s.db.ExecContext(ctx,
		"UPDATE runs SET name = ?, named = max(?, named + 1) WHERE space = ? AND id = ? AND trashed IS NULL",
		run.CleanName(name), time.Now().UnixMilli(), s.ID, id))
}

// Document gives a run back exactly as it was sent, apart from a name it got here.
func (s *Space) Document(ctx context.Context, id string) ([]byte, error) {
	return document(s.db.QueryRowContext(ctx,
		"SELECT "+documentColumns+" WHERE space = ? AND id = ? AND trashed IS NULL", s.ID, id))
}

const documentColumns = "id, document, name, named FROM runs LEFT JOIN documents ON run = n"

func document(row *sql.Row) ([]byte, error) {
	var id, name string
	var packed []byte
	var named int64
	err := row.Scan(&id, &packed, &name, &named)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	raw, err := unpack(id, packed)
	if err != nil || named == 0 {
		return raw, err
	}
	return run.Rename(raw, name, time.UnixMilli(named))
}

func unpack(id string, packed []byte) ([]byte, error) {
	if len(packed) == 0 {
		return demo.Document(id)
	}
	zip, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(zip)
}

// Space is what belongs to one person: runs, phones, browsers and settings.
type Space struct {
	*Store

	ID int64
}

// Space gives access to one space.
func (s *Store) Space(id int64) *Space { return &Space{s, id} }

// NewSpace makes an empty one.
func (s *Store) NewSpace(ctx context.Context) (*Space, error) {
	now := time.Now()
	var id int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var today int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM spaces WHERE created > ? AND demo = 0",
			now.Add(-24*time.Hour).UnixMilli()).Scan(&today); err != nil {
			return err
		}
		if today >= maxNewSpaces {
			return ErrBusy
		}
		return tx.QueryRowContext(ctx, "INSERT INTO spaces (created) VALUES (?) RETURNING id", now.UnixMilli()).Scan(&id)
	})
	return s.Space(id), err
}

// Remove deletes the space with everything in it.
func (s *Space) Remove(ctx context.Context) error {
	return changed(s.db.ExecContext(ctx, "DELETE FROM spaces WHERE id = ?", s.ID))
}

// Overview is what the command line shows of a space: enough to recognise it by.
type Overview struct {
	ID     int64
	Phones string
	Runs   int
}

// Spaces lists all spaces, apart from those of the demo.
func (s *Store) Spaces(ctx context.Context) ([]Overview, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,
		coalesce((SELECT group_concat(name, ', ') FROM devices WHERE space = spaces.id), ''),
		(SELECT count(*) FROM runs WHERE space = spaces.id AND trashed IS NULL) FROM spaces WHERE demo = 0 ORDER BY id`)
	return collect(rows, err, func(o *Overview) []any { return []any{&o.ID, &o.Phones, &o.Runs} })
}

// Device is a paired phone.
type Device struct {
	ID      int64
	Space   int64
	Name    string
	Created time.Time
	Seen    time.Time
	Away    bool // it disconnected itself: its key only still serves to come back to this space
}

const deviceColumns = "id, space, name, created, seen, away"

func (d *Device) fields() []any {
	return []any{&d.ID, &d.Space, &d.Name, millis{&d.Created}, millis{&d.Seen}, &d.Away}
}

// AddDevice pairs a phone and returns its key, which is only stored as a hash.
func (s *Space) AddDevice(ctx context.Context, name string) (id int64, token string, err error) {
	token = newToken()
	now := time.Now().UnixMilli()
	err = s.db.QueryRowContext(ctx,
		"INSERT INTO devices (space, name, token, created, seen) VALUES (?, ?, ?, ?, ?) RETURNING id",
		s.ID, name, hash(token), now, now).Scan(&id)
	return id, token, err
}

// DeviceByToken finds the phone a key belongs to, also one that is away.
func (s *Store) DeviceByToken(ctx context.Context, token string) (Device, error) {
	now := time.Now()
	var d Device
	err := s.db.QueryRowContext(ctx, "SELECT "+deviceColumns+" FROM devices WHERE token = ?", hash(token)).Scan(d.fields()...)
	if err == nil && now.Sub(d.Seen) >= seenEvery {
		d.Seen = now
		_, err = s.db.ExecContext(ctx, "UPDATE devices SET seen = ? WHERE id = ?", now.UnixMilli(), d.ID)
	}
	return d, known(err)
}

// Devices lists the phones.
func (s *Space) Devices(ctx context.Context) ([]Device, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+deviceColumns+" FROM devices WHERE space = ? ORDER BY created", s.ID)
	return collect(rows, err, (*Device).fields)
}

// Leave is a phone that disconnects itself. The browsers it logged in are logged out.
func (s *Space) Leave(ctx context.Context, device int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE space = ? AND device = ?", s.ID, device); err != nil {
			return err
		}
		return changed(tx.ExecContext(ctx, "UPDATE devices SET away = 1 WHERE space = ? AND id = ?", s.ID, device))
	})
}

// Return is a phone that was away and comes back; it gets a new key.
func (s *Space) Return(ctx context.Context, device int64, name string) (token string, err error) {
	token = newToken()
	return token, changed(s.db.ExecContext(ctx,
		"UPDATE devices SET away = 0, name = ?, token = ?, seen = ? WHERE space = ? AND id = ? AND away = 1",
		name, hash(token), time.Now().UnixMilli(), s.ID, device))
}

// RemoveDevice unpairs a phone for good and logs out the browsers it logged in, except the one that asks for it: that
// may be the only way in that is left.
func (s *Space) RemoveDevice(ctx context.Context, id, session int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE sessions SET device = NULL WHERE space = ? AND id = ? AND device = ?",
			s.ID, session, id); err != nil {
			return err
		}
		return changed(tx.ExecContext(ctx, "DELETE FROM devices WHERE space = ? AND id = ?", s.ID, id))
	})
}

// Moved is a phone that went to another space. The browsers it logged in here stay, as they may be the only way left to
// what is here. When there is nothing here, the space goes.
func (s *Space) Moved(ctx context.Context, device int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE sessions SET device = NULL WHERE space = ? AND device = ?", s.ID, device); err != nil {
			return err
		}
		if err := changed(tx.ExecContext(ctx, "DELETE FROM devices WHERE space = ? AND id = ?", s.ID, device)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM spaces WHERE id = ?1
			AND NOT EXISTS (SELECT 1 FROM runs WHERE space = ?1) AND NOT EXISTS (SELECT 1 FROM devices WHERE space = ?1)`, s.ID)
		return err
	})
}

// Session is a browser that is logged in.
type Session struct {
	ID      int64
	Space   int64
	Agent   string
	Created time.Time
	Seen    time.Time
	Demo    bool // of someone who looks around
}

const sessionColumns = "id, space, agent, created, seen, (SELECT demo FROM spaces WHERE spaces.id = space)"

func (x *Session) fields() []any {
	return []any{&x.ID, &x.Space, &x.Agent, millis{&x.Created}, millis{&x.Seen}, &x.Demo}
}

// AddSession logs a browser in; device is 0 when no phone did that.
func (s *Space) AddSession(ctx context.Context, agent string, device int64) (string, error) {
	token := newToken()
	now := time.Now().UnixMilli()
	_, err := s.db.ExecContext(ctx,
		"INSERT INTO sessions (space, token, agent, device, created, seen) VALUES (?, ?, ?, ?, ?, ?)",
		s.ID, hash(token), agent, sql.NullInt64{Int64: device, Valid: device != 0}, now, now)
	return token, err
}

// SessionByToken finds a login that is still good.
func (s *Store) SessionByToken(ctx context.Context, token string) (Session, error) {
	now := time.Now()
	var x Session
	err := s.db.QueryRowContext(ctx, "SELECT "+sessionColumns+" FROM sessions WHERE token = ? AND seen > ?",
		hash(token), now.Add(-SessionTTL).UnixMilli()).Scan(x.fields()...)
	if err == nil && now.Sub(x.Seen) >= seenEvery {
		x.Seen = now
		_, err = s.db.ExecContext(ctx, "UPDATE sessions SET seen = ? WHERE id = ?", now.UnixMilli(), x.ID)
	}
	return x, known(err)
}

// Sessions lists the browsers that are logged in, and clears out the old ones.
func (s *Space) Sessions(ctx context.Context) ([]Session, error) {
	old := time.Now().Add(-SessionTTL).UnixMilli()
	if _, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE seen <= ?", old); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT "+sessionColumns+" FROM sessions WHERE space = ? ORDER BY seen DESC", s.ID)
	return collect(rows, err, (*Session).fields)
}

// RemoveSession logs a browser out.
func (s *Space) RemoveSession(ctx context.Context, id int64) error {
	return changed(s.db.ExecContext(ctx, "DELETE FROM sessions WHERE space = ? AND id = ?", s.ID, id))
}

// NewCode makes a code that logs in once without a phone.
func (s *Space) NewCode(ctx context.Context) (string, error) {
	code := newToken()
	_, err := s.db.ExecContext(ctx, "INSERT INTO codes SELECT ?, id, ? FROM spaces WHERE id = ?",
		hash(code), time.Now().UnixMilli(), s.ID)
	return code, err
}

// UseCode gives the space of a code, which stops working.
func (s *Store) UseCode(ctx context.Context, code string) (*Space, error) {
	var space, created int64
	err := s.db.QueryRowContext(ctx, "DELETE FROM codes WHERE code = ? RETURNING space, created", hash(code)).
		Scan(&space, &created)
	if err == nil && time.Since(time.UnixMilli(created)) > codeTTL {
		err = ErrNotFound
	}
	return s.Space(space), known(err)
}

func known(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// PutSetting stores a value.
func (s *Space) PutSetting(ctx context.Context, key string, value []byte) error {
	_, err := s.db.ExecContext(ctx, "INSERT OR REPLACE INTO settings VALUES (?, ?, ?, ?)", s.ID, key, value, time.Now().UnixMilli())
	return err
}

// Setting reads a value.
func (s *Space) Setting(ctx context.Context, key string) ([]byte, error) {
	var value []byte
	err := s.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE space = ? AND key = ?", s.ID, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return value, err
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
