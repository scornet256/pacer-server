package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"git.simoncor.net/golang/pacer-server/internal/run"
	"git.simoncor.net/golang/pacer-server/internal/store"
)

// A backup file is readable, and the server is not to see what tells a place. So files.js opens and makes them, in the
// browser; here is what it needs for that.

func (w *server) export(rw http.ResponseWriter, r *http.Request) {
	select {
	case w.limits.exports <- struct{}{}:
		defer func() { <-w.limits.exports }()
	default:
		w.fail(rw, r, store.ErrBusy)
		return
	}
	rw.Header().Set("Content-Type", "application/json")
	if err := w.space(r).Export(r.Context(), rw, w.Version); err != nil {
		// Part of it is out already: breaking off is the only way to say it is not whole.
		slog.Error("export failed", "error", err)
		panic(http.ErrAbortHandler)
	}
}

// prepareImport hears which runs are in a file, and tells which of those it wants.
func (w *server) prepareImport(rw http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(rw, r.Body, maxChoice)
	var body struct {
		IDs   []string        `json:"ids"`
		Units json.RawMessage `json:"units"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		problem(rw, http.StatusBadRequest, "bad_request", "that is not a list of runs")
		return
	}
	for _, id := range body.IDs {
		if !run.ValidID(id) {
			problem(rw, http.StatusUnprocessableEntity, "bad_run", "that is not the id of a run")
			return
		}
	}
	want, err := w.space(r).Import(r.Context(), body.IDs, body.Units)
	if err != nil {
		apiFail(rw, err)
		return
	}
	answer(rw, http.StatusOK, want)
}

func (w *server) importRun(rw http.ResponseWriter, r *http.Request) {
	w.sealed(rw, r, login(r).Space, func(x *store.Sealed) error { return w.space(r).SaveRun(r.Context(), x) })
}

// sealedRun gives a run to the browser, for a file with only that one.
func (w *server) sealedRun(rw http.ResponseWriter, r *http.Request) {
	x, err := w.space(r).Run(r.Context(), r.PathValue("id"))
	if err != nil {
		apiFail(rw, err)
		return
	}
	answer(rw, http.StatusOK, x)
}

// place takes the box with another name in it.
func (w *server) place(rw http.ResponseWriter, r *http.Request) {
	body, ok := small[struct {
		Place []byte `json:"place"`
	}](rw, r)
	if ok {
		done(rw, w.space(r).SetPlace(r.Context(), r.PathValue("id"), body.Place))
	}
}

func done(rw http.ResponseWriter, err error) {
	if err != nil {
		apiFail(rw, err)
		return
	}
	rw.WriteHeader(http.StatusNoContent)
}

// importMessage is the text for the result that files.js puts in the address.
func importMessage(result string) string {
	switch result {
	case "":
		return ""
	case "other":
		return "That is not a Pacer export."
	case "demo":
		return "That file has only demo runs. To see those, look around with the demo."
	case "broken":
		return "That file is damaged, or did not arrive whole."
	case "full":
		return "There is no room for all of these runs."
	case "busy":
		return "The server is busy with other newcomers. Try again later."
	}
	result, demo := strings.CutSuffix(result, ".demo")
	result, units := strings.CutSuffix(result, ".units")
	var added, known, refused int
	if n, err := fmt.Sscanf(result, "%d.%d.%d", &added, &known, &refused); n != 3 || err != nil {
		return ""
	}
	parts := []string{fmt.Sprintf("%d imported", added)}
	if known > 0 {
		parts = append(parts, fmt.Sprintf("%d already here", known))
	}
	if refused > 0 {
		parts = append(parts, fmt.Sprintf("%d could not be read", refused))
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

// restore is for who has a file but no phone: it makes a profile for the key that the browser made, and logs it in. The
// browser looks first whether there are runs in the file.
func (w *server) restore(rw http.ResponseWriter, r *http.Request) {
	body, ok := small[struct {
		Proof string `json:"proof"`
	}](rw, r)
	if !ok {
		return
	}
	if !isProof(body.Proof) {
		problem(rw, http.StatusBadRequest, "bad_request", "that is not a proof")
		return
	}
	open, err := w.newcomers(r.Context())
	if err == nil && !open {
		err = store.ErrBusy
	}
	var space *store.Space
	if err == nil {
		space, err = w.store.NewSpace(r.Context())
	}
	if err != nil {
		apiFail(rw, err)
		return
	}
	if err = space.SetProof(r.Context(), body.Proof); err == nil {
		err = w.startSession(rw, r, space.ID, 0)
	}
	if err != nil {
		apiFail(rw, errors.Join(err, space.Remove(r.Context())))
		return
	}
	slog.Info("profile made for a file", "profile", space.ID)
	rw.WriteHeader(http.StatusNoContent)
}
