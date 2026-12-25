package demo

import (
	"testing"
	"time"

	"git.simoncor.net/golang/pacer-server/internal/run"
)

func TestRunsFollowTheCalendar(t *testing.T) {
	for _, text := range []string{"2026-12-25T12:00:00Z", "2027-01-01T00:00:00Z", "2027-07-01T09:00:00Z", "2032-12-31T23:00:00Z"} {
		now, err := time.Parse(time.RFC3339, text)
		if err != nil {
			t.Fatal(err)
		}
		runs, err := Runs(now)
		if err != nil {
			t.Fatal(err)
		}
		if len(runs) < 55 {
			t.Fatalf("%d runs", len(runs))
		}
		weeks, ids := map[int]int{}, map[string]bool{}
		for _, r := range runs {
			_, week := r.StartTime.ISOWeek()
			weeks[week]++
			ids[r.ID] = true
			if age := now.Sub(r.EndTime); age < 0 || age > 372*24*time.Hour {
				t.Errorf("%s: %s %s is %s ago", text, r.ID, r.Name, age)
			}
			if r.Name == "New York City Marathon" && r.StartTime.Weekday() != time.Sunday {
				t.Errorf("the marathon is on a %s", r.StartTime.Weekday())
			}
		}
		if len(ids) != len(runs) {
			t.Error("two runs with the same id")
		}
		for week, n := range weeks {
			if n > 2 {
				t.Errorf("%d runs in week %d", n, week)
			}
		}
	}
}

func TestDocumentMatchesTheList(t *testing.T) {
	runs, err := Runs(time.Date(2028, 3, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range runs {
		raw, err := Document(r.ID)
		if err != nil {
			t.Fatal(err)
		}
		d, err := run.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		last := d.Segments[len(d.Segments)-1]
		if d.ID != r.ID || !d.StartTime.Equal(r.StartTime) || !last.EndTime.Equal(r.EndTime) || !d.Demo {
			t.Errorf("%s is not the same run in the list", r.ID)
		}
	}
	for _, id := range []string{"", "x", "00000000-2026-4000-a000-000000000000", "00000000-abcd-4000-a000-000000000000"} {
		if _, err := Document(id); err == nil {
			t.Errorf("%q has a document", id)
		}
	}
}
