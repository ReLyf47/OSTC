package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func open(link string, compact bool) (bool, error) {
	// Only the packaged desktop app has the fixed-size WebView2 host.
	// A bare Go build, or a machine without the runtime, can still use Edge.
	if exe, err := os.Executable(); err == nil {
		path := filepath.Join(filepath.Dir(exe), "OSTCWindow.dll")
		host, err := windows.LoadLibraryEx(path, 0, windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
		if err == nil {
			if entry, err := windows.GetProcAddress(host, "ShowOSTC"); err == nil {
				var small uintptr
				if compact {
					small = 1
				}
				target, err := windows.UTF16PtrFromString(link)
				if err != nil {
					return false, err
				}
				// Keep the DLL loaded until process exit, including any outstanding
				// async WebView2 callbacks. The host runs its own STA message pump.
				runtime.LockOSThread()
				closed, _, _ := syscall.SyscallN(entry, uintptr(unsafe.Pointer(target)), small)
				runtime.UnlockOSThread()
				if closed != 0 {
					return true, nil
				}
			}
		}
	}
	size := "--window-size=990,710"
	if compact {
		size = "--window-size=740,315"
	}
	for _, root := range []string{"ProgramFiles(x86)", "ProgramFiles"} {
		base := os.Getenv(root)
		if !filepath.IsAbs(base) {
			continue
		}
		path := filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe")
		cmd := exec.Command(path, "--app="+link, size)
		if cmd.Start() == nil {
			go cmd.Wait()
			return false, nil
		}
	}
	target, _ := windows.UTF16PtrFromString(link)
	return false, windows.ShellExecute(0, nil, target, nil, nil, 1)
}

func Alert(err error) {
	message, _ := windows.UTF16PtrFromString(err.Error())
	title, _ := windows.UTF16PtrFromString("OSTC")
	windows.MessageBox(0, message, title, windows.MB_ICONERROR)
}
