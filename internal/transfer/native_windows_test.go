package transfer

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsNativeProgress(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "in"), filepath.Join(root, "out")
	data := bytes.Repeat([]byte("abcde"), 2_000_003)
	if err := os.WriteFile(src, data, 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	var total int64
	var buf []byte
	report := func(n int64) error {
		total += n
		if n < 0 || total > info.Size() {
			t.Errorf("invalid progress %d / %d", total, info.Size())
		}
		return nil
	}
	if err := copyData(src, dst, info, report, &buf); err != nil {
		t.Fatal(err)
	}
	if total != info.Size() {
		t.Fatalf("reported %d, expected %d", total, info.Size())
	}
	if err := copyData(src, dst, info, report, &buf); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected destination conflict, got %v", err)
	}
	if got, err := os.ReadFile(dst); err != nil || !bytes.Equal(data, got) {
		t.Fatalf("destination changed: %v", err)
	}
	if err := os.Remove(dst); err != nil {
		t.Fatal(err)
	}
	abort := func(int64) error { return context.Canceled }
	if err := copyData(src, dst, info, abort, &buf); !errors.Is(err, context.Canceled) {
		t.Fatalf("native callback did not cancel: %v", err)
	}
	expectAbsent(t, dst)
	if useUnbuffered(256<<20) || !useUnbuffered(5<<30) {
		t.Fatal("unexpected buffering policy")
	}
}

func TestWindowsCopyConflict(t *testing.T) {
	src := filepath.Join(t.TempDir(), "large.bin")
	dst := t.TempDir()
	data := bytes.Repeat([]byte("01234567"), 1_100_003)
	if err := os.WriteFile(src, data, 0600); err != nil {
		t.Fatal(err)
	}
	o := Options{Sources: []string{src}, Destination: dst}
	if s := runJob(t, o, false); s.Files != 1 || s.Bytes != int64(len(data)) {
		t.Fatalf("unexpected batch result: %+v", s)
	}
	if s := runJob(t, o, false); s.Skipped != 1 || s.Bytes != 0 {
		t.Fatalf("unexpected duplicate result: %+v", s)
	}
	if got, err := os.ReadFile(filepath.Join(dst, "large.bin")); err != nil || !bytes.Equal(data, got) {
		t.Fatalf("incorrect batch output: %v", err)
	}
}
