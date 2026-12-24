package run

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"math"
	"os"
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
		"off the earth":  change(func(m map[string]any) { track(m)["lat"].([]any)[0] = 91.0 }),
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
	if d.Outline() != "" || len(d.Splits(1000)) != 0 || d.Steps() != 0 || len(d.Lines()) != 0 || len(d.PaceSeries()) != 0 {
		t.Error("a run without points should have nothing to show")
	}
}

func TestOutlineStaysInItsBox(t *testing.T) {
	d, _ := load(t, "run-5")
	outline := d.Outline()
	if !strings.HasPrefix(outline, "M") || strings.Contains(outline, "-") || strings.Contains(outline, "NaN") {
		t.Errorf("odd outline %.60s", outline)
	}
}
