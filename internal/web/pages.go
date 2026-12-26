package web

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"git.simoncor.net/golang/pacer-server/internal/country"
	"git.simoncor.net/golang/pacer-server/internal/link"
	"git.simoncor.net/golang/pacer-server/internal/run"
	"git.simoncor.net/golang/pacer-server/internal/store"

	"rsc.io/qr"
)

// page is what every template gets; Data is its own part.
type page struct {
	Title   string
	Path    string // in the prompt, such as ~/runs
	Tab     string
	User    bool
	Demo    bool // someone who looks around, with made-up runs
	U       units
	TotalM  float64 // of all runs, for the bar
	Host    string
	Assets  string
	Version string
	Year    int
	Dark    []string
	Light   []string
	Data    any
}

var (
	dark  = []string{"macchiato", "midnight", "mocha", "noctalia", "nord", "tokyonight"}
	light = []string{"dawn", "gruvbox", "latte", "noctalia-light"}
)

func (w *server) parse() error {
	funcs := template.FuncMap{
		"clock":     clock,
		"hash":      func(id string) string { return id[:min(7, len(id))] },
		"ago":       func(t time.Time) string { return ago(time.Since(t)) },
		"icon":      icon,
		"flag":      country.Flag,
		"country":   country.Name,
		"marathons": marathons,
		"plural": func(n int, word string) string {
			if n == 1 {
				return "1 " + word
			}
			return strconv.Itoa(n) + " " + word + "s"
		},
		"list": func(items ...any) []any { return items },
		"thousands": func(n int) string {
			if n < 1000 {
				return strconv.Itoa(n)
			}
			return fmt.Sprintf("%d,%03d", n/1000, n%1000)
		},
	}
	names, err := fs.Glob(files, "templates/*.html")
	if err != nil {
		return err
	}
	w.pages = map[string]*template.Template{}
	for _, name := range names {
		base := path.Base(name)
		if base == "base.html" {
			continue
		}
		t, err := template.New("base.html").Funcs(funcs).ParseFS(files, "templates/base.html", name)
		if err != nil {
			return err
		}
		w.pages[strings.TrimSuffix(base, ".html")] = t
	}
	return nil
}

func (w *server) show(rw http.ResponseWriter, r *http.Request, status int, name string, p page) {
	p.Host, p.Assets, p.Version, p.Year, p.Dark, p.Light = w.host, w.assets, w.Version, time.Now().Year(), dark, light
	p.U = w.units(r)
	p.User, p.Demo = login(r).ID != 0, login(r).Demo
	if p.User {
		var err error
		if p.TotalM, err = w.space(r).DistanceM(r.Context()); err != nil {
			slog.Error("adding up the distance failed", "error", err)
		}
	}
	var out bytes.Buffer
	if err := w.pages[name].Execute(&out, p); err != nil {
		slog.Error("page failed", "page", name, "error", err)
		http.Error(rw, "something went wrong", http.StatusInternalServerError)
		return
	}
	body := out.Bytes()
	h := rw.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Vary", "Accept-Encoding")
	if takesGzip(r) {
		h.Set("Content-Encoding", "gzip")
		body = pack(body, gzip.BestSpeed)
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	rw.WriteHeader(status)
	_, _ = rw.Write(body)
}

func (w *server) fail(rw http.ResponseWriter, r *http.Request, err error) {
	status, title, text := http.StatusInternalServerError, "something went wrong", "The server's log says more."
	if errors.Is(err, store.ErrNotFound) {
		status, title, text = http.StatusNotFound, "no such file or directory", "There is nothing at this address."
	} else {
		slog.Error("request failed", "path", r.URL.Path, "error", err)
	}
	w.show(rw, r, status, "error", page{Title: title, Path: "~", Data: map[string]string{"Text": text, "Asked": r.URL.Path}})
}

// clock writes seconds as 42:17 or 1:02:17.
func clock(seconds float64) string {
	total := int(math.Round(seconds))
	if total >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", total/3600, total%3600/60, total%60)
	}
	return fmt.Sprintf("%d:%02d", total/60, total%60)
}

// marathons tells how many marathons a distance is.
func marathons(m float64) string {
	const marathon = 42195
	switch n := m / marathon; {
	case n < 0.95:
		return fmt.Sprintf("%.0f%% of a marathon", n*100)
	case n < 1.05:
		return "a marathon"
	default:
		return fmt.Sprintf("%.1f marathons", n)
	}
}

