package run

import (
	"fmt"
	"math"
	"time"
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

// step is the distance from the point before i.
func (t *Track) step(i int) float64 {
	if t.DistanceM != nil {
		return t.DistanceM[i] - t.DistanceM[i-1]
	}
	return distance(t.Lat[i-1], t.Lon[i-1], t.Lat[i], t.Lon[i])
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
		step := t.step(i)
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
	return d.moving(20_000, func(i int, v float64) *float64 {
		if kinds[d.Track.Segment[i]] != Run || v < 0.5 {
			return nil
		}
		pace := 1000 / v
		return &pace
	})
}

// SpeedSeries is in kilometres per hour. Unlike a pace it also says something about walking, so that is in it.
func (d *Document) SpeedSeries() []Sample {
	return d.moving(20_000, func(_ int, v float64) *float64 {
		speed := v * 3.6
		return &speed
	})
}

// moving is the speed in metres per second from the distance covered in the window around each point, so the graph agrees
// with the distance, the average and the splits; the speed a phone reports can be more than 10% off. The window stays
// within one segment, from the last point before it as the distance of a segment does, and does not cross a gap. A point
// on its own only has the reported speed.
func (d *Document) moving(windowMs int64, convert func(int, float64) *float64) []Sample {
	t := d.Track
	n := len(t.T)
	meters := make([]float64, n)
	first := make([]int, n) // the first point the window of each point may use
	for i := 1; i < n; i++ {
		meters[i] = meters[i-1] + t.step(i)
		switch {
		case t.gap(i-1, i):
			first[i] = i
		case t.Segment[i] != t.Segment[i-1]:
			first[i] = i - 1
		default:
			first[i] = first[i-1]
		}
	}
	half := windowMs / 2
	var out []Sample
	from, to := 0, 0
	for i := range n {
		// The point before is always in it: after standing still it can be longer ago than the window.
		for from < first[i] || from < i-1 && t.T[i]-t.T[from] > half {
			from++
		}
		to = max(to, i)
		for to < n-1 && t.Segment[to+1] == t.Segment[i] && first[to+1] == first[i] && t.T[to+1]-t.T[i] <= half {
			to++
		}
		speed := t.SpeedMps[i]
		if ms := t.T[to] - t.T[from]; ms > 0 {
			speed = (meters[to] - meters[from]) * 1000 / float64(ms)
		}
		if i > 0 && t.gap(i-1, i) {
			out = append(out, Sample{(t.T[i-1] + t.T[i]) / 2, nil})
		}
		out = append(out, Sample{t.T[i], convert(i, speed)})
	}
	return out
}

// gap tells whether nothing was recorded between two points.
func (t *Track) gap(a, b int) bool {
	const gapMs = 30_000
	return t.T[b]-t.T[a] > gapMs || t.Segment[b]-t.Segment[a] > 1
}

// CadenceSeries is steps per minute.
func (d *Document) CadenceSeries() []Sample { return d.smoothed(10_000, d.Track.CadenceSpm) }

// smoothed is a moving average over a time window, within one segment so breaks do not blur in. Points without a value
// are left out; where nothing was recorded an empty sample marks the gap.
func (d *Document) smoothed(windowMs int64, values []*float64) []Sample {
	t := d.Track
	var out []Sample
	var window []int
	sum := 0.0
	last := -1
	for i, v := range values {
		if v == nil {
			continue
		}
		window = append(window, i)
		sum += *v
		for t.T[i]-t.T[window[0]] > windowMs || t.Segment[window[0]] != t.Segment[i] {
			sum -= *values[window[0]]
			window = window[1:]
		}
		if last >= 0 && t.gap(last, i) {
			out = append(out, Sample{(t.T[last] + t.T[i]) / 2, nil})
		}
		average := sum / float64(len(window))
		out = append(out, Sample{t.T[i], &average})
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
