// Package web is the website and the API the app uses.
package web

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"git.simoncor.net/golang/pacer-server/internal/demo"
	"git.simoncor.net/golang/pacer-server/internal/link"
	"git.simoncor.net/golang/pacer-server/internal/store"
)

//go:embed templates static
var files embed.FS

const (
	sessionCookie = "pacer_session"
	linkCookie    = "pacer_link"
)

// Config is what the server needs to know about its surroundings.
type Config struct {
	BaseURL string
	Zone    *time.Location
	Version string
	Closed  bool // no space for phones that are new here
}

type server struct {
	Config
	host   string
	secure bool
	assets string // changes with every change to the static files
	store  *store.Store
	links  *link.Links
	pages  map[string]*template.Template

	demoKey string // its id
	limits  *limits
}

// New builds the handler for everything.
func New(config Config, s *store.Store) (http.Handler, error) {
	if at, err := url.Parse(config.BaseURL); err == nil && at.Scheme == "http" && at.Hostname() != "localhost" {
		return nil, errors.New("PACER_URL needs https: browsers only encrypt with that")
	}
	handler, _, err := build(config, s)
	return handler, err
}

func build(config Config, s *store.Store) (http.Handler, *server, error) {
	base, err := url.Parse(config.BaseURL)
	if err != nil {
		return nil, nil, err
	}
	if base.Host == "" || base.Scheme != "http" && base.Scheme != "https" {
		return nil, nil, errors.New("PACER_URL must look like https://pacer.example.com")
	}
	config.BaseURL = strings.TrimSuffix(config.BaseURL, "/")
	w := &server{Config: config, host: base.Hostname(), secure: base.Scheme == "https", store: s, links: link.New(), limits: newLimits()}
	source, err := fs.Sub(files, "static")
	if err != nil {
		return nil, nil, err
	}
	if w.assets, err = fingerprint(source); err != nil {
		return nil, nil, err
	}
	assets, err := static(source)
	if err != nil {
		return nil, nil, err
	}
	if err := w.parse(); err != nil {
		return nil, nil, err
	}
	key, err := demo.Key()
	if err != nil {
		return nil, nil, err
	}
	w.demoKey = store.KeyID(key.Proof)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(rw http.ResponseWriter, _ *http.Request) { _, _ = rw.Write([]byte("ok\n")) })
	mux.Handle("GET /static/", http.StripPrefix("/static/", assets))
	// Modules import each other by name, so for them the version is in the path.
	mux.Handle("GET /static/at/{version}/", http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		http.StripPrefix("/static/at/"+r.PathValue("version")+"/", assets).ServeHTTP(rw, r)
	}))
	mux.HandleFunc("GET /robots.txt", func(rw http.ResponseWriter, _ *http.Request) {
		_, _ = rw.Write([]byte("User-agent: *\nDisallow: /\n"))
	})

	mux.HandleFunc("GET /login", w.login)
	mux.HandleFunc("POST /restore", w.restore)
	mux.HandleFunc("POST /demo", w.demo)
	mux.HandleFunc("GET /enter", w.enterOpened)
	mux.HandleFunc("POST /enter", w.enter)
	mux.HandleFunc("GET /link", w.linkOpened)
	mux.HandleFunc("GET /link/status", w.linkStatus)
	mux.HandleFunc("POST /link/key", w.linkKey)
	mux.Handle("POST /link/box", w.user(w.linkBox))
	mux.HandleFunc("POST /recover", w.recoverProfile)

	mux.Handle("GET /{$}", w.user(w.heavyPage(w.home)))
	mux.Handle("GET /runs", w.user(w.heavyPage(w.runs)))
	mux.Handle("GET /runs/{id}", w.user(w.heavyPage(w.run)))
	mux.Handle("POST /runs/{id}/place", w.user(w.place))
	mux.Handle("GET /runs/{id}/sealed", w.user(w.heavyPage(w.sealedRun)))
	mux.Handle("GET /runs/trash", w.user(w.heavyPage(w.trash)))
	mux.Handle("POST /runs/trash", w.user(w.list(w.toTrash)))
	mux.Handle("POST /runs/trash/restore", w.user(w.list(w.fromTrash)))
	mux.Handle("POST /runs/trash/delete", w.user(w.list(w.erase)))
	mux.Handle("POST /runs/trash/empty", w.user(w.emptyTrash))
	mux.Handle("GET /settings", w.user(w.settings))
	mux.Handle("POST /settings/units", w.user(w.saveUnits))
	mux.Handle("GET /settings/export", w.user(w.export))
	mux.Handle("POST /settings/import", w.user(w.list(w.prepareImport)))
	mux.Handle("PUT /settings/import/{id}", w.user(w.importRun))
	mux.Handle("GET /settings/pair", w.user(w.real(w.pair)))
	mux.Handle("POST /settings/phones/{id}/remove", w.user(w.removeDevice))
	mux.Handle("POST /settings/browsers/{id}/remove", w.user(w.removeSession))
	mux.Handle("POST /settings/profile/delete", w.user(w.deleteProfile))
	mux.Handle("POST /logout", w.user(w.logout))
	mux.HandleFunc("/", func(rw http.ResponseWriter, r *http.Request) { w.fail(rw, r, store.ErrNotFound) })

	mux.HandleFunc("POST /api/v1/link/scan", w.apiScan)
	mux.HandleFunc("POST /api/v1/link/confirm", w.apiConfirm)
	mux.Handle("GET /api/v1/status", w.phone(w.apiStatus))
	mux.Handle("PUT /api/v1/key", w.phone(w.apiSaveKey))
	mux.Handle("DELETE /api/v1/device", w.phone(w.apiUnpair))
	mux.Handle("GET /api/v1/runs", w.phone(w.heavyCall(w.apiRuns)))
	mux.Handle("GET /api/v1/runs/{id}", w.phone(w.heavyCall(w.apiRun)))
	mux.Handle("PUT /api/v1/runs/{id}", w.phone(w.apiSaveRun))
	mux.Handle("GET /api/v1/readable", w.phone(w.apiReadables))
	mux.Handle("GET /api/v1/readable/{id}", w.phone(w.heavyCall(w.apiReadable)))
	mux.Handle("PUT /api/v1/readable/{id}", w.phone(w.apiSealReadable))
	mux.Handle("GET /api/v1/schedules", w.phone(w.apiSchedules))
	mux.Handle("PUT /api/v1/schedules", w.phone(w.apiSaveSchedules))
	mux.HandleFunc("/api/", func(rw http.ResponseWriter, _ *http.Request) {
		problem(rw, http.StatusNotFound, "not_found", "there is nothing here")
	})

	return w.headers(http.NewCrossOriginProtection().Handler(mux)), w, nil
}

