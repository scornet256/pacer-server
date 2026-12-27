package link

import (
	"errors"
	"testing"
	"time"
)

func phone(id int64) func(Link) (int64, int64, error) {
	return func(Link) (int64, int64, error) { return 3, id, nil }
}

func start(l *Links, kind Kind, space int64) Link {
	started, _ := l.Start(kind, space, "Firefox")
	_ = l.Offer(started.Browser, "browser key")
	return started
}

func wrong(code string) string {
	if code == "000000" {
		return "111111"
	}
	return "000000"
}

func TestPairing(t *testing.T) {
	l := New()
	started := start(l, Pair, 3)
	if polled, ok := l.Poll(started.Browser); !ok || polled.State != Waiting || polled.Code != "" {
		t.Fatal("the browser should be waiting, without a code")
	}
	ticket, _, err := l.Scan(started.Token, Phone{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.Scan(started.Token, Phone{}, false); !errors.Is(err, ErrGone) {
		t.Error("a QR code works only once")
	}
	polled, _ := l.Poll(started.Browser)
	if polled.State != Scanned || len(polled.Code) != 6 {
		t.Fatalf("the browser should show a code, got %q", polled.Code)
	}
	if err := l.Confirm(ticket, wrong(polled.Code), "", 0, phone(7)); !errors.Is(err, ErrWrongCode) {
		t.Errorf("wrong code: got %v", err)
	}
	if err := l.Confirm(ticket, polled.Code, "", 0, phone(7)); err != nil {
		t.Fatal(err)
	}
	if done, _ := l.Poll(started.Browser); done.State != Done || done.Device != 7 || done.Space != 3 {
		t.Error("the browser should hear about it")
	}
	if _, ok := l.Poll(started.Browser); ok {
		t.Error("the result is handed out once")
	}
	if err := l.Confirm(ticket, polled.Code, "", 0, phone(7)); !errors.Is(err, ErrGone) {
		t.Error("a code works only once")
	}
}

func TestLoginNeedsTheSamePairedPhone(t *testing.T) {
	l := New()
	started := start(l, Login, 0)
	if _, _, err := l.Scan(started.Token, Phone{}, false); !errors.Is(err, ErrNotPaired) {
		t.Errorf("unpaired phone: got %v", err)
	}
	welcome := start(l, Login, 0)
	if _, _, err := l.Scan(welcome.Token, Phone{}, true); err != nil {
		t.Errorf("a newcomer: got %v", err)
	}
	ticket, _, err := l.Scan(started.Token, Phone{ID: 7, Space: 9}, false)
	if err != nil {
		t.Fatal(err)
	}
	polled, _ := l.Poll(started.Browser)
	if err := l.Confirm(ticket, polled.Code, "", 8, phone(8)); !errors.Is(err, ErrGone) {
		t.Errorf("another phone: got %v", err)
	}
	if err := l.Confirm(ticket, polled.Code, "", 7, phone(7)); err != nil {
		t.Error(err)
	}
}

func TestPhoneThatIsInTheProfileAlready(t *testing.T) {
	l := New()
	started := start(l, Pair, 3)
	if _, _, err := l.Scan(started.Token, Phone{ID: 7, Space: 3}, true); !errors.Is(err, ErrSame) {
		t.Errorf("got %v", err)
	}
	if polled, _ := l.Poll(started.Browser); polled.State != Waiting {
		t.Error("the code should still work for another phone")
	}
	if _, _, err := l.Scan(started.Token, Phone{ID: 8, Space: 4}, true); err != nil {
		t.Errorf("a phone of another profile: %v", err)
	}
}

func TestFiveTries(t *testing.T) {
	l := New()
	started := start(l, Pair, 3)
	ticket, _, _ := l.Scan(started.Token, Phone{}, false)
	polled, _ := l.Poll(started.Browser)
	for range maxTries {
		_ = l.Confirm(ticket, wrong(polled.Code), "", 0, phone(7))
	}
	if err := l.Confirm(ticket, polled.Code, "", 0, phone(7)); !errors.Is(err, ErrGone) {
		t.Error("guessing should end the link")
	}
}

func TestExpires(t *testing.T) {
	l := New()
	now := time.Now()
	l.now = func() time.Time { return now }
	started := start(l, Pair, 3)
	now = now.Add(TTL)
	if _, _, err := l.Scan(started.Token, Phone{}, false); !errors.Is(err, ErrGone) {
		t.Errorf("got %v", err)
	}
	if _, ok := l.Poll(started.Browser); ok {
		t.Error("the browser should see it expired")
	}
}

func TestEmptyKeysFindNothing(t *testing.T) {
	l := New()
	l.Start(Pair, 3, "Firefox")
	if err := l.Confirm("", "", "", 0, phone(1)); !errors.Is(err, ErrGone) {
		t.Errorf("got %v", err)
	}
	if _, ok := l.Poll(""); ok {
		t.Error("an empty cookie found a link")
	}
}

func TestTheKeyTravels(t *testing.T) {
	l := New()
	bare, _ := l.Start(Pair, 3, "Firefox")
	if _, _, err := l.Scan(bare.Token, Phone{}, true); !errors.Is(err, ErrGone) {
		t.Error("a QR code works before the browser has a key")
	}
	pair := start(l, Pair, 3)
	if err := l.Give(pair.Browser, "early"); !errors.Is(err, ErrGone) {
		t.Error("a box before the scan")
	}
	ticket, scanned, err := l.Scan(pair.Token, Phone{ID: 7, Space: 3, Key: "phone key", Bare: true}, true)
	if err != nil || scanned.BrowserKey != "browser key" {
		t.Fatalf("a phone without the key of its profile: %v %+v", err, scanned)
	}
	if err := l.Offer(pair.Browser, "another"); !errors.Is(err, ErrGone) {
		t.Error("the browser changed its key after the scan")
	}
	polled, _ := l.Poll(pair.Browser)
	if polled.PhoneKey != "phone key" {
		t.Error("the browser did not get the key of the phone")
	}
	if err := l.Give(pair.Browser, "from the browser"); err != nil {
		t.Fatal(err)
	}
	got := ""
	if err := l.Confirm(ticket, polled.Code, "from the phone", 7, func(x Link) (int64, int64, error) {
		got = x.Box
		return 3, 7, nil
	}); err != nil || got != "from the browser" {
		t.Errorf("the phone got %q, %v", got, err)
	}

	login := start(l, Login, 0)
	ticket, _, _ = l.Scan(login.Token, Phone{ID: 7, Space: 3}, true)
	polled, _ = l.Poll(login.Browser)
	if err := l.Give(login.Browser, "from the browser"); err != nil {
		t.Fatal(err)
	}
	if err := l.Confirm(ticket, polled.Code, "from the phone", 7, phone(7)); err != nil {
		t.Fatal(err)
	}
	if done, _ := l.Poll(login.Browser); done.Box != "from the phone" {
		t.Errorf("the browser got %q", done.Box)
	}
}

func TestAFloodDoesNotEndTheLinksOfOthers(t *testing.T) {
	l := New()
	first, _ := l.Start(Login, 0, "Firefox")
	for range maxOpen - 1 {
		l.open = append(l.open, &Link{Kind: Login, State: Waiting, Expires: first.Expires})
	}
	if _, ok := l.Start(Login, 0, "Firefox"); ok {
		t.Error("there is no end to it")
	}
	if _, ok := l.Poll(first.Browser); !ok {
		t.Error("the first one is gone")
	}
	if _, ok := l.Start(Pair, 1, "Firefox"); !ok {
		t.Error("logins keep out who adds a phone")
	}
}
