// Package transfer implements a single, cancellable copy or move operation.
package transfer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

var errCrossDevice = errors.New("different filesystems")

type Options struct {
	Sources     []string `json:"sources"`
	Destination string   `json:"destination"`
	Move        bool     `json:"move"`
	Verify      bool     `json:"verify"`
	Conflict    string   `json:"conflict"` // skip, keep, replace, fail, ask
	Workers     int      `json:"workers"`
}

type Stats struct {
	Scanning     bool     `json:"scanning"`
	Paused       bool     `json:"paused"`
	Done         bool     `json:"done"`
	Cancelled    bool     `json:"cancelled"`
	Workers      int      `json:"workers"`
	Found        int64    `json:"found"`
	Files        int64    `json:"files"`
	Renamed      int64    `json:"renamed"` // whole trees or files moved without data transfer
	Skipped      int64    `json:"skipped"`
	Failed       int64    `json:"failed"`
	Total        int64    `json:"total"`
	Bytes        int64    `json:"bytes"`
	Processed    int64    `json:"processed"`
	Elapsed      float64  `json:"elapsed"`
	Current      string   `json:"current"`
	CurrentBytes int64    `json:"currentBytes"`
	CurrentSize  int64    `json:"currentSize"`
	Errors       []string `json:"errors,omitempty"`
}

// A worker updates its byte counter without locking the other workers out.
// Starting or ending a file and sampling the set of files use Job.mu.
type fileProgress struct {
	path  string
	size  int64
	bytes atomic.Int64
}

type Job struct {
	destination    os.FileInfo
	opts           Options
	mu             sync.Mutex
	stats          Stats
	start, pauseAt time.Time
	pausedFor      time.Duration
	pause          atomic.Pointer[chan struct{}]
	active         []fileProgress
	big            chan struct{}
	prompts        sync.Mutex
	resolver       func(Conflict) Decision
	applyAll       string
	cancel         context.CancelFunc
	reports        sync.Mutex
	reporter       func(Entry)
}

func New(o Options) (*Job, error) {
	if len(o.Sources) == 0 || o.Destination == "" {
		return nil, errors.New("specify at least one source and a destination directory")
	}
	if o.Workers < 0 || o.Workers > 128 {
		return nil, errors.New("workers must be 0 (auto) or 1–128")
	}
	if o.Workers == 0 {
		o.Workers = min(16, max(4, runtime.NumCPU()))
	}
	if o.Conflict == "" {
		o.Conflict = "skip"
	}
	switch o.Conflict {
	case "skip", "keep", "replace", "fail", "ask":
	default:
		return nil, fmt.Errorf("unknown conflict policy %q", o.Conflict)
	}
	o.Sources = append([]string(nil), o.Sources...)
	return &Job{
		opts:   o,
		stats:  Stats{Workers: o.Workers, Scanning: true},
		big:    make(chan struct{}, 2),
		active: make([]fileProgress, o.Workers),
	}, nil
}

func (j *Job) elapsed() float64 {
	if j.start.IsZero() {
		return 0
	}
	if !j.pauseAt.IsZero() {
		return (j.pauseAt.Sub(j.start) - j.pausedFor).Seconds()
	}
	return (time.Since(j.start) - j.pausedFor).Seconds()
}

func (j *Job) Snapshot() Stats {
	j.mu.Lock()
	defer j.mu.Unlock()
	s := j.stats
	if !s.Done {
		s.Elapsed = j.elapsed()
	}
	// Prefer a large transfer over short-lived neighbors, keeping the
	// displayed path, size and byte count from the same worker.
	for i := range j.active {
		f := &j.active[i]
		if f.path == "" {
			continue
		}
		n := f.bytes.Load()
		s.Bytes += n
		s.Processed += n
		if s.Current == "" || f.size > s.CurrentSize {
			s.Current, s.CurrentSize, s.CurrentBytes = f.path, f.size, n
		}
	}
	s.Errors = append([]string(nil), s.Errors...)
	return s
}

func (j *Job) Pause(pause bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.stats.Done || pause == j.stats.Paused {
		return
	}
	if pause {
		c := make(chan struct{})
		j.pause.Store(&c)
		j.pauseAt = time.Now()
	} else {
		j.pausedFor += time.Since(j.pauseAt)
		j.pauseAt = time.Time{}
		close(*j.pause.Swap(nil))
	}
	j.stats.Paused = pause
}

func (j *Job) check(ctx context.Context) error {
	if p := j.pause.Load(); p != nil {
		select {
		case <-*p:
		case <-ctx.Done():
		}
	}
	return ctx.Err()
}

func (j *Job) record(err error) {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.stats.Failed++
	if len(j.stats.Errors) < 32 {
		j.stats.Errors = append(j.stats.Errors, err.Error())
	}
}

type item struct {
	src, dst string
	info     os.FileInfo
	cross    bool
	reserved map[string]bool // incoming sibling names protected from "keep" followed by "replace"
}

// Run is single-use. Errors are accumulated so unrelated files can finish.
func (j *Job) Run(ctx context.Context) (result error) {
	j.mu.Lock()
	if !j.start.IsZero() {
		j.mu.Unlock()
		return errors.New("job already started")
	}
	j.start = time.Now()
	j.pausedFor = 0
	if j.stats.Paused {
		j.pauseAt = j.start
	}
	j.mu.Unlock()
	if j.opts.Conflict == "ask" {
		ctx, j.cancel = context.WithCancel(ctx)
		defer j.cancel()
	}
	defer func() {
		j.mu.Lock()
		defer j.mu.Unlock()
		j.stats.Elapsed = j.elapsed()
		j.stats.Done = true
		j.stats.Scanning = false
		j.stats.Paused = false
		if ctx.Err() != nil {
			j.stats.Cancelled = true
			result = ctx.Err()
		} else if j.stats.Failed > 0 {
			result = fmt.Errorf("%d transfer error(s)", j.stats.Failed)
		}
	}()
	if err := j.check(ctx); err != nil {
		return err
	}
	if j.opts.Conflict == "ask" && j.resolver == nil {
		err := errors.New("ask requires a conflict resolver")
		j.record(err)
		return err
	}
	roots, err := j.plan()
	if err != nil {
		j.record(err)
		return err
	}
	files := make(chan item, j.opts.Workers*4)
	var workers sync.WaitGroup
	for i := range j.active {
		workers.Add(1)
		go func() {
			defer workers.Done()
			var buf []byte
			for f := range files {
				if j.check(ctx) != nil {
					return
				}
				j.handle(ctx, f, &buf, &j.active[i])
			}
		}()
	}
	scan := scanner{job: j, ctx: ctx, files: files, slots: make(chan struct{}, min(16, j.opts.Workers)-1)}
	for _, r := range roots {
		if j.check(ctx) != nil {
			break
		}
		j.record(scan.visit(r))
	}
	scan.readers.Wait()
	close(files)
	j.mu.Lock()
	j.stats.Scanning = false
	j.mu.Unlock()
	workers.Wait()
	scan.finish()
	return nil
}
