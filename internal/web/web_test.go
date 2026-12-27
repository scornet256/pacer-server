package web

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"git.simoncor.net/golang/pacer-server/internal/demo"
	"git.simoncor.net/golang/pacer-server/internal/link"
	"git.simoncor.net/golang/pacer-server/internal/run"
	"git.simoncor.net/golang/pacer-server/internal/store"
)

type site struct {
	*testing.T
	url    string
	store  *store.Store
	links  *link.Links
	limits *limits

	proofs map[int64]string // what the phones of a profile prove with
}

func start(t *testing.T) *site {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "pacer.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	handler, inside, err := build(Config{BaseURL: "http://pacer.test", Zone: time.UTC, Version: "test"}, s)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return &site{t, server.URL, s, inside.links, inside.limits, map[int64]string{}}
}

func (s *site) browser() *http.Client {
	jar, err := cookiejar.New(nil)
	if err != nil {
		s.Fatal(err)
	}
	return &http.Client{Jar: jar}
}

func (s *site) do(c *http.Client, method, path, key string, body []byte, headers ...string) (int, string, string) {
	s.Helper()
	req, err := http.NewRequestWithContext(s.Context(), method, s.url+path, bytes.NewReader(body))
	if err != nil {
		s.Fatal(err)
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := c.Do(req)
	if err != nil {
		s.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	text, err := io.ReadAll(res.Body)
	if err != nil {
		s.Fatal(err)
	}
	return res.StatusCode, string(text), res.Request.URL.Path
}

// enter logs a browser in to a new space, with a link from the command line.
func (s *site) enter(c *http.Client) *store.Space {
	s.Helper()
	space, err := s.store.NewSpace(s.Context())
	if err != nil {
		s.Fatal(err)
	}
	code, err := space.NewCode(s.Context())
	if err != nil {
		s.Fatal(err)
	}
	if status, _, at := s.post(c, "/enter", "code", code); status != 200 || at != "/settings" {
		s.Fatalf("enter: %d at %s", status, at)
	}
	if status, _, _ := s.post(s.browser(), "/enter", "code", code); status != 404 {
		s.Errorf("a login link used twice: %d", status)
	}
	return space
}

// post sends a form without files.
func (s *site) post(c *http.Client, path string, fields ...string) (int, string, string) {
	s.Helper()
	form := url.Values{}
	for i := 0; i < len(fields); i += 2 {
		form.Add(fields[i], fields[i+1])
	}
	return s.do(c, "POST", path, "", []byte(form.Encode()), "Content-Type", "application/x-www-form-urlencoded")
}

func (s *site) trash(c *http.Client, id string) (int, string, string) {
	s.Helper()
	return s.post(c, "/runs/trash", "run", id)
}

// phone is the key of a phone in a new space.
func (s *site) phone() string {
	s.Helper()
	space, err := s.store.NewSpace(s.Context())
	if err != nil {
		s.Fatal(err)
	}
	_, key, err := space.AddDevice(s.Context(), "phone")
	if err != nil {
		s.Fatal(err)
	}
	return key
}

func (s *site) json(c *http.Client, path, key string, body any) (int, map[string]any) {
	s.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		s.Fatal(err)
	}
	status, text, _ := s.do(c, "POST", path, key, raw)
	var got map[string]any
	if err := json.Unmarshal([]byte(text), &got); text != "" && err != nil {
		s.Fatalf("%s: %s", path, text)
	}
	return status, got
}

// connect opens a page with a QR code, and lets a phone scan it and type the digits.
func (s *site) connect(c *http.Client, page, key string) map[string]any {
	s.Helper()
	if status, text, _ := s.do(c, "GET", page, "", nil); status != 200 || !strings.Contains(text, `class="qr"`) {
		s.Fatalf("%s shows no QR code (%d)", page, status)
	}
	at, _ := url.Parse(s.url)
	var token string
	for _, cookie := range c.Jar.Cookies(at) {
		if cookie.Name == linkCookie {
			token = s.links.TokenFor(cookie.Value)
		}
	}
	phone := &http.Client{}
	if status, _, _ := s.do(c, "POST", "/link/key", "", []byte(`{"publicKey":"`+publicKey+`"}`)); status != 204 {
		s.Fatalf("offering a key: %d", status)
	}
	status, scan := s.json(phone, "/api/v1/link/scan", key, map[string]string{"token": token, "publicKey": publicKey})
	if status != 200 {
		s.Fatalf("scan: %d %v", status, scan)
	}
	_, text, _ := s.do(c, "GET", "/link/status", "", nil)
	var state map[string]string
	if err := json.Unmarshal([]byte(text), &state); err != nil || state["state"] != "scanned" {
		s.Fatalf("status: %s", text)
	}
	if scan["gives"] == "browser" {
		if status, text, _ := s.do(c, "POST", "/link/box", "", []byte(`{"box":"from the browser","proof":"`+s.proof(c, key)+`"}`)); status != 204 {
			s.Fatalf("giving the key: %d %s", status, text)
		}
	}
	proof := s.proof(c, key)
	status, done := s.json(phone, "/api/v1/link/confirm", key, map[string]any{
		"ticket": scan["ticket"], "code": state["code"], "name": "Test <phone>", "box": "from the phone", "proof": proof,
	})
	if status != 200 {
		s.Fatalf("confirm: %d %v", status, done)
	}
	if given, _ := done["key"].(string); given != "" {
		if found, err := s.store.DeviceByToken(s.Context(), given); err == nil {
			s.proofs[found.Space] = proof
		}
	}
	if _, text, _ = s.do(c, "GET", "/link/status", "", nil); !strings.Contains(text, `"done"`) {
		s.Fatalf("status after confirming: %s", text)
	}
	return done
}

var publicKey = base64.StdEncoding.EncodeToString(make([]byte, 65))

// proof is the one of the profile a QR code is about: that of the browser, or else of the phone.
func (s *site) proof(c *http.Client, key string) string {
	s.Helper()
	at, _ := url.Parse(s.url)
	for _, cookie := range c.Jar.Cookies(at) {
		if cookie.Name == sessionCookie {
			if found, err := s.store.SessionByToken(s.Context(), cookie.Value); err == nil {
				return s.proofOf(found.Space)
			}
		}
	}
	if found, err := s.store.DeviceByToken(s.Context(), key); err == nil {
		return s.proofOf(found.Space)
	}
	return newProof()
}

func (s *site) proofOf(space int64) string {
	if s.proofs[space] == "" {
		s.proofs[space] = newProof()
	}
	return s.proofs[space]
}

func newProof() string {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	return base64.StdEncoding.EncodeToString(raw)
}

func example(t *testing.T) (id string, raw, packed []byte) {
	t.Helper()
	file, err := os.ReadFile("../run/testdata/run-3.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	zip, err := gzip.NewReader(bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	if raw, err = io.ReadAll(zip); err != nil {
		t.Fatal(err)
	}
	raw = boxed(t, raw)
	packed = pack(raw, gzip.BestSpeed)
	return regexp.MustCompile(`"id":"([0-9a-f-]{36})"`).FindStringSubmatch(string(raw))[1], raw, packed
}

// boxed is a run as phones and browsers send it.
func boxed(t *testing.T, raw []byte) []byte {
	t.Helper()
	parts, err := run.Divide(raw, "NL")
	if err != nil {
		t.Fatal(err)
	}
	key, err := demo.Key()
	if err != nil {
		t.Fatal(err)
	}
	x := store.Sealed{Schema: "pacer.sealed/v1", Open: parts.Open}
	id := regexp.MustCompile(`"id":"([^"]+)"`).FindStringSubmatch(string(parts.Open))[1]
	if x.Place, err = key.Seal("place", id, parts.Place); err != nil {
		t.Fatal(err)
	}
	if x.Route, err = key.Seal("route", id, parts.Route); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(x)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// send imports a sealed run as files.js does, and gives what the server wanted.
func (s *site) send(c *http.Client, id string, run []byte) map[string]any {
	s.Helper()
	status, want := s.json(c, "/settings/import", "", map[string]any{"ids": []string{id}})
	if status != 200 {
		s.Fatalf("import: %d %v", status, want)
	}
	if fresh, _ := want["new"].([]any); len(fresh) == 1 {
		if status, text, _ := s.do(c, "PUT", "/settings/import/"+id, "", run); status != 204 {
			s.Fatalf("import of the run: %d %s", status, text)
		}
	}
	return want
}

func TestFromFirstPhoneToRestore(t *testing.T) {
	s := start(t)
	first := s.browser()
	key, _ := s.connect(first, "/login", "")["key"].(string)
	if key == "" {
		t.Fatal("the phone got no key")
	}

	id, raw, packed := example(t)
	phone := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	for range 2 { // sending it again changes nothing
		if status, text, _ := s.do(phone, "PUT", "/api/v1/runs/"+id, key, packed, "Content-Encoding", "gzip"); status != 204 {
			t.Fatalf("upload: %d %s", status, text)
		}
	}
	if _, text, _ := s.do(phone, "GET", "/api/v1/runs", key, nil); strings.Count(text, id) != 1 {
		t.Errorf("list: %s", text)
	}
	if _, text, _ := s.do(phone, "GET", "/api/v1/runs/"+id, key, nil); strings.TrimSpace(text) != string(raw) {
		t.Error("the run does not come back as it was sent")
	}
	if status, _, _ := s.do(phone, "PUT", "/api/v1/schedules", key, []byte(`[{"id":"a"}]`)); status != 204 {
		t.Errorf("schedules: %d", status)
	}
	if _, text, _ := s.do(phone, "GET", "/api/v1/schedules", key, nil); text != `[{"id":"a"}]` {
		t.Errorf("schedules: %s", text)
	}

	// a second browser logs in with the phone
	second := s.browser()
	if _, _, at := s.do(second, "GET", "/", "", nil); at != "/login" {
		t.Errorf("not logged in, but at %s", at)
	}
	s.connect(second, "/login", key)
	for _, path := range []string{"/", "/runs", "/runs/" + id, "/runs/" + id + "/sealed", "/settings"} {
		if status, _, at := s.do(second, "GET", path, "", nil); status != 200 || at != path {
			t.Errorf("%s: %d at %s", path, status, at)
		}
	}
	if _, text, _ := s.do(second, "GET", "/settings", "", nil); strings.Contains(text, "<phone>") {
		t.Error("the name of a phone is not escaped")
	}

	// a run deleted on the website stays deleted
	if status, _, at := s.trash(second, id); status != 200 || at != "/runs" {
		t.Errorf("delete: %d at %s", status, at)
	}
	if status, _, _ := s.do(phone, "PUT", "/api/v1/runs/"+id, key, raw); status != 410 {
		t.Errorf("upload after deleting: %d", status)
	}

	// disconnecting ends the phone and the browsers it logged in
	if status, _, _ := s.do(phone, "DELETE", "/api/v1/device", key, nil); status != 204 {
		t.Errorf("unpair: %d", status)
	}
	if status, _, _ := s.do(phone, "GET", "/api/v1/status", key, nil); status != 401 {
		t.Errorf("status after unpairing: %d", status)
	}
	for _, c := range []*http.Client{first, second} {
		if _, _, at := s.do(c, "GET", "/runs", "", nil); at == "/runs" {
			t.Error("the browser of a phone that left is still logged in")
		}
	}

	// it comes back to the same space, with another key
	again, _ := s.connect(s.browser(), "/login", key)["key"].(string)
	if again == "" || again == key {
		t.Fatal("no new key after coming back")
	}
	if _, text, _ := s.do(phone, "GET", "/api/v1/schedules", again, nil); text != `[{"id":"a"}]` {
		t.Errorf("not back in the same space: %s", text)
	}
	if status, _, _ := s.do(phone, "GET", "/api/v1/status", key, nil); status != 401 {
		t.Errorf("the old key still works: %d", status)
	}
}

func TestEveryoneSeesOnlyTheirOwn(t *testing.T) {
	s := start(t)
	id, raw, _ := example(t)
	anna, bo := s.browser(), s.browser()
	annas, _ := s.connect(anna, "/login", "")["key"].(string)
	bos, _ := s.connect(bo, "/login", "")["key"].(string)
	api := &http.Client{}
	if status, _, _ := s.do(api, "PUT", "/api/v1/runs/"+id, annas, raw); status != 204 {
		t.Fatalf("upload: %d", status)
	}
	s.do(api, "PUT", "/api/v1/schedules", annas, []byte(`[{"id":"a"}]`))
	s.do(anna, "POST", "/settings/units", "", []byte("distance=imperial"), "Content-Type", "application/x-www-form-urlencoded")

	for _, path := range []string{"/runs/" + id, "/runs/" + id + "/sealed"} {
		if status, _, _ := s.do(bo, "GET", path, "", nil); status != 404 {
			t.Errorf("%s of someone else: %d", path, status)
		}
	}
	for _, path := range []string{"", "/restore", "/delete"} {
		if _, _, at := s.post(bo, "/runs/trash"+path, "run", id); !strings.HasPrefix(at, "/runs") {
			t.Errorf("%s ends at %s", path, at)
		}
	}
	if status, _, _ := s.do(anna, "GET", "/runs/"+id, "", nil); status != 200 {
		t.Errorf("someone else could throw a run away: %d", status)
	}
	for _, path := range []string{"/", "/runs", "/settings/export"} {
		if _, text, _ := s.do(bo, "GET", path, "", nil); strings.Contains(text, id) || strings.Contains(text, " mi") {
			t.Errorf("%s shows something of someone else", path)
		}
	}
	if status, _, _ := s.do(api, "GET", "/api/v1/runs/"+id, bos, nil); status != 404 {
		t.Errorf("the run of someone else over the API: %d", status)
	}
	if _, text, _ := s.do(api, "GET", "/api/v1/runs", bos, nil); strings.Contains(text, id) {
		t.Error("the list has a run of someone else")
	}
	if _, text, _ := s.do(api, "GET", "/api/v1/schedules", bos, nil); text != "[]" {
		t.Errorf("schedules of someone else: %s", text)
	}

	// phones and browsers of someone else cannot be removed; ids simply count up from 1
	for _, path := range []string{"/settings/phones/1/remove", "/settings/browsers/1/remove"} {
		if status, _, _ := s.do(bo, "POST", path, "", nil); status != 404 {
			t.Errorf("%s of someone else: %d", path, status)
		}
	}

	// the same run in two spaces is two runs
	if status, _, _ := s.do(api, "PUT", "/api/v1/runs/"+id, bos, raw); status != 204 {
		t.Errorf("the same run in another space: %d", status)
	}
	s.trash(bo, id)
	if status, _, _ := s.do(anna, "GET", "/runs/"+id, "", nil); status != 200 {
		t.Errorf("deleted by someone else: %d", status)
	}

	// a second phone, paired from the settings, does share everything
	second, _ := s.connect(anna, "/settings/pair", "")["key"].(string)
	if _, text, _ := s.do(api, "GET", "/api/v1/runs", second, nil); !strings.Contains(text, id) {
		t.Error("a second phone does not see the runs")
	}
}

func TestRemovingYourOnlyPhoneKeepsYouIn(t *testing.T) {
	s := start(t)
	here, there := s.browser(), s.browser()
	key, _ := s.connect(here, "/login", "")["key"].(string)
	s.connect(there, "/login", key)
	s.do(here, "POST", "/settings/phones/1/remove", "", nil)
	if _, _, at := s.do(here, "GET", "/runs", "", nil); at != "/runs" {
		t.Error("removing the phone locked the browser out")
	}
	if _, _, at := s.do(there, "GET", "/runs", "", nil); at == "/runs" {
		t.Error("another browser of the removed phone is still in")
	}
	// removed on the website is for good: that key does not bring anyone back
	s.connect(s.browser(), "/login", key)
	if spaces, _ := s.store.Spaces(t.Context()); len(spaces) != 2 {
		t.Errorf("a removed phone came back: %+v", spaces)
	}
}

func TestClosedForNewcomers(t *testing.T) {
	s := start(t)
	handler, inside, err := build(Config{BaseURL: "http://pacer.test", Zone: time.UTC, Closed: true}, s.store)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	s.url, s.links = server.URL, inside.links
	c := s.browser()
	if key, _ := s.connect(c, "/login", "")["key"].(string); key == "" {
		t.Fatal("the first phone has to get in")
	}
	started, _ := inside.links.Start(link.Login, 0, "")
	_ = inside.links.Offer(started.Browser, publicKey)
	status, got := s.json(&http.Client{}, "/api/v1/link/scan", "", map[string]string{"token": started.Token, "publicKey": publicKey})
	if status != 403 || got["error"] != "not_paired" {
		t.Errorf("a newcomer: %d %v", status, got)
	}
	if status, _ := s.json(s.browser(), "/restore", "", map[string]string{"proof": newProof()}); status != 429 {
		t.Errorf("a newcomer with a file: %d", status)
	}
	if key, _ := s.connect(c, "/settings/pair", "")["key"].(string); key == "" {
		t.Error("a second phone of the same person has to work")
	}
}

func TestStrangersGetNothing(t *testing.T) {
	s := start(t)
	id, raw, _ := example(t)
	c := s.browser()
	for _, path := range []string{"/", "/runs", "/runs/" + id, "/runs/" + id + "/sealed", "/settings", "/settings/pair", "/settings/export"} {
		if _, _, at := s.do(c, "GET", path, "", nil); at != "/login" {
			t.Errorf("%s ends at %s", path, at)
		}
	}
	for path, method := range map[string]string{
		"/api/v1/status": "GET", "/api/v1/runs": "GET", "/api/v1/runs/" + id: "PUT", "/api/v1/schedules": "GET", "/api/v1/device": "DELETE",
	} {
		if status, _, _ := s.do(c, method, path, "wrong", raw); status != 401 {
			t.Errorf("%s: %d", path, status)
		}
	}
	if status, _, _ := s.do(c, "POST", "/logout", "", nil, "Sec-Fetch-Site", "cross-site"); status != 403 {
		t.Errorf("a post from another site: %d", status)
	}
}

func TestBadUploads(t *testing.T) {
	s := start(t)
	key := s.phone()
	id, raw, packed := example(t)
	other := "00000000-0000-0000-0000-000000000000"
	for name, c := range map[string]struct {
		id     string
		body   []byte
		coding string
		want   int
	}{
		"another id":   {other, raw, "", 422},
		"not a run":    {id, []byte("{}"), "", 422},
		"half a file":  {id, packed[:len(packed)/2], "gzip", 400},
		"not gzip":     {id, raw, "gzip", 400},
		"gzip bomb":    {id, bomb(t), "gzip", 413},
		"path tricks":  {"..%2F..%2Fetc", raw, "", 422},
		"plain upload": {id, raw, "", 204},
	} {
		if status, text, _ := s.do(&http.Client{}, "PUT", "/api/v1/runs/"+c.id, key, c.body, "Content-Encoding", c.coding); status != c.want {
			t.Errorf("%s: got %d, want %d: %s", name, status, c.want, text)
		}
	}
}

func bomb(t *testing.T) []byte {
	t.Helper()
	var out bytes.Buffer
	zip := gzip.NewWriter(&out)
	block := make([]byte, 1<<20)
	for range maxRun>>20 + 1 {
		if _, err := zip.Write(block); err != nil {
			t.Fatal(err)
		}
	}
	if err := zip.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestUnits(t *testing.T) {
	s := start(t)
	id, raw, _ := example(t)
	c := s.browser()
	key, _ := s.connect(c, "/login", "")["key"].(string)
	s.do(&http.Client{}, "PUT", "/api/v1/runs/"+id, key, raw)
	for form, want := range map[string][]string{
		"distance=metric&speed=pace&clock=24":    {" km", "/km"},
		"distance=imperial&speed=pace&clock=12":  {" mi", "/mi", " PM"},
		"distance=imperial&speed=speed&clock=24": {" mi", "mph"},
	} {
		if status, _, at := s.do(c, "POST", "/settings/units", "", []byte(form), "Content-Type", "application/x-www-form-urlencoded"); status != 200 || at != "/settings" {
			t.Fatalf("saving: %d at %s", status, at)
		}
		_, text, _ := s.do(c, "GET", "/runs", "", nil)
		for _, part := range want {
			if !strings.Contains(text, part) {
				t.Errorf("%s: no %q on the page", form, part)
			}
		}
	}
	u := units{Units: store.Units{Imperial: true, Speed: true}}
	if got := u.Pace(360) + u.PaceUnit(); got != "6.2mph" {
		t.Errorf("10 km/h is %s", got)
	}
	if got := (units{Units: store.Units{Imperial: true}}).Pace(360); got != "9:39" {
		t.Errorf("6:00 /km is %s /mi", got)
	}
}

func TestFilesWithoutAPhone(t *testing.T) {
	s := start(t)
	c := s.browser()
	s.enter(c)
	id, raw, _ := example(t)
	if want := s.send(c, id, raw); want["known"] != 0.0 || want["back"] != 0.0 {
		t.Errorf("one run: %v", want)
	}
	_, export, _ := s.do(c, "GET", "/settings/export", "", nil)
	if !json.Valid([]byte(export)) || strings.Count(export, id) != 1 || strings.Contains(export, `"lat"`) {
		t.Fatal("the export is not whole, or not sealed")
	}
	if want := s.send(c, id, raw); want["known"] != 1.0 {
		t.Errorf("a second import should change nothing: %v", want)
	}
	s.trash(c, id)
	if want := s.send(c, id, raw); want["back"] != 1.0 {
		t.Errorf("an import should bring back a run from the trash: %v", want)
	}
	s.trash(c, id)
	s.post(c, "/runs/trash/empty")
	s.send(c, id, raw)
	if status, _, _ := s.do(c, "GET", "/runs/"+id, "", nil); status != 200 {
		t.Errorf("an import should bring back a deleted run: %d", status)
	}
	if status, _ := s.json(c, "/settings/import", "", map[string]any{"ids": []string{"../x"}}); status != 422 {
		t.Errorf("a strange id: %d", status)
	}
	for result, want := range map[string]string{
		"1.0.0": "Runs: 1 imported.", "0.2.1.units.demo": "Runs: 0 imported, 2 already here, 1 could not be read. The units are now as in the file. Demo runs were left out.",
		"other": "That is not a Pacer export.", "<b>": "", "1.x": "",
	} {
		if got := importMessage(result); got != want {
			t.Errorf("%s: %q", result, got)
		}
	}
}

func TestStartFromAFile(t *testing.T) {
	s := start(t)
	id, raw, _ := example(t)
	c, proof := s.browser(), newProof()
	if status, _ := s.json(c, "/restore", "", map[string]string{"proof": "nonsense"}); status != 400 {
		t.Errorf("without a key: %d", status)
	}
	if spaces, _ := s.store.Spaces(t.Context()); len(spaces) != 0 {
		t.Fatal("that made a profile")
	}
	if status, got := s.json(c, "/restore", "", map[string]string{"proof": proof}); status != 204 {
		t.Fatalf("restoring: %d %v", status, got)
	}
	s.send(c, id, raw)
	if status, _, _ := s.do(c, "GET", "/runs/"+id, "", nil); status != 200 {
		t.Errorf("the restored run: %d", status)
	}
	if status, _ := s.json(s.browser(), "/recover", "", map[string]string{"proof": proof}); status != 200 {
		t.Errorf("the recovery code of that profile: %d", status)
	}
}

func TestOldAppsAreToldToUpdate(t *testing.T) {
	s := start(t)
	id, _, _ := example(t)
	if status, text, _ := s.do(&http.Client{}, "PUT", "/api/v1/runs/"+id, s.phone(), []byte(`{"schema":"pacer.run/v1"}`)); status != 426 || !strings.Contains(text, "old_app") {
		t.Errorf("a readable run: %d %s", status, text)
	}
}

func TestOnlyWithHTTPS(t *testing.T) {
	for address, fine := range map[string]bool{
		"https://pacer.test": true, "http://localhost:8080": true, "http://pacer.test": false, "http://192.168.1.2:8080": false,
	} {
		if _, err := New(Config{BaseURL: address, Zone: time.UTC}, nil); (err == nil) != fine {
			t.Errorf("%s: %v", address, err)
		}
	}
}

func TestLimitedNewcomers(t *testing.T) {
	s := start(t)
	var err error
	for range 100 {
		if _, err = s.store.NewSpace(t.Context()); err != nil {
			break
		}
	}
	if !errors.Is(err, store.ErrBusy) {
		t.Errorf("got %v", err)
	}
}

func TestTrash(t *testing.T) {
	s := start(t)
	id, raw, _ := example(t)
	c, api := s.browser(), &http.Client{}
	key, _ := s.connect(c, "/login", "")["key"].(string)
	upload := func() int {
		status, _, _ := s.do(api, "PUT", "/api/v1/runs/"+id, key, raw)
		return status
	}
	upload()
	if _, text, at := s.trash(c, id); at != "/runs" || !strings.Contains(text, "1 run moved to the") {
		t.Errorf("throwing away ends at %s", at)
	}
	// gone everywhere, and the phone does not bring it back
	for _, path := range []string{"/", "/runs", "/settings/export"} {
		if _, text, _ := s.do(c, "GET", path, "", nil); strings.Contains(text, id) {
			t.Errorf("%s still has it", path)
		}
	}
	if status, _, _ := s.do(c, "GET", "/runs/"+id, "", nil); status != 404 {
		t.Errorf("the page of the run: %d", status)
	}
	if _, text, _ := s.do(api, "GET", "/api/v1/runs", key, nil); strings.Contains(text, id) {
		t.Error("the phone still sees it")
	}
	if status := upload(); status != 410 {
		t.Errorf("uploading a run from the trash: %d", status)
	}
	if _, text, _ := s.do(c, "GET", "/runs/trash", "", nil); !strings.Contains(text, id) || !strings.Contains(text, "30 days left") {
		t.Error("not in the trash")
	}

	// back again
	if _, text, _ := s.post(c, "/runs/trash/restore", "run", id); !strings.Contains(text, "1 run put back") {
		t.Error("not put back")
	}
	if status, _, _ := s.do(c, "GET", "/runs/"+id, "", nil); status != 200 {
		t.Errorf("after putting it back: %d", status)
	}

	// only what is in the trash can be deleted for good
	s.post(c, "/runs/trash/delete", "run", id)
	s.post(c, "/runs/trash/empty")
	if status := upload(); status != 204 {
		t.Fatalf("a run that was not in the trash is gone: %d", status)
	}

	// an import takes it out of the trash too
	s.trash(c, id)
	if want := s.send(c, id, raw); want["back"] != 1.0 {
		t.Error("the import did not bring it back")
	}

	s.trash(c, id)
	if _, text, _ := s.post(c, "/runs/trash/empty"); !strings.Contains(text, "1 run deleted for good") || strings.Contains(text, id) {
		t.Error("the trash is not empty")
	}
	if status := upload(); status != 410 {
		t.Errorf("uploading after emptying the trash: %d", status)
	}
}

func TestMovingToAnotherProfile(t *testing.T) {
	s := start(t)
	id, raw, _ := example(t)
	api, here, there := &http.Client{}, s.browser(), s.browser()
	key, _ := s.connect(here, "/login", "")["key"].(string)
	s.do(api, "PUT", "/api/v1/runs/"+id, key, raw)
	proof := newProof()
	s.json(there, "/restore", "", map[string]string{"proof": proof})
	s.proofs[2] = proof
	s.send(there, id, raw)

	// a phone that is here already is told so
	at, _ := s.links.Start(link.Pair, 1, "")
	_ = s.links.Offer(at.Browser, publicKey)
	if status, got := s.json(api, "/api/v1/link/scan", key, map[string]string{"token": at.Token, "publicKey": publicKey}); status != 409 || got["error"] != "same_profile" {
		t.Errorf("the same profile: %d %v", status, got)
	}
	// one of another profile gets to know that
	at, _ = s.links.Start(link.Pair, 2, "")
	_ = s.links.Offer(at.Browser, publicKey)
	if _, got := s.json(api, "/api/v1/link/scan", key, map[string]string{"token": at.Token, "publicKey": publicKey}); got["move"] != true || got["kind"] != "pair" {
		t.Errorf("another profile: %v", got)
	}

	moved, _ := s.connect(there, "/settings/pair", key)["key"].(string)
	if status, _, _ := s.do(api, "GET", "/api/v1/runs", key, nil); status != 401 {
		t.Errorf("the key of the old profile still works: %d", status)
	}
	if status, _, _ := s.do(api, "GET", "/api/v1/runs/"+id, moved, nil); status != 200 {
		t.Errorf("the run in the new profile: %d", status)
	}
	if _, _, at := s.do(here, "GET", "/runs/"+id, "", nil); at != "/runs/"+id {
		t.Error("the old profile cannot be reached any more")
	}

	// back again; and a profile that has nothing left goes
	s.trash(there, id)
	s.post(there, "/runs/trash/empty")
	s.connect(here, "/settings/pair", moved)
	if spaces, _ := s.store.Spaces(t.Context()); len(spaces) != 1 || spaces[0].ID != 1 {
		t.Errorf("left: %+v", spaces)
	}
}

func TestDeleteProfile(t *testing.T) {
	s := start(t)
	id, raw, _ := example(t)
	c, other, api := s.browser(), s.browser(), &http.Client{}
	key, _ := s.connect(c, "/login", "")["key"].(string)
	others, _ := s.connect(other, "/login", "")["key"].(string)
	for _, k := range []string{key, others} {
		s.do(api, "PUT", "/api/v1/runs/"+id, k, raw)
	}
	if _, text, at := s.post(c, "/settings/profile/delete"); at != "/login" || !strings.Contains(text, "Your profile is deleted") {
		t.Errorf("ends at %s", at)
	}
	if _, _, at := s.do(c, "GET", "/runs", "", nil); at != "/login" {
		t.Error("the browser is still logged in")
	}
	if status, _, _ := s.do(api, "GET", "/api/v1/runs", key, nil); status != 401 {
		t.Errorf("the key of the phone still works: %d", status)
	}
	if status, _, _ := s.do(other, "GET", "/runs/"+id, "", nil); status != 200 {
		t.Errorf("someone else lost a run: %d", status)
	}
	if spaces, _ := s.store.Spaces(t.Context()); len(spaces) != 1 {
		t.Errorf("left: %+v", spaces)
	}
}

func TestUnitsTravelWithTheFile(t *testing.T) {
	s := start(t)
	c := s.browser()
	space := s.enter(c)
	if err := space.SaveUnits(t.Context(), store.Units{F: true}); err != nil {
		t.Fatal(err)
	}
	send := func(units string) any {
		_, want := s.json(c, "/settings/import", "", map[string]any{"ids": []string{}, "units": json.RawMessage(units)})
		return want["units"]
	}
	// As the app writes it: without a temperature, so that one stays.
	changed := send(`{"imperial":true,"speed":true,"h12":false,"date":"month"}`)
	if got, _ := space.Units(t.Context()); got != (store.Units{Imperial: true, Speed: true, F: true, Date: store.MonthFirst}) {
		t.Errorf("after an export of the app: %+v", got)
	}
	if changed != true {
		t.Error("the change is not mentioned")
	}
	_, export, _ := s.do(c, "GET", "/settings/export", "", nil)
	if err := space.SaveUnits(t.Context(), store.Units{}); err != nil {
		t.Fatal(err)
	}
	send(`null`)
	send(`"odd"`)
	if got, _ := space.Units(t.Context()); got != (store.Units{Date: store.DayFirst}) {
		t.Errorf("files without units changed them: %+v", got)
	}
	var file struct{ Units json.RawMessage }
	if err := json.Unmarshal([]byte(export), &file); err != nil {
		t.Fatal(err)
	}
	send(string(file.Units))
	if got, _ := space.Units(t.Context()); got != (store.Units{Imperial: true, Speed: true, F: true, Date: store.MonthFirst}) {
		t.Errorf("after an export of the server: %+v", got)
	}
}

func TestDates(t *testing.T) {
	at := time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)
	for choice, want := range map[string][4]string{
		"":               {"21 Dec", "Mon 21 Dec", "21 December 2026", "Monday 21 December 2026"},
		store.MonthFirst: {"Dec 21", "Mon, Dec 21", "December 21, 2026", "Monday, December 21, 2026"},
		store.ISODate:    {"2026-12-21", "2026-12-21", "2026-12-21", "2026-12-21"},
	} {
		u := units{Units: store.Units{Date: choice}, zone: time.UTC}
		if got := [4]string{u.Day(at), u.Weekday(at), u.FullDate(at), u.Title(at)}; got != want {
			t.Errorf("%q: got %q", choice, got)
		}
	}
}

func TestCodeScannedWithTheCamera(t *testing.T) {
	s := start(t)
	status, text, _ := s.do(s.browser(), "GET", "/link", "", nil)
	if status != http.StatusOK || !strings.Contains(text, "data-open-app") {
		t.Errorf("got %d without a way into the app", status)
	}
}

func TestWeekNumbers(t *testing.T) {
	for day, want := range map[string]int{"2026-12-21": 52, "2026-12-28": 53, "2027-01-04": 1, "2025-12-29": 1} {
		start, err := time.Parse(time.DateOnly, day)
		if err != nil {
			t.Fatal(err)
		}
		if got := (week{Start: start}).Number(); got != want {
			t.Errorf("%s is week %d, want %d", day, got, want)
		}
	}
}

func TestTexts(t *testing.T) {
	for got, want := range map[string]string{
		clock(2537): "42:17", clock(3737): "1:02:17", clock(59.6): "1:00",
		marathons(4000): "9% of a marathon", marathons(42000): "a marathon", marathons(111000): "2.6 marathons",
		ago(30 * time.Second): "just now", ago(time.Hour): "1 hour ago", ago(49 * time.Hour): "2 days ago",
		browser("Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0"): "Firefox on Linux",
		browser(""): "A browser",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestTheKeyComesAlong(t *testing.T) {
	s := start(t)
	api, c := &http.Client{}, s.browser()
	if status, got := s.json(api, "/api/v1/link/scan", "", map[string]string{"token": "x"}); status != 426 || got["error"] != "old_app" {
		t.Errorf("an app without encryption: %d %v", status, got)
	}
	done := s.connect(c, "/login", "")
	key, _ := done["key"].(string)
	if done["box"] != nil {
		t.Error("the phone gave the key, and got one back")
	}
	if done = s.connect(c, "/settings/pair", ""); done["box"] != "from the browser" {
		t.Errorf("a second phone got %v", done["box"])
	}

	// the settings know which key it is, and the code opens the profile
	space := s.store.Space(1)
	id, err := space.KeyID(t.Context())
	if err != nil || len(id) != 16 {
		t.Fatalf("key id %q, %v", id, err)
	}
	if _, text, _ := s.do(c, "GET", "/settings", "", nil); !strings.Contains(text, `data-key="`+id+`"`) || !strings.Contains(text, "data-show") {
		t.Error("the settings do not know the key")
	}
	if _, text, _ := s.do(api, "GET", "/api/v1/status", key, nil); !strings.Contains(text, id) {
		t.Errorf("status: %s", text)
	}
	fresh := s.browser()
	if status, _ := s.json(fresh, "/recover", "", map[string]string{"proof": newProof()}); status != 404 {
		t.Errorf("an unknown code: %d", status)
	}
	if status, _ := s.json(fresh, "/recover", "", map[string]string{"proof": s.proof(c, "")}); status != 200 {
		t.Errorf("the right code: %d", status)
	}
	if _, _, at := s.do(fresh, "GET", "/settings", "", nil); at != "/settings" {
		t.Error("the recovery code did not log in")
	}

	// nobody can put another key in its place
	for proof, want := range map[string]int{s.proof(c, ""): 204, newProof(): 409, "nonsense": 400} {
		if status, _, _ := s.do(api, "PUT", "/api/v1/key", key, []byte(`{"proof":"`+proof+`"}`)); status != want {
			t.Errorf("a phone that says which key it has: %d, want %d", status, want)
		}
	}
	if err := space.SetProof(t.Context(), "another"); !errors.Is(err, store.ErrOtherKey) {
		t.Errorf("another key: %v", err)
	}
}
