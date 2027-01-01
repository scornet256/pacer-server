package run

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The runs are made up by the app's demo generator, and the expected numbers come from the app's own code.
func load(t *testing.T, name string) (*Document, []byte) {
	t.Helper()
	packed, err := os.ReadFile("testdata/" + name + ".json.gz")
	if err != nil {
		t.Fatal(err)
	}
	zip, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(zip)
	if err != nil {
		t.Fatal(err)
	}
	d, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return d, raw
}

func TestSameNumbersAsTheApp(t *testing.T) {
	for _, name := range []string{"run-3", "run-5"} {
		t.Run(name, func(t *testing.T) {
			d, _ := load(t, name)
			raw, err := os.ReadFile("testdata/" + name + ".expected.json")
			if err != nil {
				t.Fatal(err)
			}
			var want struct {
				Steps   int           `json:"steps"`
				Splits  [][2]float64  `json:"splits"`
				Breaks  []int         `json:"breaks"`
				Pace    [][2]*float64 `json:"pace"`
				Cadence [][2]*float64 `json:"cadence"`
			}
			if err := json.Unmarshal(raw, &want); err != nil {
				t.Fatal(err)
			}
			if got := d.Steps(); got != want.Steps {
				t.Errorf("steps: got %d, want %d", got, want.Steps)
			}
			splits := d.Splits(1000)
			if len(splits) != len(want.Splits) {
				t.Fatalf("splits: got %d, want %d", len(splits), len(want.Splits))
			}
			for i, s := range splits {
				if math.Abs(s.DistanceM-want.Splits[i][0]) > 0.5 || math.Abs(float64(s.Duration.Milliseconds())-want.Splits[i][1]) > 100 {
					t.Errorf("split %d: got %v, want %v", i+1, s, want.Splits[i])
				}
			}
			var breaks []int
			for _, s := range d.Segments {
				if s.Type != Run && !d.Planned(s) {
					breaks = append(breaks, s.Index)
				}
			}
			if len(breaks) != len(want.Breaks) || len(breaks) != d.Summary.Breaks {
				t.Errorf("breaks: got %v, want %v", breaks, want.Breaks)
			}
			compare(t, "pace", d.PaceSeries(), want.Pace)
			compare(t, "cadence", d.CadenceSeries(), want.Cadence)
		})
	}
}

func compare(t *testing.T, name string, got []Sample, want [][2]*float64) {
	t.Helper()
	if (len(got)+59)/60 != len(want) {
		t.Fatalf("%s: %d samples do not match %d", name, len(got), len(want))
	}
	for i, w := range want {
		g := got[i*60]
		if g.T != int64(*w[0]) || (g.V == nil) != (w[1] == nil) || g.V != nil && math.Abs(*g.V-*w[1]) > 0.5 {
			t.Errorf("%s sample %d differs from the app", name, i*60)
		}
	}
}

func TestDownsampleKeepsGaps(t *testing.T) {
	samples := make([]Sample, 5000)
	for i := range samples {
		v := float64(i)
		samples[i] = Sample{int64(i), &v}
	}
	samples[2503].V = nil
	small := Downsample(samples, 500)
	gaps := 0
	for _, s := range small {
		if s.V == nil {
			gaps++
		}
	}
	if len(small) != 500 || gaps != 1 {
		t.Errorf("got %d samples with %d gaps", len(small), gaps)
	}
}

