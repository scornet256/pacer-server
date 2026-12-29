package web

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"git.simoncor.net/golang/pacer-server/internal/store"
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

func TestWorkIsLimitedPerProfile(t *testing.T) {
	l := newLimits()
	var last func()
	for range workAtOnce {
		last, _ = l.start(1)
	}
	if _, ok := l.start(1); ok {
		t.Error("one profile can take everything")
	}
	if done, ok := l.start(2); !ok {
		t.Error("another profile has to wait for it")
	} else {
		done()
	}
	last()
	if _, ok := l.start(1); !ok || len(l.work) != 1 {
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

func TestMemoryIsShared(t *testing.T) {
	l := newLimits()
	if !l.hold(memory) || l.hold(1) {
		t.Error("there is no end to it")
	}
	l.hold(-memory)
	body := &held{Reader: strings.NewReader("a run"), limits: l}
	if _, err := io.ReadAll(body); err != nil || l.held != 5 {
		t.Errorf("%d held, %v", l.held, err)
	}
	l.hold(memory - 5)
	if _, err := io.ReadAll(&held{Reader: strings.NewReader("more"), limits: l}); !errors.Is(err, store.ErrBusy) {
		t.Errorf("more than there is: %v", err)
	}
	l.hold(5 - memory)
	if body.done(); l.held != 0 {
		t.Errorf("%d is never given back", l.held)
	}
}

// isFree waits until everything is given back: a visitor can have the whole answer just before that.
func (l *limits) isFree() bool {
	for range 200 {
		l.mu.Lock()
		free := l.held == 0 && len(l.work) == 0
		l.mu.Unlock()
		if free {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

func TestNothingIsUnpackedBeforeItsTurn(t *testing.T) {
	s := start(t)
	c := s.browser()
	s.post(c, "/demo")
	for range readAtOnce {
		s.limits.reading <- struct{}{}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	for _, path := range []string{"/", "/runs", "/runs/trash"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if res, err := c.Do(req); err == nil {
			_ = res.Body.Close()
			t.Errorf("%s did not wait", path)
		}
	}
	for range readAtOnce {
		<-s.limits.reading
	}
	s.limits.hold(memory)
	if status, text, _ := s.do(c, "GET", "/runs", "", nil); status != http.StatusTooManyRequests || !strings.Contains(text, "too busy") {
		t.Errorf("a list without memory for it: %d", status)
	}
	s.limits.hold(-memory)
	if status, _, _ := s.do(c, "GET", "/runs", "", nil); status != http.StatusOK || !s.limits.isFree() {
		t.Errorf("after that: %d, %d held", status, s.limits.held)
	}
}

func TestListsOfRunsAreLimited(t *testing.T) {
	s := start(t)
	c := s.browser()
	s.post(c, "/demo")
	long := `{"ids":["` + strings.Repeat("a", maxChoice) + `"]}`
	form := "run=" + strings.Repeat("a", maxChoice)
	send := func(path, body, kind string) int {
		status, _, _ := s.do(c, "POST", path, "", []byte(body), "Content-Type", kind, "Sec-Fetch-Site", "same-origin")
		return status
	}
	const isJSON, isForm = "application/json", "application/x-www-form-urlencoded"
	if got := send("/settings/import", long, isJSON); got != http.StatusBadRequest {
		t.Errorf("a list that is too long: %d", got)
	}
	for _, path := range []string{"/runs/trash", "/runs/trash/restore", "/runs/trash/delete"} {
		if got := send(path, form, isForm); got != http.StatusBadRequest {
			t.Errorf("%s with too many runs: %d", path, got)
		}
	}
	s.limits.hold(memory)
	if got := send("/settings/import", `{"ids":[]}`, isJSON); got == http.StatusOK {
		t.Error("a list without memory for it")
	}
	s.limits.hold(-memory)
	if got := send("/settings/import", `{"ids":[]}`, isJSON); got != http.StatusOK || !s.limits.isFree() {
		t.Errorf("after that: %d, %d held", got, s.limits.held)
	}
}

func TestAPageTakesItsMemoryBeforeItIsMade(t *testing.T) {
	s := start(t)
	c := s.browser()
	s.post(c, "/demo")
	w := &server{store: s.store, limits: newLimits()}
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/runs", nil)
	made, refused := 0, 0
	page := func() {
		w.heavy(httptest.NewRecorder(), r, 1, func(error) { refused++ }, func(rw http.ResponseWriter) {
			made++
			if w.limits.held < 64<<10 {
				t.Errorf("only %d held", w.limits.held)
			}
			_, _ = rw.Write([]byte("a page"))
		})
	}
	page()
	if made != 1 || refused != 0 || w.limits.held != 0 {
		t.Errorf("made %d, refused %d, held %d", made, refused, w.limits.held)
	}
	w.limits.hold(memory)
	page()
	if made != 1 || refused != 1 || w.limits.held != memory || len(w.limits.reading) != 0 {
		t.Errorf("without memory: made %d, refused %d, held %d", made, refused, w.limits.held)
	}
}
