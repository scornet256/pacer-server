package web

import (
	"io"
	"net/http"
	"sync"
	"time"

	"git.simoncor.net/golang/pacer-server/internal/store"
)

// Behind a proxy every visitor can have the same address, so limits per address belong there. These protect the server
// itself.
const (
	workAtOnce    = 8         // uploads and large answers of a profile; the website sends 4 at a time and the app 1
	readAtOnce    = 4         // runs and lists that are taken apart at the same time, as a long one takes some memory
	exportsAtOnce = 8         // of everyone
	memory        = 128 << 20 // for what is on its way in or out
	demosAtOnce   = 30
	demoEvery     = 2 * time.Second // after those
)

// limits counts what goes on.
type limits struct {
	reading chan struct{}
	exports chan struct{}

	mu    sync.Mutex
	work  map[int64]int
	held  int64
	demos float64 // that can start now
	since time.Time
	now   func() time.Time
}

func newLimits() *limits {
	return &limits{
		reading: make(chan struct{}, readAtOnce), exports: make(chan struct{}, exportsAtOnce), work: map[int64]int{},
		demos: demosAtOnce, since: time.Now(), now: time.Now,
	}
}

// start tells whether a profile may have one more thing done now; call done when it is.
func (l *limits) start(space int64) (done func(), ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.work[space] >= workAtOnce {
		return nil, false
	}
	l.work[space]++
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.work[space]--; l.work[space] == 0 {
			delete(l.work, space)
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

// hold takes n bytes of the memory there is for everyone; false when that is in use. Give them back with -n.
func (l *limits) hold(n int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n > 0 && l.held+int64(n) > memory {
		return false
	}
	l.held += int64(n)
	return true
}

// held counts what comes in as it comes in, so somebody who sends slowly holds only little.
type held struct {
	io.Reader

	limits *limits
	size   int
}

func (h *held) Read(p []byte) (int, error) {
	n, err := h.Reader.Read(p)
	if n > 0 {
		if !h.limits.hold(n) {
			return 0, store.ErrBusy
		}
		h.size += n
	}
	return n, err
}

func (h *held) done() { h.limits.hold(-h.size) }

// later keeps an answer until it is whole.
type later struct {
	http.ResponseWriter

	status int
	body   []byte
}

func (l *later) WriteHeader(status int) { l.status = status }

func (l *later) Write(p []byte) (int, error) {
	l.body = append(l.body, p...)
	return len(p), nil
}

// heavy is for answers that can be large: only a few are made at a time, and they go out when that is over. So a slow
// visitor does not keep others waiting. The memory is taken before the work starts, as after it the harm is done.
func (w *server) heavy(rw http.ResponseWriter, r *http.Request, space int64, refuse func(error), work func(http.ResponseWriter)) {
	done, ok := w.limits.start(space)
	if !ok {
		refuse(store.ErrBusy)
		return
	}
	defer done()
	turn, ok := w.limits.turn(r)
	if !ok {
		return
	}
	needs, err := w.needs(r, space)
	if err == nil && !w.limits.hold(needs) {
		err = store.ErrBusy
	}
	if err != nil {
		turn()
		refuse(err)
		return
	}
	out := &later{ResponseWriter: rw, status: http.StatusOK}
	func() {
		defer turn()
		defer func() { w.limits.hold(min(0, len(out.body)-needs)) }() // what goes out is what stays in memory
		work(out)
	}()
	defer w.limits.hold(-min(needs, len(out.body)))
	rw.WriteHeader(out.status)
	_, _ = rw.Write(out.body)
}

// needs estimates the memory for a page or answer of a profile. The largest profile there can be fits, on its own.
func (w *server) needs(r *http.Request, space int64) (int, error) {
	if id := r.PathValue("id"); id != "" {
		open, route, err := w.store.Space(space).RunWeight(r.Context(), id)
		return min(memory, 1<<20+4*open+3*route), err
	}
	runs, boxes, err := w.store.Space(space).Weight(r.Context())
	return min(memory, 64<<10+runs<<10+3*boxes), err
}

// list is for requests with the ids of many runs: they count for the profile and for the memory there is.
func (w *server) list(next http.HandlerFunc) http.HandlerFunc {
	return func(rw http.ResponseWriter, r *http.Request) {
		done, ok := w.limits.start(login(r).Space)
		if !ok {
			w.fail(rw, r, store.ErrBusy)
			return
		}
		defer done()
		body := &held{Reader: http.MaxBytesReader(rw, r.Body, maxChoice), limits: w.limits}
		defer body.done()
		r.Body = io.NopCloser(body)
		next(rw, r)
	}
}

func (w *server) heavyPage(next http.HandlerFunc) http.HandlerFunc {
	return func(rw http.ResponseWriter, r *http.Request) {
		w.heavy(rw, r, login(r).Space, func(err error) { w.fail(rw, r, err) }, func(out http.ResponseWriter) { next(out, r) })
	}
}

func (w *server) heavyCall(next func(http.ResponseWriter, *http.Request, phone)) func(http.ResponseWriter, *http.Request, phone) {
	return func(rw http.ResponseWriter, r *http.Request, p phone) {
		w.heavy(rw, r, p.ID, func(err error) { apiFail(rw, err) }, func(out http.ResponseWriter) { next(out, r, p) })
	}
}
