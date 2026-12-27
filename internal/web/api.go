package web

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"git.simoncor.net/golang/pacer-server/internal/link"
	"git.simoncor.net/golang/pacer-server/internal/run"
	"git.simoncor.net/golang/pacer-server/internal/store"
)

const (
	maxRun       = 16 << 20 // unpacked; an hour of running is about 0.3 MB
	maxSmall     = 64 << 10
	schedulesKey = "schedules"
)

func problem(rw http.ResponseWriter, status int, code, message string) {
	answer(rw, status, map[string]string{"error": code, "message": message})
}

func answer(rw http.ResponseWriter, status int, value any) {
	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(status)
	if err := json.NewEncoder(rw).Encode(value); err != nil {
		slog.Debug("answer not sent", "error", err)
	}
}

func apiFail(rw http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	switch {
	case errors.Is(err, store.ErrNotFound):
		problem(rw, http.StatusNotFound, "not_found", "there is no such run")
	case errors.Is(err, store.ErrDeleted):
		problem(rw, http.StatusGone, "deleted", err.Error())
	case errors.Is(err, link.ErrGone):
		problem(rw, http.StatusGone, "expired", err.Error())
	case errors.Is(err, link.ErrWrongCode):
		problem(rw, http.StatusForbidden, "wrong_code", err.Error())
	case errors.Is(err, link.ErrNotPaired):
		problem(rw, http.StatusForbidden, "not_paired", err.Error())
	case errors.Is(err, link.ErrNoKey):
		problem(rw, http.StatusConflict, "no_key", err.Error())
	case errors.Is(err, store.ErrOtherKey):
		problem(rw, http.StatusConflict, "other_key", err.Error())
	case errors.Is(err, store.ErrNotSealed), errors.Is(err, store.ErrOnlyDemo):
		problem(rw, http.StatusUnprocessableEntity, "bad_run", err.Error())
	case errors.Is(err, link.ErrSame):
		problem(rw, http.StatusConflict, "same_profile", err.Error())
	case errors.Is(err, store.ErrFull):
		problem(rw, http.StatusRequestEntityTooLarge, "full", err.Error())
	case errors.Is(err, store.ErrBusy):
		problem(rw, http.StatusTooManyRequests, "busy", err.Error())
	case errors.As(err, &tooLarge):
		problem(rw, http.StatusRequestEntityTooLarge, "too_large", "that is too large")
	default:
		slog.Error("request failed", "error", err)
		problem(rw, http.StatusInternalServerError, "failed", "something went wrong on the server")
	}
}

// device is the phone behind the key in the request; its ID is 0 when there is none.
func (w *server) device(r *http.Request) (store.Device, error) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return store.Device{}, nil
	}
	found, err := w.store.DeviceByToken(r.Context(), token)
	if errors.Is(err, store.ErrNotFound) {
		return store.Device{}, nil
	}
	return found, err
}

// phone lets only paired phones through, to their own space.
func (w *server) phone(next func(http.ResponseWriter, *http.Request, phone)) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		found, err := w.device(r)
		switch {
		case err != nil:
			apiFail(rw, err)
		case found.ID == 0 || found.Away:
			problem(rw, http.StatusUnauthorized, "unpaired", "this phone is not paired with this server")
		default:
			next(rw, r, phone{w.store.Space(found.Space), found.ID})
		}
	})
}

// phone is a paired phone with its space.
type phone struct {
	*store.Space

	device int64
}

func small[T any](rw http.ResponseWriter, r *http.Request) (value T, ok bool) {
	if err := json.NewDecoder(http.MaxBytesReader(rw, r.Body, maxSmall)).Decode(&value); err != nil {
		problem(rw, http.StatusBadRequest, "bad_request", "that is not the JSON this needs")
		return value, false
	}
	return value, true
}

