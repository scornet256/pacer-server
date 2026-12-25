package run

import (
	"fmt"
	"math"
	"strings"
	"time"

	"git.simoncor.net/golang/pacer-server/internal/country"
)

// The rules here are those of the app (domain/ in its repo), so both show the same numbers.

// Sample is a value at T milliseconds since the start; a nil value is a gap.
type Sample struct {
	T int64
	V *float64
}

// MarshalJSON writes [t, value], short because a run has many.
func (s Sample) MarshalJSON() ([]byte, error) {
	if s.V == nil {
		return fmt.Appendf(nil, "[%d,null]", s.T), nil
	}
	return fmt.Appendf(nil, "[%d,%.1f]", s.T, *s.V), nil
}

// Split is one kilometre or mile of running; the last one may be shorter.
type Split struct {
	Number    int
	DistanceM float64
	Duration  time.Duration
}

// PaceS is the pace in seconds per kilometre.
func (s Split) PaceS() float64 { return Pace(s.DistanceM, s.Duration.Seconds()) }

// Pace in seconds per kilometre, 0 when there is none.
func Pace(meters, seconds float64) float64 {
	if meters < 1 || seconds <= 0 {
		return 0
	}
	return seconds / meters * 1000
}

func (d *Document) kinds() map[int]string {
	kinds := make(map[int]string, len(d.Segments))
	for _, s := range d.Segments {
		kinds[s.Index] = s.Type
	}
	return kinds
}

func distance(lat1, lon1, lat2, lon2 float64) float64 {
	const radius = 6371000
	rad := math.Pi / 180
	dLat, dLon := (lat2-lat1)*rad, (lon2-lon1)*rad
	a := math.Pow(math.Sin(dLat/2), 2) + math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Pow(math.Sin(dLon/2), 2)
	return 2 * radius * math.Asin(math.Min(1, math.Sqrt(a)))
}

// Splits per unit of so many metres, over the running segments only.
func (d *Document) Splits(unit float64) []Split {
	kinds, t := d.kinds(), d.Track
	var splits []Split
	var dist, ms float64
	for i := 1; i < len(t.T); i++ {
		if t.Segment[i] != t.Segment[i-1] || kinds[t.Segment[i]] != Run {
			continue
		}
		step := distance(t.Lat[i-1], t.Lon[i-1], t.Lat[i], t.Lon[i])
		stepMs := float64(t.T[i] - t.T[i-1])
		dist += step
		ms += stepMs
		if dist >= unit {
			// The time at exactly one unit; the rest carries over.
			over := dist - unit
			overMs := stepMs * over / step
			splits = append(splits, Split{len(splits) + 1, unit, time.Duration(ms-overMs) * time.Millisecond})
			dist, ms = over, overMs
		}
	}
	if dist > unit*0.05 {
		splits = append(splits, Split{len(splits) + 1, dist, time.Duration(ms) * time.Millisecond})
	}
	return splits
}

// Steps over the run, added up from the cadence; 0 when the phone has no step sensor.
func (d *Document) Steps() int {
	const maxGapMs = 30_000
	t := d.Track
	if t.CadenceSpm == nil {
		return 0
	}
	steps := 0.0
	for i := 1; i < len(t.T); i++ {
		a, b := t.CadenceSpm[i-1], t.CadenceSpm[i]
		var cadence float64
		switch {
		case a != nil && b != nil:
			cadence = (*a + *b) / 2
		case a != nil:
			cadence = *a
		case b != nil:
			cadence = *b
		}
		steps += cadence * float64(min(t.T[i]-t.T[i-1], maxGapMs)) / 60_000
	}
	return int(math.Round(steps))
}

