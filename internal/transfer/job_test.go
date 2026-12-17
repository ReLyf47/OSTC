package transfer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFixture(t *testing.T, name, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(contents), 0644); err != nil {
		t.Fatal(err)
	}
}

func expectContents(t *testing.T, name, want string) {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil || !bytes.Equal(data, []byte(want)) {
		t.Fatalf("unexpected contents of %q (%d bytes, want %d): %v", name, len(data), len(want), err)
	}
}

func expectAbsent(t *testing.T, name string) {
	t.Helper()
	if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%q should be absent, got %v", name, err)
	}
}

func newJob(t *testing.T, o Options) *Job {
	t.Helper()
	j, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func runJob(t *testing.T, o Options, wantError bool) Stats {
	t.Helper()
	j := newJob(t, o)
	err := j.Run(t.Context())
	s := j.Snapshot()
	if (err != nil) != wantError || (s.Failed > 0) != wantError || (len(s.Errors) > 0) != wantError {
		t.Fatalf("want error %t, got %v, %+v", wantError, err, s)
	}
	if !s.Done || s.Scanning || s.Paused || s.Cancelled || s.Current != "" || s.Elapsed < 0 {
		t.Fatalf("invalid final state: %+v", s)
	}
	return s
}

func TestInvalidOptions(t *testing.T) {
	for _, o := range []Options{
		{Destination: "out"},
		{Sources: []string{"a"}},
		{Sources: []string{"a"}, Destination: "out", Workers: -1},
		{Sources: []string{"a"}, Destination: "out", Workers: 129},
		{Sources: []string{"a"}, Destination: "out", Conflict: "unknown"},
	} {
		if _, err := New(o); err == nil {
			t.Errorf("accepted %+v", o)
		}
	}
}

func TestParallelCopyTree(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "资料 ⚡"), filepath.Join(root, "new", "output")
	if err := os.MkdirAll(filepath.Join(src, "empty"), 0755); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(root, "empty.txt"), "")
	// Span multiple scan batches, while keeping the worker queue smaller than a batch.
	const count = 270
	for i := range count {
		writeFixture(t, filepath.Join(src, fmt.Sprint(i)), fmt.Sprintf("%03d", i))
	}
	s := runJob(t, Options{Sources: []string{src, filepath.Join(root, "empty.txt")}, Destination: dst, Workers: 4}, false)
	if s.Workers != 4 || s.Files != count+1 || s.Found != s.Files || s.Bytes != count*3 || s.Total != s.Bytes || s.Skipped != 0 {
		t.Fatalf("bad totals: %+v", s)
	}
	tree := filepath.Join(dst, filepath.Base(src))
	if d, err := os.Stat(filepath.Join(tree, "empty")); err != nil || !d.IsDir() {
		t.Fatalf("empty directory missing: %v", err)
	}
	for i := range count {
		expectContents(t, filepath.Join(tree, fmt.Sprint(i)), fmt.Sprintf("%03d", i))
	}
	expectContents(t, filepath.Join(dst, "empty.txt"), "")
}

func TestLargeVerifiedCopy(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "blob"), filepath.Join(root, "out")
	data := strings.Repeat("\x00ab\xffcd", 1500000) + "tail"
	writeFixture(t, src, data)
	stamp := time.Unix(1692010101, 0)
	if err := os.Chtimes(src, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	s := runJob(t, Options{Sources: []string{src}, Destination: dst, Verify: true}, false)
	if s.Files != 1 || s.Bytes != int64(len(data)) || s.Bytes != s.Total {
		t.Fatalf("incorrect byte count: %+v", s)
	}
	name := filepath.Join(dst, "blob")
	if info, err := os.Stat(name); err != nil || !info.ModTime().Equal(stamp) {
		t.Fatalf("modification time mismatch: %v (%v)", info, err)
	}
	writeFixture(t, src, "independent")
	expectContents(t, name, data)
}

func TestConflictPolicies(t *testing.T) {
	for _, move := range []bool{false, true} {
		for _, policy := range []string{"", "skip", "fail", "keep", "replace"} {
			t.Run(fmt.Sprintf("move=%t/%s", move, policy), func(t *testing.T) {
				root := t.TempDir()
				src, dst := filepath.Join(root, "report.csv"), filepath.Join(root, "out")
				first := filepath.Join(dst, "report.csv")
				second := filepath.Join(dst, "report (2).csv")
				third := filepath.Join(dst, "report (3).csv")
				writeFixture(t, src, "new")
				writeFixture(t, first, "old")
				writeFixture(t, second, "other")
				o := Options{Sources: []string{src}, Destination: dst, Move: move, Conflict: policy}
				s := runJob(t, o, policy == "fail")
				if policy == "replace" {
					expectContents(t, first, "new")
				} else {
					expectContents(t, first, "old")
				}
				expectContents(t, second, "other")
				if policy == "keep" {
					expectContents(t, third, "new")
				} else {
					expectAbsent(t, third)
				}
				transferred := policy == "replace" || policy == "keep"
				if move && transferred {
					expectAbsent(t, src)
				} else {
					expectContents(t, src, "new")
				}
				if (s.Files == 1) != (!move && transferred) || (s.Renamed == 1) != (move && transferred) ||
					(s.Skipped == 1) != (policy == "" || policy == "skip") {
					t.Fatalf("unexpected totals: %+v", s)
				}
			})
		}
	}
}

