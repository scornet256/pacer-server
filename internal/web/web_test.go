package web

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"mime/multipart"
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

	"git.simoncor.net/golang/pacer-server/internal/link"
	"git.simoncor.net/golang/pacer-server/internal/store"
)

type site struct {
	*testing.T
	url   string
	store *store.Store
	links *link.Links
}

func start(t *testing.T) *site {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "pacer.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	handler, links, err := build(Config{BaseURL: "http://pacer.test", Zone: time.UTC, Version: "test"}, s)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return &site{t, server.URL, s, links}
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

// form makes what a browser sends; the field "file" becomes a file, without a name when it is empty.
func (s *site) form(fields ...string) ([]byte, string) {
	s.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for i := 0; i < len(fields); i += 2 {
		name, value := fields[i], fields[i+1]
		if name != "file" {
			_ = form.WriteField(name, value)
			continue
		}
		file := ""
		if value != "" {
			file = "runs.json"
		}
		part, err := form.CreateFormFile(name, file)
		if err != nil {
			s.Fatal(err)
		}
		_, _ = part.Write([]byte(value))
	}
	_ = form.Close()
	return body.Bytes(), form.FormDataContentType()
}

func (s *site) setup(c *http.Client) {
	s.Helper()
	code, err := s.store.NewSetupCode(s.Context())
	if err != nil {
		s.Fatal(err)
	}
	form, kind := s.form("code", strings.ToLower(code), "file", "")
	post := []string{"Content-Type", kind}
	if status, _, at := s.do(c, "POST", "/setup", "", form, post...); status != 200 || at != "/settings/pair" {
		s.Fatalf("setup: %d at %s", status, at)
	}
	if status, _, _ := s.do(s.browser(), "POST", "/setup", "", form, post...); status != 403 {
		s.Errorf("a setup code used twice: %d", status)
	}
}

func (s *site) json(c *http.Client, path, key string, body any) (int, map[string]any) {
	s.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		s.Fatal(err)
	}
	status, text, _ := s.do(c, "POST", path, key, raw)
	var got map[string]any
	if err := json.Unmarshal([]byte(text), &got); err != nil {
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
	status, scan := s.json(phone, "/api/v1/link/scan", key, map[string]string{"token": token})
	if status != 200 {
		s.Fatalf("scan: %d %v", status, scan)
	}
	_, text, _ := s.do(c, "GET", "/link/status", "", nil)
	var state map[string]string
	if err := json.Unmarshal([]byte(text), &state); err != nil || state["state"] != "scanned" {
		s.Fatalf("status: %s", text)
	}
	status, done := s.json(phone, "/api/v1/link/confirm", key,
		map[string]any{"ticket": scan["ticket"], "code": state["code"], "name": "Test <phone>"})
	if status != 200 {
		s.Fatalf("confirm: %d %v", status, done)
	}
	if _, text, _ = s.do(c, "GET", "/link/status", "", nil); !strings.Contains(text, `"done"`) {
		s.Fatalf("status after confirming: %s", text)
	}
	return done
}

func example(t *testing.T) (id string, raw, packed []byte) {
	t.Helper()
	packed, err := os.ReadFile("../run/testdata/run-3.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	zip, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		t.Fatal(err)
	}
	if raw, err = io.ReadAll(zip); err != nil {
		t.Fatal(err)
	}
	return regexp.MustCompile(`"id":"([0-9a-f-]{36})"`).FindStringSubmatch(string(raw))[1], raw, packed
}

func TestFromFirstPhoneToRestore(t *testing.T) {
	s := start(t)
	first := s.browser()
	s.setup(first)
	key, _ := s.connect(first, "/settings/pair", "")["key"].(string)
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
	if _, text, _ := s.do(phone, "GET", "/api/v1/runs/"+id, key, nil); text != string(raw) {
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
	for _, path := range []string{"/", "/runs", "/runs/" + id, "/runs/" + id + "/download", "/settings"} {
		if status, _, at := s.do(second, "GET", path, "", nil); status != 200 || at != path {
			t.Errorf("%s: %d at %s", path, status, at)
		}
	}
	if _, text, _ := s.do(second, "GET", "/settings", "", nil); strings.Contains(text, "<phone>") {
		t.Error("the name of a phone is not escaped")
	}

	// a run deleted on the website stays deleted
	if status, _, at := s.do(second, "POST", "/runs/"+id+"/delete", "", nil); status != 200 || at != "/runs" {
		t.Errorf("delete: %d at %s", status, at)
	}
	if status, _, _ := s.do(phone, "PUT", "/api/v1/runs/"+id, key, raw); status != 410 {
		t.Errorf("upload after deleting: %d", status)
	}

	// unpairing ends the phone and the browser it logged in, not the first one
	if status, _, _ := s.do(phone, "DELETE", "/api/v1/device", key, nil); status != 204 {
		t.Errorf("unpair: %d", status)
	}
	if status, _, _ := s.do(phone, "GET", "/api/v1/status", key, nil); status != 401 {
		t.Errorf("status after unpairing: %d", status)
	}
	if _, _, at := s.do(second, "GET", "/runs", "", nil); at == "/runs" {
		t.Error("the browser of a removed phone is still logged in")
	}
	if _, _, at := s.do(first, "GET", "/runs", "", nil); at != "/runs" {
		t.Error("the first browser was logged out too")
	}
}

func TestStrangersGetNothing(t *testing.T) {
	s := start(t)
	id, raw, _ := example(t)
	c := s.browser()
	for _, path := range []string{"/", "/runs", "/runs/" + id, "/runs/" + id + "/download", "/settings", "/settings/pair", "/settings/export"} {
		if _, _, at := s.do(c, "GET", path, "", nil); at != "/setup" {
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
	_, key, err := s.store.AddDevice(t.Context(), "phone")
	if err != nil {
		t.Fatal(err)
	}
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
	_, key, err := s.store.AddDevice(t.Context(), "phone")
	if err != nil {
		t.Fatal(err)
	}
	id, raw, _ := example(t)
	s.do(&http.Client{}, "PUT", "/api/v1/runs/"+id, key, raw)
	c := s.browser()
	s.setup(c)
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
	s.setup(c)
	id, raw, _ := example(t)
	send := func(content []byte) (int, string) {
		body, kind := s.form("file", string(content))
		status, text, _ := s.do(c, "POST", "/settings/import", "", body, "Content-Type", kind)
		return status, text
	}
	if status, text := send(raw); status != 200 || !strings.Contains(text, "Runs: 1 imported.") {
		t.Errorf("one run: %d", status)
	}
	_, export, _ := s.do(c, "GET", "/settings/export", "", nil)
	if !json.Valid([]byte(export)) || strings.Count(export, id) != 1 {
		t.Fatal("the export is not whole")
	}
	if _, text := send([]byte(export)); !strings.Contains(text, "0 imported, 1 already here") {
		t.Error("a second import should change nothing")
	}
	s.do(c, "POST", "/runs/"+id+"/delete", "", nil)
	if _, text := send([]byte(export)); !strings.Contains(text, "Runs: 1 imported.") {
		t.Error("an import should bring back a deleted run")
	}
	if _, text := send([]byte(`{"schema":"other"}`)); !strings.Contains(text, "not a Pacer export") {
		t.Error("another file should be refused")
	}
	if _, text := send([]byte(`{"schema":"pacer.export/v1","runs":[{}]}`)); !strings.Contains(text, "1 could not be read") {
		t.Error("a damaged run should be counted")
	}
}

func TestBackFromTheSetupPage(t *testing.T) {
	s := start(t)
	back := func() bool {
		_, text, _ := s.do(s.browser(), "GET", "/setup", "", nil)
		return strings.Contains(text, `href="/login"`)
	}
	if back() {
		t.Error("without a phone there is nothing to go back to")
	}
	if _, _, err := s.store.AddDevice(t.Context(), "Phone"); err != nil {
		t.Fatal(err)
	}
	if !back() {
		t.Error("no way back to the QR code")
	}
	c := s.browser()
	s.setup(c)
	if _, _, at := s.do(c, "GET", "/setup", "", nil); at != "/settings/pair" {
		t.Errorf("someone who is logged in ends at %s", at)
	}
}

func TestRestoreFromTheLoginPage(t *testing.T) {
	s := start(t)
	id, raw, _ := example(t)
	stranger := s.browser()
	body, kind := s.form("code", "AAAA-AAAA-AAAA-AAAA", "file", string(raw))
	if status, _, _ := s.do(stranger, "POST", "/setup", "", body, "Content-Type", kind); status != 403 {
		t.Errorf("a wrong code: %d", status)
	}
	// The file in front of the code: must not get in either.
	body, kind = s.form("file", string(raw), "code", "AAAA-AAAA-AAAA-AAAA")
	if status, _, _ := s.do(stranger, "POST", "/setup", "", body, "Content-Type", kind); status != 403 {
		t.Errorf("no code first: %d", status)
	}
	if runs, _ := s.store.Runs(t.Context()); len(runs) != 0 {
		t.Fatal("a file without the code was taken in")
	}
	code, err := s.store.NewSetupCode(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	c := s.browser()
	body, kind = s.form("code", code, "file", string(raw))
	_, text, at := s.do(c, "POST", "/setup", "", body, "Content-Type", kind)
	if !strings.HasPrefix(at, "/settings") || !strings.Contains(text, "Runs: 1 imported.") {
		t.Errorf("restoring ended at %s", at)
	}
	if status, _, _ := s.do(c, "GET", "/runs/"+id, "", nil); status != 200 {
		t.Errorf("the restored run: %d", status)
	}
}

func TestUnitsTravelWithTheFile(t *testing.T) {
	s := start(t)
	c := s.browser()
	s.setup(c)
	if err := s.store.SaveUnits(t.Context(), store.Units{F: true}); err != nil {
		t.Fatal(err)
	}
	send := func(content string) string {
		body, kind := s.form("file", content)
		_, text, _ := s.do(c, "POST", "/settings/import", "", body, "Content-Type", kind)
		return text
	}
	// As the app writes it: without a temperature, so that one stays.
	text := send(`{"schema":"pacer.export/v1","units":{"imperial":true,"speed":true,"h12":false},"runs":[]}`)
	if got, _ := s.store.Units(t.Context()); got != (store.Units{Imperial: true, Speed: true, F: true}) {
		t.Errorf("after an export of the app: %+v", got)
	}
	if !strings.Contains(text, "The units are now as in the file.") {
		t.Error("the change is not mentioned")
	}
	_, export, _ := s.do(c, "GET", "/settings/export", "", nil)
	if err := s.store.SaveUnits(t.Context(), store.Units{}); err != nil {
		t.Fatal(err)
	}
	send(`{"schema":"pacer.export/v1","runs":[]}`)
	send(`{"schema":"pacer.export/v1","units":"odd","runs":[]}`)
	if got, _ := s.store.Units(t.Context()); got != (store.Units{}) {
		t.Errorf("files without units changed them: %+v", got)
	}
	send(export)
	if got, _ := s.store.Units(t.Context()); got != (store.Units{Imperial: true, Speed: true, F: true}) {
		t.Errorf("after an export of the server: %+v", got)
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
