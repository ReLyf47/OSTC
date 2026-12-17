package transfer

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestSmallNTFS(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	data := bytes.Repeat([]byte("abcd"), smallBufferSize/4)
	if err := os.WriteFile(src, data, 0600); err != nil {
		t.Fatal(err)
	}
	stamp := time.Unix(1600000000, 0)
	if err := os.Chtimes(src, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	a, _ := wide(src)
	b, _ := wide(dst)
	var buf []byte
	ok, err := trySmallFile(a, b, int64(len(data)), &buf)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Skip("test requires an ordinary file on NTFS")
	}
	actual, err := os.ReadFile(dst)
	if err != nil || !bytes.Equal(actual, data) {
		t.Fatalf("bad content %v", err)
	}
	info, err := os.Stat(dst)
	if err != nil || !info.ModTime().Equal(stamp) {
		t.Fatalf("bad timestamp %v", err)
	}
	if ok, e := trySmallFile(a, b, int64(len(data)), &buf); !ok || !errors.Is(e, os.ErrExist) {
		t.Fatalf("conflict %v %v", ok, e)
	}
	if err := os.Remove(dst); err != nil {
		t.Fatal(err)
	}
	if err := windows.SetFileAttributes(a, windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_ARCHIVE); err != nil {
		t.Fatal(err)
	}
	if ok, e := trySmallFile(a, b, int64(len(data)), &buf); ok || e != nil {
		t.Fatalf("hidden %v %v", ok, e)
	}
	if err := windows.SetFileAttributes(a, windows.FILE_ATTRIBUTE_ARCHIVE); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src+":test", []byte("metadata"), 0600); err != nil {
		t.Fatal(err)
	}
	if ok, e := trySmallFile(a, b, int64(len(data)), &buf); ok || e != nil {
		t.Fatalf("named stream %v %v", ok, e)
	}
	if e := copyData(src, dst, info, nil, &buf); e != nil {
		t.Fatal(e)
	}
	if got, e := os.ReadFile(dst + ":test"); e != nil || string(got) != "metadata" {
		t.Fatalf("missing stream %v", e)
	}
}
