package store

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.simoncor.net/golang/pacer-server/internal/demo"
	"git.simoncor.net/golang/pacer-server/internal/run"
)

// example is a run as phones had it, and the same one sealed.
func example(t *testing.T) (raw []byte, x *Sealed) {
	t.Helper()
	file, err := os.Open("../run/testdata/run-3.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	zip, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	if raw, err = io.ReadAll(zip); err != nil {
		t.Fatal(err)
	}
	return raw, sealed(t, raw)
}

func sealed(t *testing.T, raw []byte) *Sealed {
	t.Helper()
	doc, err := run.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	parts, err := run.Divide(raw, "NL")
	if err != nil {
		t.Fatal(err)
	}
	key, err := demo.Key()
	if err != nil {
		t.Fatal(err)
	}
	x := &Sealed{Schema: sealedSchema, Open: parts.Open}
	if x.Place, err = key.Seal("place", doc.ID, parts.Place); err != nil {
		t.Fatal(err)
	}
	if x.Route, err = key.Seal("route", doc.ID, parts.Route); err != nil {
		t.Fatal(err)
	}
	return x
}

func open(t *testing.T) (*Store, *Space, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pacer.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	space, err := s.NewSpace(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return s, space, path
}

func TestReadableRunsAreSealedByThePhone(t *testing.T) {
	s, space, path := open(t)
	ctx := t.Context()
	raw, x := example(t)
	doc, err := run.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	old, err := packed(raw)
	if err != nil {
		t.Fatal(err)
	}
	// as the migration leaves it, in the trash and with a name that was given on the website
	for _, query := range []string{`INSERT INTO runs (n, space, id, start, schedule, distance_m, run_distance_m, duration_s,
		moving_s, breaks, uploaded, named, trashed) VALUES (7, ?1, ?2, 1, '', 1, 1, 1, 1, 0, 1, 5, 9e12)`,
		`INSERT INTO documents (run, document) SELECT 7, ?3 WHERE ?1 > 0 AND ?2 <> ''`,
		`INSERT INTO readable SELECT 7, 'secret name', 'NL', '{"tempC":4}' WHERE ?1 > 0 AND ?2 <> ''`} {
		args := []any{space.ID, doc.ID, old}
		if _, err := s.db.Exec(query, args[:2+strings.Count(query, "?3")]...); err != nil {
			t.Fatal(err)
		}
	}
	if ids, err := space.ReadableIDs(ctx); err != nil || len(ids) != 1 || ids[0] != doc.ID {
		t.Fatalf("readable: %v, %v", ids, err)
	}
	whole, country, err := space.Readable(ctx, doc.ID)
	if err != nil || country != "NL" || !strings.Contains(string(whole), `"secret name"`) || !strings.Contains(string(whole), `"tempC":4`) ||
		!strings.Contains(string(whole), `"lat"`) {
		t.Errorf("not whole: %s, %v", country, err)
	}
	if err := space.SealReadable(ctx, x); err != nil {
		t.Fatal(err)
	}
	if n, err := space.CountReadable(ctx); err != nil || n != 0 {
		t.Errorf("%d left, %v", n, err)
	}
	if err := space.SealReadable(ctx, x); !errors.Is(err, ErrNotFound) {
		t.Errorf("sealing twice: %v", err)
	}
	if trash, err := space.Trash(ctx); err != nil || len(trash) != 1 || !bytes.Equal(trash[0].Place, x.Place) {
		t.Errorf("it left the trash, %v", err)
	}

	// nothing readable stays behind in the files
	for _, name := range []string{path, path + "-wal"} {
		content, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(content, []byte("secret name")) || bytes.Contains(content, old[100:200]) {
			t.Errorf("%s still has the readable run", filepath.Base(name))
		}
	}
}

func TestSaveRunTakesOnlySealedOnes(t *testing.T) {
	_, space, _ := open(t)
	raw, x := example(t)
	for name, change := range map[string]func(x *Sealed){
		"no boxes":      func(x *Sealed) { x.Place, x.Route = nil, nil },
		"a loose route": func(x *Sealed) { x.Route = []byte(`{"lat":[52]}`) },
		"a whole run":   func(x *Sealed) { x.Open = raw },
		"no schema":     func(x *Sealed) { x.Schema = "" },
	} {
		bad := *x
		change(&bad)
		if err := space.SaveRun(t.Context(), &bad); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := space.SaveRun(t.Context(), x); err != nil {
		t.Error(err)
	}
}

// The box with the name that was chosen last stays, whatever comes in later.
func TestTheLastNameWins(t *testing.T) {
	_, space, _ := open(t)
	ctx := t.Context()
	raw, plain := example(t)
	id := plainID(t, plain)
	named := func(name string, at time.Time) *Sealed {
		changed, err := run.Put(raw, map[string]any{"name": name, "namedAt": at})
		if err != nil {
			t.Fatal(err)
		}
		return sealed(t, changed)
	}
	expect := func(when string, want *Sealed) {
		t.Helper()
		if got, err := space.Run(ctx, id); err != nil || !bytes.Equal(got.Place, want.Place) || !bytes.Equal(got.Route, plain.Route) && when == "first" {
			t.Errorf("%s: another box, %v", when, err)
		}
	}
	save := func(x *Sealed) {
		t.Helper()
		if err := space.SaveRun(ctx, x); err != nil {
			t.Fatal(err)
		}
	}
	save(plain)
	expect("first", plain)
	here := named("here", time.Now())
	if err := space.SetPlace(ctx, id, here.Place); err != nil {
		t.Fatal(err)
	}
	save(plain)
	expect("sent again without a name", here)
	save(named("older", time.Now().Add(-time.Hour)))
	expect("an older name", here)
	newer := named("newer", time.Now().Add(time.Hour))
	save(newer)
	expect("a newer name", newer)
	if err := space.SetPlace(ctx, id, here.Place); err != nil {
		t.Fatal(err)
	}
	expect("named here again, with a clock that is behind", here)
	got, err := space.Run(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if doc, err := run.ParseOpen(got.Open); err != nil || doc.Named() <= time.Now().UnixMilli() {
		t.Errorf("the phone cannot see that this name is newer: %v", err)
	}
	if err := space.SetPlace(ctx, "another", here.Place); !errors.Is(err, ErrNotFound) {
		t.Errorf("a run that is not there: %v", err)
	}
	if err := space.SetPlace(ctx, id, []byte("a name")); !errors.Is(err, ErrNotSealed) {
		t.Errorf("a name that is not sealed: %v", err)
	}
}

func plainID(t *testing.T, x *Sealed) string {
	t.Helper()
	var doc struct{ ID string }
	if err := json.Unmarshal(x.Open, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.ID
}
