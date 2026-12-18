package transfer

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32     = windows.NewLazySystemDLL("kernel32.dll")
	copyEx       = kernel32.NewProc("CopyFileExW")
	copy2        = kernel32.NewProc("CopyFile2")
	memoryStatus = kernel32.NewProc("GlobalMemoryStatusEx")
)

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
	if s.err != nil {
		return 1
	}
	total = max(s.reported, min(total, s.size)) // alternate streams may be included
	s.err = s.progress(total - s.reported)
	s.reported = total
	if s.err != nil {
		return 1
	} // PROGRESS_CANCEL also deletes the partial output
	return 0
}

// COPYFILE2_EXTENDED_PARAMETERS and the ChunkFinished variant of COPYFILE2_MESSAGE.
// The two HANDLE fields vary in size between 32-bit and 64-bit Windows.
type copyParams struct {
	size, flags uint32
	cancel      *int32
	callback    uintptr
	state       *copyState
}

type chunkMessage struct {
	kind, padding, stream, flags                                     uint32
	source, destination                                              windows.Handle
	chunk, chunkSize, streamSize, streamBytes, totalSize, totalBytes int64
}

var chunkCallback = windows.NewCallback(func(message *chunkMessage, state *copyState) uintptr {
	switch message.kind {
	case 2: // COPYFILE2_CALLBACK_CHUNK_FINISHED
		return state.update(message.totalBytes)
	case 3, 5: // STREAM_STARTED or POLL_CONTINUE, including offloaded copies
		return state.update(state.reported)
	}
	return 0
})

// Unlike CopyFileExW, CopyFile2 reports errors as HRESULTs, not GetLastError.
func nativeCopy(a, b *uint16, flags uintptr, state *copyState) error {
	if state != nil && copy2.Find() == nil {
		p := copyParams{flags: uint32(flags), callback: chunkCallback, state: state}
		p.size = uint32(unsafe.Sizeof(p))
		hr, _, _ := copy2.Call(uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(b)), uintptr(unsafe.Pointer(&p)))
		runtime.KeepAlive(state)
		if int32(hr) >= 0 {
			return nil
		}
		if uint32(hr)>>16 == 0x8007 {
			return syscall.Errno(hr & 0xffff)
		}
		return fmt.Errorf("CopyFile2 failed (HRESULT %#x)", uint32(hr))
	}
	var cb uintptr
	if state != nil {
		cb = callback
	}
	ok, _, err := copyEx.Call(uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(b)), cb, uintptr(unsafe.Pointer(state)), 0, flags)
	runtime.KeepAlive(state)
	if ok == 0 {
		return err
	}
	return nil
}

// At most two large copies run concurrently. Bound the cache budget for
// each and avoid letting multi-gigabyte transfers exhaust available RAM.
func useUnbuffered(size int64) bool {
	if size < 1<<30 {
		return false
	}
	if size >= 4<<30 {
		return true
	}
	var status struct {
		length, load         uint32
		totalPhys, availPhys uint64
		rest                 [5]uint64
	}
	status.length = uint32(unsafe.Sizeof(status))
	ok, _, _ := memoryStatus.Call(uintptr(unsafe.Pointer(&status)))
	return ok == 0 || uint64(size) > status.availPhys/4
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
	var state *copyState
	if info.Size() >= 8<<20 && progress != nil {
		state = &copyState{progress: progress, size: info.Size()}
	}
	if useUnbuffered(info.Size()) {
		flags |= noBuffering
	}
	for {
		err := nativeCopy(a, b, flags, state)
		if state != nil && state.err != nil {
			return state.err
		}
		if err == nil {
			break
		}
		if err == windows.ERROR_FILE_EXISTS || err == windows.ERROR_ALREADY_EXISTS {
			return os.ErrExist
		}
		if flags != failIfExists && (errors.Is(err, windows.ERROR_INVALID_PARAMETER) || errors.Is(err, windows.ERROR_NOT_SUPPORTED)) {
			flags = failIfExists
			continue
		}
		return err
	}
	if state != nil && state.reported < info.Size() {
		// Some filesystems finish without a final chunk callback.
		_ = progress(info.Size() - state.reported)
	}
	return nil
}
