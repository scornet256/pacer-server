package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"time"

	"git.simoncor.net/golang/pacer-server/internal/store"
	"git.simoncor.net/golang/pacer-server/internal/weather"
)

const unitsKey = "units"

// units is how numbers are written; the same choices as in the app.
type units struct {
	Imperial bool `json:"imperial"`
	Speed    bool `json:"speed"` // instead of pace
	H12      bool `json:"h12"`
	F        bool `json:"fahrenheit"`

	zone *time.Location
}

func (w *server) units(r *http.Request) units {
	u := units{}
	raw, err := w.store.Setting(r.Context(), unitsKey)
	if err == nil {
		err = json.Unmarshal(raw, &u)
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		slog.Error("reading the units failed", "error", err)
	}
	u.zone = w.Zone
	return u
}

func (w *server) saveUnits(rw http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(rw, r.Body, maxSmall)
	raw, err := json.Marshal(units{
		Imperial: r.FormValue("distance") == "imperial",
		Speed:    r.FormValue("speed") == "speed",
		H12:      r.FormValue("clock") == "12",
		F:        r.FormValue("temperature") == "f",
	})
	if err == nil {
		err = w.store.PutSetting(r.Context(), unitsKey, raw)
	}
	if err != nil {
		w.fail(rw, r, err)
		return
	}
	http.Redirect(rw, r, "/settings", http.StatusSeeOther)
}

// UnitM is one kilometre or one mile in metres.
func (u units) UnitM() float64 {
	if u.Imperial {
		return 1609.344
	}
	return 1000
}

// Unit is km or mi.
func (u units) Unit() string {
	if u.Imperial {
		return "mi"
	}
	return "km"
}

// Distance in kilometres or miles.
func (u units) Distance(m float64) string { return fmt.Sprintf("%.2f", m/u.UnitM()) }

// Whole is a distance without decimals.
func (u units) Whole(m float64) string { return fmt.Sprintf("%.0f", m/u.UnitM()) }

// Pace writes seconds per kilometre as pace or speed.
func (u units) Pace(secondsPerKm float64) string {
	switch {
	case secondsPerKm <= 0:
		return "–"
	case u.Speed:
		return fmt.Sprintf("%.1f", 3600/secondsPerKm*1000/u.UnitM())
	default:
		return clock(secondsPerKm * u.UnitM() / 1000)
	}
}

// PaceUnit goes with Pace.
func (u units) PaceUnit() string {
	switch {
	case u.Speed && u.Imperial:
		return "mph"
	case u.Speed:
		return "km/h"
	default:
		return "/" + u.Unit()
	}
}

// PaceName is what Pace shows.
func (u units) PaceName() string {
	if u.Speed {
		return "speed"
	}
	return "pace"
}

// Temp writes a temperature in Celsius the way it was chosen.
func (u units) Temp(w weather.Weather) string {
	if u.F {
		return fmt.Sprintf("%.0f °F", w.Fahrenheit())
	}
	// Adding zero turns -0 into 0.
	return fmt.Sprintf("%.0f °C", math.Round(w.TempC)+0)
}

// Wind goes along with the distance.
func (u units) Wind(kmh float64) string {
	if u.Imperial {
		return fmt.Sprintf("%.0f mph", kmh/1.609344)
	}
	return fmt.Sprintf("%.0f km/h", kmh)
}

// Step is the length of a step.
func (u units) Step(m float64) string {
	if u.Imperial {
		return fmt.Sprintf("%.1f", m/0.3048)
	}
	return fmt.Sprintf("%.2f", m)
}

// Short is m or ft.
func (u units) Short() string {
	if u.Imperial {
		return "ft"
	}
	return "m"
}

// Time of day.
func (u units) Time(t time.Time) string {
	if u.H12 {
		return t.In(u.zone).Format("3:04 PM")
	}
	return t.In(u.zone).Format("15:04")
}
