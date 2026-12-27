package web

import (
	"net/http"
)

// These bring runs from before routes were sealed to the phone, that brings them back sealed. They can go together with
// store/readable.go.

func (w *server) apiReadables(rw http.ResponseWriter, r *http.Request, p phone) {
	ids, err := p.ReadableIDs(r.Context())
	if err != nil {
		apiFail(rw, err)
		return
	}
	if ids == nil {
		ids = []string{}
	}
	answer(rw, http.StatusOK, map[string]any{"ids": ids})
}

func (w *server) apiReadable(rw http.ResponseWriter, r *http.Request, p phone) {
	raw, country, err := p.Readable(r.Context(), r.PathValue("id"))
	if err != nil {
		apiFail(rw, err)
		return
	}
	answer(rw, http.StatusOK, map[string]any{"run": raw, "country": country})
}

func (w *server) apiSealReadable(rw http.ResponseWriter, r *http.Request, p phone) {
	if x := w.sealed(rw, r, p.ID); x != nil {
		done(rw, p.SealReadable(r.Context(), x))
	}
}
