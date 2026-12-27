package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"git.simoncor.net/golang/pacer-server/internal/demo"
)

// Everyone who looks around gets a space with the demo runs, to try everything on. The runs are not in there: they are
// the same for everyone.
const (
	demoTTL      = 24 * time.Hour   // after the last visit
	maxDemos     = 200              // more, and the one that was not used for longest makes way,
	demoIdle     = 15 * time.Minute // unless it was used just now
	maxDemoSpace = 20 << 20         // packed, for what is imported
)

// NewDemo makes a space with the demo runs.
func (s *Store) NewDemo(ctx context.Context) (*Space, error) {
	now := time.Now()
	runs, err := demo.Runs(now)
	if err != nil {
		return nil, err
	}
	space := s.Space(0)
	return space, s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM spaces WHERE id IN (SELECT id FROM spaces WHERE demo = 1
			ORDER BY coalesce((SELECT max(seen) FROM sessions WHERE space = spaces.id), created) DESC LIMIT -1 OFFSET ?1)
			AND coalesce((SELECT max(seen) FROM sessions WHERE space = spaces.id), created) < ?2`,
			maxDemos-1, now.Add(-demoIdle).UnixMilli()); err != nil {
			return err
		}
		var open int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM spaces WHERE demo = 1").Scan(&open); err != nil {
			return err
		}
		if open >= maxDemos {
			return ErrBusy
		}
		if err := tx.QueryRowContext(ctx, "INSERT INTO spaces (created, demo) VALUES (?, 1) RETURNING id", now.UnixMilli()).
			Scan(&space.ID); err != nil {
			return err
		}
		for _, r := range runs {
			if err := space.addDemo(ctx, tx, r); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Space) addDemo(ctx context.Context, tx *sql.Tx, r demo.Run) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO runs (space, id, start, schedule, distance_m, run_distance_m,
		duration_s, moving_s, breaks, uploaded, place, demo) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1)`,
		s.ID, r.ID, r.StartTime.UnixMilli(), r.Schedule, r.Summary.DistanceM, r.Summary.RunDistanceM,
		r.Summary.DurationS, r.Summary.MovingS, r.Summary.Breaks, time.Now().UnixMilli(), r.Place)
	return err
}

// DropDemos deletes the spaces of who stopped looking around.
func (s *Store) DropDemos(ctx context.Context) (int64, error) {
	return count(s.db.ExecContext(ctx, `DELETE FROM spaces WHERE demo = 1 AND created <= ?1
		AND NOT EXISTS (SELECT 1 FROM sessions WHERE space = spaces.id AND seen > ?1)`, time.Now().Add(-demoTTL).UnixMilli()))
}

// isDemo tells whether this is the space of someone who looks around.
func (s *Space) isDemo(ctx context.Context) (bool, error) {
	var is bool
	err := s.db.QueryRowContext(ctx, "SELECT demo FROM spaces WHERE id = ?", s.ID).Scan(&is)
	return is, known(err)
}

// most is how much fits in the space.
func (s *Space) most(ctx context.Context, tx *sql.Tx) (int64, error) {
	var is bool
	err := tx.QueryRowContext(ctx, "SELECT demo FROM spaces WHERE id = ?", s.ID).Scan(&is)
	if is {
		return maxDemoSpace, err
	}
	return maxSpace, known(err)
}

// importDemo puts a demo run back; false when it is not one of ours.
func (s *Space) importDemo(ctx context.Context, id string) (bool, error) {
	r, err := demo.Find(id)
	if errors.Is(err, demo.ErrUnknown) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return true, s.tx(ctx, func(tx *sql.Tx) error { return s.addDemo(ctx, tx, r) })
}
