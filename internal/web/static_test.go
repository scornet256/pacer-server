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
	handler, err := New(Config{BaseURL: "http://pacer.test"}, s.store)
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
