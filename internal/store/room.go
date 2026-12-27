package store

import (
	"context"
	"database/sql"
	"strings"
	"time"
	"unicode"
)

const emptyTTL = 30 * 24 * time.Hour

// SetMost sets how large the database may get, in bytes. Newcomers get in until it is half full.
func (s *Store) SetMost(most int64) { s.most = most }

// used is how much of that is in use.
func (s *Store) used(ctx context.Context, tx *sql.Tx) (int64, error) {
	var size int64
	err := tx.QueryRowContext(ctx, `SELECT (page_count - freelist_count) * page_size
		FROM pragma_page_count, pragma_freelist_count, pragma_page_size`).Scan(&size)
	return size, err
}

// DropEmpty deletes profiles without a run or a phone that nobody opened for a month.
func (s *Store) DropEmpty(ctx context.Context) (int64, error) {
	return count(s.db.ExecContext(ctx, `DELETE FROM spaces WHERE demo = 0 AND created <= ?1
		AND NOT EXISTS (SELECT 1 FROM runs WHERE space = spaces.id)
		AND NOT EXISTS (SELECT 1 FROM devices WHERE space = spaces.id)
		AND NOT EXISTS (SELECT 1 FROM sessions WHERE space = spaces.id AND seen > ?1)`, time.Now().Add(-emptyTTL).UnixMilli()))
}

// CleanName is a name on one line, without what a terminal or a browser takes for something else than text.
func CleanName(name string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case !unicode.IsPrint(r), r == unicode.ReplacementChar:
			return -1
		}
		return r
	}, name)), " ")
}
