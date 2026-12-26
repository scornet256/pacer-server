package store

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"strings"
	"testing"
)

func zipped(t *testing.T, text string) []byte {
	t.Helper()
	var out bytes.Buffer
	w := gzip.NewWriter(&out)
	if _, err := io.WriteString(w, text); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestReadBundleCompressed(t *testing.T) {
	const export = `{"schema":"pacer.export/v1","runs":[{},{}]}`
	whole := zipped(t, export)
	bundle, err := ReadBundle(bytes.NewReader(whole), 1000)
	if err != nil || len(bundle.Runs) != 2 {
		t.Fatalf("got %v, %v", bundle, err)
	}
	if _, err := ReadBundle(strings.NewReader(export), int64(len(export))); err != nil {
		t.Errorf("a file of exactly the limit: %v", err)
	}
	if _, err := ReadBundle(bytes.NewReader(whole[:len(whole)-12]), 1000); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("cut off: %v", err)
	}
	wrong := bytes.Clone(whole)
	wrong[len(wrong)-6] ^= 0xff
	if _, err := ReadBundle(bytes.NewReader(wrong), 1000); !errors.Is(err, ErrDamaged) {
		t.Errorf("damaged: %v", err)
	}
	if _, err := ReadBundle(bytes.NewReader(zipped(t, strings.Repeat(" ", 100_000))), 1000); !errors.Is(err, ErrDamaged) {
		t.Errorf("a small file that unpacks to a lot: %v", err)
	}
	if _, err := ReadBundle(bytes.NewReader(zipped(t, "hello")), 1000); !errors.Is(err, ErrNotPacer) {
		t.Errorf("something else: %v", err)
	}
}
