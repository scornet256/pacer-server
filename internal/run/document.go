// Package run reads the open part of the runs that phones send, and works out what the website shows of them.
package run

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"
	"unicode/utf8"
)

// The formats of a run. The first is a whole one, as the server has them from before routes were sealed; the second is
// without all that tells a place, see docs/encryption.md.
const (
	Whole = "pacer.run/v1"
	Open  = "pacer.run/v2"
)

// The kinds of segment.
const (
	Run   = "RUN"
	Walk  = "WALK"
	Stand = "STAND"
)

// Document is one run.
type Document struct {
	Schema    string    `json:"schema"`
	ID        string    `json:"id"`
	StartTime time.Time `json:"startTime"`
	EndTime   time.Time `json:"endTime"`
	NamedAt   time.Time `json:"namedAt"` // when the user chose the name, so the last choice wins
	Demo      bool      `json:"demo"`
	Schedule  string    `json:"schedule"`
	Plan      *Plan     `json:"plan"`
	Barometer bool      `json:"barometer"`
	Summary   Summary   `json:"summary"`
	Segments  []Segment `json:"segments"`
	Track     Track     `json:"track"`
}

// Summary holds the totals the app worked out.
type Summary struct {
	DistanceM     float64 `json:"distanceM"`
	RunDistanceM  float64 `json:"runDistanceM"`
	WalkDistanceM float64 `json:"walkDistanceM"`
	DurationS     float64 `json:"durationS"`
	MovingS       float64 `json:"movingS"`
	BreakS        float64 `json:"breakS"`
	Breaks        int     `json:"breaks"`
}

// Segment is a stretch of running, walking or standing.
type Segment struct {
	Index     int       `json:"index"`
	Type      string    `json:"type"`
	StartTime time.Time `json:"startTime"`
	EndTime   time.Time `json:"endTime"`
	DistanceM float64   `json:"distanceM"`
	Auto      bool      `json:"auto"`
}

// Duration of the segment.
func (s Segment) Duration() time.Duration { return s.EndTime.Sub(s.StartTime) }

// Track has one value per point in every column; T is in milliseconds since the start.
type Track struct {
	T          []int64    `json:"t"`
	Lat        []float64  `json:"lat"`
	Lon        []float64  `json:"lon"`
	SpeedMps   []float64  `json:"speedMps"`
	Segment    []int      `json:"segment"`
	CadenceSpm []*float64 `json:"cadenceSpm"`
	DistanceM  []float64  `json:"distanceM"` // since the start; only when there are no positions
}

// Plan is the interval schedule the run followed.
type Plan struct {
	Repeats         int `json:"repeats"`
	RunSeconds      int `json:"runSeconds"`
	WalkSeconds     int `json:"walkSeconds"`
	WarmupSeconds   int `json:"warmupSeconds"`
	CooldownSeconds int `json:"cooldownSeconds"`
}

var uuid = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// ValidID tells whether id is a run id.
func ValidID(id string) bool { return uuid.MatchString(id) }

const (
	maxPoints   = 200_000 // more than two days, with one every second
	maxSegments = 10_000
	maxMeters   = 1_000_000
	maxSchedule = 200 // letters; "7 × 3:30 / 1:30" is a usual one
)

// Parse reads and checks a run document, so everything after it can trust the columns.
func Parse(raw []byte) (*Document, error) {
	var d Document
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("not a run document: %w", err)
	}
	switch {
	case d.Schema != Whole && d.Schema != Open:
		return nil, fmt.Errorf("unknown schema %q", d.Schema)
	case !ValidID(d.ID):
		return nil, errors.New("the run id is not a uuid")
	case d.EndTime.Before(d.StartTime) || d.StartTime.IsZero():
		return nil, errors.New("the run ends before it starts")
	}
	if utf8.RuneCountInString(d.Schedule) > maxSchedule {
		return nil, errors.New("the name of the schedule is too long")
	}
	n := len(d.Track.T)
	if n > maxPoints || len(d.Segments) > maxSegments ||
		len(d.Track.DistanceM) > 0 && d.Track.DistanceM[len(d.Track.DistanceM)-1]-d.Track.DistanceM[0] > maxMeters {
		return nil, errors.New("the run is too long")
	}
	sizes := []int{len(d.Track.SpeedMps), len(d.Track.Segment)}
	if d.Schema == Whole {
		sizes = append(sizes, len(d.Track.Lat), len(d.Track.Lon))
	} else {
		sizes = append(sizes, len(d.Track.DistanceM))
	}
	for _, size := range sizes {
		if size != n {
			return nil, errors.New("the track columns differ in length")
		}
	}
	if d.Track.CadenceSpm != nil && len(d.Track.CadenceSpm) != n {
		return nil, errors.New("the track columns differ in length")
	}
	for i := range n {
		if i > 0 && d.Track.T[i] < d.Track.T[i-1] {
			return nil, errors.New("the track goes back in time")
		}
		if i > 0 && d.Track.DistanceM != nil && d.Track.DistanceM[i] < d.Track.DistanceM[i-1] {
			return nil, errors.New("the distance goes back")
		}
	}
	for _, s := range d.Segments {
		if s.Type != Run && s.Type != Walk && s.Type != Stand {
			return nil, fmt.Errorf("unknown segment type %q", s.Type)
		}
	}
	return &d, nil
}

// ParseOpen reads the part that a phone or browser leaves open, and refuses one that tells more than it should.
func ParseOpen(raw []byte) (*Document, error) {
	d, err := Parse(raw)
	if err != nil {
		return nil, err
	}
	var all, track map[string]json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(all["track"], &track); err != nil {
		return nil, err
	}
	if d.Schema != Open || holds(all, placeFields) || holds(track, routeFields) {
		return nil, errors.New("this run is not sealed")
	}
	return d, nil
}

func holds(fields map[string]json.RawMessage, names []string) bool {
	return slices.ContainsFunc(names, func(name string) bool { _, found := fields[name]; return found })
}
