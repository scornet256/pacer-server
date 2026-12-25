// Package country tells in which country a place is, without asking anyone: the borders are in the program.
package country

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed" // for the borders
	"encoding/binary"
	"errors"
	"io"
	"math"
	"sync"
)

// The borders of Natural Earth; tools/country made the file.
//
//go:embed borders.bin.gz
var file []byte

const (
	grid = 500 // steps in a degree
	near = 0.1 // degrees; a run along the sea may be just outside a simplified coast
)

type point struct{ x, y float64 }

type country struct {
	code, name string
	rings      [][]point
	min, max   point
}

var load = sync.OnceValues(func() ([]country, error) {
	zip, err := gzip.NewReader(bytes.NewReader(file))
	if err != nil {
		return nil, err
	}
	in := bufio.NewReader(zip)
	var all []country
	for {
		one, err := read(in)
		if errors.Is(err, io.EOF) {
			return all, nil
		} else if err != nil {
			return nil, err
		}
		all = append(all, one)
	}
})

func read(in *bufio.Reader) (country, error) {
	c := country{min: point{math.Inf(1), math.Inf(1)}, max: point{math.Inf(-1), math.Inf(-1)}}
	code := make([]byte, 2)
	if _, err := io.ReadFull(in, code); err != nil {
		return c, err // the end of the file, when there is no next one
	}
	c.code = string(code)
	damaged := errors.New("the borders are damaged")
	size, err := binary.ReadUvarint(in)
	if err != nil || size > 200 {
		return c, damaged
	}
	name := make([]byte, size)
	if _, err := io.ReadFull(in, name); err != nil {
		return c, damaged
	}
	c.name = string(name)
	rings, err := binary.ReadUvarint(in)
	if err != nil {
		return c, damaged
	}
	for range rings {
		n, err := binary.ReadUvarint(in)
		if err != nil {
			return c, damaged
		}
		var ring []point
		var x, y int64
		for range n {
			dx, err := binary.ReadVarint(in)
			if err != nil {
				return c, damaged
			}
			dy, err := binary.ReadVarint(in)
			if err != nil {
				return c, damaged
			}
			x, y = x+dx, y+dy
			p := point{float64(x) / grid, float64(y) / grid}
			c.min = point{min(c.min.x, p.x), min(c.min.y, p.y)}
			c.max = point{max(c.max.x, p.x), max(c.max.y, p.y)}
			ring = append(ring, p)
		}
		c.rings = append(c.rings, ring)
	}
	return c, nil
}

// At is the code of the country at a place, such as NL; empty when that is nowhere near one.
func At(lat, lon float64) (string, error) {
	all, err := load()
	if err != nil {
		return "", err
	}
	p := point{lon, lat}
	closest, code := near, ""
	for i := range all {
		c := &all[i]
		if p.x < c.min.x-near || p.x > c.max.x+near || p.y < c.min.y-near || p.y > c.max.y+near {
			continue
		}
		if c.holds(p) {
			return c.code, nil
		}
		if d := c.distance(p, closest); d < closest {
			closest, code = d, c.code
		}
	}
	return code, nil
}

// holds counts how many borders are crossed on the way out; a hole crosses one more.
func (c *country) holds(p point) bool {
	in := false
	for _, ring := range c.rings {
		a := ring[len(ring)-1]
		for _, b := range ring {
			if (a.y > p.y) != (b.y > p.y) && p.x < (b.x-a.x)*(p.y-a.y)/(b.y-a.y)+a.x {
				in = !in
			}
			a = b
		}
	}
	return in
}

// distance to the border in degrees of latitude, or most when it is further.
func (c *country) distance(p point, most float64) float64 {
	squeeze := math.Cos(p.y * math.Pi / 180)
	for _, ring := range c.rings {
		a := ring[len(ring)-1]
		for _, b := range ring {
			ax, ay, dx, dy := (p.x-a.x)*squeeze, p.y-a.y, (b.x-a.x)*squeeze, b.y-a.y
			f := 0.0
			if size := dx*dx + dy*dy; size > 0 {
				f = max(0, min(1, (ax*dx+ay*dy)/size))
			}
			most = min(most, math.Hypot(ax-f*dx, ay-f*dy))
			a = b
		}
	}
	return most
}

// Name of a country by its code, empty when there is none.
func Name(code string) string {
	all, err := load()
	if err != nil {
		return ""
	}
	for i := range all {
		if all[i].code == code {
			return all[i].name
		}
	}
	return ""
}

// Flag is the emoji for a code: the same two letters, in the alphabet for flags. Vatican City gets a church.
func Flag(code string) string {
	if len(code) != 2 {
		return ""
	}
	if code == "VA" {
		return "⛪"
	}
	return string([]rune{'🇦' + rune(code[0]-'A'), '🇦' + rune(code[1]-'A')})
}
