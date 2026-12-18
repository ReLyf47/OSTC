package explorer

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const chooserKey = `Software\OSTC`

// SkipChooser defaults to false even when the key is missing or unreadable.
func SkipChooser() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, chooserKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, typ, err := k.GetIntegerValue("SkipChooser")
	return err == nil && typ == registry.DWORD && v == 1
}

func SetSkipChooser(skip bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, chooserKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	var value uint32
	if skip {
		value = 1
	}
	return k.SetDWordValue("SkipChooser", value)
}

// TaskDialogIndirect is exported by Common Controls v6. Activate it only on
// the calling thread, including in plain Go builds without a PE manifest.
const chooserManifest = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <assemblyIdentity type="win32" name="OSTC.Chooser" version="1.0.0.0" processorArchitecture="*"/>
  <dependency><dependentAssembly>
    <assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls"
      version="6.0.0.0" processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/>
  </dependentAssembly></dependency>
</assembly>`

func chooserContext() (uintptr, error) {
	// CreateActCtxW takes a file path. The file is no longer needed once it
	// returns, so no installation step or permanent sidecar is necessary.
	f, err := os.CreateTemp("", "ostc-*.manifest")
	if err != nil {
		return 0, err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(chooserManifest)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return 0, err
	}
	var ctx struct { // ACTCTXW
		size, flags              uint32
		source                   *uint16
		architecture, language   uint16
		directory, resource, app *uint16
		module                   uintptr
	}
	ctx.size = uint32(unsafe.Sizeof(ctx))
	ctx.source = windows.StringToUTF16Ptr(f.Name())
	h, _, err := kernel.NewProc("CreateActCtxW").Call(uintptr(unsafe.Pointer(&ctx)))
	if h == ^uintptr(0) {
		return 0, err
	}
	return h, nil
}

// commctrl.h packs both structures at byte alignment, even on Win64.
// Store pointer bytes explicitly to prevent Go inserting padding after DWORDs.
type dialogPointer [unsafe.Sizeof(uintptr(0))]byte

func packed(value uintptr) dialogPointer { return *(*dialogPointer)(unsafe.Pointer(&value)) }

type taskButton struct {
	id   int32
	text dialogPointer
}

type taskConfig struct {
	size                          uint32
	owner, instance               dialogPointer
	flags, common                 uint32
	title, icon, heading, content dialogPointer
	count                         uint32
	buttons                       dialogPointer
	defaultButton                 int32
	radioCount                    uint32
	radios                        dialogPointer
	defaultRadio                  int32
	verification, details         dialogPointer
	expand, collapse              dialogPointer
	footerIcon, footer            dialogPointer
	callback, callbackData        dialogPointer
	width                         uint32
}

func (cfg *taskConfig) show() (int32, bool, error) {
	h, err := chooserContext()
	if err != nil {
		return 0, false, err
	}
	defer kernel.NewProc("ReleaseActCtx").Call(h)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var cookie uintptr
	ok, _, err := kernel.NewProc("ActivateActCtx").Call(h, uintptr(unsafe.Pointer(&cookie)))
	if ok == 0 {
		return 0, false, err
	}
	defer kernel.NewProc("DeactivateActCtx").Call(0, cookie)
	dll, err := windows.LoadLibraryEx("comctl32.dll", 0, windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return 0, false, err
	}
	defer windows.FreeLibrary(dll)
	show, err := windows.GetProcAddress(dll, "TaskDialogIndirect")
	if err != nil {
		return 0, false, err
	}
	var button, checked int32
	hr, _, _ := syscall.SyscallN(show, uintptr(unsafe.Pointer(cfg)), uintptr(unsafe.Pointer(&button)),
		0, uintptr(unsafe.Pointer(&checked)))
	if int32(hr) < 0 {
		return 0, false, fmt.Errorf("show paste chooser (HRESULT %#x)", uint32(hr))
	}
	return button, checked != 0, nil
}

// Cancel and window close return (false, false, nil). Only explicit selection
// of the first command may opt the user out of subsequent prompts.
func choose(p Paste) (useOSTC, askWindows bool, err error) {
	if len(p.Sources) == 0 || p.Destination == "" || strings.ContainsRune(p.Destination, 0) {
		return false, false, os.ErrInvalid
	}
	if SkipChooser() {
		return true, false, nil
	}
	verb, noun := "Copy", "items"
	if p.Move {
		verb = "Move"
	}
	if len(p.Sources) == 1 {
		noun = "item"
	}
	const (
		withOSTC     = 101
		withExplorer = 102
		commandLinks = 0x10
		cancelButton = 0x08
	)
	// Pointer fields in the packed structures are invisible to Go's GC.
	var pins runtime.Pinner
	defer pins.Unpin()
	text := func(s string) dialogPointer {
		ptr := windows.StringToUTF16Ptr(s)
		pins.Pin(ptr)
		return packed(uintptr(unsafe.Pointer(ptr)))
	}
	buttons := [...]taskButton{
		{withOSTC, text(verb + " with OSTC")},
		{withExplorer, text(verb + " with File Explorer")},
	}
	pins.Pin(&buttons[0])
	cfg := taskConfig{
		size:          uint32(unsafe.Sizeof(taskConfig{})),
		flags:         commandLinks,
		common:        cancelButton,
		title:         text("OSTC"),
		heading:       text(fmt.Sprintf("%s %d %s to %s?", verb, len(p.Sources), noun, p.Destination)),
		count:         uint32(len(buttons)),
		buttons:       packed(uintptr(unsafe.Pointer(&buttons[0]))),
		defaultButton: withOSTC,
		verification:  text("Always use OSTC"),
	}
	button, remember, err := cfg.show()
	if err != nil {
		return false, false, err
	}
	if button == withOSTC && remember {
		err = SetSkipChooser(true)
	}
	return button == withOSTC, button == withExplorer, err
}
