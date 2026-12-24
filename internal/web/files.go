package web

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"git.simoncor.net/simon/pacer-server/internal/store"
)

const maxImport = 256 << 20 // a thousand runs or so

func (w *server) added() {
	if w.Added != nil {
		w.Added()
	}
}

func (w *server) export(rw http.ResponseWriter, r *http.Request) {
	name := "pacer-runs-" + time.Now().In(w.Zone).Format(time.DateOnly) + ".json"
	rw.Header().Set("Content-Type", "application/json")
	rw.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	if err := w.store.Export(r.Context(), rw, w.Version); err != nil {
		// Part of the file is out already: breaking off is the only way to say it is not whole.
		slog.Error("export failed", "error", err)
		panic(http.ErrAbortHandler)
	}
}

func (w *server) importRuns(rw http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(rw, r.Body, maxImport)
	file, _, err := r.FormFile("file")
	if err != nil {
		w.showSettings(rw, r, http.StatusBadRequest, "That file did not arrive whole, or is larger than 256 MB.")
		return
	}
	defer func() {
		_ = file.Close()
		_ = r.MultipartForm.RemoveAll()
	}()
	done, err := w.store.Import(r.Context(), file)
	if errors.Is(err, store.ErrNotPacer) {
		w.showSettings(rw, r, http.StatusUnprocessableEntity, "That is not a Pacer export.")
		return
	} else if err != nil {
		w.fail(rw, r, err)
		return
	}
	w.added()
	parts := []string{fmt.Sprintf("%d imported", done.Added)}
	if done.Known > 0 {
		parts = append(parts, fmt.Sprintf("%d already here", done.Known))
	}
	if done.Refused > 0 {
		parts = append(parts, fmt.Sprintf("%d could not be read", done.Refused))
	}
	w.showSettings(rw, r, http.StatusOK, "Runs: "+strings.Join(parts, ", ")+".")
}
