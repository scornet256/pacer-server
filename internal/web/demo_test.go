package web

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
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
	if status, text, _ := s.do(a, "GET", "/runs/"+all[0], "", nil); status != 200 || !strings.Contains(text, `class="weather"`) {
		t.Errorf("a demo run: %d, or it has no weather", status)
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
	body, kind := s.form("file", export)
	if _, text, _ := s.do(a, "POST", "/settings/import", "", body, "Content-Type", kind); !strings.Contains(text, "1 imported") {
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
	if waiting, err := s.store.WithoutWeather(t.Context()); err != nil || len(waiting) != 0 {
		t.Errorf("%d demo runs wait for weather: %v", len(waiting), err)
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
	_, export, _ := s.do(c, "GET", "/settings/export", "", nil)
	body, kind := s.form("file", export)
	if _, text, at := s.do(s.browser(), "POST", "/restore", "", body, "Content-Type", kind); at != "/login" || !strings.Contains(text, "only demo runs") {
		t.Errorf("a profile made of demo runs, at %s", at)
	}
	own := s.browser()
	s.enter(own)
	if _, text, _ := s.do(own, "POST", "/settings/import", "", body, "Content-Type", kind); !strings.Contains(text, "Demo runs were left out") {
		t.Error("nothing said about the demo runs")
	}
	if n := len(s.runIDs(own)); n != 0 {
		t.Errorf("%d demo runs in a real profile", n)
	}
}

// The script of the page stops at the first list that is not there, and then draws no graph at all.
func TestRunPagesHaveEveryList(t *testing.T) {
	s := start(t)
	c, _ := s.look()
	missing := regexp.MustCompile(`"(bands|pace|t|lat|lon|lines)":null`)
	for _, id := range s.runIDs(c) {
		status, text, _ := s.do(c, "GET", "/runs/"+id, "", nil)
		if found := missing.FindString(text); status != 200 || found != "" {
			t.Errorf("run %s: %d %s", id, status, found)
		}
	}
}
