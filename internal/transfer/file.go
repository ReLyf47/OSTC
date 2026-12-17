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
)

const large = 64 << 20

var errSkip = errors.New("destination exists, skipped")

type worker struct {
	job      *Job
	ctx      context.Context
	buf      *[]byte
	reported int64
	renamed  bool
}

func (j *Job) handle(ctx context.Context, f item, buf *[]byte) {
	if f.info.Size() >= large {
		select {
		case j.big <- struct{}{}:
			defer func() { <-j.big }()
		case <-ctx.Done():
			return
		}
	}
	j.mu.Lock()
	j.stats.Current = f.src
	j.mu.Unlock()
	w := worker{job: j, ctx: ctx, buf: buf}
	err := w.transfer(f)
	j.mu.Lock()
	j.inFlight.Add(-w.reported)
	switch {
	case err == nil:
		if w.renamed {
			j.stats.Renamed++
		} else {
			j.stats.Files++
			j.stats.Bytes += f.info.Size()
		}
	case errors.Is(err, errSkip):
		j.stats.Skipped++
	}
	j.stats.Processed += f.info.Size()
	j.mu.Unlock()
	if err != nil && !errors.Is(err, errSkip) {
		j.record(fmt.Errorf("%s → %s: %w", f.src, f.dst, err))
	}
}

func (w *worker) progress(n int64) error {
	w.reported += n
	w.job.inFlight.Add(n)
	return w.job.check(w.ctx)
}

func (w *worker) transfer(f item) error {
	j := w.job
	policy := j.opts.Conflict
	dst := f.dst
	for n := 2; ; n++ {
		if err := j.check(w.ctx); err != nil {
			return err
		}
		var err error
		replace := false
		if j.opts.Move || policy == "replace" || j.opts.Verify || f.info.Size() >= large {
			// Check collisions before doing expensive work. The final rename still
			// enforces no-replace atomically for every policy except explicit replace.
			if old, e := os.Lstat(dst); e == nil {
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
			err = renamePath(f.src, dst, replace)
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
				err = copyData(f.src, dst, f.info, w.progress, w.buf)
			} else {
				err = w.staged(f, dst, replace)
			}
		}
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		switch policy {
		case "keep":
			w.job.inFlight.Add(-w.reported)
			w.reported = 0
			dst = numbered(f.dst, n, false)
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
