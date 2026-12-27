// Package demo has a year of made-up runs all over the world, for who wants to look around first. The app has the same
// file; tools/demo makes it.
package demo

import (
	"bytes"
	"compress/gzip"
	_ "embed" // for the file below
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"git.simoncor.net/golang/pacer-server/internal/run"
	"git.simoncor.net/golang/pacer-server/internal/seal"
)

//go:embed runs.json.gz
var file []byte

// ErrUnknown is for an id that is not of a demo run.
var ErrUnknown = errors.New("not a demo run")

// Code is the recovery code of every demo. It is no secret, and neither are these runs.
const Code = "DEM0-DEM0-DEM0-DEM0-DEM0-DEM0-D17X"

// Key seals the demo runs, so that they work as everyone's do.
var Key = sync.OnceValues(func() (*seal.Key, error) { return seal.New(Code) })

// The countries of the runs in the file, in the same order.
const countries = "NL NL NL NL IN NL MA SG NL NL JP KR CN NL NL ES NL NL FR NL NL US GB NL NL TR US US NL GR DK PT NL NL IS NL NL NL AU NZ NL NL CA NL NL NL NL NL DE NL NL MX NL NL US US NL NL ZA KE BR AR US NL NL NL"

// Run is a demo run, moved to the year in its id.
type Run struct {
	*run.Document // without the track and the segments

	Place []byte // sealed
}

type original struct {
	raw     []byte
	doc     run.Document
	country string
	place   []byte
}

type year struct {
	number int
	runs   []original
}

var load = sync.OnceValues(func() (*year, error) {
	zip, err := gzip.NewReader(bytes.NewReader(file))
	if err != nil {
		return nil, err
	}
	var all struct {
		Year int               `json:"year"`
		Runs []json.RawMessage `json:"runs"`
	}
	if err := json.NewDecoder(zip).Decode(&all); err != nil {
		return nil, err
	}
	y := &year{number: all.Year}
	where := strings.Fields(countries)
	if len(where) != len(all.Runs) {
		return nil, errors.New("not every demo run has a country")
	}
	for i, raw := range all.Runs {
		doc, err := run.Parse(raw)
		if err != nil {
			return nil, err
		}
		parts, err := run.Divide(raw, where[i])
		if err != nil {
			return nil, err
		}
		o := original{raw: raw, country: where[i], doc: *doc, place: parts.Place}
		o.doc.Track = run.Track{}
		y.runs = append(y.runs, o)
	}
	return y, nil
})

// Runs lists all demo runs, at their last time before now.
func Runs(now time.Time) ([]Run, error) {
	y, err := load()
	if err != nil {
		return nil, err
	}
	runs := make([]Run, len(y.runs))
	for i := range y.runs {
		number := now.Year() + 1
		for y.runs[i].doc.EndTime.Add(y.to(number)).After(now) {
			number--
		}
		if runs[i], err = y.run(&y.runs[i], number); err != nil {
			return nil, err
		}
	}
	return runs, nil
}

// Find gives the demo run with this id.
func Find(id string) (Run, error) {
	y, o, number, err := find(id)
	if err != nil {
		return Run{}, err
	}
	return y.run(o, number)
}

var moment = regexp.MustCompile(`"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ"`)

// Sealed gives the open part of the run with this id, and its sealed route.
func Sealed(id string) (open, route []byte, err error) {
	raw, where, err := document(id)
	if err != nil {
		return nil, nil, err
	}
	parts, err := run.Divide(raw, where)
	if err != nil {
		return nil, nil, err
	}
	key, err := Key()
	if err != nil {
		return nil, nil, err
	}
	route, err = key.Seal("route", id, parts.Route)
	return parts.Open, route, err
}

func document(id string) (raw []byte, country string, err error) {
	y, o, number, err := find(id)
	if err != nil {
		return nil, "", err
	}
	raw = bytes.Replace(o.raw, []byte(o.doc.ID), []byte(id), 1)
	return moment.ReplaceAllFunc(raw, func(text []byte) []byte {
		at, err := time.Parse(`"`+time.RFC3339+`"`, string(text))
		if err != nil {
			return text
		}
		return []byte(at.Add(y.to(number)).Format(`"` + time.RFC3339 + `"`))
	}), o.country, nil
}

// The second part of an id is the year.
const yearAt, yearEnd = 9, 13

func withYear(id string, number int) string { return id[:yearAt] + strconv.Itoa(number) + id[yearEnd:] }

func find(id string) (y *year, o *original, number int, err error) {
	if !run.ValidID(id) {
		return nil, nil, 0, ErrUnknown
	}
	if number, err = strconv.Atoi(id[yearAt:yearEnd]); err != nil || number < 2000 {
		return nil, nil, 0, ErrUnknown
	}
	if y, err = load(); err != nil {
		return nil, nil, 0, err
	}
	for i := range y.runs {
		if y.runs[i].doc.ID == withYear(id, y.number) {
			return y, &y.runs[i], number, nil
		}
	}
	return nil, nil, 0, ErrUnknown
}

// to is how far to move a run to the same day of the same week in another year.
func (y *year) to(number int) time.Duration { return firstWeek(number).Sub(firstWeek(y.number)) }

// firstWeek is the Monday of ISO week 1, the week with 4 January in it.
func firstWeek(number int) time.Time {
	day := time.Date(number, time.January, 4, 0, 0, 0, 0, time.UTC)
	return day.AddDate(0, 0, -(int(day.Weekday())+6)%7)
}

func (y *year) run(o *original, number int) (Run, error) {
	doc := o.doc
	doc.ID = withYear(doc.ID, number)
	doc.StartTime = doc.StartTime.Add(y.to(number))
	doc.EndTime = doc.EndTime.Add(y.to(number))
	doc.Segments = nil // these still have the times of the original
	key, err := Key()
	if err != nil {
		return Run{}, err
	}
	place, err := key.Seal("place", doc.ID, o.place)
	return Run{Document: &doc, Place: place}, err
}
