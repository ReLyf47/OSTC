package transfer

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

func isLink(info os.FileInfo) bool { return info.Mode()&os.ModeSymlink != 0 }

func removeDir(path string) error {
	if err := unix.Rmdir(path); err != nil {
		return &os.PathError{Op: "rmdir", Path: path, Err: err}
	}
	return nil
}

func renamePath(src, dst string, replace bool) error {
	var err error
	if replace {
		err = unix.Rename(src, dst)
	} else {
		// Never fall back to a stat followed by rename: a concurrent writer
		// could create the target in between and lose its file.
		err = unix.Renameat2(unix.AT_FDCWD, src, unix.AT_FDCWD, dst, unix.RENAME_NOREPLACE)
	}
	switch err {
	case nil:
		return nil
	case unix.EEXIST, unix.ENOTEMPTY:
		return os.ErrExist
	case unix.EXDEV:
		return errCrossDevice
	default:
		return &os.LinkError{Op: "rename", Old: src, New: dst, Err: err}
	}
}

// Match Go's minimum kernel version for reliable copy_file_range semantics.
var supportsRangeCopy = sync.OnceValue(func() bool {
	var u unix.Utsname
	var major, minor int
	if unix.Uname(&u) != nil {
		return false
	}
	fmt.Sscanf(unix.ByteSliceToString(u.Release[:]), "%d.%d", &major, &minor)
	return major > 5 || major == 5 && minor >= 3
})

func copyData(src, dst string, info os.FileInfo, progress func(int64) error, buf *[]byte) (err error) {
	// O_NONBLOCK prevents hanging if a FIFO replaces a regular file mid-scan.
	in, err := os.OpenFile(src, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	checkSource := func() error {
		now, err := in.Stat()
		if err != nil {
			return err
		}
		if !now.Mode().IsRegular() || !os.SameFile(now, info) ||
			now.Size() != info.Size() || !now.ModTime().Equal(info.ModTime()) {
			return errors.New("source changed during transfer")
		}
		return nil
	}
	if err := checkSource(); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() {
		// Never clean up an unrelated file that took the original name.
		var opened, named unix.Stat_t
		if statErr := unix.Fstat(int(out.Fd()), &opened); statErr != nil {
			err = errors.Join(err, statErr)
			out.Close()
			return
		}
		if closeErr := out.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
		if unix.Lstat(dst, &named) != nil || named.Dev != opened.Dev || named.Ino != opened.Ino {
			err = errors.Join(err, errors.New("destination changed during transfer"))
			return
		}
		if err == nil && named.Size != info.Size() {
			err = errors.New("destination size mismatch")
		}
		if err != nil {
			if cleanupErr := unix.Unlink(dst); cleanupErr != nil {
				err = errors.Join(err, cleanupErr)
			}
		}
	}()

	if err := copyLinux(in, out, info, progress, buf); err != nil {
		return err
	}
	if err := checkSource(); err != nil {
		return err
	}
	if err := out.Chmod(info.Mode().Perm()); err != nil {
		return err
	}
	mt, err := unix.TimeToTimespec(info.ModTime())
	if err != nil {
		return err
	}
	ts := []unix.Timespec{{Nsec: unix.UTIME_OMIT}, mt}
	fd := int(out.Fd())
	err = unix.UtimesNanoAt(fd, "", ts, unix.AT_EMPTY_PATH)
	if err == unix.EINVAL || err == unix.ENOENT { // Before Linux 5.8
		err = unix.UtimesNano("/proc/self/fd/"+strconv.Itoa(fd), ts)
	}
	return err
}

func copyLinux(in, out *os.File, info os.FileInfo, progress func(int64) error, buf *[]byte) error {
	size := info.Size()
	if size == 0 {
		// Some virtual files advertise zero bytes despite returning data.
		var b [1]byte
		if n, err := in.Read(b[:]); n != 0 || err != io.EOF {
			if err != nil {
				return err
			}
			return errors.New("source size mismatch")
		}
		return progress(0)
	}
	// A single copy-on-write extent clone can finish an entire large file.
	// Skip the extra syscall for small files.
	if size >= 64<<10 {
		if unix.IoctlFileClone(int(out.Fd()), int(in.Fd())) == nil {
			return progress(size)
		}
		// st_blocks counts 512-byte units, independent of filesystem block size.
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Blocks < size/512 {
			return copySparse(in, out, size, progress, buf)
		}
	}
	return copyExtent(in, out, size, progress, buf)
}

// copy_file_range may turn holes into allocated blocks. Seek past the holes
// in sparse disk images, copying only the extents containing actual data.
func copySparse(in, out *os.File, size int64, progress func(int64) error, buf *[]byte) error {
	fd := int(in.Fd())
	for pos := int64(0); pos < size; {
		start, err := unix.Seek(fd, pos, unix.SEEK_DATA)
		switch err {
		case unix.ENXIO: // Only a trailing hole remains.
			if err := out.Truncate(size); err != nil {
				return err
			}
			return progress(size - pos)
		case unix.EINVAL, unix.EOPNOTSUPP: // Filesystem lacks SEEK_DATA.
			return copyExtent(in, out, size-pos, progress, buf)
		case nil:
		default:
			return err
		}
		if start < pos || start >= size {
			return errors.New("invalid data extent or source changed")
		}
		if start > pos {
			if _, err := out.Seek(start, io.SeekStart); err != nil {
				return err
			}
			if err := progress(start - pos); err != nil {
				return err
			}
		}
		end, err := unix.Seek(fd, start, unix.SEEK_HOLE)
		if err == unix.EINVAL || err == unix.EOPNOTSUPP {
			return copyExtent(in, out, size-start, progress, buf)
		}
		if err != nil {
			return err
		}
		if end <= start || end > size {
			return errors.New("invalid hole offset or source changed")
		}
		if _, err := in.Seek(start, io.SeekStart); err != nil {
			return err
		}
		if err := copyExtent(in, out, end-start, progress, buf); err != nil {
			return err
		}
		pos = end
	}
	return nil
}

func copyExtent(in, out *os.File, size int64, progress func(int64) error, buf *[]byte) error {
	if supportsRangeCopy() {
		rfd, wfd := int(in.Fd()), int(out.Fd())
		for size > 0 {
			// Bound latency for pause/cancel on non-cloning filesystems.
			n, err := unix.CopyFileRange(rfd, nil, wfd, nil, int(min(size, 8<<20)), 0)
			if err == unix.EINTR {
				continue
			}
			if err != nil {
				switch err {
				case unix.EXDEV, unix.ENOSYS, unix.EINVAL, unix.EOPNOTSUPP, unix.EPERM:
					// Continue with a userspace buffer at the current offsets.
				default:
					return err
				}
				break
			}
			if n == 0 {
				break
			}
			size -= int64(n)
			if err := progress(int64(n)); err != nil {
				return err
			}
		}
	}
	return copyBuffered(in, out, size, progress, buf)
}

func copyBuffered(in, out *os.File, size int64, progress func(int64) error, buf *[]byte) error {
	if size > 0 && len(*buf) == 0 {
		*buf = make([]byte, 1<<20)
	}
	for size > 0 {
		block := (*buf)[:min(size, int64(len(*buf)))]
		if _, err := io.ReadFull(in, block); err != nil {
			return err
		}
		if _, err := out.Write(block); err != nil {
			return err
		}
		size -= int64(len(block))
		if err := progress(int64(len(block))); err != nil {
			return err
		}
	}
	return nil
}
