package desktop

import (
	"os"
	"os/exec"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func open(link string, compact bool) error {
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
			return nil
		}
	}
	target, _ := windows.UTF16PtrFromString(link)
	return windows.ShellExecute(0, nil, target, nil, nil, 1)
}

func Alert(err error) {
	message, _ := windows.UTF16PtrFromString(err.Error())
	title, _ := windows.UTF16PtrFromString("OSTC")
	windows.MessageBox(0, message, title, windows.MB_ICONERROR)
}
