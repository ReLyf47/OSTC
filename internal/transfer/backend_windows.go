package transfer

import (
	"errors"
	"os"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var copyEx = windows.NewLazySystemDLL("kernel32.dll").NewProc("CopyFileExW")

func wide(s string) (*uint16, error) {
	if len(s) >= 240 && !strings.HasPrefix(s, `\\?\`) {
		if strings.HasPrefix(s, `\\`) {
			s = `\\?\UNC\` + s[2:]
		} else {
			s = `\\?\` + s
		}
	}
	return windows.UTF16PtrFromString(s)
}

func isLink(info os.FileInfo) bool {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return info.Mode()&os.ModeSymlink != 0 || ok && data.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

func removeDir(path string) error {
	p, e := wide(path)
	if e != nil {
		return e
	}
	return windows.RemoveDirectory(p)
}

func renamePath(src, dst string, replace bool) error {
	a, e := wide(src)
	if e != nil {
		return e
	}
	b, e := wide(dst)
	if e != nil {
		return e
	}
	var flags uint32
	if replace {
		flags = windows.MOVEFILE_REPLACE_EXISTING
	}
	// Never pass MOVEFILE_COPY_ALLOWED. We verify cross-volume moves ourselves.
	e = windows.MoveFileEx(a, b, flags)
	if e == windows.ERROR_NOT_SAME_DEVICE {
		return errCrossDevice
	}
	if e == windows.ERROR_FILE_EXISTS || e == windows.ERROR_ALREADY_EXISTS {
		return os.ErrExist
	}
	return e
}

type copyState struct {
	progress       func(int64) error
	reported, size int64
	err            error
}

func (s *copyState) update(total int64) uintptr {
	total = min(total, s.size) // alternate streams may be included in the callback
	s.err = s.progress(total - s.reported)
	s.reported = total
	if s.err != nil {
		return 1
	} // PROGRESS_CANCEL also deletes the partial output
	return 0
}

// LARGE_INTEGER occupies two words in the Win32 callback ABI.
var callback = syncCallback()

func syncCallback() uintptr {
	if runtime.GOARCH == "386" {
		return windows.NewCallback(func(_, _, lo, hi, _, _, _, _, _, _, _, _ uintptr, s *copyState) uintptr {
			return s.update(int64(hi)<<32 | int64(lo))
		})
	}
	return windows.NewCallback(func(_, done, _, _, _, _, _, _ uintptr, s *copyState) uintptr {
		return s.update(int64(done))
	})
}

func copyData(src, dst string, info os.FileInfo, progress func(int64) error, buf *[]byte) error {
	a, e := wide(src)
	if e != nil {
		return e
	}
	b, e := wide(dst)
	if e != nil {
		return e
	}
	if info.Size() <= smallBufferSize {
		if ok, err := trySmallFile(a, b, info.Size(), buf); ok {
			return err
		}
	}
	const failIfExists = 1
	const noBuffering = 0x1000
	flags := uintptr(failIfExists)
	var cb uintptr
	var state *copyState
	if info.Size() >= 8<<20 {
		cb = callback
		state = &copyState{progress: progress, size: info.Size()}
		if info.Size() >= 1<<30 {
			flags |= noBuffering
		}
	}
	for {
		ok, _, err := copyEx.Call(uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(b)), cb, uintptr(unsafe.Pointer(state)), 0, flags)
		runtime.KeepAlive(state)
		if state != nil && state.err != nil {
			return state.err
		}
		if ok != 0 {
			break
		}
		if err == windows.ERROR_FILE_EXISTS || err == windows.ERROR_ALREADY_EXISTS {
			return os.ErrExist
		}
		if flags&noBuffering != 0 && (errors.Is(err, windows.ERROR_INVALID_PARAMETER) || errors.Is(err, windows.ERROR_NOT_SUPPORTED)) {
			flags = failIfExists
			continue
		}
		return err
	}
	if state != nil && state.reported < info.Size() {
		// An already completed small copy counts even if cancellation just arrived.
		_ = progress(info.Size() - state.reported)
	}
	return nil
}
