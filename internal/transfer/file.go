package transfer

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const large = 64 << 20

var errSkip = errors.New("destination exists, skipped")

type worker struct {
	job      *Job
	ctx      context.Context
	buf      *[]byte
	active   *fileProgress
	dst      string
	approved os.FileInfo
	renamed  bool
}

func (j *Job) handle(ctx context.Context, f item, buf *[]byte, active *fileProgress) {
	if f.info.Size() >= large {
		select {
		case j.big <- struct{}{}:
			defer func() { <-j.big }()
		case <-ctx.Done():
			if j.reporter != nil {
				j.report(Entry{Source: f.src, Destination: f.dst, Result: "cancelled", Size: f.info.Size()})
			}
			return
		}
	}
	j.mu.Lock()
	active.path, active.size = f.src, f.info.Size()
	active.bytes.Store(0)
	j.mu.Unlock()
	w := worker{job: j, ctx: ctx, buf: buf, active: active, dst: f.dst}
	err := w.transfer(f)
	result := "failed"
	j.mu.Lock()
	active.path = ""
	switch {
	case err == nil:
		if w.renamed {
			result = "renamed"
			j.stats.Renamed++
		} else {
			result = "copied"
			j.stats.Files++
			j.stats.Bytes += f.info.Size()
		}
	case errors.Is(err, errSkip):
		result = "skipped"
		j.stats.Skipped++
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		result = "cancelled"
	}
	if result != "cancelled" {
		j.stats.Processed += f.info.Size()
	}
	j.mu.Unlock()
	if result == "failed" {
		j.record(fmt.Errorf("%s → %s: %w", f.src, w.dst, err))
	}
	if j.reporter != nil {
		j.report(Entry{Source: f.src, Destination: w.dst, Result: result, Size: f.info.Size()})
	}
}

func (w *worker) progress(n int64) error {
	w.active.bytes.Add(n)
	return w.job.check(w.ctx)
}

func (w *worker) transfer(f item) error {
	j := w.job
	policy := j.opts.Conflict
	next := 2
	for {
		if err := j.check(w.ctx); err != nil {
			return err
		}
		var err error
		replace := false
		if w.approved != nil {
			if err := unchanged(f); err != nil {
				return err
			}
			if err := unchanged(item{src: w.dst, info: w.approved}); err != nil {
				return err
			}
			replace = true
		} else if j.opts.Move || policy == "replace" || j.opts.Verify || f.info.Size() >= large {
			// Check collisions before doing expensive work. The final rename still
			// enforces no-replace atomically for every policy except explicit replace.
			if old, e := os.Lstat(w.dst); e == nil {
				if policy != "replace" {
					err = os.ErrExist
				} else if !old.Mode().IsRegular() || isLink(old) || os.SameFile(f.info, old) {
					return errors.New("refusing to replace a link, directory, special file or source alias")
				} else {
					replace = true
				}
			} else if !errors.Is(e, os.ErrNotExist) {
				return e
			}
		}
		if err == nil && j.opts.Move && !f.cross {
			err = renamePath(f.src, w.dst, replace)
			if err == nil {
				w.renamed = true
				return nil
			}
			if errors.Is(err, errCrossDevice) {
				f.cross = true
				err = nil
			}
		}
		if err == nil {
			if !j.opts.Move && !j.opts.Verify && policy != "replace" && f.info.Size() < large {
				// Fast path: no destination stat, staging rename or extra opens for small files.
				err = copyData(f.src, w.dst, f.info, w.progress, w.buf)
			} else {
				err = w.staged(f, w.dst, replace)
			}
		}
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		w.active.bytes.Store(0)
		if policy == "ask" {
			action, old, err := j.resolve(w.ctx, f)
			if err != nil {
				return err
			}
			policy = action
			if action == "replace" {
				w.approved = old
				continue
			}
		}
		switch policy {
		case "keep":
			// A later "replace" must never destroy an earlier "keep both"
			// result that happened to match another incoming filename.
			for {
				w.dst = numbered(f.dst, next, false)
				next++
				if len(f.reserved) == 0 || !f.reserved[strings.ToUpper(filepath.Base(w.dst))] {
					break
				}
			}
		case "skip":
			return errSkip
		default:
			return err
		}
	}
}