func (w *server) apiScan(rw http.ResponseWriter, r *http.Request) {
	body, ok := small[struct {
		Token string `json:"token"`
		Key   string `json:"publicKey"`
		Bare  bool   `json:"needsKey"`
	}](rw, r)
	if !ok {
		return
	}
	if !isPublicKey(body.Key) {
		problem(rw, http.StatusUpgradeRequired, "old_app", "this needs a newer version of Pacer")
		return
	}
	device, err := w.device(r)
	if err != nil {
		apiFail(rw, err)
		return
	}
	newcomers, err := w.newcomers(r.Context())
	if err != nil {
		apiFail(rw, err)
		return
	}
	scanner := link.Phone{ID: device.ID, Space: device.Space, Key: body.Key, Bare: body.Bare}
	if device.Away {
		scanner.Space = 0
	}
	ticket, found, err := w.links.Scan(body.Token, scanner, newcomers)
	if err != nil {
		apiFail(rw, err)
		return
	}
	kind := found.Kind
	if device.ID == 0 || device.Away {
		kind = link.Pair // the phone needs a key first; the browser is logged in along with it
	}
	gives, keyID := "browser", ""
	if found.Kind == link.Login {
		gives = "phone"
		if device.ID != 0 {
			if keyID, err = w.store.Space(device.Space).KeyID(r.Context()); err != nil {
				apiFail(rw, err)
				return
			}
		}
	}
	answer(rw, http.StatusOK, map[string]any{
		"ticket": ticket, "kind": kind, "browser": found.Agent, "server": w.host,
		"move":      kind == link.Pair && scanner.Space != 0 && scanner.Space != found.Space,
		"publicKey": found.BrowserKey, "gives": gives, "keyId": keyID,
		"expiresInS": int(time.Until(found.Expires).Seconds()),
	})
}

func (w *server) apiConfirm(rw http.ResponseWriter, r *http.Request) {
	body, ok := small[struct {
		Ticket string `json:"ticket"`
		Code   string `json:"code"`
		Name   string `json:"name"`
		Box    string `json:"box"`
		Proof  string `json:"proof"`
	}](rw, r)
	if !ok {
		return
	}
	device, err := w.device(r)
	if err != nil {
		apiFail(rw, err)
		return
	}
	name := store.CleanName(body.Name)
	if name == "" || utf8.RuneCountInString(name) > 60 {
		name = "Phone"
	}
	key, box := "", ""
	err = w.links.Confirm(body.Ticket, body.Code, body.Box, device.ID, func(l link.Link) (space, id int64, err error) {
		if l.Box == "" || l.Kind == link.Login && !isProof(body.Proof) {
			return 0, 0, link.ErrNoKey
		}
		if l.Kind == link.Pair {
			box = l.Box
		} else if device.ID != 0 {
			if err := w.store.Space(device.Space).SetProof(r.Context(), body.Proof); err != nil {
				return 0, 0, err
			}
		}
		switch {
		case l.Kind == link.Pair && !device.Away && device.ID != 0 && device.Space == l.Space: // it only needed the key
		case l.Kind == link.Pair && device.Away && device.Space == l.Space:
			key, err = w.store.Space(l.Space).Return(r.Context(), device.ID, name)
		case l.Kind == link.Pair:
			id, key, err = w.store.Space(l.Space).AddDevice(r.Context(), name)
			if err == nil && device.ID != 0 && !device.Away {
				err = w.store.Space(device.Space).Moved(r.Context(), device.ID)
			}
			return l.Space, id, err
		case device.ID == 0:
			own, err := w.store.NewSpace(r.Context())
			if err != nil {
				return 0, 0, err
			}
			if err := own.SetProof(r.Context(), body.Proof); err != nil {
				return 0, 0, errors.Join(err, own.Remove(r.Context()))
			}
			id, key, err = own.AddDevice(r.Context(), name)
			return own.ID, id, err
		case device.Away:
			key, err = w.store.Space(device.Space).Return(r.Context(), device.ID, name)
		}
		return device.Space, device.ID, err
	})
	if err != nil {
		apiFail(rw, err)
		return
	}
	result := map[string]string{"server": w.host}
	if box != "" {
		result["box"] = box
	}
	if key != "" {
		result["key"] = key
		slog.Info("phone paired", "name", name)
	}
	answer(rw, http.StatusOK, result)
}

// newcomers tells whether a phone that is not known here gets a space of its own.
func (w *server) newcomers(ctx context.Context) (bool, error) {
	if !w.Closed {
		return true, nil
	}
	spaces, err := w.store.Spaces(ctx)
	return len(spaces) == 0, err // the first one has to get in somehow
}

func (w *server) apiStatus(rw http.ResponseWriter, r *http.Request, p phone) {
	runs, err := p.Count(r.Context())
	if err != nil {
		apiFail(rw, err)
		return
	}
	id, err := p.KeyID(r.Context())
	if err != nil {
		apiFail(rw, err)
		return
	}
	answer(rw, http.StatusOK, map[string]any{"server": w.host, "version": w.Version, "runs": runs, "keyId": id})
}

func (w *server) apiUnpair(rw http.ResponseWriter, r *http.Request, p phone) {
	if err := p.Leave(r.Context(), p.device); err != nil {
		apiFail(rw, err)
		return
	}
	rw.WriteHeader(http.StatusNoContent)
}

