package explorer

import (
	"errors"
	"fmt"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	createShellInstance = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	pathFromIDList      = windows.NewLazySystemDLL("shell32.dll").NewProc("SHGetPathFromIDListEx")

	clsShellWindows  = shellGUID("{9BA05972-F6A8-11CF-A442-00A0C90A8F39}")
	iidShellWindows  = shellGUID("{85CB6900-4D95-11CF-960C-0080C7F4EE85}")
	iidWebBrowser2   = shellGUID("{D30C1661-CDAF-11D0-8A3E-00C04FC9E26E}")
	iidProvider      = shellGUID("{6D5140C1-7436-11CE-8034-00AA006009FA}")
	sidTopBrowser    = shellGUID("{4C96BE40-915C-11CF-99D3-00AA004AE837}")
	iidShellBrowser  = shellGUID("{000214E2-0000-0000-C000-000000000046}")
	iidFolderView    = shellGUID("{CDE725B0-CCC9-4519-917E-325D72FAB4CE}")
	iidPersistFolder = shellGUID("{1AC3D9F0-175C-11D1-95BE-00609797EA4F}")
)

func shellGUID(s string) *windows.GUID {
	g, err := windows.GUIDFromString(s)
	if err != nil {
		panic(err) // Static SDK identifiers.
	}
	return &g
}

// The COM slots below follow the Windows SDK's ExDisp.h and ShObjIdl_core.h.
// The highest slot used is IWebBrowser2::get_HWND (37).
type shellObject struct{ methods *[38]uintptr }

func (o *shellObject) release() {
	syscall.SyscallN(o.methods[2], uintptr(unsafe.Pointer(o)))
}

func (o *shellObject) get(slot int, out unsafe.Pointer) bool {
	hr, _, _ := syscall.SyscallN(o.methods[slot], uintptr(unsafe.Pointer(o)), uintptr(out))
	return int32(hr) >= 0
}

// IUnknown::QueryInterface and IFolderView::GetFolder both take an IID and
// an interface output pointer. The caller owns the resulting reference.
func (o *shellObject) query(slot int, iid *windows.GUID) *shellObject {
	var out *shellObject
	hr, _, _ := syscall.SyscallN(o.methods[slot], uintptr(unsafe.Pointer(o)),
		uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 {
		return nil
	}
	return out
}

// folder is called on a COM-initialized STA thread. Tabs can share one
// CabinetWClass window. Only accept the shell view that owns the focus.
func folder(foreground, defView uintptr) (string, error) {
	if foreground == 0 || defView == 0 {
		return "", errors.New("no active Explorer view")
	}
	var shell *shellObject
	hr, _, _ := createShellInstance.Call(uintptr(unsafe.Pointer(clsShellWindows)), 0,
		windows.CLSCTX_INPROC_SERVER|windows.CLSCTX_LOCAL_SERVER,
		uintptr(unsafe.Pointer(iidShellWindows)), uintptr(unsafe.Pointer(&shell)))
	if int32(hr) < 0 || shell == nil {
		return "", fmt.Errorf("open Explorer window collection: HRESULT %#x", uint32(hr))
	}
	defer shell.release()
	var count int32
	if !shell.get(7, unsafe.Pointer(&count)) { // IShellWindows::get_Count
		return "", errors.New("cannot enumerate Explorer windows")
	}
	for i := int32(0); i < count; i++ {
		if path := shell.tabPath(i, foreground, defView); filepath.IsAbs(path) {
			return path, nil
		}
	}
	return "", errors.New("active Explorer view has no matching filesystem folder")
}

func (o *shellObject) tabPath(index int32, foreground, defView uintptr) string {
	// IShellWindows::Item takes a VT_I4 VARIANT by value. The Win64 ABI
	// passes a pointer to the 24-byte value. Win32 pushes four words.
	const vtI4 = 3
	var dispatch *shellObject
	var hr uintptr
	if unsafe.Sizeof(uintptr(0)) == 8 {
		v := [3]uint64{vtI4, uint64(index)}
		hr, _, _ = syscall.SyscallN(o.methods[8], uintptr(unsafe.Pointer(o)),
			uintptr(unsafe.Pointer(&v)), uintptr(unsafe.Pointer(&dispatch)))
	} else {
		hr, _, _ = syscall.SyscallN(o.methods[8], uintptr(unsafe.Pointer(o)),
			vtI4, 0, uintptr(index), 0, uintptr(unsafe.Pointer(&dispatch)))
	}
	if int32(hr) < 0 || dispatch == nil {
		return ""
	}
	defer dispatch.release()
	web := dispatch.query(0, iidWebBrowser2)
	if web == nil {
		return ""
	}
	defer web.release()
	var hwnd uintptr
	if !web.get(37, unsafe.Pointer(&hwnd)) || hwnd != foreground {
		return ""
	}
	provider := web.query(0, iidProvider)
	if provider == nil {
		return ""
	}
	defer provider.release()
	var browser *shellObject
	// IServiceProvider::QueryService(SID_STopLevelBrowser, IID_IShellBrowser)
	hr, _, _ = syscall.SyscallN(provider.methods[3], uintptr(unsafe.Pointer(provider)),
		uintptr(unsafe.Pointer(sidTopBrowser)), uintptr(unsafe.Pointer(iidShellBrowser)),
		uintptr(unsafe.Pointer(&browser)))
	if int32(hr) < 0 || browser == nil {
		return ""
	}
	defer browser.release()
	var view *shellObject
	if !browser.get(15, unsafe.Pointer(&view)) || view == nil { // QueryActiveShellView
		return ""
	}
	defer view.release()
	var active uintptr
	if !view.get(3, unsafe.Pointer(&active)) || active != defView { // IOleWindow::GetWindow
		return ""
	}
	fv := view.query(0, iidFolderView)
	if fv == nil {
		return ""
	}
	defer fv.release()
	pf := fv.query(5, iidPersistFolder) // IFolderView::GetFolder
	if pf == nil {
		return ""
	}
	defer pf.release()
	var pidl unsafe.Pointer
	if !pf.get(5, unsafe.Pointer(&pidl)) || pidl == nil { // IPersistFolder2::GetCurFolder
		return ""
	}
	defer windows.CoTaskMemFree(pidl)
	buf := make([]uint16, 32768)
	ok, _, _ := pathFromIDList.Call(uintptr(pidl), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
	if ok == 0 {
		return ""
	}
	return windows.UTF16ToString(buf)
}
