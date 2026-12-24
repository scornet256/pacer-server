package weather

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func fake(t *testing.T, answer func(r *http.Request) string) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		_, _ = rw.Write([]byte(answer(r)))
	}))
	t.Cleanup(server.Close)
	return &Client{Recent: server.URL + "/recent", Past: server.URL + "/past", HTTP: server.Client()}
}

func hours(day, temp string) string {
	times, temps, ones := make([]string, 24), make([]string, 24), make([]string, 24)
	for i := range times {
		times[i], temps[i], ones[i] = fmt.Sprintf(`"%sT%02d:00"`, day, i), "1", "1"
	}
	temps[18] = temp
	return fmt.Sprintf(`{"hourly":{"time":[%s],"temperature_2m":[%s],"weather_code":[%s],"wind_speed_10m":[%s],"wind_direction_10m":[%s],"is_day":[%s]}}`,
		strings.Join(times, ","), strings.Join(temps, ","), strings.Join(ones, ","), strings.Join(ones, ","),
		strings.Join(ones, ","), strings.Join(ones, ","))
}

func TestClosestHourAndNoExactPlace(t *testing.T) {
	var asked string
	c := fake(t, func(r *http.Request) string { asked = r.URL.String(); return hours("2020-05-01", "7.5") })
	w, err := c.At(context.Background(), 52.29123, 4.65789, time.Date(2020, 5, 1, 17, 40, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if w.TempC != 7.5 || !w.Day || w.Words() != "mostly clear" {
		t.Errorf("got %+v", w)
	}
	if !strings.HasPrefix(asked, "/past?") || !strings.Contains(asked, "latitude=52.3&longitude=4.7&") {
		t.Errorf("asked %s", asked)
	}
}

func TestNotKnownYet(t *testing.T) {
	now := time.Now().UTC().Truncate(24 * time.Hour).Add(18 * time.Hour)
	c := fake(t, func(*http.Request) string { return hours(now.Format(time.DateOnly), "null") })
	if _, err := c.At(context.Background(), 52, 4, now); !errors.Is(err, ErrUnknown) {
		t.Errorf("got %v", err)
	}
	c = fake(t, func(*http.Request) string { return `{"hourly":{}}` })
	if _, err := c.At(context.Background(), 52, 4, now); !errors.Is(err, ErrUnknown) {
		t.Errorf("got %v", err)
	}
}

func TestWindDirection(t *testing.T) {
	for from, want := range map[int]string{0: "N", 22: "N", 23: "NE", 90: "E", 180: "S", 225: "SW", 337: "NW", 338: "N", 360: "N"} {
		if got := (Weather{From: from}).Compass(); got != want {
			t.Errorf("%d: got %s, want %s", from, got, want)
		}
	}
	if got := (Weather{From: 270}).Arrow(); got != 90 {
		t.Errorf("a west wind should point east, not %d", got)
	}
}

func TestEveryCodeHasAPicture(t *testing.T) {
	for code, want := range map[int]string{
		0: "☀️", 2: "⛅", 3: "☁️", 45: "🌫️", 51: "🌦️", 63: "🌧️", 73: "🌨️", 81: "🌧️", 86: "🌨️", 95: "⛈️",
	} {
		if got := (Weather{Code: code, Day: true}).Emoji(); got != want {
			t.Errorf("%d: got %s, want %s", code, got, want)
		}
	}
	if got := (Weather{Code: 0}).Emoji(); got != "🌙" {
		t.Errorf("a clear night is %s", got)
	}
}