func fingerprint(static fs.FS) (string, error) {
	sum := sha256.New()
	err := fs.WalkDir(static, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(static, path)
		_, _ = sum.Write(data)
		return err
	})
	return hex.EncodeToString(sum.Sum(nil))[:12], err
}

func (w *server) headers(next http.Handler) http.Handler {
	policy := strings.Join([]string{
		"default-src 'none'", "script-src 'self'", "style-src 'self' 'unsafe-inline'", "img-src 'self' data: blob:",
		"font-src 'self'", "connect-src 'self' https://tiles.openfreemap.org", "worker-src 'self' blob:",
		"form-action 'self'", "frame-ancestors 'none'", "base-uri 'none'",
	}, "; ")
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		h := rw.Header()
		h.Set("Content-Security-Policy", policy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Robots-Tag", "noindex, nofollow")
		h.Set("Cache-Control", "no-store")
		if w.secure {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(rw, r)
	})
}

type sessionKey struct{}

// user lets only browsers that are logged in through; the others go to the login page.
func (w *server) user(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if found := w.session(r); found.ID != 0 {
			next(rw, r.WithContext(context.WithValue(r.Context(), sessionKey{}, found)))
			return
		}
		http.Redirect(rw, r, "/login", http.StatusSeeOther)
	})
}

// session looks up the login of a browser; its ID is 0 when there is none.
func (w *server) session(r *http.Request) store.Session {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return store.Session{}
	}
	found, err := w.store.SessionByToken(r.Context(), cookie.Value)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			slog.Error("looking up a login failed", "error", err)
		}
		return store.Session{}
	}
	return found
}

// login of this request, on the pages behind user; elsewhere its ID is 0.
func login(r *http.Request) store.Session {
	found, _ := r.Context().Value(sessionKey{}).(store.Session)
	return found
}

// space of the browser that is logged in.
func (w *server) space(r *http.Request) *store.Space { return w.store.Space(login(r).Space) }

func (w *server) startSession(rw http.ResponseWriter, r *http.Request, space, device int64) error {
	token, err := w.store.Space(space).AddSession(r.Context(), browser(r.UserAgent()), device)
	if err != nil {
		return err
	}
	w.leaveDemo(r)
	w.cookie(rw, sessionCookie, token, store.SessionTTL)
	return nil
}

func (w *server) cookie(rw http.ResponseWriter, name, value string, age time.Duration) {
	seconds := int(age.Seconds())
	if value == "" {
		seconds = -1
	}
	//nolint:gosec // Secure is off only when PACER_URL is plain http, for trying it out locally
	http.SetCookie(rw, &http.Cookie{
		Name: name, Value: value, Path: "/", MaxAge: seconds, HttpOnly: true, Secure: w.secure, SameSite: http.SameSiteLaxMode,
	})
}

// browser makes "Firefox on Linux" of a user agent.
func browser(agent string) string {
	pick := func(fallback string, pairs ...string) string {
		for i := 0; i < len(pairs); i += 2 {
			if strings.Contains(agent, pairs[i]) {
				return pairs[i+1]
			}
		}
		return fallback
	}
	name := pick("A browser", "Firefox/", "Firefox", "Edg/", "Edge", "OPR/", "Opera", "Vivaldi", "Vivaldi",
		"Chrome/", "Chrome", "Safari/", "Safari")
	system := pick("", "Android", "Android", "iPhone", "iPhone", "iPad", "iPad", "Windows", "Windows", "Mac OS X", "macOS",
		"Linux", "Linux")
	if system == "" {
		return name
	}
	return name + " on " + system
}