// Cadence is the average number of steps per minute while running, 0 when unknown.
func (d *Document) Cadence() float64 {
	kinds, sum, n := d.kinds(), 0.0, 0
	for i, c := range d.Track.CadenceSpm {
		if c != nil && kinds[d.Track.Segment[i]] == Run {
			sum += *c
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}

// PaceSeries is the running pace in seconds per kilometre, with gaps where there was no running.
func (d *Document) PaceSeries() []Sample {
	kinds := d.kinds()
	return d.smoothed(20_000, func(i int) *float64 { return &d.Track.SpeedMps[i] }, func(i int, v float64) *float64 {
		if kinds[d.Track.Segment[i]] != Run || v < 0.5 {
			return nil
		}
		pace := 1000 / v
		return &pace
	})
}

// CadenceSeries is steps per minute.
func (d *Document) CadenceSeries() []Sample { return d.column(d.Track.CadenceSpm, 10_000) }

// AltitudeSeries is metres above sea level.
func (d *Document) AltitudeSeries() []Sample { return d.column(d.Track.AltitudeM, 30_000) }

func (d *Document) column(values []*float64, windowMs int64) []Sample {
	if values == nil {
		return nil
	}
	same := func(_ int, v float64) *float64 { return &v }
	return d.smoothed(windowMs, func(i int) *float64 { return values[i] }, same)
}

// smoothed is a moving average over a time window, within one segment so breaks do not blur in. Points without a value
// are left out; where nothing was recorded an empty sample marks the gap.
func (d *Document) smoothed(windowMs int64, value func(int) *float64, convert func(int, float64) *float64) []Sample {
	const gapMs = 30_000
	t := d.Track
	var out []Sample
	var window []int
	sum := 0.0
	last := -1
	for i := range t.T {
		v := value(i)
		if v == nil {
			continue
		}
		window = append(window, i)
		sum += *v
		for t.T[i]-t.T[window[0]] > windowMs || t.Segment[window[0]] != t.Segment[i] {
			sum -= *value(window[0])
			window = window[1:]
		}
		if last >= 0 && (t.T[i]-t.T[last] > gapMs || t.Segment[i]-t.Segment[last] > 1) {
			out = append(out, Sample{(t.T[last] + t.T[i]) / 2, nil})
		}
		out = append(out, Sample{t.T[i], convert(i, sum/float64(len(window)))})
		last = i
	}
	return out
}

// Downsample keeps a chart light; a gap anywhere in a step stays a gap.
func Downsample(samples []Sample, most int) []Sample {
	if len(samples) <= most {
		return samples
	}
	out := make([]Sample, 0, most)
	for i := range most {
		part := samples[i*len(samples)/most : (i+1)*len(samples)/most]
		pick := part[0]
		for _, s := range part {
			if s.V == nil {
				pick = s
				break
			}
		}
		out = append(out, pick)
	}
	return out
}

// Planned tells whether the plan asked for this walk; then it is no break. At least half of it has to fall in a walk
// of the plan, which leaves room for the seconds the app needs to notice a change.
func (d *Document) Planned(s Segment) bool {
	if d.Plan == nil || s.Type == Run || s.Duration() <= 0 {
		return false
	}
	var overlap time.Duration
	at := d.StartTime
	walk := func(seconds int) {
		end := at.Add(time.Duration(seconds) * time.Second)
		from, to := at, end
		if s.StartTime.After(from) {
			from = s.StartTime
		}
		if s.EndTime.Before(to) {
			to = s.EndTime
		}
		if to.After(from) {
			overlap += to.Sub(from)
		}
		at = end
	}
	walk(d.Plan.WarmupSeconds)
	for i := 1; i <= min(d.Plan.Repeats, 1000); i++ {
		at = at.Add(time.Duration(d.Plan.RunSeconds) * time.Second)
		if i < d.Plan.Repeats {
			walk(d.Plan.WalkSeconds)
		}
	}
	walk(d.Plan.CooldownSeconds)
	return overlap*2 >= s.Duration()
}

// Line is a part of the route of one kind, as [lon, lat] pairs.
type Line struct {
	Type   string       `json:"type"`
	Coords [][2]float64 `json:"coords"`
}

// Lines is the route; each part starts where the one before it ended, so the route stays connected.
func (d *Document) Lines() []Line {
	kinds, t := d.kinds(), d.Track
	var lines []Line
	for i := range t.T {
		at := [2]float64{t.Lon[i], t.Lat[i]}
		if i == 0 || t.Segment[i] != t.Segment[i-1] {
			line := Line{Type: kinds[t.Segment[i]]}
			if i > 0 {
				line.Coords = append(line.Coords, [2]float64{t.Lon[i-1], t.Lat[i-1]})
			}
			lines = append(lines, line)
		}
		last := &lines[len(lines)-1]
		last.Coords = append(last.Coords, at)
	}
	return lines
}

// Country is the code of the country where it started, empty without a route or when that was nowhere.
func (d *Document) Country() (string, error) {
	if len(d.Track.T) == 0 {
		return "", nil
	}
	return country.At(d.Track.Lat[0], d.Track.Lon[0])
}

// Outline is the shape of the route as an SVG path in a 100 by 100 box, for lists.
func (d *Document) Outline() string {
	const most, box, margin = 150, 100.0, 6.0
	t := d.Track
	if len(t.T) < 2 {
		return ""
	}
	minLat, maxLat, minLon, maxLon := 90.0, -90.0, 180.0, -180.0
	for i := range t.T {
		minLat, maxLat = min(minLat, t.Lat[i]), max(maxLat, t.Lat[i])
		minLon, maxLon = min(minLon, t.Lon[i]), max(maxLon, t.Lon[i])
	}
	squeeze := math.Cos((minLat + maxLat) / 2 * math.Pi / 180)
	width, height := (maxLon-minLon)*squeeze, maxLat-minLat
	size := max(width, height)
	if size == 0 {
		return ""
	}
	scale := (box - 2*margin) / size
	var path strings.Builder
	step := max(1, len(t.T)/most)
	for i := 0; i < len(t.T); i += step {
		x := box/2 + ((t.Lon[i]-minLon)*squeeze-width/2)*scale
		y := box/2 - ((t.Lat[i]-minLat)-height/2)*scale
		if i == 0 {
			fmt.Fprintf(&path, "M%.1f %.1f", x, y)
		} else {
			fmt.Fprintf(&path, "L%.1f %.1f", x, y)
		}
	}
	return path.String()
}
