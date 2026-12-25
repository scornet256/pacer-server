package web

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
)

const maxChoice = 4 << 20 // the ids of a hundred thousand runs

// number reads a count from the address, 0 when there is none.
func number(r *http.Request, name string) int {
	n, err := strconv.Atoi(r.FormValue(name))
	if err != nil {
		return 0
	}
	return max(0, n)
}

func (w *server) trash(rw http.ResponseWriter, r *http.Request) {
	rows, err := w.space(r).Trash(r.Context())
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	w.show(rw, r, http.StatusOK, "trash", page{Title: "Trash", Path: "~/runs/trash", Tab: "runs", Data: map[string]any{
		"Rows": rows, "Restored": number(r, "restored"), "Deleted": number(r, "deleted"),
	}})
}

// choice does something with the runs that were ticked, and goes to a page that tells how many there were.
func (w *server) choice(rw http.ResponseWriter, r *http.Request, next string,
	work func(context.Context, ...string) (int64, error),
) {
	r.Body = http.MaxBytesReader(rw, r.Body, maxChoice)
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "that did not arrive whole", http.StatusBadRequest)
		return
	}
	n, err := work(r.Context(), r.PostForm["run"]...)
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	http.Redirect(rw, r, fmt.Sprintf("%s=%d", next, n), http.StatusSeeOther)
}

func (w *server) toTrash(rw http.ResponseWriter, r *http.Request) {
	w.choice(rw, r, "/runs?trashed", w.space(r).ToTrash)
}

func (w *server) fromTrash(rw http.ResponseWriter, r *http.Request) {
	w.choice(rw, r, "/runs/trash?restored", w.space(r).FromTrash)
	w.added() // the weather may be missing
}

func (w *server) erase(rw http.ResponseWriter, r *http.Request) {
	w.choice(rw, r, "/runs/trash?deleted", w.space(r).Erase)
}

func (w *server) emptyTrash(rw http.ResponseWriter, r *http.Request) {
	n, err := w.space(r).EmptyTrash(r.Context())
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	http.Redirect(rw, r, fmt.Sprintf("/runs/trash?deleted=%d", n), http.StatusSeeOther)
}

// deleteProfile removes the space with everything in it, also this login.
func (w *server) deleteProfile(rw http.ResponseWriter, r *http.Request) {
	space := w.space(r)
	if err := space.Remove(r.Context()); err != nil {
		w.fail(rw, r, err)
		return
	}
	slog.Info("profile deleted", "profile", space.ID)
	w.cookie(rw, sessionCookie, "", 0)
	next := "/login?profile=deleted"
	if login(r).Demo {
		next = "/login" // nothing of anyone was deleted
	}
	http.Redirect(rw, r, next, http.StatusSeeOther)
}
