// Command pacer-server keeps the runs of the Pacer app and shows them on a website.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	_ "time/tzdata"

	"git.simoncor.net/simon/pacer-server/internal/run"
	"git.simoncor.net/simon/pacer-server/internal/store"
	"git.simoncor.net/simon/pacer-server/internal/web"
)

// set by goreleaser
var version = "dev"

const usage = `usage: pacer-server [command]

  serve              run the website and the API (default)
  setup-code         print a new one-time code to log in with, for when no phone is paired or it is lost
  import <file>      add the runs of a Pacer export
  health             exit 0 when the server on this machine answers

environment:
  PACER_LISTEN       address to listen on (:8080)
  PACER_URL          address people and phones use, such as https://pacer.example.com (http://localhost:8080)
  PACER_DATA         folder for the database (./data)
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
	case "setup-code":
		return withStore(func(s *store.Store) error {
			code, err := s.NewSetupCode(ctx)
			if err == nil {
				fmt.Printf("%s\n\nOpen %s/setup and enter it there. It works once.\n", code, env("PACER_URL", "http://localhost:8080"))
			}
			return err
		})
	case "import":
		if len(args) != 2 {
			return errors.New("import needs one file")
		}
		return withStore(func(s *store.Store) error { return importFile(ctx, s, args[1]) })
	case "health":
		return health(ctx)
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
		devices, err := s.Devices(ctx)
		if err != nil {
			return err
		}
		base := env("PACER_URL", "http://localhost:8080")
		if len(devices) == 0 {
			code, err := s.NewSetupCode(ctx)
			if err != nil {
				return err
			}
			slog.Info("no phone is paired yet, log in with this one-time code", "code", code, "at", base+"/setup")
		}
		handler, err := web.New(web.Config{BaseURL: base, Zone: zone, Version: version}, s)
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

func importFile(ctx context.Context, s *store.Store, name string) error {
	data, err := os.ReadFile(name) //nolint:gosec // the file the user named
	if err != nil {
		return err
	}
	var export struct {
		Schema string            `json:"schema"`
		Runs   []json.RawMessage `json:"runs"`
	}
	if err := json.NewDecoder(bytes.NewReader(data)).Decode(&export); err != nil {
		return err
	}
	if export.Schema != "pacer.export/v1" {
		return fmt.Errorf("%s is not a Pacer export", name)
	}
	added := 0
	for _, raw := range export.Runs {
		doc, err := run.Parse(raw)
		if err != nil {
			return err
		}
		if doc.Demo {
			continue
		}
		if err := s.SaveRun(ctx, doc, raw); errors.Is(err, store.ErrDeleted) {
			continue
		} else if err != nil {
			return err
		}
		added++
	}
	fmt.Printf("%d runs imported\n", added)
	return nil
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
