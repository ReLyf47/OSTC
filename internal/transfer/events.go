package transfer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"
)

type Conflict struct {
	Source, Destination         string
	SourceSize, DestinationSize int64
	SourceTime, DestinationTime time.Time
}

type Decision struct {
	Action string // skip, keep, replace or cancel
	All    bool
}

type Entry struct {
	Source, Destination string
	Result              string // copied, renamed, skipped, failed or cancelled
	Size                int64
}

// SetResolver installs the interactive handler for "ask" before Run. Only one
// prompt is open at a time. The handler should return when the caller cancels.
func (j *Job) SetResolver(fn func(Conflict) Decision) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.start.IsZero() {
		j.resolver = fn
	}
}

// SetReporter registers a serialized callback before Run. A whole directory
// moved by one rename generates one entry. Reports can safely call Snapshot.
func (j *Job) SetReporter(fn func(Entry)) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.start.IsZero() {
		j.reporter = fn
	}
}

func (j *Job) report(e Entry) {
	j.reports.Lock()
	defer j.reports.Unlock()
	j.reporter(e)
}

func (j *Job) canReplace() bool {
	return j.opts.Conflict == "replace" || j.opts.Conflict == "ask"
}

func (j *Job) resolve(ctx context.Context, f item) (string, os.FileInfo, error) {
	j.prompts.Lock()
	defer j.prompts.Unlock()
	if err := j.check(ctx); err != nil {
		return "", nil, err
	}
	dst, err := os.Lstat(f.dst)
	if err != nil {
		return "", nil, err
	}
	// Windows FileInfo may resolve identity lazily. Pin it before waiting for
	// the user so a changed target cannot silently inherit the approval.
	if !dst.Mode().IsRegular() || isLink(dst) || !os.SameFile(dst, dst) ||
		!os.SameFile(f.info, f.info) || os.SameFile(f.info, dst) {
		return "", nil, errors.New("unsafe destination or source alias")
	}
	if j.applyAll != "" {
		return j.applyAll, dst, nil
	}
	answer := j.resolver(Conflict{
		Source: f.src, Destination: f.dst,
		SourceSize: f.info.Size(), DestinationSize: dst.Size(),
		SourceTime: f.info.ModTime(), DestinationTime: dst.ModTime(),
	})
	switch answer.Action {
	case "cancel":
		j.cancel()
		return "", nil, context.Canceled
	case "skip", "keep", "replace":
		if answer.All {
			j.applyAll = answer.Action
		}
	default:
		return "", nil, fmt.Errorf("invalid conflict decision %q", answer.Action)
	}
	return answer.Action, dst, j.check(ctx)
}
