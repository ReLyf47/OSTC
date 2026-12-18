package explorer

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	parent      = user.NewProc("GetParent")
	asyncKey    = user.NewProc("GetAsyncKeyState")
	nextHook    = user.NewProc("CallNextHookEx")
	stopName, _ = windows.UTF16PtrFromString(`Local\OSTC.Paste.Stop`)
)

type view struct {
	window, list uintptr
	desktop      bool
}

func class(h windows.HWND) string {
	var buf [64]uint16
	n, err := windows.GetClassName(h, &buf[0], int32(len(buf)))
	if err != nil || n <= 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

func focused() (view, bool) {
	fg := windows.GetForegroundWindow()
	kind := class(fg)
	if kind != "CabinetWClass" && kind != "Progman" && kind != "WorkerW" {
		return view{}, false
	}
	tid, _ := windows.GetWindowThreadProcessId(fg, nil)
	var gui windows.GUIThreadInfo
	gui.Size = uint32(unsafe.Sizeof(gui))
	if tid == 0 || windows.GetGUIThreadInfo(tid, &gui) != nil || gui.MenuOwner != 0 {
		return view{}, false
	}
	c := class(gui.Focus)
	if c != "DirectUIHWND" && c != "SysListView32" {
		return view{}, false
	}
	list, _, _ := parent.Call(uintptr(gui.Focus))
	return view{uintptr(fg), list, kind != "CabinetWClass"}, class(windows.HWND(list)) == "SHELLDLL_DefView"
}

func down(key uintptr) bool {
	state, _, _ := asyncKey.Call(key)
	return state&0x8000 != 0
}

func otherModifier() bool { return down(0x10) || down(0x12) || down(0x5b) || down(0x5c) }

type request struct {
	target view
	seq    uintptr
}

// The hook only filters Ctrl+V. Keep clipboard reads, COM calls and all disk
// access off the message thread. No keystrokes are recorded.
func filter(requests chan<- request) uintptr {
	type keyEvent struct {
		Key, Scan, Flags, Time uint32
		Extra                  uintptr
	}
	held := false
	return windows.NewCallback(func(code int32, message uintptr, event *keyEvent) uintptr {
		if code == 0 && event.Key == 'V' && event.Flags&0x10 == 0 { // ignore injected input
			switch message {
			case 0x101, 0x105:
				if held {
					held = false
					return 1
				}
			case 0x100:
				if held {
					return 1
				}
				if down(0x11) && !otherModifier() {
					if target, ok := focused(); ok {
						if has, _, _ := hasFormat.Call(fileDrop); has != 0 {
							select {
							case requests <- request{target, sequence()}:
								held = true
								return 1
							default:
							}
						}
					}
				}
			}
		}
		r, _, _ := nextHook.Call(0, uintptr(code), message, uintptr(unsafe.Pointer(event)))
		return r
	})
}

func (r request) current() bool {
	v, ok := focused()
	return ok && v == r.target && sequence() == r.seq
}

// Hand unsupported shell locations back to Explorer only if focus and
// clipboard are unchanged. Restore the user's physical Ctrl state.
func (r request) fallback() {
	if !r.current() || otherModifier() {
		return
	}
	type input struct {
		Kind uint32
		Key  struct {
			VK, Scan    uint16
			Flags, Time uint32
			Extra       uintptr
		}
		Pad [8]byte // INPUT union also holds the larger MOUSEINPUT
	}
	var keys []input
	add := func(vk uint16, flags uint32) {
		k := input{Kind: 1}
		k.Key.VK = vk
		k.Key.Flags = flags
		keys = append(keys, k)
	}
	ctrl := down(0x11)
	if !ctrl {
		add(0x11, 0)
	}
	add('V', 0)
	add('V', 2)
	if !ctrl {
		add(0x11, 2)
	}
	user.NewProc("SendInput").Call(uintptr(len(keys)), uintptr(unsafe.Pointer(&keys[0])), unsafe.Sizeof(input{}))
}

func (r request) dispatch() error {
	var dest string
	var err error
	if r.target.desktop {
		dest, err = windows.KnownFolderPath(windows.FOLDERID_Desktop, 0)
	} else {
		dest, err = folder(r.target.window, r.target.list)
	}
	if err != nil {
		return err
	}
	if !r.current() {
		return errors.New("paste target changed")
	}
	p, err := readAt(dest, r.seq)
	if err != nil {
		return err
	}
	// GetClipboardData may have rendered a delayed file list and advanced
	// the sequence while our thread held the clipboard open.
	r.seq = p.Sequence
	if !r.current() {
		return errors.New("clipboard or view changed")
	}
	useOSTC, useWindows, err := choose(p)
	if (!useOSTC && err != nil) || useWindows {
		// Windows restores focus asynchronously after a modal dialog. Only
		// hand back the paste if it is still the original view and folder.
		for i := 0; i < 15 && !r.current(); i++ {
			time.Sleep(15 * time.Millisecond)
		}
		if !r.target.desktop {
			now, e := folder(r.target.window, r.target.list)
			if e != nil || now != dest {
				return nil
			}
		}
		r.fallback()
		return nil
	}
	if !useOSTC || sequence() != p.Sequence {
		return nil
	}
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	cmd, err := self("--explorer")
	if err != nil {
		return err
	}
	cmd.Stdin = bytes.NewReader(data)
	if err = cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

func resolve(requests <-chan request) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED)
	ok := err == nil || err == syscall.Errno(1)
	if ok {
		defer windows.CoUninitialize()
	}
	for req := range requests {
		if !ok || req.dispatch() != nil {
			req.fallback()
		}
	}
}

