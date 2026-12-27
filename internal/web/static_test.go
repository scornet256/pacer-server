package web

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCompressed(t *testing.T) {
	s := start(t)
	handler, err := New(Config{BaseURL: "https://pacer.test"}, s.store)
	if err != nil {
		t.Fatal(err)
	}
	get := func(path, accept string) (http.Header, []byte) {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
		req.Header.Set("Accept-Encoding", accept)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != http.StatusOK {
			t.Errorf("%s: %d", path, res.Code)
		}
		return res.Header(), res.Body.Bytes()
	}
	for path, kind := range map[string]string{
		"/static/site.css?v=1":              "text/css; charset=utf-8",
		"/static/maplibre/maplibre-gl.mjs":  "text/javascript; charset=utf-8",
		"/static/images/pacer.svg":          "image/svg+xml",
		"/link":                             "text/html; charset=utf-8",
		"/static/fonts/maven-pro-var.woff2": "font/woff2",
	} {
		plain, raw := get(path, "gzip;q=0, br")
		if plain.Get("Content-Encoding") != "" || plain.Get("Content-Type") != kind {
			t.Errorf("%s without gzip: %v", path, plain)
		}
		h, packed := get(path, "br, gzip;q=0.8")
		if kind == "font/woff2" { // compressed already
			if h.Get("Content-Encoding") != "" || !bytes.Equal(raw, packed) {
				t.Errorf("%s: %v", path, h)
			}
			continue
		}
		if h.Get("Content-Encoding") != "gzip" || h.Get("Vary") != "Accept-Encoding" || h.Get("Content-Type") != kind {
			t.Errorf("%s: %v", path, h)
			continue
		}
		zip, err := gzip.NewReader(bytes.NewReader(packed))
		if err != nil {
			t.Fatal(err)
		}
		if back, err := io.ReadAll(zip); err != nil || !bytes.Equal(back, raw) || len(packed) >= len(raw) {
			t.Errorf("%s: %d bytes became %d, %v", path, len(raw), len(packed), err)
		}
	}
}

func TestNoListOfFiles(t *testing.T) {
	s := start(t)
	for _, path := range []string{"/static/", "/static/fonts", "/static/fonts/", "/static/../server.go", "/static/nothing.js"} {
		if status, _, _ := s.do(s.browser(), http.MethodGet, path, "", nil); status != http.StatusNotFound {
			t.Errorf("%s: %d", path, status)
		}
	}
}

func TestCaching(t *testing.T) {
	s := start(t)
	get := func(path, tag string) (int, http.Header) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, s.url+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("If-None-Match", tag)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res.StatusCode, res.Header
	}
	const year, hour = "public, max-age=31536000, immutable", "public, max-age=3600"
	for path, cache := range map[string]string{
		"/static/run.js?v=1": year, "/static/run.js": hour, "/static/fonts/maven-pro-var.woff2": year,
	} {
		status, h := get(path, "")
		if got := h.Get("Cache-Control"); status != http.StatusOK || got != cache {
			t.Errorf("%s: %d, %s", path, status, got)
		}
		if status, _ := get(path, h.Get("ETag")); status != http.StatusNotModified {
			t.Errorf("%s again: %d", path, status)
		}
		if status, _ := get(path, `"other"`); status != http.StatusOK {
			t.Errorf("%s changed: %d", path, status)
		}
	}
}
