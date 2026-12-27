package web

import (
	"net/http"
	"sync"
	"time"

	"git.simoncor.net/golang/pacer-server/internal/store"
)

// Behind a proxy every visitor can have the same address, so limits per address belong there. These protect the server
// itself.
const (
	uploadsAtOnce = 8 // of a profile; the website sends 4 at a time and the app 1
	readAtOnce    = 4 // runs that are taken apart at the same time, as a long one takes some memory
	demosAtOnce   = 30
	demoEvery     = 2 * time.Second // after those
)

// limits counts what goes on.
type limits struct {
	reading chan struct{}

	mu      sync.Mutex
	uploads map[int64]int
	demos   float64 // that can start now
	since   time.Time
	now     func() time.Time
}

func newLimits() *limits {
	return &limits{
		reading: make(chan struct{}, readAtOnce), uploads: map[int64]int{}, demos: demosAtOnce, since: time.Now(), now: time.Now,
	}
}

// upload tells whether a profile may send one more now; call done when it is in.
func (l *limits) upload(space int64) (done func(), ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.uploads[space] >= uploadsAtOnce {
		return nil, false
	}
	l.uploads[space]++
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.uploads[space]--; l.uploads[space] == 0 {
			delete(l.uploads, space)
		}
	}, true
}

// demo tells whether one more can start.
func (l *limits) demo() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.demos = min(demosAtOnce, l.demos+now.Sub(l.since).Seconds()/demoEvery.Seconds())
	l.since = now
	if l.demos < 1 {
		return false
	}
	l.demos--
	return true
}

// turn waits until there is room to take a run apart; false when the visitor is gone before that.
func (l *limits) turn(r *http.Request) (done func(), ok bool) {
	select {
	case l.reading <- struct{}{}:
		return func() { <-l.reading }, true
	case <-r.Context().Done():
		return nil, false
	}
}

// uploading lets a profile send only so many runs at once.
func (w *server) uploading(rw http.ResponseWriter, space int64) (done func(), ok bool) {
	if done, ok = w.limits.upload(space); !ok {
		apiFail(rw, store.ErrBusy)
	}
	return done, ok
}
