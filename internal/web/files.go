package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"git.simoncor.net/golang/pacer-server/internal/store"
)

const (
	maxImport  = 256 << 20 // a thousand runs or so
	maxRestore = 64 << 20  // from someone who is not logged in
)

func (w *server) added() {
	if w.Added != nil {
		w.Added()
	}
}

func (w *server) export(rw http.ResponseWriter, r *http.Request) {
	name := "pacer-runs-" + time.Now().In(w.Zone).Format(time.DateOnly) + ".json"
	rw.Header().Set("Content-Type", "application/json")
	rw.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	if err := w.space(r).Export(r.Context(), rw, w.Version); err != nil {
		// Part of the file is out already: breaking off is the only way to say it is not whole.
		slog.Error("export failed", "error", err)
		panic(http.ErrAbortHandler)
	}
}

func (w *server) importRuns(rw http.ResponseWriter, r *http.Request) {
	most := int64(maxImport)
	if login(r).Demo { // that is a stranger too
		if !w.restoring.TryLock() {
			w.imported(rw, r, store.Imported{}, store.ErrBusy)
			return
		}
		defer w.restoring.Unlock()
		most = maxRestore
	}
	r.Body = http.MaxBytesReader(rw, r.Body, most)
	file, _, err := r.FormFile("file")
	if err != nil {
		w.imported(rw, r, store.Imported{}, errBroken)
		return
	}
	defer func() {
		_ = file.Close()
		_ = r.MultipartForm.RemoveAll()
	}()
	bundle, err := store.ReadBundle(file, most)
	if err != nil {
		w.imported(rw, r, store.Imported{}, err)
		return
	}
	done, err := w.space(r).Import(r.Context(), bundle)
	w.imported(rw, r, done, err)
}

var errBroken = errors.New("the file did not arrive whole")

// imported goes to the settings, which tell how it went.
func (w *server) imported(rw http.ResponseWriter, r *http.Request, done store.Imported, err error) {
	if done.Added > 0 {
		w.added()
	}
	result := fmt.Sprintf("%d.%d.%d", done.Added, done.Known, done.Refused)
	if done.Units {
		result += ".units"
	}
	if done.Demo > 0 {
		result += ".demo"
	}
	if err != nil {
		if result = importProblem(err); result == "" {
			w.fail(rw, r, err)
			return
		}
	}
	http.Redirect(rw, r, "/settings?import="+result, http.StatusSeeOther)
}

// importProblem is a word for what is wrong with a file, empty when it is not the file.
func importProblem(err error) string {
	var large *http.MaxBytesError
	switch {
	case errors.Is(err, store.ErrNotPacer):
		return "other"
	case errors.Is(err, store.ErrOnlyDemo):
		return "demo"
	case errors.Is(err, errBroken), errors.Is(err, store.ErrDamaged), errors.Is(err, io.ErrUnexpectedEOF), errors.As(err, &large):
		return "broken"
	case errors.Is(err, store.ErrFull):
		return "full"
	case errors.Is(err, store.ErrBusy):
		return "busy"
	default:
		return ""
	}
}

// importMessage is the text for the result that imported puts in the address.
func importMessage(result string) string {
	switch result {
	case "":
		return ""
	case "other":
		return "That is not a Pacer export."
	case "demo":
		return "That file has only demo runs. To see those, look around with the demo."
	case "broken":
		return "That file did not arrive whole, or is too large."
	case "full":
		return "There is no room for all of these runs."
	case "busy":
		return "The server is busy with other newcomers. Try again later."
	}
	result, demo := strings.CutSuffix(result, ".demo")
	result, units := strings.CutSuffix(result, ".units")
	var done store.Imported
	if n, err := fmt.Sscanf(result, "%d.%d.%d", &done.Added, &done.Known, &done.Refused); n != 3 || err != nil {
		return ""
	}
	parts := []string{fmt.Sprintf("%d imported", done.Added)}
	if done.Known > 0 {
		parts = append(parts, fmt.Sprintf("%d already here", done.Known))
	}
	if done.Refused > 0 {
		parts = append(parts, fmt.Sprintf("%d could not be read", done.Refused))
	}
	message := "Runs: " + strings.Join(parts, ", ") + "."
	if units {
		message += " The units are now as in the file."
	}
	if demo {
		message += " Demo runs were left out."
	}
	return message
}

// restore is for who has a file but no phone: it makes a space with those runs, and logs the browser in to it. This is
// open to everyone, so nothing is stored before the file turns out to have runs.
func (w *server) restore(rw http.ResponseWriter, r *http.Request) {
	if found := w.session(r); found.ID != 0 && !found.Demo {
		http.Redirect(rw, r, "/settings", http.StatusSeeOther)
		return
	}
	space, done, err := w.restored(rw, r)
	if err == nil {
		err = w.startSession(rw, r, space.ID, 0)
	}
	if err != nil {
		problem := importProblem(err)
		if problem == "" {
			w.fail(rw, r, err)
			return
		}
		http.Redirect(rw, r, "/login?import="+problem, http.StatusSeeOther)
		return
	}
	slog.Info("profile made from a file", "profile", space.ID, "runs", done.Added)
	w.imported(rw, r, done, nil)
}

func (w *server) restored(rw http.ResponseWriter, r *http.Request) (*store.Space, store.Imported, error) {
	var none store.Imported
	if open, err := w.newcomers(r.Context()); err != nil {
		return nil, none, err
	} else if !open || !w.restoring.TryLock() {
		return nil, none, store.ErrBusy
	}
	defer w.restoring.Unlock()
	r.Body = http.MaxBytesReader(rw, r.Body, maxRestore)
	file, _, err := r.FormFile("file")
	if err != nil {
		return nil, none, errBroken
	}
	defer func() {
		_ = file.Close()
		_ = r.MultipartForm.RemoveAll()
	}()
	bundle, err := store.ReadBundle(file, maxRestore)
	if err != nil {
		return nil, none, err
	}
	if err := bundle.HasRuns(); err != nil {
		return nil, none, err
	}
	space, err := w.store.NewSpace(r.Context())
	if err != nil {
		return nil, none, err
	}
	done, err := space.Import(r.Context(), bundle)
	if err != nil {
		// Not on the request: that may be what ended.
		return nil, none, errors.Join(err, space.Remove(context.WithoutCancel(r.Context())))
	}
	return space, done, nil
}
