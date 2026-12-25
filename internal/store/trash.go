package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// TrashTTL is how long a run stays in the trash.
const TrashTTL = 30 * 24 * time.Hour

// Trashed is a run in the trash.
type Trashed struct {
	Row

	At time.Time
}

// DaysLeft until it is deleted for good, rounded up.
func (t Trashed) DaysLeft() int {
	return max(0, int((time.Until(t.At.Add(TrashTTL))+24*time.Hour-1)/(24*time.Hour)))
}

// Trash lists the runs in it, the last one that was thrown away first.
func (s *Space) Trash(ctx context.Context) ([]Trashed, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, start, schedule, distance_m, run_distance_m, duration_s, moving_s,
		outline, name, demo, coalesce(country, ''), trashed FROM runs WHERE space = ? AND trashed IS NOT NULL ORDER BY trashed DESC, start DESC`, s.ID)
	return collect(rows, err, func(t *Trashed) []any {
		return []any{
			&t.ID, millis{&t.Start}, &t.Schedule, &t.DistanceM, &t.RunDistanceM, &t.DurationS, &t.MovingS, &t.Outline,
			&t.Name, &t.Demo, &t.Country, millis{&t.At},
		}
	})
}

const chosen = " AND id IN (SELECT value FROM json_each(?))"

// ToTrash throws runs away, for now. It tells how many there were.
func (s *Space) ToTrash(ctx context.Context, ids ...string) (int64, error) {
	return count(s.db.ExecContext(ctx, "UPDATE runs SET trashed = ? WHERE space = ? AND trashed IS NULL"+chosen,
		time.Now().UnixMilli(), s.ID, list(ids)))
}

// FromTrash puts runs back.
func (s *Space) FromTrash(ctx context.Context, ids ...string) (int64, error) {
	return count(s.db.ExecContext(ctx, "UPDATE runs SET trashed = NULL WHERE space = ? AND trashed IS NOT NULL"+chosen,
		s.ID, list(ids)))
}

// Erase deletes runs in the trash for good.
func (s *Space) Erase(ctx context.Context, ids ...string) (int64, error) {
	return s.erase(ctx, "space = ?"+chosen, s.ID, list(ids))
}

// EmptyTrash deletes everything in it for good.
func (s *Space) EmptyTrash(ctx context.Context) (int64, error) {
	return s.erase(ctx, "space = ?", s.ID)
}

// EraseOld deletes what was in the trash of anyone for long enough.
func (s *Store) EraseOld(ctx context.Context) (int64, error) {
	return s.erase(ctx, "trashed <= ?", time.Now().Add(-TrashTTL).UnixMilli())
}

// erase remembers which runs they were, so a phone that still has them does not bring them back.
func (s *Store) erase(ctx context.Context, which string, args ...any) (erased int64, err error) {
	which = " FROM runs WHERE trashed IS NOT NULL AND " + which
	err = s.tx(ctx, func(tx *sql.Tx) error {
		//nolint:gosec // only fixed text from this file, the values are arguments
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO deleted_runs SELECT space, id, unixepoch() * 1000"+which,
			args...); err != nil {
			return err
		}
		erased, err = count(tx.ExecContext(ctx, "DELETE"+which, args...))
		return err
	})
	return erased, err
}

func list(ids []string) string {
	raw, _ := json.Marshal(ids) // strings always work
	return string(raw)
}

func count(res sql.Result, err error) (int64, error) {
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
