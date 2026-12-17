package desktop

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// IFileOpenDialog, IShellItemArray and IShellItem slots from ShObjIdl_core.h.
type dialogObject struct{ methods *[29]uintptr }

func (o *dialogObject) release() {
	syscall.SyscallN(o.methods[2], uintptr(unsafe.Pointer(o)))
}

func (o *dialogObject) get(slot int, out unsafe.Pointer) error {
	hr, _, _ := syscall.SyscallN(o.methods[slot], uintptr(unsafe.Pointer(o)), uintptr(out))
	if int32(hr) < 0 {
		return fmt.Errorf("read picker selection (HRESULT %#x)", uint32(hr))
	}
	return nil
}

func (o *dialogObject) pathAt(index uint32) (string, error) {
	var item *dialogObject
	// IShellItemArray::GetItemAt
	hr, _, _ := syscall.SyscallN(o.methods[8], uintptr(unsafe.Pointer(o)),
		uintptr(index), uintptr(unsafe.Pointer(&item)))
	if int32(hr) < 0 || item == nil {
		return "", fmt.Errorf("get selection %d (HRESULT %#x)", index+1, uint32(hr))
	}
	defer item.release()
	const sigdnFileSystemPath = 0x80058000
	var path *uint16
	// IShellItem::GetDisplayName
	hr, _, _ = syscall.SyscallN(item.methods[5], uintptr(unsafe.Pointer(item)),
		sigdnFileSystemPath, uintptr(unsafe.Pointer(&path)))
	if int32(hr) < 0 || path == nil {
		return "", fmt.Errorf("get filesystem path (HRESULT %#x)", uint32(hr))
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(path))
	return windows.UTF16PtrToString(path), nil
}

func browse(dir bool) ([]string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE)
	if err != nil && err != syscall.Errno(windows.S_FALSE) {
		return nil, fmt.Errorf("initialize file picker: %w", err)
	}
	defer windows.CoUninitialize()
	class, err := windows.GUIDFromString("{DC1C5A9C-E88A-4DDE-A5A1-60F82A20AEF7}")
	if err != nil {
		return nil, err
	}
	iid, err := windows.GUIDFromString("{D57C7288-D4AD-4768-BE02-9D969532D960}")
	if err != nil {
		return nil, err
	}
	var dialog *dialogObject
	create := windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	hr, _, _ := create.Call(uintptr(unsafe.Pointer(&class)), 0, windows.CLSCTX_INPROC_SERVER,
		uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&dialog)))
	if int32(hr) < 0 || dialog == nil {
		return nil, fmt.Errorf("create file picker (HRESULT %#x)", uint32(hr))
	}
	defer dialog.release()

	const (
		noChangeDir     = 0x8
		pickFolders     = 0x20
		forceFilesystem = 0x40
		multiple        = 0x200
		pathMustExist   = 0x800
		fileMustExist   = 0x1000
		noResolveLinks  = 0x100000
		noRecent        = 0x2000000
		cancelled       = 0x800704C7
	)
	var opts uint32
	if err := dialog.get(10, unsafe.Pointer(&opts)); err != nil { // GetOptions
		return nil, err
	}
	opts |= noChangeDir | forceFilesystem | pathMustExist | noRecent | noResolveLinks
	if dir {
		opts |= pickFolders
	} else {
		opts |= multiple | fileMustExist
	}
	// SetOptions, then IModalWindow::Show. No native parent in browser mode.
	hr, _, _ = syscall.SyscallN(dialog.methods[9], uintptr(unsafe.Pointer(dialog)), uintptr(opts))
	if int32(hr) < 0 {
		return nil, fmt.Errorf("configure file picker (HRESULT %#x)", uint32(hr))
	}
	hr, _, _ = syscall.SyscallN(dialog.methods[3], uintptr(unsafe.Pointer(dialog)), 0)
	if uint32(hr) == cancelled {
		return []string{}, nil
	}
	if int32(hr) < 0 {
		return nil, fmt.Errorf("show file picker (HRESULT %#x)", uint32(hr))
	}
	var items *dialogObject
	if err := dialog.get(27, unsafe.Pointer(&items)); err != nil { // GetResults
		return nil, err
	}
	defer items.release()
	var count uint32
	if err := items.get(7, unsafe.Pointer(&count)); err != nil { // GetCount
		return nil, err
	}
	paths := make([]string, count)
	for index := range count {
		path, err := items.pathAt(index)
		if err != nil {
			return nil, err
		}
		paths[index] = path
	}
	return paths, nil
}
