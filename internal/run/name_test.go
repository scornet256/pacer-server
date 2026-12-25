package run

import (
	"strings"
	"testing"
	"time"
)

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{
		"  park run at Amsterdam\nwith my dad ": "park run at Amsterdam with my dad",
		"\t \x00":                               "",
		strings.Repeat("é", 200):                strings.Repeat("é", MaxName),
	} {
		if got := CleanName(in); got != want {
			t.Errorf("%q became %q", in, got)
		}
	}
}

func TestRename(t *testing.T) {
	at := time.UnixMilli(1_790_000_000_123)
	raw := []byte(`{"schema":"pacer.run/v1","id":"x","track":{"t":[1,2]},"weather":{"code":3}}`)
	named, err := Rename(raw, "with <dad> & mum", at)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{`"track":{"t":[1,2]}`, `"weather":{"code":3}`, `"schema":"pacer.run/v1"`} {
		if !strings.Contains(string(named), part) {
			t.Errorf("%s is gone from %s", part, named)
		}
	}
	if again, err := Rename(named, "with <dad> & mum", at); err != nil || string(again) != string(named) {
		t.Errorf("the same name changed the document: %s, %v", again, err)
	}
	if none, err := Rename(named, "", at.Add(time.Second)); err != nil || strings.Contains(string(none), `"name"`) {
		t.Errorf("the name is still there: %s, %v", none, err)
	}
}
