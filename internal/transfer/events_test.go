package transfer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// Conflict reports use canonical paths. On Windows TEMP can contain an
// 8.3 directory alias even when the actual profile name is longer.
func canonicalTempDir(t *testing.T) string {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAskAndReport(t *testing.T) {
	for _, move := range []bool{false, true} {
		t.Run(fmt.Sprintf("move=%t", move), func(t *testing.T) {
			src := filepath.Join(canonicalTempDir(t), "incoming")
			dst := canonicalTempDir(t)
			target := filepath.Join(dst, "incoming")
			for _, name := range []string{"replace", "keep", "skip", "bad", "fresh"} {
				writeFixture(t, filepath.Join(src, name), "incoming")
				if name != "fresh" {
					writeFixture(t, filepath.Join(target, name), "old")
				}
			}
			writeFixture(t, filepath.Join(target, "keep (2)"), "occupied")
			j := newJob(t, Options{Sources: []string{src}, Destination: dst, Move: move, Conflict: "ask", Workers: 6})
			calls := 0
			var active atomic.Int32
			j.SetResolver(func(c Conflict) Decision {
				if active.Add(1) != 1 {
					t.Error("concurrent prompts")
				}
				defer active.Add(-1)
				calls++
				name := filepath.Base(c.Source)
				if c.SourceSize != 8 || c.DestinationSize != 3 || c.SourceTime.IsZero() || c.DestinationTime.IsZero() ||
					c.Source != filepath.Join(src, name) || c.Destination != filepath.Join(target, name) {
					t.Errorf("bad conflict: %+v", c)
				}
				if j.Snapshot().Done {
					t.Error("conflict after completion")
				}
				return Decision{Action: name}
			})
			entries := make(map[string]Entry)
			j.SetReporter(func(e Entry) {
				if j.Snapshot().Done || e.Size != 8 {
					t.Errorf("bad entry: %+v", e)
				}
				entries[filepath.Base(e.Source)] = e
			})
			if err := j.Run(t.Context()); err == nil {
				t.Fatal("invalid decision should fail")
			}
			s := j.Snapshot()
			if calls != 4 || s.Failed != 1 || s.Skipped != 1 || s.Cancelled || s.Files+s.Renamed != 3 || len(entries) != 5 {
				t.Fatalf("calls=%d, stats=%+v, entries=%+v", calls, s, entries)
			}
			result := "copied"
			if move {
				result = "renamed"
			}
			for _, name := range []string{"replace", "keep", "fresh"} {
				if entries[name].Result != result {
					t.Errorf("bad result: %+v", entries[name])
				}
				if move {
					expectAbsent(t, filepath.Join(src, name))
				}
			}
			if entries["skip"].Result != "skipped" || entries["bad"].Result != "failed" ||
				entries["keep"].Destination != filepath.Join(target, "keep (3)") {
				t.Fatalf("wrong report: %+v", entries)
			}
			for _, name := range []string{"skip", "bad"} {
				expectContents(t, filepath.Join(src, name), "incoming")
				expectContents(t, filepath.Join(target, name), "old")
			}
			expectContents(t, filepath.Join(target, "keep"), "old")
			expectContents(t, filepath.Join(target, "keep (2)"), "occupied")
			expectContents(t, filepath.Join(target, "keep (3)"), "incoming")
			expectContents(t, filepath.Join(target, "replace"), "incoming")
		})
	}
}

func TestAskApplyAllAndCancel(t *testing.T) {
	for _, action := range []string{"keep", "skip", "replace", "cancel"} {
		t.Run(action, func(t *testing.T) {
			src := filepath.Join(t.TempDir(), "tree")
			dst := t.TempDir()
			const count = 28
			for i := range count {
				writeFixture(t, filepath.Join(src, fmt.Sprint(i)), "new")
				writeFixture(t, filepath.Join(dst, "tree", fmt.Sprint(i)), "old")
			}
			j := newJob(t, Options{Sources: []string{src}, Destination: dst, Workers: 5, Conflict: "ask", Verify: true})
			var calls, cancelled atomic.Int32
			j.SetResolver(func(c Conflict) Decision {
				calls.Add(1)
				if action == "cancel" {
					j.Pause(true) // cancellation must wake queued and paused workers
				}
				return Decision{Action: action, All: true}
			})
			j.SetReporter(func(e Entry) {
				if e.Result == "cancelled" {
					cancelled.Add(1)
				}
			})
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			err := j.Run(ctx)
			s := j.Snapshot()
			if calls.Load() != 1 || s.Failed != 0 || !s.Done || s.Paused || s.Cancelled != (action == "cancel") {
				t.Fatalf("%d prompts, stats=%+v", calls.Load(), s)
			}
			if action == "cancel" {
				if !errors.Is(err, context.Canceled) || cancelled.Load() == 0 || s.Files != 0 || s.Bytes != 0 {
					t.Fatalf("invalid cancellation: %v, %+v", err, s)
				}
			} else if err != nil || s.Files+s.Skipped != count {
				t.Fatalf("%v, %+v", err, s)
			}
			for i := range count {
				path := filepath.Join(dst, "tree", fmt.Sprint(i))
				if action == "replace" {
					expectContents(t, path, "new")
				} else {
					expectContents(t, path, "old")
				}
				if action == "keep" {
					expectContents(t, path+" (2)", "new")
				}
			}
		})
	}
}

func TestAskProtectsPendingMove(t *testing.T) {
	src, dst := canonicalTempDir(t), canonicalTempDir(t)
	first := filepath.Join(src, "a")
	second := filepath.Join(src, "a (2)")
	writeFixture(t, first, "1")
	writeFixture(t, second, "2")
	writeFixture(t, filepath.Join(dst, "a"), "old")
	j := newJob(t, Options{Sources: []string{first, second}, Destination: dst, Workers: 1, Move: true, Conflict: "ask"})
	j.SetResolver(func(c Conflict) Decision {
		if c.Source == first {
			return Decision{Action: "keep"}
		}
		return Decision{Action: "replace"}
	})
	if err := j.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	expectContents(t, filepath.Join(dst, "a"), "old")
	expectContents(t, filepath.Join(dst, "a (2)"), "2")
	expectContents(t, filepath.Join(dst, "a (3)"), "1")
}

func TestAskRejectsChangedDestination(t *testing.T) {
	src := filepath.Join(t.TempDir(), "file")
	dst := t.TempDir()
	target := filepath.Join(dst, "file")
	writeFixture(t, src, "new")
	writeFixture(t, target, "old")
	o := Options{Sources: []string{src}, Destination: dst, Move: true, Conflict: "ask"}
	runJob(t, o, true) // missing resolver
	j := newJob(t, o)
	j.SetResolver(func(c Conflict) Decision {
		if err := os.WriteFile(c.Destination, []byte("changed while waiting"), 0644); err != nil {
			t.Error(err)
		}
		return Decision{Action: "replace"}
	})
	if err := j.Run(t.Context()); err == nil || j.Snapshot().Failed != 1 {
		t.Fatalf("replaced changed destination: %v", err)
	}
	expectContents(t, src, "new")
	expectContents(t, target, "changed while waiting")
}

func TestExternalCancelWhilePrompting(t *testing.T) {
	src := filepath.Join(t.TempDir(), "file")
	dst := t.TempDir()
	target := filepath.Join(dst, "file")
	writeFixture(t, src, "new")
	writeFixture(t, target, "old")
	j := newJob(t, Options{Sources: []string{src}, Destination: dst, Move: true, Conflict: "ask"})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	prompting := make(chan struct{}, 1)
	j.SetResolver(func(c Conflict) Decision {
		prompting <- struct{}{}
		<-ctx.Done()
		// Even a belated approval must not revive a cancelled move.
		return Decision{Action: "replace"}
	})
	done := make(chan error, 1)
	go func() { done <- j.Run(ctx) }()
	select {
	case <-prompting:
	case <-ctx.Done():
		t.Fatal("no conflict raised")
	}
	j.Pause(true)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || !j.Snapshot().Cancelled {
			t.Fatalf("failed to cancel: %v, %+v", err, j.Snapshot())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("stuck after cancellation")
	}
	expectContents(t, src, "new")
	expectContents(t, target, "old")
}

func TestCurrentProgress(t *testing.T) {
	j := newJob(t, Options{Sources: []string{"a", "b"}, Destination: "dest", Workers: 2})
	for i, path := range []string{"a", "b"} {
		p := &j.active[i]
		p.path, p.size = path, int64(i+1)*large
		w := worker{job: j, ctx: t.Context(), active: p}
		if err := w.progress(int64(10 + i)); err != nil {
			t.Fatal(err)
		}
	}
	if s := j.Snapshot(); s.Current != "b" || s.CurrentSize != 2*large || s.CurrentBytes != 11 || s.Bytes != 21 || s.Processed != 21 {
		t.Fatalf("mixed progress: %+v", s)
	}
	j.active[1].path = ""
	if s := j.Snapshot(); s.Current != "a" || s.CurrentSize != large || s.CurrentBytes != 10 || s.Bytes != 10 {
		t.Fatalf("stale progress: %+v", s)
	}
}
