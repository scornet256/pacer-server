package web

import (
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"

	"git.simoncor.net/golang/pacer-server/internal/store"
)

// The key of a profile never comes here. This is what helps phones and browsers to hand it to each other, and what lets
// someone in who has the recovery code; see docs/encryption.md.

func isBytes(text string, size int) bool {
	raw, err := base64.StdEncoding.DecodeString(text)
	return err == nil && len(raw) == size
}

func isPublicKey(text string) bool { return isBytes(text, 65) }

func isProof(text string) bool { return isBytes(text, 32) }

// linkKey takes the public key of the browser, that draws the QR code after that.
func (w *server) linkKey(rw http.ResponseWriter, r *http.Request) {
	body, ok := small[struct {
		Key string `json:"publicKey"`
	}](rw, r)
	if !ok {
		return
	}
	cookie, err := r.Cookie(linkCookie)
	if err != nil || !isPublicKey(body.Key) {
		problem(rw, http.StatusBadRequest, "bad_request", "that is not a public key")
		return
	}
	if err := w.links.Offer(cookie.Value, body.Key); err != nil {
		apiFail(rw, err)
		return
	}
	rw.WriteHeader(http.StatusNoContent)
}

// linkBox takes the key of the profile from a browser that adds a phone, in a box only that phone can open.
func (w *server) linkBox(rw http.ResponseWriter, r *http.Request) {
	body, ok := small[struct {
		Box   string `json:"box"`
		Proof string `json:"proof"`
	}](rw, r)
	if !ok {
		return
	}
	cookie, err := r.Cookie(linkCookie)
	if err != nil || !isProof(body.Proof) || body.Box == "" {
		problem(rw, http.StatusBadRequest, "bad_request", "that is not a key in a box")
		return
	}
	if err = w.space(r).SetProof(r.Context(), body.Proof); err == nil {
		err = w.links.Give(cookie.Value, body.Box)
	}
	if err != nil {
		apiFail(rw, err)
		return
	}
	rw.WriteHeader(http.StatusNoContent)
}

// apiSaveKey hears from a phone which key a profile without one has from now on.
func (w *server) apiSaveKey(rw http.ResponseWriter, r *http.Request, p phone) {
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
	if err := p.SetProof(r.Context(), body.Proof); err != nil {
		apiFail(rw, err)
		return
	}
	rw.WriteHeader(http.StatusNoContent)
}

// recoverProfile logs in someone who has the recovery code. The code itself stays in the browser.
func (w *server) recoverProfile(rw http.ResponseWriter, r *http.Request) {
	body, ok := small[struct {
		Proof string `json:"proof"`
	}](rw, r)
	if !ok {
		return
	}
	space, err := w.store.SpaceByProof(r.Context(), body.Proof)
	if err == nil {
		err = w.startSession(rw, r, space.ID, 0)
	}
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			problem(rw, http.StatusNotFound, "unknown", "no profile here has that code")
			return
		}
		apiFail(rw, err)
		return
	}
	slog.Info("recovery code used", "profile", space.ID)
	answer(rw, http.StatusOK, map[string]string{"next": "/"})
}

// enterOpened is for a login link. The code in it is after a #, which only the browser knows, so it is in no log, and a
// program that looks at the link does not use it up: app.js puts it in the form.
func (w *server) enterOpened(rw http.ResponseWriter, r *http.Request) {
	w.show(rw, r, http.StatusOK, "enter", page{Title: "Log in", Path: "~"})
}

// enter logs in with a link from the command line of the server.
func (w *server) enter(rw http.ResponseWriter, r *http.Request) {
	space, err := w.store.UseCode(r.Context(), r.PostFormValue("code"))
	if err == nil {
		err = w.startSession(rw, r, space.ID, 0)
	}
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	slog.Info("login link used", "profile", space.ID)
	http.Redirect(rw, r, "/settings", http.StatusSeeOther)
}