func ago(d time.Duration) string {
	count := func(n int, unit string) string {
		if n == 1 {
			return "1 " + unit + " ago"
		}
		return fmt.Sprintf("%d %ss ago", n, unit)
	}
	switch {
	case d < 2*time.Minute:
		return "just now"
	case d < time.Hour:
		return count(int(d.Minutes()), "minute")
	case d < 24*time.Hour:
		return count(int(d.Hours()), "hour")
	default:
		return count(int(d.Hours()/24), "day")
	}
}

// ---------- overview ----------

type total struct {
	Name      string
	Runs      int
	DistanceM float64
	RunM      float64
	MovingS   float64
	PaceS     float64
}

func (t *total) add(r store.Row) {
	t.Runs++
	t.DistanceM += r.DistanceM
	t.RunM += r.RunDistanceM
	t.MovingS += r.MovingS
	t.PaceS = run.Pace(t.RunM, t.MovingS)
}

type week struct {
	Start     time.Time
	End       time.Time
	Runs      int
	DistanceM float64
	Percent   int
	Label     bool
}

// Number is the ISO week, as on calendars here: it starts on Monday, and week 1 has the first Thursday of the year.
func (w week) Number() int {
	_, number := w.Start.ISOWeek()
	return number
}

const (
	weeksShown  = 12
	latestShown = 20 // the page shows as many of these as fit
)

func monday(t time.Time) time.Time {
	back := (int(t.Weekday()) + 6) % 7
	return time.Date(t.Year(), t.Month(), t.Day()-back, 0, 0, 0, 0, t.Location())
}

func (w *server) weeks(rows []store.Row, now time.Time) []week {
	weeks := make([]week, weeksShown)
	this := monday(now)
	for i := range weeks {
		start := this.AddDate(0, 0, -7*(weeksShown-1-i))
		weeks[i] = week{Start: start, End: start.AddDate(0, 0, 6)}
	}
	most := 0
	for _, r := range rows {
		start := monday(r.Start.In(w.Zone))
		for i := range weeks {
			if weeks[i].Start.Equal(start) {
				weeks[i].Runs++
				weeks[i].DistanceM += r.DistanceM
				if weeks[i].DistanceM > weeks[most].DistanceM {
					most = i
				}
			}
		}
	}
	for i := range weeks {
		if weeks[most].DistanceM > 0 {
			weeks[i].Percent = int(math.Round(100 * weeks[i].DistanceM / weeks[most].DistanceM))
		}
		weeks[i].Label = weeks[i].DistanceM > 0 && (i == most || i == weeksShown-1)
	}
	return weeks
}

func (w *server) home(rw http.ResponseWriter, r *http.Request) {
	rows, err := w.space(r).Runs(r.Context())
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	phones, err := w.space(r).Devices(r.Context())
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	now := time.Now().In(w.Zone)
	totals := []total{{Name: "this week"}, {Name: now.Format("January")}, {Name: now.Format("2006")}, {Name: "all time"}}
	for _, row := range rows {
		at := row.Start.In(w.Zone)
		totals[3].add(row)
		if at.Year() == now.Year() {
			totals[2].add(row)
			if at.Month() == now.Month() {
				totals[1].add(row)
			}
		}
		if !at.Before(monday(now)) {
			totals[0].add(row)
		}
	}
	w.show(rw, r, http.StatusOK, "home", page{Title: "Overview", Path: "~", Tab: "home", Data: map[string]any{
		"Paired": len(phones) > 0, "All": totals[3], "Totals": totals[:3], "Weeks": w.weeks(rows, now), "Latest": rows[:min(latestShown, len(rows))],
	}})
}

// ---------- runs ----------

type month struct {
	total
	Rows []store.Row
}

func (w *server) runs(rw http.ResponseWriter, r *http.Request) {
	rows, err := w.space(r).Runs(r.Context())
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	trash, err := w.space(r).Trash(r.Context())
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	var months []*month
	for _, row := range rows {
		name := row.Start.In(w.Zone).Format("January 2006")
		if len(months) == 0 || months[len(months)-1].Name != name {
			months = append(months, &month{total: total{Name: name}})
		}
		last := months[len(months)-1]
		last.add(row)
		last.Rows = append(last.Rows, row)
	}
	w.show(rw, r, http.StatusOK, "runs", page{Title: "Runs", Path: "~/runs", Tab: "runs", Data: map[string]any{
		"Months": months, "Trash": len(trash), "Moved": number(r, "trashed"),
	}})
}

const chartPoints = 500

type interval struct {
	Kind      string
	Label     string
	DurationS float64
	DistanceM float64
	PaceS     float64
}

type splitRow struct {
	run.Split
	Partial bool
	Percent int
	Fastest bool
}

type band [2]int64

