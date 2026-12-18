package explorer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	startupKey   = `Software\Microsoft\Windows\CurrentVersion\Run`
	startupValue = "OSTC Explorer Paste"
)

// A Run command is limited to 260 characters. Quote the executable even if
// its current path has no spaces. Only the explicit opt-in writes this entry.
func startupCommand(exe string) (string, error) {
	if !filepath.IsAbs(exe) || strings.ContainsAny(exe, "\"\x00") {
		return "", errors.New("invalid OSTC application path")
	}
	command := `"` + filepath.Clean(exe) + `" --listen`
	if len(windows.StringToUTF16(command))-1 > 260 {
		return "", errors.New("the OSTC path is too long for sign-in. Move OSTC to a shorter path")
	}
	return command, nil
}

func readStartup() (string, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, startupKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer key.Close()
	command, typ, err := key.GetStringValue(startupValue)
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if typ != registry.SZ {
		return "", errors.New("unexpected type for the OSTC sign-in setting")
	}
	return command, nil
}

func writeStartup(command string) error {
	if command == "" {
		key, err := registry.OpenKey(registry.CURRENT_USER, startupKey, registry.SET_VALUE)
		if err == nil {
			defer key.Close()
			err = key.DeleteValue(startupValue)
		}
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, startupKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.SetStringValue(startupValue, command)
}

func thisCommand() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	// The MSI can use a short path while the Start menu uses the long one.
	// Expand 8.3 aliases for consistent upgrade and uninstall checks.
	if strings.Contains(exe, "~") {
		var path [261]uint16
		n, err := windows.GetLongPathName(windows.StringToUTF16Ptr(exe), &path[0], uint32(len(path)))
		if err == nil && n > 0 && n < uint32(len(path)) {
			exe = windows.UTF16ToString(path[:n])
		}
	}
	return startupCommand(exe)
}

func registered(command string, read func() (string, error)) (bool, error) {
	current, err := read()
	return command != "" && strings.EqualFold(current, command), err
}

// StartupEnabled reports this installation's per-user registration, separate
// from the live listener. Windows can delay or disable a startup app.
func StartupEnabled() bool {
	command, err := thisCommand()
	if err != nil {
		return false
	}
	match, err := registered(command, readStartup)
	return err == nil && match
}

// Enable applies the user's preference both now and at subsequent sign-ins.
// A change to a running listener must still update the startup preference.
func Enable(on bool) error {
	var command string
	if on {
		var err error
		command, err = thisCommand()
		if err != nil {
			return err
		}
	}
	return configurePaste(command, Enabled(), setListener, writeStartup)
}

func configurePaste(command string, running bool, listen func(bool) error, save func(string) error) error {
	if command == "" {
		// Try both even if one operation fails. Startup may need removing
		// when the listener is already stopped, and conversely.
		return errors.Join(save(""), listen(false))
	}
	if err := listen(true); err != nil {
		return err
	}
	if err := save(command); err != nil {
		err = fmt.Errorf("could not save Explorer paste for sign-in: %w", err)
		if !running {
			return errors.Join(err, listen(false))
		}
		return err
	}
	return nil
}

// RemoveInstalledPaste is for MSI uninstall. Leave a separate portable
// installation's registration and its current listener alone.
func RemoveInstalledPaste() error {
	command, err := thisCommand()
	if err != nil {
		return err
	}
	match, err := registered(command, readStartup)
	if err != nil || !match {
		return err
	}
	return Enable(false)
}
