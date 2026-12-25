package web

import (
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
	maxRun       = 64 << 20 // unpacked; an hour of running is about 0.3 MB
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
	}](rw, r)
	if !ok {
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
	scanner := link.Phone{ID: device.ID, Space: device.Space}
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
	answer(rw, http.StatusOK, map[string]any{
		"ticket": ticket, "kind": kind, "move": kind == link.Pair && scanner.Space != 0, "browser": found.Agent, "server": w.host,
		"expiresInS": int(time.Until(found.Expires).Seconds()),
	})
}

func (w *server) apiConfirm(rw http.ResponseWriter, r *http.Request) {
	body, ok := small[struct {
		Ticket string `json:"ticket"`
		Code   string `json:"code"`
		Name   string `json:"name"`
	}](rw, r)
	if !ok {
		return
	}
	device, err := w.device(r)
	if err != nil {
		apiFail(rw, err)
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 60 {
		name = "Phone"
	}
	key := ""
	err = w.links.Confirm(body.Ticket, body.Code, device.ID, func(l link.Link) (space, id int64, err error) {
		switch {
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
	rows, err := p.Runs(r.Context())
	if err != nil {
		apiFail(rw, err)
		return
	}
	answer(rw, http.StatusOK, map[string]any{"server": w.host, "version": w.Version, "runs": len(rows)})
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
		Name      string    `json:"name,omitempty"`
		NamedAt   time.Time `json:"namedAt,omitzero"`
	}
	list := make([]item, 0, len(rows))
	for _, row := range rows {
		one := item{ID: row.ID, StartTime: row.Start.UTC(), DistanceM: row.DistanceM}
		if row.Named > 0 {
			one.Name, one.NamedAt = row.Name, time.UnixMilli(row.Named).UTC()
		}
		list = append(list, one)
	}
	answer(rw, http.StatusOK, map[string]any{"runs": list})
}

func (w *server) apiRun(rw http.ResponseWriter, r *http.Request, p phone) {
	raw, err := p.Document(r.Context(), r.PathValue("id"))
	if err != nil {
		apiFail(rw, err)
		return
	}
	rw.Header().Set("Content-Type", "application/json")
	_, _ = rw.Write(raw)
}

func (w *server) apiSaveRun(rw http.ResponseWriter, r *http.Request, p phone) {
	var body io.Reader = http.MaxBytesReader(rw, r.Body, maxRun)
	if r.Header.Get("Content-Encoding") == "gzip" {
		zip, err := gzip.NewReader(body)
		if err != nil {
			problem(rw, http.StatusBadRequest, "bad_request", "that is not gzip")
			return
		}
		body = http.MaxBytesReader(rw, zip, maxRun)
	}
	raw, err := io.ReadAll(body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			apiFail(rw, err)
		} else {
			problem(rw, http.StatusBadRequest, "bad_request", "the run did not arrive whole")
		}
		return
	}
	doc, err := run.Parse(raw)
	if err != nil {
		problem(rw, http.StatusUnprocessableEntity, "bad_run", err.Error())
		return
	}
	if doc.ID != r.PathValue("id") {
		problem(rw, http.StatusUnprocessableEntity, "bad_run", "the id in the run is not the one in the address")
		return
	}
	if err := p.SaveRun(r.Context(), doc, raw); err != nil {
		apiFail(rw, err)
		return
	}
	w.added()
	slog.Info("run received", "run", doc.ID, "device", p.device)
	rw.WriteHeader(http.StatusNoContent)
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