// chart is what run.js draws; every value is on the same clock, in milliseconds since the start.
type chart struct {
	Units    units        `json:"units"`
	Duration int64        `json:"duration"`
	Bands    []band       `json:"bands"`
	Pace     []run.Sample `json:"pace"`
	Cadence  []run.Sample `json:"cadence"`
	Altitude []run.Sample `json:"altitude"`
	T        []int64      `json:"t"`
	Lat      []float64    `json:"lat"`
	Lon      []float64    `json:"lon"`
	Lines    []run.Line   `json:"lines"`
}

func (w *server) run(rw http.ResponseWriter, r *http.Request) {
	raw, err := w.space(r).Document(r.Context(), r.PathValue("id"))
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	d, err := run.Parse(raw)
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	data := chart{
		Units:    w.units(r),
		Duration: d.EndTime.Sub(d.StartTime).Milliseconds(),
		Pace:     run.Downsample(d.PaceSeries(), chartPoints),
		Cadence:  run.Downsample(d.CadenceSeries(), chartPoints),
		Altitude: run.Downsample(d.AltitudeSeries(), chartPoints),
		Bands:    []band{}, // a run without walks or breaks has none, and the page counts on a list
		T:        d.Track.T, Lat: d.Track.Lat, Lon: d.Track.Lon, Lines: d.Lines(),
	}
	var intervals []interval
	for _, s := range d.Segments {
		label := map[string]string{run.Run: "run", run.Walk: "walk", run.Stand: "stand"}[s.Type]
		if s.Type != run.Run {
			data.Bands = append(data.Bands, band{
				s.StartTime.Sub(d.StartTime).Milliseconds(), s.EndTime.Sub(d.StartTime).Milliseconds(),
			})
			if !d.Planned(s) {
				label += " (break)"
			}
		}
		seconds := s.Duration().Seconds()
		intervals = append(intervals, interval{
			strings.ToLower(s.Type), label, seconds, s.DistanceM, run.Pace(s.DistanceM, seconds),
		})
	}
	sky, err := w.space(r).Weather(r.Context(), d.ID)
	if err != nil {
		slog.Error("reading the weather failed", "error", err)
	}
	u := w.units(r)
	splits := d.Splits(u.UnitM())
	fastest, slowest := math.Inf(1), 0.0
	for _, s := range splits {
		fastest, slowest = min(fastest, s.PaceS()), max(slowest, s.PaceS())
	}
	rows := make([]splitRow, len(splits))
	for i, s := range splits {
		rows[i] = splitRow{s, s.DistanceM < u.UnitM()-1, int(math.Round(100 * fastest / max(s.PaceS(), 1))), s.PaceS() == fastest}
	}
	steps := d.Steps()
	stride := 0.0
	if steps > 0 {
		stride = d.Summary.DistanceM / float64(steps)
	}
	where, err := d.Country()
	if err != nil {
		slog.Error("looking up the country failed", "error", err)
	}
	title, plan := d.Name, "free run"
	if d.Schedule != "" {
		plan = d.Schedule
	}
	if title == "" {
		title = strings.ToUpper(plan[:1]) + plan[1:]
	}
	w.show(rw, r, http.StatusOK, "run", page{
		Title: title, Path: "~/runs/" + d.ID[:7], Tab: "runs", Data: map[string]any{
			"Run": d, "Country": where, "Plan": plan, "MaxName": run.MaxName, "Weather": sky, "Chart": data, "Intervals": intervals, "Splits": rows, "Steps": steps, "Stride": stride,
			"Cadence": d.Cadence(), "PaceS": run.Pace(d.Summary.RunDistanceM, d.Summary.MovingS), "HasMap": len(d.Track.T) > 1,
		},
	})
}

// rename gives a run a name, or takes it away.
func (w *server) rename(rw http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(rw, r.Body, maxSmall)
	id := r.PathValue("id")
	if err := w.space(r).Rename(r.Context(), id, r.FormValue("name")); err != nil {
		w.fail(rw, r, err)
		return
	}
	http.Redirect(rw, r, "/runs/"+url.PathEscape(id), http.StatusSeeOther)
}

func (w *server) download(rw http.ResponseWriter, r *http.Request) {
	raw, err := w.space(r).Document(r.Context(), r.PathValue("id"))
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	rw.Header().Set("Content-Type", "application/json")
	rw.Header().Set("Content-Disposition", `attachment; filename="pacer-run-`+r.PathValue("id")+`.json"`)
	_, _ = rw.Write(raw)
}

// ---------- settings ----------

func (w *server) settings(rw http.ResponseWriter, r *http.Request) {
	phones, err := w.space(r).Devices(r.Context())
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	sessions, err := w.space(r).Sessions(r.Context())
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	runs, err := w.space(r).Count(r.Context())
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	w.show(rw, r, http.StatusOK, "settings", page{Title: "Settings", Path: "~/settings", Tab: "settings", Data: map[string]any{
		"Runs": runs, "Phones": phones, "Sessions": sessions, "This": login(r).ID, "Message": importMessage(r.FormValue("import")),
	}})
}

