package web

import (
	"compress/gzip"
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
	case errors.As(err, &tooLarge):
		problem(rw, http.StatusRequestEntityTooLarge, "too_large", "that is too large")
	default:
		slog.Error("request failed", "error", err)
		problem(rw, http.StatusInternalServerError, "failed", "something went wrong on the server")
	}
}

// deviceID is the phone behind the key in the request, 0 when there is none.
func (w *server) deviceID(r *http.Request) (int64, error) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return 0, nil
	}
	id, err := w.store.DeviceByToken(r.Context(), token)
	if errors.Is(err, store.ErrNotFound) {
		return 0, nil
	}
	return id, err
}

// phone lets only paired phones through.
func (w *server) phone(next func(http.ResponseWriter, *http.Request, int64)) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		id, err := w.deviceID(r)
		switch {
		case err != nil:
			apiFail(rw, err)
		case id == 0:
			problem(rw, http.StatusUnauthorized, "unpaired", "this phone is not paired with this server")
		default:
			next(rw, r, id)
		}
	})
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
	device, err := w.deviceID(r)
	if err != nil {
		apiFail(rw, err)
		return
	}
	ticket, found, err := w.links.Scan(body.Token, device)
	if err != nil {
		apiFail(rw, err)
		return
	}
	answer(rw, http.StatusOK, map[string]any{
		"ticket": ticket, "kind": found.Kind, "browser": found.Agent, "server": w.host,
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
	device, err := w.deviceID(r)
	if err != nil {
		apiFail(rw, err)
		return
	}
	key := ""
	err = w.links.Confirm(body.Ticket, body.Code, device, func(kind link.Kind) (int64, error) {
		if kind == link.Login {
			return device, nil
		}
		name := strings.TrimSpace(body.Name)
		if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 60 {
			name = "Phone"
		}
		var id int64
		id, key, err = w.store.AddDevice(r.Context(), name)
		return id, err
	})
	if err != nil {
		apiFail(rw, err)
		return
	}
	result := map[string]string{"server": w.host}
	if key != "" {
		result["key"] = key
		slog.Info("phone paired", "name", body.Name)
	}
	answer(rw, http.StatusOK, result)
}

func (w *server) apiStatus(rw http.ResponseWriter, r *http.Request, _ int64) {
	rows, err := w.store.Runs(r.Context())
	if err != nil {
		apiFail(rw, err)
		return
	}
	answer(rw, http.StatusOK, map[string]any{"server": w.host, "version": w.Version, "runs": len(rows)})
}

func (w *server) apiUnpair(rw http.ResponseWriter, r *http.Request, device int64) {
	if err := w.store.RemoveDevice(r.Context(), device); err != nil {
		apiFail(rw, err)
		return
	}
	rw.WriteHeader(http.StatusNoContent)
}

func (w *server) apiRuns(rw http.ResponseWriter, r *http.Request, _ int64) {
	rows, err := w.store.Runs(r.Context())
	if err != nil {
		apiFail(rw, err)
		return
	}
	type item struct {
		ID        string    `json:"id"`
		StartTime time.Time `json:"startTime"`
		DistanceM float64   `json:"distanceM"`
	}
	list := make([]item, 0, len(rows))
	for _, row := range rows {
		list = append(list, item{row.ID, row.Start.UTC(), row.DistanceM})
	}
	answer(rw, http.StatusOK, map[string]any{"runs": list})
}

func (w *server) apiRun(rw http.ResponseWriter, r *http.Request, _ int64) {
	raw, err := w.store.Document(r.Context(), r.PathValue("id"))
	if err != nil {
		apiFail(rw, err)
		return
	}
	rw.Header().Set("Content-Type", "application/json")
	_, _ = rw.Write(raw)
}

func (w *server) apiSaveRun(rw http.ResponseWriter, r *http.Request, device int64) {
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
	if err := w.store.SaveRun(r.Context(), doc, raw); err != nil {
		apiFail(rw, err)
		return
	}
	w.added()
	slog.Info("run received", "run", doc.ID, "device", device)
	rw.WriteHeader(http.StatusNoContent)
}

func (w *server) apiSchedules(rw http.ResponseWriter, r *http.Request, _ int64) {
	raw, err := w.store.Setting(r.Context(), schedulesKey)
	if errors.Is(err, store.ErrNotFound) {
		raw = []byte("[]")
	} else if err != nil {
		apiFail(rw, err)
		return
	}
	rw.Header().Set("Content-Type", "application/json")
	_, _ = rw.Write(raw)
}

func (w *server) apiSaveSchedules(rw http.ResponseWriter, r *http.Request, _ int64) {
	list, ok := small[[]json.RawMessage](rw, r)
	if !ok {
		return
	}
	raw, err := json.Marshal(list)
	if err == nil {
		err = w.store.PutSetting(r.Context(), schedulesKey, raw)
	}
	if err != nil {
		apiFail(rw, err)
		return
	}
	rw.WriteHeader(http.StatusNoContent)
}
