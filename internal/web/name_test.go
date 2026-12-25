package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestLastNameWins(t *testing.T) {
	s := start(t)
	c := s.browser()
	key, _ := s.connect(c, "/login", "")["key"].(string)
	id, raw, _ := example(t)
	phone := &http.Client{}
	send := func(name string, at time.Time) {
		t.Helper()
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		if name != "" {
			doc["name"], doc["namedAt"] = name, at.Format(time.RFC3339Nano)
		}
		body, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if status, text, _ := s.do(phone, "PUT", "/api/v1/runs/"+id, key, body); status != 204 {
			t.Fatalf("upload: %d %s", status, text)
		}
	}
	expect := func(when, name string) {
		t.Helper()
		_, list, _ := s.do(phone, "GET", "/api/v1/runs", key, nil)
		_, doc, _ := s.do(phone, "GET", "/api/v1/runs/"+id, key, nil)
		_, page, _ := s.do(c, "GET", "/runs/"+id, "", nil)
		part := `"name":"` + name + `"`
		if !strings.Contains(list, part) || !strings.Contains(doc, part) || !strings.Contains(page, `<h1 class="show-title">`+name+`</h1>`) {
			t.Errorf("%s: the run is not called %q", when, name)
		}
	}
	send("", time.Time{})
	if _, list, _ := s.do(phone, "GET", "/api/v1/runs", key, nil); strings.Contains(list, "name") {
		t.Errorf("a name in the list of %s", list)
	}
	if status, _, at := s.post(c, "/runs/"+id+"/name", "name", " with my dad "); status != 200 || at != "/runs/"+id {
		t.Fatalf("rename: %d at %s", status, at)
	}
	expect("named here", "with my dad")
	send("", time.Time{})
	expect("sent again without a name", "with my dad")
	send("older", time.Now().Add(-time.Hour))
	expect("an older name", "with my dad")
	send("newer", time.Now().Add(time.Hour))
	expect("a newer name", "newer")
	s.post(c, "/runs/"+id+"/name", "name", "from a slow clock")
	expect("named here again", "from a slow clock")
	s.post(c, "/runs/"+id+"/name", "name", "")
	if _, doc, _ := s.do(phone, "GET", "/api/v1/runs/"+id, key, nil); strings.Contains(doc, `"name"`) || !strings.Contains(doc, "namedAt") {
		t.Error("the name is not taken away")
	}

	other := s.browser()
	s.enter(other)
	if status, _, _ := s.post(other, "/runs/"+id+"/name", "name", "not yours"); status != 404 {
		t.Errorf("renaming a run of someone else: %d", status)
	}
}

func TestRenameInADemo(t *testing.T) {
	s := start(t)
	c, _ := s.look()
	id := s.runIDs(c)[0]
	if _, text, _ := s.post(c, "/runs/"+id+"/name", "name", "<b>mine</b>"); !strings.Contains(text, "&lt;b&gt;mine&lt;/b&gt;") {
		t.Error("the demo run has no new name")
	}
}