func (w *server) removeDevice(rw http.ResponseWriter, r *http.Request) {
	w.remove(rw, r, func(ctx context.Context, id int64) error {
		return w.space(r).RemoveDevice(ctx, id, login(r).ID)
	})
}

func (w *server) removeSession(rw http.ResponseWriter, r *http.Request) {
	w.remove(rw, r, w.space(r).RemoveSession)
}

func (w *server) remove(rw http.ResponseWriter, r *http.Request, work func(context.Context, int64) error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		err = store.ErrNotFound
	} else {
		err = work(r.Context(), id)
	}
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	http.Redirect(rw, r, "/settings", http.StatusSeeOther)
}

func (w *server) logout(rw http.ResponseWriter, r *http.Request) {
	w.leaveDemo(r)
	if err := w.space(r).RemoveSession(r.Context(), login(r).ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		w.fail(rw, r, err)
		return
	}
	w.cookie(rw, sessionCookie, "", 0)
	http.Redirect(rw, r, "/login", http.StatusSeeOther)
}

// ---------- pairing and logging in ----------

func (w *server) pair(rw http.ResponseWriter, r *http.Request) {
	w.showLink(rw, r, link.Pair, page{Title: "Pair a phone", Path: "~/settings/pair", Tab: "settings"})
}

func (w *server) login(rw http.ResponseWriter, r *http.Request) {
	if found := w.session(r); found.ID != 0 && !found.Demo {
		http.Redirect(rw, r, "/", http.StatusSeeOther)
		return
	}
	w.showLink(rw, r, link.Login, page{Title: "Log in", Path: "~"})
}

func (w *server) showLink(rw http.ResponseWriter, r *http.Request, kind link.Kind, p page) {
	started := w.links.Start(kind, login(r).Space, browser(r.UserAgent()))
	// The token comes after a #, so no server or proxy ever has it in a log.
	address := w.BaseURL + "/link#" + started.Token
	code, err := qr.Encode(address, qr.M)
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	var squares strings.Builder
	for y := range code.Size {
		for x := range code.Size {
			if code.Black(x, y) {
				fmt.Fprintf(&squares, "M%d %dh1v1h-1z", x+4, y+4)
			}
		}
	}
	w.cookie(rw, linkCookie, started.Browser, link.TTL)
	newcomers, err := w.newcomers(r.Context())
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	p.Data = map[string]any{
		"Newcomers": newcomers, "Gone": r.FormValue("profile") == "deleted", "Message": importMessage(r.FormValue("import")),
		"Kind": string(kind), "Squares": squares.String(),
		"App":  template.URL("pacer:" + address), //nolint:gosec // our own address
		"Size": code.Size + 8, "Seconds": int(link.TTL.Seconds()),
	}
	w.show(rw, r, http.StatusOK, "link", p)
}

// linkOpened is for who scans the QR code with the camera instead of with Pacer. The token is after the #, which only
// the browser knows, so app.js makes the button.
func (w *server) linkOpened(rw http.ResponseWriter, r *http.Request) {
	w.show(rw, r, http.StatusOK, "open", page{Title: "Continue in Pacer", Path: "~"})
}

func (w *server) linkStatus(rw http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(linkCookie)
	if err != nil {
		answer(rw, http.StatusOK, map[string]string{"state": "expired"})
		return
	}
	found, ok := w.links.Poll(cookie.Value)
	if !ok {
		answer(rw, http.StatusOK, map[string]string{"state": "expired"})
		return
	}
	result := map[string]string{"state": string(found.State)}
	switch found.State {
	case link.Scanned:
		result["code"] = found.Code
	case link.Done:
		result["next"] = "/settings"
		w.cookie(rw, linkCookie, "", 0)
		if found.Kind == link.Login {
			result["next"] = "/"
			if err := w.startSession(rw, r, found.Space, found.Device); err != nil {
				apiFail(rw, err)
				return
			}
		}
	case link.Waiting:
	}
	answer(rw, http.StatusOK, result)
}

// enter logs in with a link from the command line of the server.
func (w *server) enter(rw http.ResponseWriter, r *http.Request) {
	space, err := w.store.UseCode(r.Context(), r.FormValue("code"))
	if err == nil {
		err = w.startSession(rw, r, space.ID, 0)
	}
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	slog.Info("login link used", "profile", space.ID)
	http.Redirect(rw, r, "/settings", http.StatusSeeOther)
}
