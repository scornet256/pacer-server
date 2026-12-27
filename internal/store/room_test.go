package store

import (
	"errors"
	"testing"
	"time"
)

func TestTheDatabaseDoesNotGrowForever(t *testing.T) {
	s, space, _ := open(t)
	_, x := example(t)
	s.SetMost(1 << 10)
	if _, err := s.NewSpace(t.Context()); !errors.Is(err, ErrBusy) {
		t.Errorf("a newcomer in a full database: %v", err)
	}
	if err := space.SaveRun(t.Context(), x); !errors.Is(err, ErrFull) {
		t.Errorf("a run in a full database: %v", err)
	}
	s.SetMost(1 << 30)
	if err := space.SaveRun(t.Context(), x); err != nil {
		t.Error(err)
	}
	if _, err := s.NewSpace(t.Context()); err != nil {
		t.Errorf("a newcomer when there is room: %v", err)
	}
}

func TestDropEmpty(t *testing.T) {
	s, runs, _ := open(t)
	ctx := t.Context()
	_, x := example(t)
	if err := runs.SaveRun(ctx, x); err != nil {
		t.Fatal(err)
	}
	var spaces [4]*Space // with a phone, with a browser, nothing, and nothing but new
	for i := range spaces {
		var err error
		if spaces[i], err = s.NewSpace(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := spaces[0].AddDevice(ctx, "phone"); err != nil {
		t.Fatal(err)
	}
	if _, err := spaces[1].AddSession(ctx, "browser", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE spaces SET created = ? WHERE id <> ?", time.Now().Add(-emptyTTL-time.Hour).UnixMilli(), spaces[3].ID); err != nil {
		t.Fatal(err)
	}
	if n, err := s.DropEmpty(ctx); err != nil || n != 1 {
		t.Errorf("%d deleted, %v", n, err)
	}
	left, err := s.Spaces(ctx)
	if err != nil || len(left) != 4 {
		t.Errorf("left: %+v, %v", left, err)
	}
	for _, one := range left {
		if one.ID == spaces[2].ID {
			t.Error("the empty one is still there")
		}
	}
}

func TestCleanName(t *testing.T) {
	for name, want := range map[string]string{
		"evil\x1b[31mRED\x1b[0m\n1: 999 runs": "evil[31mRED[0m 1: 999 runs", " Simon's  Pixel 9 ": "Simon's Pixel 9",
		"a\u202eb\u009bc\xff": "abc", "téléfoon 📱": "téléfoon 📱", "\x07": "",
	} {
		if got := CleanName(name); got != want {
			t.Errorf("%q became %q", name, got)
		}
	}
}

// box looks sealed, and is about so many kB.
func box(size int) []byte {
	made := make([]byte, 29+size<<10)
	made[0] = 1
	return made
}

func TestAnotherNameNeedsRoomToo(t *testing.T) {
	s, space, _ := open(t)
	ctx := t.Context()
	_, x := example(t)
	x.Place = box(1)
	if err := space.SaveRun(ctx, x); err != nil {
		t.Fatal(err)
	}
	doc, err := x.Check()
	if err != nil {
		t.Fatal(err)
	}
	if err := space.SetPlace(ctx, doc.ID, box(4)); !errors.Is(err, ErrNotSealed) {
		t.Errorf("a box that is too large: %v", err)
	}
	s.SetMost(1 << 10)
	if err := space.SetPlace(ctx, doc.ID, box(3)); !errors.Is(err, ErrFull) {
		t.Errorf("a larger box in a full database: %v", err)
	}
	if err := space.SetPlace(ctx, doc.ID, box(1)); err != nil {
		t.Errorf("one of the same size: %v", err)
	}
	if err := space.SaveRun(ctx, x); err != nil {
		t.Errorf("the same run again: %v", err)
	}
	s.SetMost(1 << 30)
	if err := space.SetPlace(ctx, doc.ID, box(3)); err != nil {
		t.Errorf("when there is room: %v", err)
	}
	if err := space.SetPlace(ctx, "another", box(1)); !errors.Is(err, ErrNotFound) {
		t.Errorf("a run that is not there: %v", err)
	}
	x.Place = box(4)
	if err := space.SaveRun(ctx, x); !errors.Is(err, ErrNotSealed) {
		t.Errorf("a run with a box that is too large: %v", err)
	}
}

func TestAProfileHasSoManyRuns(t *testing.T) {
	s, space, _ := open(t)
	_, x := example(t)
	if _, err := s.db.Exec(`WITH RECURSIVE c(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM c WHERE i < ?)
		INSERT INTO runs (space, id, start, schedule, distance_m, run_distance_m, duration_s, moving_s, breaks, uploaded, place)
		SELECT ?, 'run-' || i, i, '', 1, 1, 1, 1, 0, 1, x'01' FROM c`, maxRuns, space.ID); err != nil {
		t.Fatal(err)
	}
	if err := space.SaveRun(t.Context(), x); !errors.Is(err, ErrFull) {
		t.Errorf("one more: %v", err)
	}
	if _, err := s.db.Exec("DELETE FROM runs WHERE id = 'run-1'"); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second time it takes its own place
		if err := space.SaveRun(t.Context(), x); err != nil {
			t.Error(err)
		}
	}
}

func TestWeight(t *testing.T) {
	_, space, _ := open(t)
	ctx := t.Context()
	_, x := example(t)
	x.Place = box(2)
	if err := space.SaveRun(ctx, x); err != nil {
		t.Fatal(err)
	}
	doc, err := x.Check()
	if err != nil {
		t.Fatal(err)
	}
	if runs, boxes, err := space.Weight(ctx); runs != 1 || boxes != len(x.Place) || err != nil {
		t.Errorf("%d runs of %d, %v", runs, boxes, err)
	}
	if open, route, err := space.RunWeight(ctx, doc.ID); open != len(x.Open) || route != len(x.Route) || err != nil {
		t.Errorf("open %d instead of %d, route %d instead of %d, %v", open, len(x.Open), route, len(x.Route), err)
	}
	if open, route, err := space.RunWeight(ctx, "another"); open != 0 || route != 0 || err != nil {
		t.Errorf("no run: %d, %d, %v", open, route, err)
	}
}