func self(args ...string) (*exec.Cmd, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return exec.Command(exe, args...), nil
}

// Enabled reports whether a listener is running in this logon session.
func Enabled() bool {
	h, err := windows.OpenEvent(windows.SYNCHRONIZE, false, stopName)
	if err != nil {
		return false
	}
	windows.CloseHandle(h)
	return true
}

// setListener affects only this session. The process that requested a change
// reports any errors to the user, so the child never opens its own dialog.
func setListener(on bool) error {
	if on == Enabled() {
		return nil
	}
	if on {
		cmd, err := self("--listen", "--quiet")
		if err != nil {
			return err
		}
		if err = cmd.Start(); err != nil {
			return err
		}
		go cmd.Wait()
	} else {
		h, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, stopName)
		if err != nil {
			return err
		}
		err = windows.SetEvent(h)
		windows.CloseHandle(h)
		if err != nil {
			return err
		}
	}
	for range 100 {
		time.Sleep(20 * time.Millisecond)
		if Enabled() == on {
			return nil
		}
	}
	return errors.New("could not change the Explorer paste handler")
}

func Listen() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if Enabled() {
		return nil
	}
	requests := make(chan request, 1)
	defer close(requests)
	go resolve(requests)
	module, _, _ := kernel.NewProc("GetModuleHandleW").Call(0)
	hook, _, err := user.NewProc("SetWindowsHookExW").Call(13, filter(requests), module, 0)
	if hook == 0 {
		return err
	}
	defer user.NewProc("UnhookWindowsHookEx").Call(hook)
	var msg [8]uintptr
	get := user.NewProc("GetMessageW")
	user.NewProc("PeekMessageW").Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 0)
	event, e := windows.CreateEvent(nil, 1, 0, stopName)
	if event != 0 {
		defer windows.CloseHandle(event)
	}
	if e == windows.ERROR_ALREADY_EXISTS {
		return nil
	}
	if e != nil {
		return e
	}
	thread := windows.GetCurrentThreadId()
	go func() {
		windows.WaitForSingleObject(event, windows.INFINITE)
		user.NewProc("PostThreadMessageW").Call(uintptr(thread), 0x12, 0, 0)
	}()
	for {
		r, _, e := get.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) == -1 {
			return e
		}
		if r == 0 {
			return nil
		}
	}
}