func TestKeepBesideSource(t *testing.T) {
	root := t.TempDir()
	file, dir := filepath.Join(root, ".env"), filepath.Join(root, "dir.ext")
	writeFixture(t, file, "file")
	writeFixture(t, filepath.Join(dir, "item"), "nested")
	runJob(t, Options{Sources: []string{file, dir}, Destination: root, Conflict: "keep"}, false)
	expectContents(t, filepath.Join(root, ".env (2)"), "file")
	expectContents(t, filepath.Join(root, "dir.ext (2)", "item"), "nested")
}

func TestMoveRenameAndMerge(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "dir"), filepath.Join(root, "out")
	o := Options{Sources: []string{src}, Destination: dst, Move: true}
	writeFixture(t, filepath.Join(src, "one"), "v1")
	writeFixture(t, filepath.Join(src, "nested", "two"), "v2")
	if s := runJob(t, o, false); s.Renamed != 1 || s.Files != 0 || s.Bytes != 0 {
		t.Fatalf("expected one directory rename: %+v", s)
	}
	expectAbsent(t, src)
	writeFixture(t, filepath.Join(src, "one"), "changed")
	writeFixture(t, filepath.Join(src, "nested", "three"), "v3")
	if s := runJob(t, o, false); s.Skipped != 1 || s.Renamed != 1 {
		t.Fatalf("expected partial merge: %+v", s)
	}
	expectContents(t, filepath.Join(src, "one"), "changed")
	expectAbsent(t, filepath.Join(src, "nested", "three"))
	tree := filepath.Join(dst, "dir")
	expectContents(t, filepath.Join(tree, "one"), "v1")
	expectContents(t, filepath.Join(tree, "nested", "two"), "v2")
	expectContents(t, filepath.Join(tree, "nested", "three"), "v3")
	o.Conflict = "replace"
	runJob(t, o, false)
	expectAbsent(t, src)
	expectContents(t, filepath.Join(tree, "one"), "changed")
}

func TestRejectUnsafePlansBeforeMoving(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "tree"), filepath.Join(root, "absent")
	child := filepath.Join(src, "child")
	other := filepath.Join(root, "other", "child")
	parent := filepath.Join(root, "in", "tree")
	writeFixture(t, child, "C")
	writeFixture(t, other, "O")
	writeFixture(t, filepath.Join(parent, "leaf"), "L")
	for name, o := range map[string]Options{
		"self":                 {Sources: []string{src}, Destination: root},
		"self-move-keep":       {Sources: []string{src}, Destination: root, Conflict: "keep"},
		"descendant":           {Sources: []string{src}, Destination: filepath.Join(src, "sub", "out")},
		"duplicate":            {Sources: []string{child, child}, Destination: dst},
		"parent-and-child":     {Sources: []string{src, child}, Destination: dst},
		"same-basename":        {Sources: []string{child, other}, Destination: dst},
		"target-covers-source": {Sources: []string{parent, child}, Destination: root},
		"missing":              {Sources: []string{child, filepath.Join(root, "missing")}, Destination: dst},
		"file-as-directory":    {Sources: []string{child}, Destination: other},
	} {
		t.Run(name, func(t *testing.T) {
			o.Move = true
			runJob(t, o, true)
			expectContents(t, child, "C")
			expectContents(t, other, "O")
			expectContents(t, filepath.Join(parent, "leaf"), "L")
			expectAbsent(t, filepath.Join(src, "sub"))
			expectAbsent(t, dst)
		})
	}
}

func TestRejectHardLinkAlias(t *testing.T) {
	src := filepath.Join(t.TempDir(), "item")
	dst := t.TempDir()
	writeFixture(t, src, "safe")
	if err := os.Link(src, filepath.Join(dst, "item")); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	runJob(t, Options{Sources: []string{src}, Destination: dst, Move: true, Conflict: "replace"}, true)
	expectContents(t, src, "safe")
	expectContents(t, filepath.Join(dst, "item"), "safe")
}

func TestDoNotFollowLinks(t *testing.T) {
	root := t.TempDir()
	src, dst, outside := filepath.Join(root, "source"), t.TempDir(), t.TempDir()
	writeFixture(t, filepath.Join(outside, "file"), "untouched")
	if err := os.Symlink(outside, src); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	o := Options{Sources: []string{src}, Destination: dst, Conflict: "replace"}
	runJob(t, o, true)
	expectAbsent(t, filepath.Join(dst, "source"))
	if err := os.Rename(src, filepath.Join(dst, "source")); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(src, "file"), "new")
	o.Move = true
	runJob(t, o, true)
	expectContents(t, filepath.Join(outside, "file"), "untouched")
	expectContents(t, filepath.Join(src, "file"), "new")
}