func TestParseRefuses(t *testing.T) {
	_, raw := load(t, "run-5")
	change := func(work func(map[string]any)) []byte {
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		work(m)
		out, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	track := func(m map[string]any) map[string]any { return m["track"].(map[string]any) }
	for name, bad := range map[string][]byte{
		"not json":       []byte("hello"),
		"another schema": change(func(m map[string]any) { m["schema"] = "pacer.run/v9" }),
		"bad id":         change(func(m map[string]any) { m["id"] = "../../etc" }),
		"ends early":     change(func(m map[string]any) { m["endTime"] = "2001-01-01T00:00:00Z" }),
		"short column":   change(func(m map[string]any) { track(m)["lat"] = track(m)["lat"].([]any)[1:] }),
		"short cadence":  change(func(m map[string]any) { track(m)["cadenceSpm"] = []any{1.0} }),
		"back in time":   change(func(m map[string]any) { track(m)["t"].([]any)[0] = 1e12 }),
		"unknown type":   change(func(m map[string]any) { m["segments"].([]any)[0].(map[string]any)["type"] = "SWIM" }),
	} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestEmptyTrack(t *testing.T) {
	d := &Document{StartTime: time.Unix(0, 0), EndTime: time.Unix(60, 0)}
	if d.outline() != "" || len(d.Splits(1000)) != 0 || d.Steps() != 0 || len(d.PaceSeries()) != 0 {
		t.Error("a run without points should have nothing to show")
	}
}

func TestOutlineStaysInItsBox(t *testing.T) {
	d, _ := load(t, "run-5")
	outline := d.outline()
	if !strings.HasPrefix(outline, "M") || strings.Contains(outline, "-") || strings.Contains(outline, "NaN") {
		t.Errorf("odd outline %.60s", outline)
	}
}

func TestSplitsWithoutPositions(t *testing.T) {
	for _, name := range []string{"run-3", "run-5"} {
		d, raw := load(t, name)
		parts, err := Divide(raw, "NL")
		if err != nil {
			t.Fatal(err)
		}
		open, err := ParseOpen(parts.Open)
		if err != nil {
			t.Fatal(err)
		}
		got, want := open.Splits(1000), d.Splits(1000)
		if len(got) != len(want) || len(got) == 0 {
			t.Fatalf("%s: %d splits, want %d", name, len(got), len(want))
		}
		for i := range got {
			if off := got[i].Duration - want[i].Duration; off.Abs() > 200*time.Millisecond || math.Abs(got[i].DistanceM-want[i].DistanceM) > 1 {
				t.Errorf("%s: split %d is %v, want %v", name, i+1, got[i], want[i])
			}
		}
	}
}

func TestSpeedIncludesWalks(t *testing.T) {
	d, _ := load(t, "run-3")
	pace, speed := d.PaceSeries(), d.SpeedSeries()
	if len(pace) != len(speed) {
		t.Fatalf("%d and %d samples", len(pace), len(speed))
	}
	walking := 0
	for i := range speed {
		switch {
		case pace[i].V == nil && speed[i].V != nil:
			walking++
		case pace[i].V != nil && (speed[i].V == nil || math.Abs(3600 / *pace[i].V - *speed[i].V) > 1e-6):
			t.Fatalf("sample %d is another speed", i)
		}
	}
	if walking == 0 {
		t.Error("the walks are not in it")
	}
}

func TestTheDistanceCountsNotTheReportedSpeed(t *testing.T) {
	// The phone says 2.4 m/s, the distance 2.75; then 8 s of standing still, and 3 s of walking on.
	d := &Document{Segments: []Segment{{Index: 0, Type: Run}, {Index: 1, Type: "WALK"}}}
	add := func(second int64, meters float64, segment int) {
		t := &d.Track
		t.T, t.DistanceM = append(t.T, second*1000), append(t.DistanceM, meters)
		t.SpeedMps, t.Segment = append(t.SpeedMps, 2.4), append(t.Segment, segment)
	}
	for i := range int64(61) {
		add(i, float64(i)*2.75, 0)
	}
	for i := range int64(3) {
		add(68+i, 165+float64(i+1)*3, 1)
	}
	for _, s := range d.SpeedSeries() {
		want := 9.9
		if s.T > 60_000 {
			want = 3.24
		}
		if s.V == nil || math.Abs(*s.V-want) > 1e-6 {
			t.Errorf("at %d ms: %v, want %v", s.T, s.V, want)
		}
	}
}

func TestNoEndlessRuns(t *testing.T) {
	_, raw := load(t, "run-3")
	columns := map[string]any{}
	for _, name := range []string{"t", "lat", "lon", "speedMps", "segment"} {
		columns[name] = make([]int, maxPoints+1)
	}
	far := map[string]any{"distanceM": []int{0, maxMeters + 1}}
	for _, name := range []string{"t", "lat", "lon", "speedMps", "segment"} {
		far[name] = []int{0, 0}
	}
	for name, change := range map[string]map[string]any{
		"metres": {"track": far}, "points": {"track": columns}, "segments": {"segments": make([]map[string]any, maxSegments+1)},
		"letters": {"schedule": strings.Repeat("7", maxSchedule+1)},
	} {
		if changed, err := Put(raw, change); err != nil {
			t.Fatal(err)
		} else if _, err := Parse(changed); err == nil || !strings.Contains(err.Error(), "too long") {
			t.Errorf("too many %s: %v", name, err)
		}
	}
}

// The website and the app split the same example.
func TestSplitAsTheAppDoes(t *testing.T) {
	raw, err := os.ReadFile("../web/testdata/run-parts.json")
	if err != nil {
		t.Fatal(err)
	}
	var example struct {
		Country string
		Run     json.RawMessage
		Parts   struct{ Open, Place, Route any }
	}
	if err := json.Unmarshal(raw, &example); err != nil {
		t.Fatal(err)
	}
	parts, err := Divide(example.Run, example.Country)
	if err != nil {
		t.Fatal(err)
	}
	for name, pair := range map[string][2]any{
		"open": {parts.Open, example.Parts.Open}, "place": {parts.Place, example.Parts.Place}, "route": {parts.Route, example.Parts.Route},
	} {
		var got any
		if err := json.Unmarshal(pair[0].([]byte), &got); err != nil || !reflect.DeepEqual(got, pair[1]) {
			t.Errorf("the %s part differs, %v", name, err)
		}
	}
}

func TestParseOpenRefusesWhatTellsAPlace(t *testing.T) {
	_, raw := load(t, "run-3")
	parts, err := Divide(raw, "NL")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseOpen(raw); err == nil {
		t.Error("a whole run was accepted")
	}
	for _, bad := range []map[string]any{
		{"name": "x"}, {"weather": map[string]any{}}, {"country": "NL"}, {"schema": Whole}, {"track": map[string]any{"t": []int{}, "lat": []int{}}},
	} {
		if changed, err := Put(parts.Open, bad); err != nil {
			t.Fatal(err)
		} else if _, err := ParseOpen(changed); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
	back, err := Put(parts.Open, map[string]any{"namedAt": At(5), "plan": nil})
	if d, bad := ParseOpen(back); err != nil || bad != nil || d.Named() != 5 || d.Plan != nil {
		t.Errorf("changed: %v, %v", err, bad)
	}
}
