// Package run reads the app's run documents (pacer.run/v1) and works out what the website shows of them.
package run

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"
)

// Schema is the only format the server takes; additive changes keep it, see docs/sync.md in the app's repo.
const Schema = "pacer.run/v1"

// The kinds of segment.
const (
	Run   = "RUN"
	Walk  = "WALK"
	Stand = "STAND"
)

// Document is one run as the app sends it.
type Document struct {
	Schema    string    `json:"schema"`
	ID        string    `json:"id"`
	StartTime time.Time `json:"startTime"`
	EndTime   time.Time `json:"endTime"`
	Name      string    `json:"name"`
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
	AccuracyM  []float64  `json:"accuracyM"`
	SpeedMps   []float64  `json:"speedMps"`
	Segment    []int      `json:"segment"`
	AltitudeM  []*float64 `json:"altitudeM"`
	CadenceSpm []*float64 `json:"cadenceSpm"`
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

// Parse reads and checks a run document, so everything after it can trust the columns.
func Parse(raw []byte) (*Document, error) {
	var d Document
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("not a run document: %w", err)
	}
	switch {
	case d.Schema != Schema:
		return nil, fmt.Errorf("unknown schema %q", d.Schema)
	case !ValidID(d.ID):
		return nil, errors.New("the run id is not a uuid")
	case d.EndTime.Before(d.StartTime) || d.StartTime.IsZero():
		return nil, errors.New("the run ends before it starts")
	}
	n := len(d.Track.T)
	for _, size := range []int{
		len(d.Track.Lat), len(d.Track.Lon), len(d.Track.AccuracyM), len(d.Track.SpeedMps), len(d.Track.Segment),
	} {
		if size != n {
			return nil, errors.New("the track columns differ in length")
		}
	}
	if d.Track.AltitudeM != nil && len(d.Track.AltitudeM) != n || d.Track.CadenceSpm != nil && len(d.Track.CadenceSpm) != n {
		return nil, errors.New("the track columns differ in length")
	}
	for i := range n {
		if d.Track.Lat[i] < -90 || d.Track.Lat[i] > 90 || d.Track.Lon[i] < -180 || d.Track.Lon[i] > 180 {
			return nil, errors.New("a position is not on earth")
		}
		if i > 0 && d.Track.T[i] < d.Track.T[i-1] {
			return nil, errors.New("the track goes back in time")
		}
	}
	for _, s := range d.Segments {
		if s.Type != Run && s.Type != Walk && s.Type != Stand {
			return nil, fmt.Errorf("unknown segment type %q", s.Type)
		}
	}
	return &d, nil
}
