package seal

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"io"
	"strings"
	"testing"
)

const code = "DEM0-DEM0-DEM0-DEM0-DEM0-DEM0-DEM0"

func TestSeal(t *testing.T) {
	key, err := New(code)
	if err != nil {
		t.Fatal(err)
	}
	box, err := key.Seal("place", "run", []byte(strings.Repeat("hello", 9)))
	if err != nil || !Valid(box) || len(box) != 1024+29 {
		t.Fatalf("a box of %d bytes, %v", len(box), err)
	}
	if _, err := key.aead.Open(nil, box[1:13], box[13:], bound("place", "another")); err == nil {
		t.Error("it opens for another run")
	}
	plain, err := key.aead.Open(nil, box[1:13], box[13:], bound("place", "run"))
	if err != nil {
		t.Fatal(err)
	}
	zip, err := gzip.NewReader(bytes.NewReader(plain[4 : 4+binary.BigEndian.Uint32(plain)]))
	if err != nil {
		t.Fatal(err)
	}
	if text, err := io.ReadAll(zip); err != nil || string(text) != strings.Repeat("hello", 9) {
		t.Errorf("got %q, %v", text, err)
	}
	for _, bad := range [][]byte{nil, {1}, box[:len(box)-1], append([]byte{2}, box[1:]...)} {
		if Valid(bad) {
			t.Errorf("%d bytes pass for a box", len(bad))
		}
	}
	for _, bad := range []string{"", "DEMO", strings.Repeat("U", 28)} {
		if _, err := New(bad); err == nil {
			t.Errorf("%q passes for a code", bad)
		}
	}
}
