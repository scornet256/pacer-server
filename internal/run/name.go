package run

import (
	"encoding/json"
	"strings"
	"time"
	"unicode"
)

// MaxName is the longest name of a run, in characters.
const MaxName = 100

// CleanName is a name as it is kept: one line, without spaces around it, and not too long.
func CleanName(name string) string {
	name = strings.Join(strings.FieldsFunc(name, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if letters := []rune(name); len(letters) > MaxName {
		name = strings.TrimSpace(string(letters[:MaxName]))
	}
	return name
}

// Named is when the user chose the name in milliseconds, 0 when that did not happen.
func (d *Document) Named() int64 {
	if d.NamedAt.IsZero() {
		return 0
	}
	return d.NamedAt.UnixMilli()
}

// Rename puts another name in a document. One that has that name already stays exactly as it is.
func Rename(raw []byte, name string, at time.Time) ([]byte, error) {
	var now struct {
		Name    string    `json:"name"`
		NamedAt time.Time `json:"namedAt"`
	}
	if err := json.Unmarshal(raw, &now); err != nil {
		return nil, err
	}
	if now.Name == name && now.NamedAt.Equal(at) {
		return raw, nil
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, err
	}
	var err error
	if all["name"], err = json.Marshal(name); err != nil {
		return nil, err
	}
	if name == "" {
		delete(all, "name")
	}
	if all["namedAt"], err = json.Marshal(at.UTC()); err != nil {
		return nil, err
	}
	return json.Marshal(all)
}
