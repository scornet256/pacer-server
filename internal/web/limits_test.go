package web

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDemosAreLimited(t *testing.T) {
	l, now := newLimits(), time.Now()
	l.since, l.now = now, func() time.Time { return now }
	for i := range demosAtOnce {
		if !l.demo() {
			t.Fatalf("demo %d is refused", i)
		}
	}
	if l.demo() {
		t.Error("there is no end to it")
	}
	now = now.Add(demoEvery)
	if !l.demo() || l.demo() {
		t.Error("after a while there is room for exactly one more")
	}
}

func TestUploadsAreLimitedPerProfile(t *testing.T) {
	l := newLimits()
	var last func()
	for range uploadsAtOnce {
		last, _ = l.upload(1)
	}
	if _, ok := l.upload(1); ok {
		t.Error("one profile can take everything")
	}
	if done, ok := l.upload(2); !ok {
		t.Error("another profile has to wait for it")
	} else {
		done()
	}
	last()
	if _, ok := l.upload(1); !ok || len(l.uploads) != 1 {
		t.Error("what is done still counts")
	}
}

func TestLookingAtALoginLinkDoesNotUseIt(t *testing.T) {
	s := start(t)
	space, err := s.store.NewSpace(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	code, err := space.NewCode(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	c := s.browser()
	for _, path := range []string{"/enter", "/enter?code=" + code} {
		if status, text, at := s.do(c, "GET", path, "", nil); status != http.StatusOK || !strings.Contains(text, "data-enter") || strings.Contains(at, "settings") {
			t.Errorf("%s: %d at %s", path, status, at)
		}
	}
	if _, _, at := s.post(c, "/enter", "code", code); at != "/settings" {
		t.Errorf("the link brings to %s", at)
	}
}
