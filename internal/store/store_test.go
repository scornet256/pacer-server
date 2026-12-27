package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// A database from before there were spaces keeps everything, in the first space.
func TestFromBeforeSpaces(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pacer.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{migrations[0], migrations[1], `
INSERT INTO runs VALUES ('a', 1, '', '', 1000, 900, 60, 50, 0, '', 1, x'00'), ('b', 2, '', '', 500, 500, 60, 50, 0, '', 1, x'00');
INSERT INTO weather VALUES ('b', '{"tempC":4}');
INSERT INTO deleted_runs VALUES ('c', 1);
INSERT INTO devices VALUES (4, 'Edge', '` + hash("key") + `', 1, 1);
INSERT INTO sessions VALUES (5, '` + hash("cookie") + `', 'Firefox', 4, 1, 9e15);
INSERT INTO settings VALUES ('units', CAST('{"imperial":true}' AS BLOB), 1), ('setup-code', x'00', 1);
PRAGMA user_version = 2;`} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second time there is nothing left to do
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		ctx := t.Context()
		device, err := s.DeviceByToken(ctx, "key")
		if err != nil || device.ID != 4 || device.Space != 1 || device.Away {
			t.Errorf("phone: %+v, %v", device, err)
		}
		if x, err := s.SessionByToken(ctx, "cookie"); err != nil || x.ID != 5 || x.Space != 1 {
			t.Errorf("browser: %+v, %v", x, err)
		}
		space := s.Space(1)
		if rows, err := space.Runs(ctx); err != nil || len(rows) != 2 || rows[0].ID != "b" || rows[1].DistanceM != 1000 {
			t.Errorf("runs: %+v, %v", rows, err)
		}
		var weather string
		if err := s.db.QueryRow("SELECT group_concat(id || coalesce(weather, '-') ORDER BY id) FROM readable JOIN runs ON n = run").
			Scan(&weather); err != nil || weather != `a-,b{"tempC":4}` {
			t.Errorf("weather: %s, %v", weather, err)
		}
		if u, err := space.Units(ctx); err != nil || !u.Imperial {
			t.Errorf("units: %+v, %v", u, err)
		}
		var documents string
		if err := s.db.QueryRow(`SELECT group_concat(id || hex(document) ORDER BY id) FROM documents JOIN runs ON n = run`).
			Scan(&documents); err != nil || documents != "a00,b00" {
			t.Errorf("documents: %s, %v", documents, err)
		}
		var kept int
		if err := s.db.QueryRow(`SELECT (SELECT count(*) FROM deleted_runs WHERE space = 1 AND id = 'c')
			+ (SELECT count(*) FROM settings) + (SELECT count(*) FROM pragma_foreign_key_check)`).Scan(&kept); err != nil || kept != 2 {
			t.Errorf("the rest: %d, %v", kept, err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNoSpaceInAnEmptyDatabase(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "pacer.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if spaces, err := s.Spaces(t.Context()); err != nil || len(spaces) != 0 {
		t.Errorf("got %+v, %v", spaces, err)
	}
}

func TestTrashIsKeptThirtyDays(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "pacer.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	ctx, day := t.Context(), 24*time.Hour
	space, err := s.NewSpace(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for id, trashed := range map[string]any{
		"kept": nil, "fresh": now.Add(-29 * day).UnixMilli(), "old": now.Add(-30*day - time.Minute).UnixMilli(),
	} {
		if _, err := s.db.Exec(`INSERT INTO runs (space, id, start, schedule, distance_m, run_distance_m, duration_s,
			moving_s, breaks, uploaded, trashed) VALUES (?, ?, 1, '', 1, 1, 1, 1, 0, 1, ?)`,
			space.ID, id, trashed); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec("INSERT INTO documents (run, document) SELECT n, x'00' FROM runs"); err != nil {
		t.Fatal(err)
	}
	if n, err := s.EraseOld(ctx); err != nil || n != 1 {
		t.Errorf("erased %d, %v", n, err)
	}
	if trash, err := space.Trash(ctx); err != nil || len(trash) != 1 || trash[0].ID != "fresh" || trash[0].DaysLeft() != 1 {
		t.Errorf("trash: %+v, %v", trash, err)
	}
	if runs, err := space.Runs(ctx); err != nil || len(runs) != 1 || runs[0].ID != "kept" {
		t.Errorf("runs: %+v, %v", runs, err)
	}
	if n, err := space.Count(ctx); err != nil || n != 1 {
		t.Errorf("counted %d, %v", n, err)
	}
	var documents int
	if err := s.db.QueryRow("SELECT count(*) FROM documents").Scan(&documents); err != nil || documents != 2 {
		t.Errorf("%d documents are left, %v", documents, err)
	}
	var remembered string
	if err := s.db.QueryRow("SELECT id FROM deleted_runs").Scan(&remembered); err != nil || remembered != "old" {
		t.Errorf("remembered %q, %v", remembered, err)
	}
}

func TestSeenIsKeptPerMinute(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "pacer.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	ctx := t.Context()
	space, err := s.NewSpace(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, phone, err := space.AddDevice(ctx, "phone")
	if err != nil {
		t.Fatal(err)
	}
	browser, err := space.AddSession(ctx, "browser", 0)
	if err != nil {
		t.Fatal(err)
	}
	visit := map[string]func() error{
		"devices":  func() error { _, err := s.DeviceByToken(ctx, phone); return err },
		"sessions": func() error { _, err := s.SessionByToken(ctx, browser); return err },
	}
	for table, visit := range visit {
		for _, c := range []struct {
			before time.Duration
			writes bool
		}{{10 * time.Second, false}, {2 * time.Minute, true}} {
			before := time.Now().Add(-c.before).UnixMilli()
			if _, err := s.db.Exec("UPDATE "+table+" SET seen = ?", before); err != nil {
				t.Fatal(err)
			}
			if err := visit(); err != nil {
				t.Fatal(err)
			}
			var seen int64
			if err := s.db.QueryRow("SELECT seen FROM " + table).Scan(&seen); err != nil || (seen != before) != c.writes {
				t.Errorf("%s after %v: written is %v, %v", table, c.before, seen != before, err)
			}
		}
	}
	if _, err := s.db.Exec("UPDATE sessions SET seen = ?", time.Now().Add(-SessionTTL).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionByToken(ctx, browser); !errors.Is(err, ErrNotFound) {
		t.Errorf("an old login still works: %v", err)
	}
}
