// Package link connects a phone and a browser: the browser shows a QR code, the phone scans it, only then the browser
// shows a 6-digit code, and typing that in the app completes it. Adding a phone to a space and logging in both work this
// way. A phone that is new here and scans the code of a login gets a space of its own.
package link

import (
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"
)

// Kind is what a link is for.
type Kind string

// The kinds of link.
const (
	Pair  Kind = "pair"  // the browser is logged in and adds a phone to its space
	Login Kind = "login" // a phone logs a browser in
)

// State is how far a link is.
type State string

// The states of a link.
const (
	Waiting State = "waiting" // for the scan
	Scanned State = "scanned" // the browser shows the code
	Done    State = "done"
)

const (
	// TTL is how long a QR code works.
	TTL      = 3 * time.Minute
	maxTries = 5
	maxOpen  = 20_000 // of a kind; when there are more, new ones have to wait
)

// Errors the phone gets back.
var (
	ErrGone      = errors.New("this code has expired or was already scanned")
	ErrWrongCode = errors.New("that code is not right")
	ErrNotPaired = errors.New("this phone is not paired yet")
	ErrNoKey     = errors.New("the key of the profile did not come along")
	ErrSame      = errors.New("this phone is in this profile already")
)

// Link is one QR code on a screen.
type Link struct {
	Kind    Kind
	Token   string // in the QR code
	Browser string // in a cookie: only the browser that asked gets the code and the result
	Agent   string // the browser, for the phone to show
	State   State
	Code    string // for the user to type, once scanned
	Space   int64  // that the browser is logged in to, or gets logged in to
	Device  int64  // the phone that completed it
	Expires time.Time

	// The public halves of the pairs that phone and browser made, and the key of the profile in a box that only the two
	// of them can open: the phone gives it when it logs a browser in, the browser when it adds a phone.
	BrowserKey string
	PhoneKey   string
	Box        string

	ticket string // for the phone that scanned
	phone  int64  // that phone, when paired
	tries  int
}

// Links are the open links. They live in memory: after a restart the page just asks for a new one.
type Links struct {
	mu   sync.Mutex
	open []*Link
	now  func() time.Time
}

// New makes an empty set.
func New() *Links { return &Links{now: time.Now} }

// Start opens a link for a browser; false when there are too many. Those that are open stay, so nobody can end the login
// of someone else, and logins do not keep out who is adding a phone.
func (l *Links) Start(kind Kind, space int64, agent string) (Link, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep()
	open := 0
	for _, x := range l.open {
		if x.Kind == kind {
			open++
		}
	}
	if open >= maxOpen {
		return Link{}, false
	}
	link := &Link{
		Kind: kind, Space: space, Token: rand.Text(), Browser: rand.Text(), Agent: agent, State: Waiting, Expires: l.now().Add(TTL),
	}
	l.open = append(l.open, link)
	return *link, true
}

// Phone is the one that scans. Everything is 0 when it is new here.
type Phone struct {
	ID    int64
	Space int64 // that it is connected to, 0 when it disconnected itself
	Key   string
	Bare  bool // it does not have the key of its profile
}

// Offer takes the public key of a browser, before its QR code is shown.
func (l *Links) Offer(browser, key string) error {
	return l.with(browser, Waiting, func(x *Link) { x.BrowserKey = key })
}

// Give takes the box from a browser that adds a phone. The phone gets it for the right code.
func (l *Links) Give(browser, box string) error {
	return l.with(browser, Scanned, func(x *Link) {
		if x.Kind == Pair {
			x.Box = box
		}
	})
}

func (l *Links) with(browser string, state State, work func(*Link)) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep()
	found := l.find(func(x *Link) string { return x.Browser }, browser)
	if found == nil || found.State != state {
		return ErrGone
	}
	work(found)
	return nil
}

// Scan is the phone reading the QR code. One that is new can only log in when newcomers are welcome. It works once per
// link.
func (l *Links) Scan(token string, phone Phone, newcomers bool) (ticket string, link Link, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep()
	found := l.find(func(x *Link) string { return x.Token }, token)
	if found == nil || found.State != Waiting || found.BrowserKey == "" {
		return "", Link{}, ErrGone
	}
	if found.Kind == Login && phone.ID == 0 && !newcomers {
		return "", Link{}, ErrNotPaired
	}
	if found.Kind == Pair && phone.Space == found.Space && !phone.Bare {
		return "", Link{}, ErrSame // the code still works for another phone
	}
	number, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", Link{}, err
	}
	found.State = Scanned
	found.Code = fmt.Sprintf("%06d", number)
	found.ticket = rand.Text()
	found.phone = phone.ID
	found.PhoneKey = phone.Key
	return found.ticket, *found, nil
}

// Confirm checks the typed code, and takes the box of a phone that logs a browser in. complete runs when it is right and returns the space and the phone; the link is
// done after that.
func (l *Links) Confirm(ticket, code, box string, device int64, complete func(Link) (space, phone int64, err error)) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep()
	found := l.find(func(x *Link) string { return x.ticket }, ticket)
	if found == nil || found.State != Scanned || found.phone != device {
		return ErrGone
	}
	if subtle.ConstantTimeCompare([]byte(found.Code), []byte(code)) != 1 {
		found.tries++
		if found.tries >= maxTries {
			l.remove(found)
			return ErrGone
		}
		return ErrWrongCode
	}
	if found.Kind == Login {
		found.Box = box
	}
	space, phone, err := complete(*found)
	if err != nil {
		return err
	}
	found.Space, found.Device = space, phone
	found.State = Done
	return nil
}

// Poll is the browser looking how far its link is. A link that is done is handed out once.
func (l *Links) Poll(browser string) (Link, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep()
	found := l.find(func(x *Link) string { return x.Browser }, browser)
	if found == nil {
		return Link{}, false
	}
	if found.State == Done {
		l.remove(found)
	}
	return *found, true
}

// TokenFor gives the token in the QR code of a browser's link, for tests.
func (l *Links) TokenFor(browser string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if found := l.find(func(x *Link) string { return x.Browser }, browser); found != nil {
		return found.Token
	}
	return ""
}

func (l *Links) find(key func(*Link) string, value string) *Link {
	if value == "" {
		return nil
	}
	for _, x := range l.open {
		if subtle.ConstantTimeCompare([]byte(key(x)), []byte(value)) == 1 {
			return x
		}
	}
	return nil
}

func (l *Links) remove(link *Link) {
	for i, x := range l.open {
		if x == link {
			l.open = append(l.open[:i:i], l.open[i+1:]...)
			return
		}
	}
}

func (l *Links) sweep() {
	kept := l.open[:0:0]
	for _, x := range l.open {
		if x.Expires.After(l.now()) {
			kept = append(kept, x)
		}
	}
	l.open = kept
}