func unchanged(f item) error {
	now, err := os.Lstat(f.src)
	if err != nil {
		return err
	}
	if !os.SameFile(f.info, now) || isLink(now) || now.Size() != f.info.Size() || !now.ModTime().Equal(f.info.ModTime()) {
		return fmt.Errorf("file changed during transfer: %s", f.src)
	}
	return nil
}

func (w *worker) staged(f item, dst string, replace bool) (err error) {
	j := w.job
	// On Windows a path-based FileInfo loads its identity lazily. Resolve
	// it before copying so later checks cannot adopt a replaced source.
	if !os.SameFile(f.info, f.info) {
		return errors.New("cannot establish source file identity")
	}
	temp := filepath.Join(filepath.Dir(dst), ".ostc-"+rand.Text()+".part")
	if err = copyData(f.src, temp, f.info, w.progress, w.buf); err != nil {
		return err
	}
	// On Windows the fast path omits callbacks for smaller files. Their
	// copied bytes are complete while verification is still in progress.
	w.active.bytes.Store(f.info.Size())
	st, err := os.Lstat(temp)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || isLink(st) || !os.SameFile(st, st) {
		return fmt.Errorf("cannot establish staged file identity: %s", temp)
	}
	stage := item{src: temp, info: st}
	published := false
	defer func() {
		if !published && unchanged(stage) == nil {
			if e := os.Remove(temp); e != nil {
				err = errors.Join(err, e)
			}
		}
	}()
	if st.Size() != f.info.Size() {
		return errors.New("staged file length mismatch")
	}
	if err = unchanged(f); err != nil {
		return err
	}
	if j.opts.Move || j.opts.Verify {
		if err = w.verify(f.src, temp, f.info.Size()); err != nil {
			return fmt.Errorf("verification failed: %w", err)
		}
		if err = unchanged(f); err != nil {
			return err
		}
	}
	if err = j.check(w.ctx); err != nil {
		return err
	}
	if err = unchanged(stage); err != nil {
		return err
	}
	if w.approved != nil {
		if err = unchanged(item{src: dst, info: w.approved}); err != nil {
			return err
		}
	}
	if err = renamePath(temp, dst, replace); err != nil {
		return err
	}
	published = true
	if j.opts.Move {
		stage.src = dst
		if err = unchanged(stage); err != nil {
			return err
		}
		if err = unchanged(f); err != nil {
			return err
		}
		return os.Remove(f.src)
	}
	return nil
}

// Compare the two streams directly; no hash collisions and no per-file buffers.
func (w *worker) verify(src, dst string, size int64) error {
	a, err := os.Open(src)
	if err != nil {
		return err
	}
	defer a.Close()
	b, err := os.Open(dst)
	if err != nil {
		return err
	}
	defer b.Close()
	st, err := b.Stat()
	if err != nil {
		return err
	}
	if st.Size() != size {
		return errors.New("length mismatch")
	}
	if len(*w.buf) < 1<<20 {
		*w.buf = make([]byte, 1<<20)
	}
	block := int64(len(*w.buf) / 2)
	for offset := int64(0); offset < size; offset += block {
		if err := w.job.check(w.ctx); err != nil {
			return err
		}
		n := min(block, size-offset)
		x, y := (*w.buf)[:n], (*w.buf)[block:block+n]
		if _, err = io.ReadFull(a, x); err != nil {
			return err
		}
		if _, err = io.ReadFull(b, y); err != nil {
			return err
		}
		if !bytes.Equal(x, y) {
			return fmt.Errorf("content mismatch in block at offset %d", offset)
		}
	}
	return nil
}
