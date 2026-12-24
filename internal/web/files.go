package web

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"git.simoncor.net/golang/pacer-server/internal/store"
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
		w.imported(rw, r, store.Imported{}, errBroken)
		return
	}
	defer func() {
		_ = file.Close()
		_ = r.MultipartForm.RemoveAll()
	}()
	done, err := w.store.Import(r.Context(), file)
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
	var large *http.MaxBytesError
	switch {
	case errors.Is(err, store.ErrNotPacer):
		result = "other"
	case errors.Is(err, errBroken), errors.Is(err, io.ErrUnexpectedEOF), errors.As(err, &large):
		result = "broken"
	case err != nil:
		w.fail(rw, r, err)
		return
	}
	http.Redirect(rw, r, "/settings?import="+result, http.StatusSeeOther)
}

// importMessage is the text for the result that imported puts in the address.
func importMessage(result string) string {
	switch result {
	case "":
		return ""
	case "other":
		return "That is not a Pacer export."
	case "broken":
		return "That file did not arrive whole, or is larger than 256 MB."
	}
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
	return message
}

// useSetupCode logs in with the code of the server, and takes in a backup when there is one with it. This page is open
// to everyone, so nothing of the file is looked at before the code is right.
func (w *server) useSetupCode(rw http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(rw, r.Body, maxImport)
	form, err := r.MultipartReader()
	if err != nil {
		w.showSetup(rw, r, http.StatusBadRequest)
		return
	}
	var code []byte
	if part, err := form.NextPart(); err == nil && part.FormName() == "code" {
		code, _ = io.ReadAll(io.LimitReader(part, 100))
	}
	err = w.store.UseSetupCode(r.Context(), string(code))
	if errors.Is(err, store.ErrNotFound) {
		// A browser only shows the answer once it could send everything.
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, maxRun))
		w.showSetup(rw, r, http.StatusForbidden)
		return
	}
	if err == nil {
		err = w.startSession(rw, r, 0)
	}
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	slog.Info("setup code used")
	file, err := form.NextPart()
	if err != nil || file.FormName() != "file" || file.FileName() == "" {
		http.Redirect(rw, r, "/settings/pair", http.StatusSeeOther)
		return
	}
	done, err := w.store.Import(r.Context(), file)
	w.imported(rw, r, done, err)
}