// Report when Run reaches the wait on the pause gate, without timing sleeps.
type waitingContext struct {
	context.Context
	waiting chan struct{}
}

func (c waitingContext) Done() <-chan struct{} {
	select {
	case c.waiting <- struct{}{}:
	default:
	}
	return c.Context.Done()
}

func TestPauseAndResumeOrCancel(t *testing.T) {
	for _, cancelPaused := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancel=%t", cancelPaused), func(t *testing.T) {
			root := t.TempDir()
			src, dst := filepath.Join(root, "file"), filepath.Join(root, "out")
			writeFixture(t, src, "data")
			j := newJob(t, Options{Sources: []string{src}, Destination: dst, Move: true})
			j.Pause(true)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			wait := waitingContext{ctx, make(chan struct{}, 1)}
			done := make(chan error, 1)
			go func() { done <- j.Run(wait) }()
			select {
			case <-wait.waiting:
			case <-ctx.Done():
				t.Fatal("job did not pause")
			}
			if s := j.Snapshot(); !s.Paused || s.Done {
				t.Fatalf("not paused: %+v", s)
			}
			expectAbsent(t, dst)
			if cancelPaused {
				cancel()
			} else {
				j.Pause(false)
			}
			select {
			case err := <-done:
				if (cancelPaused && !errors.Is(err, context.Canceled)) || (!cancelPaused && err != nil) {
					t.Fatal(err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("job failed to exit")
			}
			if s := j.Snapshot(); !s.Done || s.Paused || s.Cancelled != cancelPaused || s.Failed != 0 {
				t.Fatalf("invalid state: %+v", s)
			}
			if cancelPaused {
				expectContents(t, src, "data")
				expectAbsent(t, dst)
			} else {
				expectAbsent(t, src)
				expectContents(t, filepath.Join(dst, "file"), "data")
			}
			if err := j.Run(t.Context()); err == nil {
				t.Fatal("started a completed job twice")
			}
		})
	}
}

// Cancel at the first checkpoint where the staged file is visible. A timer
// would race with fast disks and copy-on-write cloning.
type cancelOnStaging struct {
	context.Context
	directory string
	cancel    context.CancelFunc
}

func (c cancelOnStaging) Err() error {
	if c.Context.Err() == nil {
		entries, _ := os.ReadDir(c.directory)
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), ".part") {
				c.cancel()
			}
		}
	}
	return c.Context.Err()
}

func TestCancelReplacementPreservesOriginal(t *testing.T) {
	src, dst := filepath.Join(t.TempDir(), "data"), t.TempDir()
	contents := strings.Repeat("012345678", 1000000)
	writeFixture(t, src, contents)
	writeFixture(t, filepath.Join(dst, "data"), "old")
	j := newJob(t, Options{Sources: []string{src}, Destination: dst, Conflict: "replace", Verify: true})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := j.Run(cancelOnStaging{ctx, dst, cancel}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation: %v, %+v", err, j.Snapshot())
	}
	if s := j.Snapshot(); !s.Cancelled || s.Failed != 0 || s.Files != 0 || s.Bytes != 0 {
		t.Fatalf("invalid state after cancellation: %+v", s)
	}
	expectContents(t, src, contents)
	expectContents(t, filepath.Join(dst, "data"), "old")
	if entries, err := os.ReadDir(dst); err != nil || len(entries) != 1 {
		t.Fatalf("temporary file leak: %v (%v)", entries, err)
	}
}

func TestCrossVolumeMove(t *testing.T) {
	alt := os.Getenv("OSTC_CROSS_VOLUME")
	if alt == "" {
		t.Skip("set OSTC_CROSS_VOLUME to a directory on a different filesystem")
	}
	dst, err := os.MkdirTemp(alt, "ostc-move-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dst)
	src := filepath.Join(t.TempDir(), "tree")
	data := strings.Repeat("abc\x00", 2200001)
	file := filepath.Join(src, "nested", "file")
	target := filepath.Join(dst, "tree", "nested", "file")
	writeFixture(t, file, data)
	o := Options{Sources: []string{src}, Destination: dst, Move: true}
	if s := runJob(t, o, false); s.Renamed != 0 || s.Files != 1 || s.Bytes != int64(len(data)) {
		t.Fatalf("expected cross-volume transfer: %+v", s)
	}
	expectAbsent(t, src)
	expectContents(t, target, data)
	writeFixture(t, file, "replacement")
	if s := runJob(t, o, false); s.Skipped != 1 || s.Files != 0 {
		t.Fatalf("collision not skipped: %+v", s)
	}
	expectContents(t, target, data)
	expectContents(t, file, "replacement")
	o.Conflict = "replace"
	runJob(t, o, false)
	expectContents(t, target, "replacement")
	expectAbsent(t, src)
}
