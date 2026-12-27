// Command pacer-server keeps the runs of the Pacer app and shows them on a website.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata"

	"git.simoncor.net/golang/pacer-server/internal/store"
	"git.simoncor.net/golang/pacer-server/internal/web"
)

// set by goreleaser
var version = "dev"

const usage = `usage: pacer-server [command]

  serve              run the website and the API (default)
  profiles           list the profiles: every person that uses this server has one
  login-link [profile]
                     print a link that logs in once; it does not open any route
  health             exit 0 when the server on this machine answers
  version            print the version

environment:
  PACER_LISTEN       address to listen on (:8080)
  PACER_URL          address people and phones use, such as https://pacer.example.com (http://localhost:8080)
  PACER_DATA         folder for the database (./data)
  PACER_NEWCOMERS    off: phones that are new here do not get a profile of their own
  PACER_STORAGE      size in GB that the database may grow to (5)
  TZ                 time zone for dates (Europe/Amsterdam)
`

func main() {
	if err := command(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "pacer-server:", err)
		os.Exit(1)
	}
}

func command(args []string) error {
	name := "serve"
	if len(args) > 0 {
		name = args[0]
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch name {
	case "serve":
		return serve(ctx)
	case "profiles":
		return withStore(func(s *store.Store) error { return listSpaces(ctx, s) })
	case "login-link":
		return withStore(func(s *store.Store) error { return loginLink(ctx, s, args[1:]) })
	case "health":
		return health(ctx)
	case "version":
		fmt.Println(version)
		return nil
	default:
		fmt.Print(usage)
		return nil
	}
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func withStore(work func(*store.Store) error) error {
	dir := env("PACER_DATA", "data")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	s, err := store.Open(filepath.Join(dir, "pacer.db"))
	if err != nil {
		return err
	}
	return errors.Join(work(s), s.Close())
}

func serve(ctx context.Context) error {
	return withStore(func(s *store.Store) error {
		zone, err := time.LoadLocation(env("TZ", "Europe/Amsterdam"))
		if err != nil {
			return err
		}
		size, err := strconv.ParseFloat(env("PACER_STORAGE", "5"), 64)
		if err != nil || size <= 0 {
			return errors.New("PACER_STORAGE is a number of GB, such as 5")
		}
		s.SetMost(int64(size * (1 << 30)))
		if os.Getenv("GOMEMLIMIT") == "" {
			debug.SetMemoryLimit(512 << 20) // cleans up sooner above this, and gives memory back
		}
		base := env("PACER_URL", "http://localhost:8080")
		// On its own context: it has to be done before the database closes.
		background, cancel := context.WithCancel(ctx)
		var work sync.WaitGroup
		defer func() { cancel(); work.Wait() }()
		work.Go(func() { cleanUp(background, s) })
		handler, err := web.New(web.Config{BaseURL: base, Zone: zone, Version: version,
			Closed: env("PACER_NEWCOMERS", "on") == "off"}, s)
		if err != nil {
			return err
		}
		server := &http.Server{
			Addr:              env("PACER_LISTEN", ":8080"),
			Handler:           handler,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       2 * time.Minute,
			WriteTimeout:      2 * time.Minute,
			IdleTimeout:       2 * time.Minute,
		}
		failed := make(chan error, 1)
		go func() { failed <- server.ListenAndServe() }()
		slog.Info("listening", "address", server.Addr, "url", base, "version", version)
		select {
		case err := <-failed:
			return err
		case <-ctx.Done():
			stopping, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			return server.Shutdown(stopping)
		}
	})
}

// cleanUp deletes what is in the trash long enough, and demos and empty profiles nobody uses, every hour until ctx ends.
func cleanUp(ctx context.Context, s *store.Store) {
	hourly := time.NewTicker(time.Hour)
	defer hourly.Stop()
	for {
		if n, err := s.EraseOld(ctx); err != nil && ctx.Err() == nil {
			slog.Error("emptying the trash failed", "error", err)
		} else if n > 0 {
			slog.Info("old trash deleted", "runs", n)
		}
		if n, err := s.DropDemos(ctx); err != nil && ctx.Err() == nil {
			slog.Error("clearing out demos failed", "error", err)
		} else if n > 0 {
			slog.Info("old demos deleted", "demos", n)
		}
		if n, err := s.DropEmpty(ctx); err != nil && ctx.Err() == nil {
			slog.Error("clearing out empty profiles failed", "error", err)
		} else if n > 0 {
			slog.Info("empty profiles deleted", "profiles", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-hourly.C:
		}
	}
}

func listSpaces(ctx context.Context, s *store.Store) error {
	spaces, err := s.Spaces(ctx)
	for _, x := range spaces {
		fmt.Printf("%d: %d runs, phones: %s\n", x.ID, x.Runs, cmp.Or(store.CleanName(x.Phones), "none"))
	}
	return err
}

// pick finds the profile that was named, or the only one there is.
func pick(ctx context.Context, s *store.Store, args []string) (*store.Space, error) {
	spaces, err := s.Spaces(ctx)
	if err != nil {
		return nil, err
	}
	if len(args) == 0 && len(spaces) == 1 {
		return s.Space(spaces[0].ID), nil
	}
	for _, x := range spaces {
		if len(args) == 1 && args[0] == strconv.FormatInt(x.ID, 10) {
			return s.Space(x.ID), nil
		}
	}
	return nil, errors.New("name a profile by its number, see: pacer-server profiles")
}

func loginLink(ctx context.Context, s *store.Store, args []string) error {
	space, err := pick(ctx, s, args)
	if err != nil {
		return err
	}
	code, err := space.NewCode(ctx)
	if err == nil {
		fmt.Printf("%s/enter#%s\n\nIt works once, for a day.\n", env("PACER_URL", "http://localhost:8080"), code)
	}
	return err
}

func health(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	listen := env("PACER_LISTEN", ":8080")
	if listen[0] == ':' {
		listen = "127.0.0.1" + listen
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+listen+"/healthz", nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("answered %s", res.Status)
	}
	return nil
}
