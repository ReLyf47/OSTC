package explorer

import (
	"os"
	"runtime"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestShellAPIs(t *testing.T) {
	for _, proc := range []*windows.LazyProc{clipboardOpen, clipboardClose, clipboardData, clipboardSequence, hasFormat, registerFormat, dragQuery, globalLock, globalUnlock, globalSize, parent, asyncKey, nextHook, createShellInstance, pathFromIDList, windows.NewLazySystemDLL("ntdll.dll").NewProc("RtlMoveMemory")} {
		if err := proc.Find(); err != nil {
			t.Fatal(err)
		}
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != syscall.Errno(1) {
		t.Fatal(err)
	}
	defer windows.CoUninitialize()
	if path, err := folder(0, 0); err == nil || path != "" {
		t.Fatal("accepted a missing view")
	}
}

// Explicit local smoke test only. Does not generate input or replace a
// running handler. Keep the listener alive only for the start/stop check.
func TestListenerLifecycle(t *testing.T) {
	if os.Getenv("OSTC_TEST_LISTENER") != "1" || Enabled() {
		t.Skip("requires an idle Windows desktop and OSTC_TEST_LISTENER=1")
	}
	result := make(chan error, 1)
	go func() { result <- Listen() }()
	timeout := time.After(5 * time.Second)
	for !Enabled() {
		select {
		case err := <-result:
			t.Fatalf("listener stopped: %v", err)
		case <-time.After(time.Millisecond * 10):
		case <-timeout:
			t.Fatal("listener did not start")
		}
	}
	// Leave the user's startup preference intact.
	if err := setListener(false); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-timeout:
		t.Fatal("listener did not stop")
	}
}
