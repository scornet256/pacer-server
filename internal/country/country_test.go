package country

import "testing"

func TestAt(t *testing.T) {
	for _, x := range []struct {
		place    string
		lat, lon float64
		want     string
	}{
		{"Amsterdam", 52.3615, 4.8800, "NL"},
		{"the beach of Zandvoort", 52.3750, 4.5230, "NL"},
		{"Nijmegen", 51.8290, 5.8690, "NL"},
		{"Kleve, just over the border", 51.7880, 6.1390, "DE"},
		{"Paris", 48.8635, 2.3270, "FR"},
		{"Oslo", 59.91, 10.75, "NO"},
		{"Lesotho, inside South Africa", -29.6, 28.2, "LS"},
		{"Cape Town", -33.9000, 18.4080, "ZA"},
		{"Vatican City", 41.9034, 12.4530, "VA"},
		{"Monaco", 43.7385, 7.4246, "MC"},
		{"Singapore", 1.2868, 103.8545, "SG"},
		{"Hong Kong", 22.2820, 114.1580, "HK"},
		{"Honolulu", 21.2710, -157.8220, "US"},
		{"the Golden Gate Bridge", 37.8200, -122.4785, "US"},
		{"Auckland", -36.8430, 174.7660, "NZ"},
		{"Fiji", -17.7765, 177.4356, "FJ"},
		{"the middle of the Atlantic", 30, -40, ""},
		{"null island", 0, 0, ""},
	} {
		if got, err := At(x.lat, x.lon); err != nil || got != x.want {
			t.Errorf("%s: %q, %v", x.place, got, err)
		}
	}
}

func TestFlagAndName(t *testing.T) {
	if got := Flag("NL") + Name("NL"); got != "🇳🇱Netherlands" {
		t.Errorf("got %s", got)
	}
	if got := Flag("VA"); got != "⛪" {
		t.Errorf("got %s for Vatican City", got)
	}
	if got := Flag("") + Name("") + Name("ZZ"); got != "" {
		t.Errorf("got %q for nowhere", got)
	}
}

func BenchmarkAt(b *testing.B) {
	for b.Loop() {
		_, _ = At(52.3615, 4.8800)
	}
}
