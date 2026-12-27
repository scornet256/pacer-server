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
