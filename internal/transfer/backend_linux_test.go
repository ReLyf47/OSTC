package transfer

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func linuxFixture(t *testing.T, data []byte) (string, string, os.FileInfo) {
	t.Helper()
	root := t.TempDir()
	src, dst := filepath.Join(root, "input"), filepath.Join(root, "output")
	if err := os.WriteFile(src, data, 0750); err != nil {
		t.Fatal(err)
	}
	mt := time.Unix(1650000000, 123456789)
	if err := os.Chtimes(src, mt, mt); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	return src, dst, info
}

func TestLinuxCopyData(t *testing.T) {
	for _, data := range [][]byte{nil, []byte("👋"), bytes.Repeat([]byte("abc"), 3<<20)} {
		src, dst, info := linuxFixture(t, data)
		var copied int64
		var buf []byte
		report := func(n int64) error { copied += n; return nil }
		if err := copyData(src, dst, info, report, &buf); err != nil {
			t.Fatal(err)
		}
		if err := copyData(src, dst, info, report, &buf); !errors.Is(err, os.ErrExist) {
			t.Fatalf("conflict returned %v", err)
		}
		got, err := os.ReadFile(dst)
		if err != nil || !bytes.Equal(got, data) || copied != info.Size() {
			t.Fatalf("copied %d of %d bytes, read error %v", copied, info.Size(), err)
		}
		st, err := os.Stat(dst)
		if err != nil || st.Mode().Perm() != info.Mode().Perm() ||
			!st.ModTime().Equal(info.ModTime()) || os.SameFile(info, st) {
			t.Fatalf("bad copy metadata: %v (%v)", st, err)
		}
	}
}

func TestLinuxCopyCleanup(t *testing.T) {
	src, dst, info := linuxFixture(t, []byte("data"))
	var buf []byte
	for _, cb := range []func(int64) error{
		func(int64) error { return context.Canceled },
		func(int64) error { return os.Truncate(src, 0) },
	} {
		if err := copyData(src, dst, info, cb, &buf); err == nil {
			t.Fatal("expected failed transfer")
		}
		if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("partial file was left behind: %v", err)
		}
	}
}

func TestLinuxCopyCleanupRespectsReplacedFile(t *testing.T) {
	src, dst, info := linuxFixture(t, []byte("data"))
	var buf []byte
	err := copyData(src, dst, info, func(int64) error {
		if err := os.Remove(dst); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, []byte("unrelated"), 0600); err != nil {
			t.Fatal(err)
		}
		return context.Canceled
	}, &buf)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(dst); err != nil || string(data) != "unrelated" {
		t.Fatal("removed or modified unrelated file")
	}
}

func TestLinuxBufferedContinuation(t *testing.T) {
	src, dst, _ := linuxFixture(t, []byte("abcdefghi"))
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if _, err := in.Seek(3, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := out.WriteString("abc"); err != nil {
		t.Fatal(err)
	}
	var copied int64
	buf := make([]byte, 4)
	if err := copyBuffered(in, out, 6, func(n int64) error { copied += n; return nil }, &buf); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(dst); err != nil || string(data) != "abcdefghi" || copied != 6 {
		t.Fatalf("buffered result %q, count %d, error %v", data, copied, err)
	}
}

func TestLinuxSparseExtents(t *testing.T) {
	const size = 8 << 20
	dir := t.TempDir()
	in, err := os.Create(filepath.Join(dir, "disk.img"))
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if err := in.Truncate(size); err != nil {
		t.Fatal(err)
	}
	want := make([]byte, size)
	for _, offset := range []int64{2 << 20, 5<<20 + 17} {
		if _, err := in.WriteAt([]byte("data"), offset); err != nil {
			t.Fatal(err)
		}
		copy(want[offset:], "data")
	}
	out, err := os.Create(filepath.Join(dir, "result.img"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	var copied int64
	var buf []byte
	// Exercise the extent walker even on a filesystem that supports FICLONE.
	if err := copySparse(in, out, size, func(n int64) error { copied += n; return nil }, &buf); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(out.Name())
	if err != nil || !bytes.Equal(got, want) || copied != size {
		t.Fatalf("sparse copy differs, total %d, error %v", copied, err)
	}
	if first, err := unix.Seek(int(in.Fd()), 0, unix.SEEK_DATA); err == nil && first > 0 {
		if data, err := unix.Seek(int(out.Fd()), 0, unix.SEEK_DATA); err != nil || data == 0 {
			t.Fatalf("leading hole not preserved: offset %d, error %v", data, err)
		}
	}
}

func TestLinuxRenameAndRemoveDir(t *testing.T) {
	src, dst, info := linuxFixture(t, []byte("new"))
	if err := os.WriteFile(dst, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := renamePath(src, dst, false); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected conflict, got %v", err)
	}
	if err := removeDir(dst); err == nil {
		t.Fatal("rmdir removed a file")
	}
	if old, err := os.ReadFile(dst); err != nil || string(old) != "old" {
		t.Fatal("conflict lost existing file")
	}
	if err := renamePath(src, dst, true); err != nil {
		t.Fatal(err)
	}
	if moved, err := os.Stat(dst); err != nil || !os.SameFile(info, moved) {
		t.Fatal("file not renamed")
	}
}

func TestLinuxCrossDevice(t *testing.T) {
	data := bytes.Repeat([]byte("xyz"), 400000)
	src, _, info := linuxFixture(t, data)
	tmp, err := os.MkdirTemp("/dev/shm", "ostc-test-")
	if err != nil {
		t.Skip("no writable tmpfs")
	}
	defer os.RemoveAll(tmp)
	dst := filepath.Join(tmp, "output")
	if err := renamePath(src, dst, false); err == nil {
		t.Skip("temp directories share a filesystem")
	} else if !errors.Is(err, errCrossDevice) {
		t.Fatal(err)
	}
	var buf []byte
	if err := copyData(src, dst, info, func(int64) error { return nil }, &buf); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(dst); err != nil || !bytes.Equal(got, data) {
		t.Fatal("cross-device copy differs")
	}
}

func TestRejectAmbiguousParentAfterSymlink(t *testing.T) {
	root := t.TempDir()
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	writeFixture(t, filepath.Join(a, "file"), "keep a")
	writeFixture(t, filepath.Join(b, "file"), "keep b")
	if err := os.Mkdir(filepath.Join(b, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(b, "sub"), filepath.Join(a, "link")); err != nil {
		t.Fatal(err)
	}
	runJob(t, Options{Move: true, Sources: []string{a + "/link/../file"}, Destination: t.TempDir()}, true)
	expectContents(t, filepath.Join(a, "file"), "keep a")
	expectContents(t, filepath.Join(b, "file"), "keep b")
}

func TestReplaceMoveRejectsFoldedSiblingNames(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "data"), t.TempDir()
	writeFixture(t, filepath.Join(src, "A"), "first")
	writeFixture(t, filepath.Join(src, "a"), "second")
	if items, err := os.ReadDir(src); err != nil || len(items) != 2 {
		t.Skip("requires case-sensitive source")
	}
	writeFixture(t, filepath.Join(dst, "data", "a"), "old")
	runJob(t, Options{Move: true, Conflict: "replace", Sources: []string{src}, Destination: dst}, true)
	expectContents(t, filepath.Join(src, "A"), "first")
	expectContents(t, filepath.Join(src, "a"), "second")
	expectContents(t, filepath.Join(dst, "data", "a"), "old")
}
