package run

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

// What tells a place: in the run itself, and in its track.
var (
	placeFields = []string{"name", "weather", "country"}
	routeFields = []string{"lat", "lon", "accuracyM", "altitudeM"}
)

// Parts is a run document, split as parts.js does it: an open part, and two to seal with what tells a place.
type Parts struct{ Open, Place, Route []byte }

// Divide is for the demo only, as other runs come here split and sealed.
func Divide(raw []byte, country string) (Parts, error) {
	var parts Parts
	d, err := Parse(raw)
	if err != nil {
		return parts, err
	}
	var all, track map[string]json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil {
		return parts, err
	}
	if err := json.Unmarshal(all["track"], &track); err != nil {
		return parts, err
	}
	route := take(track, routeFields)
	place := take(all, placeFields)
	extra := map[string]any{"country": country, "outline": d.outline()}
	for name, value := range extra {
		if value != "" {
			place[name] = quoted(value)
		}
	}
	track["distanceM"] = quoted(d.distances())
	all["track"], all["schema"] = quoted(track), quoted(Open)
	parts = Parts{quoted(all), quoted(place), quoted(route)}
	return parts, nil
}

func take(from map[string]json.RawMessage, names []string) map[string]json.RawMessage {
	taken := map[string]json.RawMessage{}
	for _, name := range names {
		if value, found := from[name]; found {
			taken[name] = value
			delete(from, name)
		}
	}
	return taken
}

func quoted(value any) json.RawMessage {
	raw, _ := json.Marshal(value) // text, finite numbers and maps of those always work
	return raw
}

// distances tells how far it was at every point, in tenths of a metre.
func (d *Document) distances() []float64 {
	sum, all := 0.0, make([]float64, len(d.Track.T))
	for i := range all {
		if i > 0 {
			sum += d.Track.step(i)
		}
		all[i] = math.Floor(sum*10+0.5) / 10
	}
	return all
}

// outline is the shape of the route as an SVG path in a box of 1000 by 1000, for lists.
func (d *Document) outline() string {
	const most, size, inside = 150, 1000.0, 880.0
	t := d.Track
	if len(t.T) < 2 {
		return ""
	}
	south, north, west, east := 90.0, -90.0, 180.0, -180.0
	for i := range t.T {
		south, north = min(south, t.Lat[i]), max(north, t.Lat[i])
		west, east = min(west, t.Lon[i]), max(east, t.Lon[i])
	}
	squeeze := math.Cos((south + north) / 2 * math.Pi / 180)
	width, height := (east-west)*squeeze, north-south
	if max(width, height) == 0 {
		return ""
	}
	scale := inside / max(width, height)
	var path strings.Builder
	for i := 0; i < len(t.T); i += max(1, len(t.T)/most) {
		letter := "L"
		if i == 0 {
			letter = "M"
		}
		fmt.Fprintf(&path, "%s%d %d", letter, int(math.Floor(size/2+((t.Lon[i]-west)*squeeze-width/2)*scale+0.5)),
			int(math.Floor(size/2-(t.Lat[i]-south-height/2)*scale+0.5)))
	}
	return path.String()
}

// Named is when the user chose the name in milliseconds, 0 when that did not happen.
func (d *Document) Named() int64 {
	if d.NamedAt.IsZero() {
		return 0
	}
	return d.NamedAt.UnixMilli()
}

// Put changes fields in a document; nil takes one away.
func Put(raw []byte, fields map[string]any) ([]byte, error) {
	var all map[string]json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, err
	}
	for name, value := range fields {
		if value == nil {
			delete(all, name)
			continue
		}
		text, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		all[name] = text
	}
	return json.Marshal(all)
}

// At writes a time in milliseconds as in a document.
func At(ms int64) time.Time { return time.UnixMilli(ms).UTC() }
