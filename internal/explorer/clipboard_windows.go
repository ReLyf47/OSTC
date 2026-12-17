// Package explorer provides an opt-in, per-session Explorer paste handler.
package explorer

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user              = windows.NewLazySystemDLL("user32.dll")
	kernel            = windows.NewLazySystemDLL("kernel32.dll")
	clipboardOpen     = user.NewProc("OpenClipboard")
	clipboardClose    = user.NewProc("CloseClipboard")
	clipboardData     = user.NewProc("GetClipboardData")
	clipboardSequence = user.NewProc("GetClipboardSequenceNumber")
	hasFormat         = user.NewProc("IsClipboardFormatAvailable")
	registerFormat    = user.NewProc("RegisterClipboardFormatW")
	dragQuery         = windows.NewLazySystemDLL("shell32.dll").NewProc("DragQueryFileW")
	globalLock        = kernel.NewProc("GlobalLock")
	globalUnlock      = kernel.NewProc("GlobalUnlock")
	globalSize        = kernel.NewProc("GlobalSize")
)

const fileDrop = 15 // CF_HDROP

type Paste struct {
	Sources     []string
	Destination string
	Move        bool
	Sequence    uintptr
}

func sequence() uintptr {
	n, _, _ := clipboardSequence.Call()
	return n
}

func dropEffect() uint32 {
	name, _ := windows.UTF16PtrFromString("Preferred DropEffect")
	format, _, _ := registerFormat.Call(uintptr(unsafe.Pointer(name)))
	if format == 0 {
		return 1
	}
	h, _, _ := clipboardData.Call(format)
	if h == 0 {
		return 1
	}
	size, _, _ := globalSize.Call(h)
	if size < 4 {
		return 0
	}
	ptr, _, _ := globalLock.Call(h)
	if ptr == 0 {
		return 0
	}
	defer globalUnlock.Call(h)
	var effect uint32
	windows.NewLazySystemDLL("ntdll.dll").NewProc("RtlMoveMemory").Call(uintptr(unsafe.Pointer(&effect)), ptr, 4)
	return effect
}

func readFiles(expected uintptr) (Paste, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var p Paste
	for n := 0; ; n++ {
		if ok, _, err := clipboardOpen.Call(0); ok != 0 {
			break
		} else if n == 4 {
			return p, err
		}
		time.Sleep(10 * time.Millisecond)
	}
	defer clipboardClose.Call()
	if expected != 0 && sequence() != expected {
		return p, errors.New("clipboard changed before paste")
	}
	h, _, _ := clipboardData.Call(fileDrop)
	if h == 0 {
		return p, errors.New("copy or cut files in Explorer first")
	}
	count, _, _ := dragQuery.Call(h, 0xffffffff, 0, 0)
	if count == 0 || count > 100000 {
		return p, errors.New("copy or cut files in Explorer first")
	}
	switch dropEffect() & 7 {
	case 2:
		p.Move = true
	case 1, 5: // Explorer commonly offers COPY | LINK.
	default:
		return p, errors.New("unsupported clipboard drop effect")
	}
	buf := make([]uint16, 32768)
	for i := uintptr(0); i < count; i++ {
		size, _, _ := dragQuery.Call(h, i, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if size == 0 || size >= uintptr(len(buf)-1) {
			return p, errors.New("invalid clipboard path")
		}
		path := windows.UTF16ToString(buf[:size])
		if !filepath.IsAbs(path) || strings.Contains(strings.ToUpper(path), `\$RECYCLE.BIN\`) {
			return p, errors.New("unsupported clipboard location")
		}
		p.Sources = append(p.Sources, path)
	}
	p.Sequence = sequence()
	return p, nil
}

func Read(destination string) (Paste, error) {
	return readAt(destination, 0)
}

func readAt(destination string, expected uintptr) (Paste, error) {
	p, err := readFiles(expected)
	if err != nil {
		return Paste{}, err
	}
	p.Destination = filepath.Clean(destination)
	if info, err := os.Stat(p.Destination); err != nil || !info.IsDir() {
		return Paste{}, errors.New("paste into a filesystem folder")
	}
	for _, src := range p.Sources {
		if _, err := os.Lstat(src); err != nil {
			return Paste{}, err
		}
	}
	return p, nil
}

// ClearCut only retires the original cut after a fully successful move.
// A later copy on the clipboard must never be touched.
func ClearCut(seq uintptr) {
	if seq == 0 {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if ok, _, _ := clipboardOpen.Call(0); ok == 0 {
		return
	}
	defer clipboardClose.Call()
	if sequence() == seq {
		user.NewProc("EmptyClipboard").Call()
	}
}
