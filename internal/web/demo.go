package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"git.simoncor.net/golang/pacer-server/internal/store"
)

// demo is for who wants to look around first: it logs the browser in to a space of its own, full of made-up runs.
func (w *server) demo(rw http.ResponseWriter, r *http.Request) {
	if w.session(r).ID == 0 {
		if !w.limits.demo() {
			w.fail(rw, r, store.ErrBusy)
			return
		}
		space, err := w.store.NewDemo(r.Context())
		if err == nil {
			err = w.startSession(rw, r, space.ID, 0)
		}
		if err != nil {
			w.fail(rw, r, err)
			return
		}
		slog.Info("demo started", "profile", space.ID)
	}
	http.Redirect(rw, r, "/", http.StatusSeeOther)
}

// real keeps a demo away from what needs a phone: that starts on the login page, as for everyone who is new.
func (w *server) real(next http.HandlerFunc) http.HandlerFunc {
	return func(rw http.ResponseWriter, r *http.Request) {
		if login(r).Demo {
			http.Redirect(rw, r, "/login", http.StatusSeeOther)
			return
		}
		next(rw, r)
	}
}

// leaveDemo deletes the demo this browser was in, if it was in one.
func (w *server) leaveDemo(r *http.Request) {
	old := w.session(r)
	if !old.Demo {
		return
	}
	if err := w.store.Space(old.Space).Remove(context.WithoutCancel(r.Context())); err != nil && !errors.Is(err, store.ErrNotFound) {
		slog.Error("deleting a demo failed", "error", err)
	}
}
