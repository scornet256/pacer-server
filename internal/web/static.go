package web

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
)

// asset is a static file, ready to be sent.
type asset struct {
	kind   string
	tag    string // changes with the content
	raw    []byte
	packed []byte // with gzip, nil when that does not make it smaller
}

// static serves the static files. They are compressed once, at the start.
func static(from fs.FS) (http.Handler, error) {
	assets := map[string]asset{}
	err := fs.WalkDir(from, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := fs.ReadFile(from, name)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(raw)
		a := asset{kind: mime.TypeByExtension(path.Ext(name)), tag: hex.EncodeToString(sum[:8]), raw: raw}
		if a.kind == "" {
			a.kind = http.DetectContentType(raw)
		}
		if packed := pack(raw, gzip.BestCompression); len(packed) < len(raw)*9/10 {
			a.packed = packed
		}
		assets[name] = a
		return nil
	})
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		a, ok := assets[r.URL.Path]
		if !ok {
			http.NotFound(rw, r)
			return
		}
		h := rw.Header()
		if r.URL.Query().Has("v") || strings.HasPrefix(r.RequestURI, "/static/at/") || path.Ext(r.URL.Path) == ".woff2" { // a font that changes gets another name
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			h.Set("Cache-Control", "public, max-age=3600")
		}
		h.Set("Content-Type", a.kind)
		tag, body := a.tag, a.raw
		if a.packed != nil {
			h.Set("Vary", "Accept-Encoding")
			if takesGzip(r) {
				h.Set("Content-Encoding", "gzip")
				tag, body = a.tag+"-gzip", a.packed
			}
		}
		h.Set("ETag", `"`+tag+`"`)
		http.ServeContent(rw, r, "", time.Time{}, bytes.NewReader(body))
	}), err
}

func pack(raw []byte, level int) []byte {
	var out bytes.Buffer
	zip, _ := gzip.NewWriterLevel(&out, level) // only fails for a level that does not exist
	_, _ = zip.Write(raw)                      // a buffer takes everything
	_ = zip.Close()
	return out.Bytes()
}

// takesGzip tells whether a browser wants it; every one does, unless it says q=0.
func takesGzip(r *http.Request) bool {
	for part := range strings.SplitSeq(r.Header.Get("Accept-Encoding"), ",") {
		name, q, _ := strings.Cut(strings.ReplaceAll(part, " ", ""), ";")
		if strings.EqualFold(name, "gzip") {
			return strings.Trim(strings.TrimPrefix(q, "q="), "0.") != "" || q == ""
		}
	}
	return false
}
