package web

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"git.simoncor.net/golang/pacer-server/internal/demo"
)

func (s *site) look() (*http.Client, string) {
	s.Helper()
	c := s.browser()
	status, text, at := s.post(c, "/demo")
	if status != 200 || at != "/" || !strings.Contains(text, `class="demo-bar"`) {
		s.Fatalf("demo: %d at %s", status, at)
	}
	return c, text
}

func (s *site) runIDs(c *http.Client) []string {
	s.Helper()
	_, text, _ := s.do(c, "GET", "/runs", "", nil)
	var ids []string
	for _, m := range regexp.MustCompile(`name="run" value="([^"]+)"`).FindAllStringSubmatch(text, -1) {
		ids = append(ids, m[1])
	}
	return ids
}

func TestDemoIsOfOneVisitor(t *testing.T) {
	s := start(t)
	a, _ := s.look()
	b, _ := s.look()
	all := s.runIDs(a)
	if len(all) < 55 {
		t.Fatalf("%d runs", len(all))
	}
	if status, text, _ := s.do(a, "GET", "/runs/"+all[0], "", nil); status != 200 || !strings.Contains(text, `data-code="`+demo.Code) {
		t.Errorf("a demo run: %d, or the browser gets no key", status)
	}

	// Everything works, and only for this visitor.
	_, export, _ := s.do(a, "GET", "/settings/export", "", nil)
	s.trash(a, all[0])
	s.post(a, "/runs/trash/empty")
	s.post(a, "/settings/units", "distance", "imperial")
	if n := len(s.runIDs(a)); n != len(all)-1 {
		t.Errorf("%d runs left of %d", n, len(all))
	}
	if n := len(s.runIDs(b)); n != len(all) {
		t.Errorf("another visitor has %d runs", n)
	}
	if strings.Count(export, `"pacer.sealed/v1"`) != len(all) {
		t.Error("not every run is in the export")
	}
	if _, want := s.json(a, "/settings/import", "", map[string]any{"ids": all}); want["back"] != 1.0 || want["known"] != float64(len(all)-1) {
		t.Error("the deleted run did not come back from the export")
	}
	if status, _, _ := s.do(a, "GET", "/runs/"+all[0], "", nil); status != 200 {
		t.Errorf("the run that came back: %d", status)
	}

	// Leaving throws it away; who comes back starts over.
	s.post(a, "/logout")
	if _, _, at := s.do(a, "GET", "/runs", "", nil); at != "/login" {
		t.Errorf("logged out, but at %s", at)
	}
	if n, err := s.store.DropDemos(t.Context()); err != nil || n != 0 {
		t.Errorf("%d demos in use were deleted: %v", n, err)
	}
	c, text := s.look()
	if n := len(s.runIDs(c)); n != len(all) || strings.Contains(text, "min/mi") {
		t.Errorf("a new demo is not new: %d runs", n)
	}
}

func TestDemoIsNoProfile(t *testing.T) {
	s := start(t)
	c, _ := s.look()
	spaces, err := s.store.Spaces(t.Context())
	if err != nil || len(spaces) != 0 {
		t.Errorf("%d spaces: %v", len(spaces), err)
	}

	// A demo cannot get a phone, but the phone can log this browser in to runs of its own.
	if _, _, at := s.do(c, "GET", "/settings/pair", "", nil); at != "/login" {
		t.Errorf("pairing in a demo is at %s", at)
	}
	s.connect(c, "/login", "")
	if _, text, _ := s.do(c, "GET", "/", "", nil); strings.Contains(text, `class="demo-bar"`) {
		t.Error("still in the demo after logging in")
	}
	if n := len(s.runIDs(c)); n != 0 {
		t.Errorf("%d demo runs came along", n)
	}
}

func TestDemoRunsStayInTheDemo(t *testing.T) {
	s := start(t)
	c, _ := s.look()
	id := s.runIDs(c)[0]
	_, run, _ := s.do(c, "GET", "/runs/"+id+"/sealed", "", nil)
	own := s.browser()
	s.enter(own)
	if status, text, _ := s.do(own, "PUT", "/settings/import/"+id, "", []byte(run)); status != 422 {
		t.Errorf("a demo run in a real profile: %d %s", status, text)
	}
}

func TestRenameInADemo(t *testing.T) {
	s := start(t)
	c, _ := s.look()
	all := s.runIDs(c)
	var other struct{ Place []byte }
	_, text, _ := s.do(c, "GET", "/runs/"+all[1]+"/sealed", "", nil)
	if err := json.Unmarshal([]byte(text), &other); err != nil {
		t.Fatal(err)
	}
	if status, _ := s.json(c, "/runs/"+all[0]+"/place", "", other); status != 204 {
		t.Errorf("renaming: %d", status)
	}
	stranger := s.browser()
	s.enter(stranger)
	if status, _ := s.json(stranger, "/runs/"+all[0]+"/place", "", other); status != 404 {
		t.Errorf("renaming a run of someone else: %d", status)
	}
}

// The script of the page stops at the first list that is not there, and then draws no graph at all.
func TestRunPagesHaveEveryList(t *testing.T) {
	s := start(t)
	c, _ := s.look()
	missing := regexp.MustCompile(`"(bands|pace|t|segment|kinds|place|route)":null`)
	for _, id := range s.runIDs(c) {
		status, text, _ := s.do(c, "GET", "/runs/"+id, "", nil)
		if found := missing.FindString(text); status != 200 || found != "" {
			t.Errorf("run %s: %d %s", id, status, found)
		}
	}
}

func TestEveryWeekShowsItsTotal(t *testing.T) {
	s := start(t)
	c, _ := s.look()
	_, text, _ := s.do(c, "GET", "/", "", nil)
	bars := strings.Count(text, `role="listitem"`)
	empty := strings.Count(text, " · 0 runs")
	if totals := strings.Count(text, `class="bar-value"`); bars != weeksShown || totals != bars-empty {
		t.Errorf("%d weeks, %d without a run, %d totals", bars, empty, totals)
	}
}
