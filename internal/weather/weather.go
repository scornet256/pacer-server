// Package weather looks up what the weather was like during a run, at Open-Meteo.
package weather

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"time"

	"git.simoncor.net/golang/pacer-server/internal/run"
)

// ErrUnknown is for a time and place without weather data (yet).
var ErrUnknown = errors.New("no weather data")

// Weather at one moment.
type Weather struct {
	Code  int     `json:"code"` // WMO 4677, as Open-Meteo uses it
	TempC float64 `json:"tempC"`
	WindK float64 `json:"windKmh"`
	From  int     `json:"windFrom"` // degrees, 0 is a wind from the north
	Day   bool    `json:"day"`
}

// Store keeps the weather with the runs.
type Store interface {
	WithoutWeather(ctx context.Context) ([]string, error)
	Document(ctx context.Context, id string) ([]byte, error)
	SetWeather(ctx context.Context, id string, w *Weather) error
}

// Client asks Open-Meteo.
type Client struct {
	Recent string // address for the last months
	Past   string // address for before that; it runs some days behind
	HTTP   *http.Client
}

// New makes a client for the real service.
func New() *Client {
	return &Client{
		Recent: "https://api.open-meteo.com/v1/forecast",
		Past:   "https://archive-api.open-meteo.com/v1/archive",
		HTTP:   &http.Client{Timeout: 20 * time.Second},
	}
}

// At gives the weather of the hour closest to a time. The place is rounded to a tenth of a degree, some 10 km: enough
// for the weather, and it does not tell where someone runs.
func (c *Client) At(ctx context.Context, lat, lon float64, at time.Time) (*Weather, error) {
	at = at.UTC().Round(time.Hour)
	base := c.Past
	if time.Since(at) < 80*24*time.Hour {
		base = c.Recent
	}
	day := at.Format(time.DateOnly)
	query := url.Values{
		"latitude": {fmt.Sprintf("%.1f", lat)}, "longitude": {fmt.Sprintf("%.1f", lon)},
		"hourly":     {"temperature_2m,weather_code,wind_speed_10m,wind_direction_10m,is_day"},
		"start_date": {day}, "end_date": {day}, "timezone": {"GMT"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("open-meteo answered %s", res.Status)
	}
	var answer struct {
		Hourly struct {
			Time []string   `json:"time"`
			Temp []*float64 `json:"temperature_2m"`
			Code []*int     `json:"weather_code"`
			Wind []*float64 `json:"wind_speed_10m"`
			From []*int     `json:"wind_direction_10m"`
			Day  []*int     `json:"is_day"`
		} `json:"hourly"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, res.Body, 1<<20)).Decode(&answer); err != nil {
		return nil, err
	}
	h, hour := answer.Hourly, at.Hour()
	if min(len(h.Time), len(h.Temp), len(h.Code), len(h.Wind), len(h.From), len(h.Day)) <= hour ||
		h.Time[hour] != at.Format("2006-01-02T15:04") ||
		h.Temp[hour] == nil || h.Code[hour] == nil || h.Wind[hour] == nil || h.From[hour] == nil || h.Day[hour] == nil {
		return nil, ErrUnknown
	}
	return &Weather{
		Code: *h.Code[hour], TempC: *h.Temp[hour], WindK: *h.Wind[hour], From: *h.From[hour], Day: *h.Day[hour] == 1,
	}, nil
}

// Keep adds the weather to runs that have none: at the start, whenever wake gets a signal, and every few hours for
// what failed before. It returns when ctx ends.
func (c *Client) Keep(ctx context.Context, s Store, wake <-chan struct{}) {
	again := time.NewTicker(6 * time.Hour)
	defer again.Stop()
	for {
		if err := c.fill(ctx, s); err != nil && ctx.Err() == nil {
			slog.Warn("weather not complete, trying again later", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-again.C:
		}
	}
}

func (c *Client) fill(ctx context.Context, s Store) error {
	ids, err := s.WithoutWeather(ctx)
	if err != nil {
		return err
	}
	var missing error
	for _, id := range ids {
		raw, err := s.Document(ctx, id)
		if err != nil {
			return err
		}
		d, err := run.Parse(raw)
		if err != nil || len(d.Track.T) == 0 {
			// Nowhere to look it up for: remember that.
			if err := s.SetWeather(ctx, id, nil); err != nil {
				return err
			}
			continue
		}
		middle := d.StartTime.Add(d.EndTime.Sub(d.StartTime) / 2)
		w, err := c.At(ctx, d.Track.Lat[0], d.Track.Lon[0], middle)
		if errors.Is(err, ErrUnknown) {
			missing = err
			continue
		} else if err != nil {
			return err
		}
		if err := s.SetWeather(ctx, id, w); err != nil {
			return err
		}
	}
	return missing
}

// Emoji and a word for it.
func (w Weather) Emoji() string {
	switch {
	case w.Code == 0 && !w.Day:
		return "🌙"
	case w.Code == 0:
		return "☀️"
	case w.Code == 1 && !w.Day:
		return "🌙"
	case w.Code == 1:
		return "🌤️"
	case w.Code == 2 && !w.Day:
		return "☁️"
	case w.Code == 2:
		return "⛅"
	case w.Code == 3:
		return "☁️"
	case w.Code <= 48:
		return "🌫️"
	case w.Code <= 57 && w.Day, w.Code == 80 && w.Day:
		return "🌦️"
	case w.Code <= 67, w.Code >= 80 && w.Code <= 82:
		return "🌧️"
	case w.Code <= 77, w.Code == 85, w.Code == 86:
		return "🌨️"
	default:
		return "⛈️"
	}
}

// Words for the emoji.
func (w Weather) Words() string {
	switch {
	case w.Code == 0:
		return "clear"
	case w.Code == 1:
		return "mostly clear"
	case w.Code == 2:
		return "partly cloudy"
	case w.Code == 3:
		return "overcast"
	case w.Code <= 48:
		return "fog"
	case w.Code <= 57:
		return "drizzle"
	case w.Code <= 67:
		return "rain"
	case w.Code <= 77, w.Code == 85, w.Code == 86:
		return "snow"
	case w.Code <= 82:
		return "showers"
	default:
		return "thunderstorm"
	}
}

// Compass names where the wind comes from, such as SW.
func (w Weather) Compass() string {
	names := [...]string{"N", "NE", "E", "SE", "S", "SW", "W", "NW"}
	return names[(w.From%360*2+45)/90%len(names)]
}

// Arrow is how far to turn an arrow that points up, to have it point where the wind blows to.
func (w Weather) Arrow() int { return (w.From + 180) % 360 }

// Fahrenheit is TempC the other way.
func (w Weather) Fahrenheit() float64 { return math.Round(w.TempC*9/5 + 32) }