func (w *server) apiRuns(rw http.ResponseWriter, r *http.Request, p phone) {
	rows, err := p.Runs(r.Context())
	if err != nil {
		apiFail(rw, err)
		return
	}
	type item struct {
		ID        string    `json:"id"`
		StartTime time.Time `json:"startTime"`
		DistanceM float64   `json:"distanceM"`
		NamedAt   time.Time `json:"namedAt,omitzero"`
		Place     []byte    `json:"place,omitempty"` // for the name in it
	}
	list := make([]item, 0, len(rows))
	for _, row := range rows {
		one := item{ID: row.ID, StartTime: row.Start.UTC(), DistanceM: row.DistanceM}
		if row.Named > 0 {
			one.Place, one.NamedAt = row.Place, run.At(row.Named)
		}
		list = append(list, one)
	}
	answer(rw, http.StatusOK, map[string]any{"runs": list})
}

func (w *server) apiRun(rw http.ResponseWriter, r *http.Request, p phone) {
	x, err := p.Run(r.Context(), r.PathValue("id"))
	if err != nil {
		apiFail(rw, err)
		return
	}
	answer(rw, http.StatusOK, x)
}

func (w *server) apiSaveRun(rw http.ResponseWriter, r *http.Request, p phone) {
	w.sealed(rw, r, p.ID, func(x *store.Sealed) error {
		err := p.SaveRun(r.Context(), x)
		if err == nil {
			slog.Info("run received", "run", r.PathValue("id"), "device", p.device)
		}
		return err
	})
}

// sealed reads the run in a request, has it saved and answers. Nothing is unpacked before it is its turn, as a small
// request can unpack to a large one.
func (w *server) sealed(rw http.ResponseWriter, r *http.Request, space int64, save func(*store.Sealed) error) {
	finish, ok := w.limits.start(space)
	if !ok {
		apiFail(rw, store.ErrBusy)
		return
	}
	defer finish()
	body := &held{Reader: http.MaxBytesReader(rw, r.Body, maxRun), limits: w.limits}
	defer body.done()
	raw, err := io.ReadAll(body)
	if err != nil {
		notWhole(rw, err)
		return
	}
	turn, ok := w.limits.turn(r)
	if !ok {
		return
	}
	defer turn()
	if r.Header.Get("Content-Encoding") == "gzip" {
		zip, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			problem(rw, http.StatusBadRequest, "bad_request", "that is not gzip")
			return
		}
		if raw, err = io.ReadAll(http.MaxBytesReader(rw, zip, maxRun)); err != nil {
			notWhole(rw, err)
			return
		}
	}
	var x store.Sealed
	if err := json.Unmarshal(raw, &x); err != nil {
		problem(rw, http.StatusUnprocessableEntity, "bad_run", "that is not a run")
		return
	}
	if x.Schema == run.Whole {
		problem(rw, http.StatusUpgradeRequired, "old_app", "this needs a newer version of Pacer, that seals routes")
		return
	}
	doc, err := x.Check()
	if err != nil {
		problem(rw, http.StatusUnprocessableEntity, "bad_run", err.Error())
		return
	}
	if doc.ID != r.PathValue("id") {
		problem(rw, http.StatusUnprocessableEntity, "bad_run", "the id in the run is not the one in the address")
		return
	}
	done(rw, save(&x))
}

func notWhole(rw http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) || errors.Is(err, store.ErrBusy) {
		apiFail(rw, err)
	} else {
		problem(rw, http.StatusBadRequest, "bad_request", "the run did not arrive whole")
	}
}

func (w *server) apiSchedules(rw http.ResponseWriter, r *http.Request, p phone) {
	raw, err := p.Setting(r.Context(), schedulesKey)
	if errors.Is(err, store.ErrNotFound) {
		raw = []byte("[]")
	} else if err != nil {
		apiFail(rw, err)
		return
	}
	rw.Header().Set("Content-Type", "application/json")
	_, _ = rw.Write(raw)
}

func (w *server) apiSaveSchedules(rw http.ResponseWriter, r *http.Request, p phone) {
	list, ok := small[[]json.RawMessage](rw, r)
	if !ok {
		return
	}
	raw, err := json.Marshal(list)
	if err == nil {
		err = p.PutSetting(r.Context(), schedulesKey, raw)
	}
	if err != nil {
		apiFail(rw, err)
		return
	}
	rw.WriteHeader(http.StatusNoContent)
}
