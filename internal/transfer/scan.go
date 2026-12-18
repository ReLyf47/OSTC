package transfer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

func key(s string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(s)
	}
	return s
}

// filepath.Abs cleans ".." lexically. On Linux that could change which
// file a move removes if the preceding component is a symlink.
func Absolute(path string) (string, error) {
	if runtime.GOOS == "linux" && strings.Contains(path, "..") {
		parts := strings.Split(path, "/")
		for i, component := range parts {
			if component != ".." {
				continue
			}
			prefix := strings.Join(parts[:i+1], "/")
			raw, e := os.Stat(prefix)
			if e != nil {
				return "", e
			}
			clean, e := os.Stat(filepath.Clean(prefix))
			if e != nil || !os.SameFile(raw, clean) {
				return "", fmt.Errorf("ambiguous parent path through a link: %s", path)
			}
		}
	}
	return filepath.Abs(path)
}

// Resolve existing parents before testing for a destination inside a source,
// including a not-yet-created path below a junction.
func resolved(path string) (string, error) {
	if path == "" {
		return "", errors.New("empty path")
	}
	p, err := Absolute(path)
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" {
		if strings.HasPrefix(p, `\\.\`) || strings.HasPrefix(p, `\\?\`) || strings.Contains(p[len(filepath.VolumeName(p)):], ":") {
			return "", fmt.Errorf("device paths and alternate streams are unsupported: %s", p)
		}
		for _, part := range strings.Split(p[len(filepath.VolumeName(p)):], `\`) {
			if part != "" && (!filepath.IsLocal(part) || strings.TrimRight(part, ". ") != part) {
				return "", fmt.Errorf("unsafe path component: %q", part)
			}
		}
	}
	suffix := ""
	for {
		_, err := os.Lstat(p)
		if err == nil {
			real, err := filepath.EvalSymlinks(p)
			if err != nil {
				return "", err
			}
			return filepath.Join(real, suffix), nil
		}
		if !errors.Is(err, os.ErrNotExist) || filepath.Dir(p) == p {
			return "", err
		}
		suffix = filepath.Join(filepath.Base(p), suffix)
		p = filepath.Dir(p)
	}
}

func ancestors(path string, set map[string]bool) bool {
	for {
		if set[key(path)] {
			return true
		}
		parent := filepath.Dir(path)
		if parent == path {
			return false
		}
		path = parent
	}
}

func (j *Job) plan() ([]item, error) {
	dest, err := resolved(j.opts.Destination)
	if err != nil {
		return nil, err
	}
	sources, targets := map[string]bool{}, map[string]bool{}
	replaceNames := map[string]bool{}
	var roots []item
	for _, path := range j.opts.Sources {
		if path == "" {
			return nil, errors.New("empty source path")
		}
		info, err := os.Lstat(filepath.Clean(path))
		if err != nil {
			return nil, err
		}
		if isLink(info) || (!info.IsDir() && !info.Mode().IsRegular()) {
			return nil, fmt.Errorf("unsupported source: %s", path)
		}
		src, err := resolved(path)
		if err != nil {
			return nil, err
		}
		if src == filepath.Dir(src) {
			return nil, fmt.Errorf("cannot transfer a filesystem root: %s", src)
		}
		dst := filepath.Join(dest, filepath.Base(src))
		if j.canReplace() {
			folded := strings.ToUpper(filepath.Base(dst))
			if replaceNames[folded] {
				return nil, fmt.Errorf("ambiguous replacement names: %s", dst)
			}
			replaceNames[folded] = true
		}
		if sources[key(src)] || targets[key(dst)] {
			return nil, fmt.Errorf("duplicate source or destination name: %s", src)
		}
		if key(src) == key(dst) && (j.opts.Move || j.opts.Conflict != "keep") {
			return nil, fmt.Errorf("source and target are identical: %s", src)
		}
		sources[key(src)], targets[key(dst)] = true, true
		roots = append(roots, item{src: src, dst: dst, info: info, reserved: replaceNames})
	}
	if ancestors(dest, sources) {
		return nil, fmt.Errorf("destination is within a source: %s", dest)
	}
	// Bind mounts and alternate Windows drive names can hide the same
	// directory behind paths with no common prefix.
	for p := dest; ; p = filepath.Dir(p) {
		if parent, e := os.Stat(p); e == nil {
			for _, r := range roots {
				if r.info.IsDir() && os.SameFile(parent, r.info) {
					return nil, fmt.Errorf("destination aliases source tree: %s", dest)
				}
			}
		}
		if p == filepath.Dir(p) {
			break
		}
	}
	for _, r := range roots {
		if ancestors(filepath.Dir(r.src), sources) || ancestors(filepath.Dir(r.src), targets) {
			return nil, fmt.Errorf("overlapping source and target trees: %s", r.src)
		}
		if d, err := os.Lstat(r.dst); err == nil && os.SameFile(r.info, d) && (j.opts.Move || j.opts.Conflict != "keep") {
			return nil, fmt.Errorf("target aliases source: %s", r.src)
		}
	}
	if err := os.MkdirAll(dest, 0755); err != nil {
		return nil, err
	}
	j.destination, err = os.Stat(dest)
	if err != nil {
		return nil, err
	}
	return roots, nil
}

type scanner struct {
	job     *Job
	ctx     context.Context
	files   chan<- item
	dirs    []item
	mu      sync.Mutex
	slots   chan struct{}
	readers sync.WaitGroup
}

func numbered(path string, n int, dir bool) string {
	ext := filepath.Ext(path)
	if dir || ext == filepath.Base(path) {
		ext = ""
	}
	return fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(path, ext), n, ext)
}

func (s *scanner) visit(f item) error {
	j := s.job
	if isLink(f.info) || (!f.info.IsDir() && !f.info.Mode().IsRegular()) {
		return fmt.Errorf("unsupported link or special file: %s", f.src)
	}
	if !f.info.IsDir() {
		j.mu.Lock()
		j.stats.Found++
		j.stats.Total += f.info.Size()
		j.mu.Unlock()
		select {
		case s.files <- f:
			return nil
		case <-s.ctx.Done():
			return s.ctx.Err()
		}
	}
	base := f.dst
	if os.SameFile(f.info, j.destination) {
		return fmt.Errorf("refusing to traverse destination: %s", f.src)
	}
	for n := 2; ; n++ {
		if err := j.check(s.ctx); err != nil {
			return err
		}
		d, err := os.Lstat(f.dst)
		switch {
		case err == nil:
			if j.opts.Conflict == "keep" {
				f.dst = numbered(base, n, true)
				continue
			}
			if isLink(d) || !d.IsDir() || os.SameFile(f.info, d) {
				return fmt.Errorf("unsafe or conflicting destination directory: %s", f.dst)
			}
		case errors.Is(err, os.ErrNotExist):
			if j.opts.Move && !f.cross {
				err = renamePath(f.src, f.dst, false)
				if err == nil {
					j.mu.Lock()
					j.stats.Renamed++
					j.mu.Unlock()
					if j.reporter != nil {
						j.report(Entry{Source: f.src, Destination: f.dst, Result: "renamed"})
					}
					return nil
				}
				if errors.Is(err, os.ErrExist) {
					continue
				}
				if !errors.Is(err, errCrossDevice) {
					return fmt.Errorf("move %s: %w", f.src, err)
				}
				f.cross = true
			}
			if err := os.Mkdir(f.dst, f.info.Mode().Perm()|0700); err != nil {
				if errors.Is(err, os.ErrExist) {
					continue
				}
				return err
			}
			if runtime.GOOS == "linux" {
				s.mu.Lock()
				s.dirs = append(s.dirs, f)
				s.mu.Unlock()
			}
		default:
			return err
		}
		break
	}
	if j.opts.Move {
		s.mu.Lock()
		s.dirs = append(s.dirs, item{src: f.src, info: f.info})
		s.mu.Unlock()
	}
	// Bounded concurrent readers interleave files from different directories,
	// avoiding threads contending on one NTFS directory index. Never wait for
	// a free slot here: a deep tree must be able to progress synchronously.
	select {
	case s.slots <- struct{}{}:
		s.readers.Add(1)
		go func() {
			defer s.readers.Done()
			defer func() { <-s.slots }()
			j.record(s.enumerate(f))
		}()
		return nil
	default:
		return s.enumerate(f)
	}
}

func (s *scanner) enumerate(dir item) error {
	in, err := os.Open(dir.src)
	if err != nil {
		return err
	}
	defer in.Close()
	// Never remove entries while relying on the same directory's read cursor.
	batch := 256
	if s.job.opts.Move || s.job.canReplace() {
		batch = -1
	}
	for {
		infos, err := in.Readdir(batch)
		// Moving from a case-sensitive volume to a case-insensitive one
		// must not let one incoming item replace a sibling just transferred.
		var seen map[string]bool
		if s.job.canReplace() {
			seen = make(map[string]bool, len(infos))
			for _, entry := range infos {
				k := strings.ToUpper(entry.Name())
				if seen[k] {
					return fmt.Errorf("ambiguous replacement names under %s: %s", dir.src, entry.Name())
				}
				seen[k] = true
			}
		}
		for _, info := range infos {
			if e := s.job.check(s.ctx); e != nil {
				return e
			}
			name := info.Name()
			if runtime.GOOS == "windows" && (!filepath.IsLocal(name) || strings.TrimRight(name, ". ") != name) {
				s.job.record(fmt.Errorf("unsupported name: %q", name))
				continue
			}
			f := item{src: filepath.Join(dir.src, name), dst: filepath.Join(dir.dst, name), info: info, cross: dir.cross, reserved: seen}
			s.job.record(s.visit(f))
		}
		if err == io.EOF {
			return nil
		}
		if err != nil || batch < 0 {
			return err
		}
	}
}

func (s *scanner) finish() {
	// Only rmdir can clean up sources. Never recursively remove skipped, new
	// or failed entries. Restore directory modes after the children are written.
	stats := s.job.Snapshot()
	for i := len(s.dirs) - 1; i >= 0; i-- {
		d := s.dirs[i]
		if d.dst != "" {
			s.job.record(os.Chmod(d.dst, d.info.Mode().Perm()))
		} else if stats.Failed == 0 && stats.Skipped == 0 && s.ctx.Err() == nil {
			now, err := os.Lstat(d.src)
			if err != nil || !os.SameFile(d.info, now) {
				s.job.record(fmt.Errorf("source directory changed: %s", d.src))
				continue
			}
			if err := removeDir(d.src); err != nil {
				s.job.record(fmt.Errorf("remove empty directory %s: %w", d.src, err))
			}
		}
	}
}
