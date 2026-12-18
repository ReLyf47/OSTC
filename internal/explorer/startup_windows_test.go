package explorer

import (
	"errors"
	"strings"
	"testing"
)

const installedCommand = `"C:\Program Files\OSTC\OSTC.exe" --listen`

func TestStartupCommand(t *testing.T) {
	for _, exe := range []string{`C:\Program Files\OSTC\OSTC.exe`, `D:\工具 & 软件\OSTC.exe`} {
		command, err := startupCommand(exe)
		if err != nil || command != `"`+exe+`" --listen` {
			t.Fatalf("%q: %v", command, err)
		}
	}
	for _, exe := range []string{"OSTC.exe", `C:\bad"path.exe`, "C:\\bad\x00name.exe",
		`D:\` + strings.Repeat("📁", 125) + `\OSTC.exe`} {
		if _, err := startupCommand(exe); err == nil {
			t.Errorf("accepted invalid path %q", exe)
		}
	}
}

func TestInstalledRegistration(t *testing.T) {
	for current, want := range map[string]bool{
		installedCommand:                  true,
		strings.ToLower(installedCommand): true,
		"":                                false,
		`"D:\Portable\OSTC.exe" --listen`: false,
		installedCommand + " --extra":     false,
	} {
		match, err := registered(installedCommand, func() (string, error) { return current, nil })
		if err != nil || match != want {
			t.Errorf("registration %q: got %t, %v", current, match, err)
		}
	}
}

// All state is in memory. Never change the tester's listener or Run values.
func TestPastePreference(t *testing.T) {
	for _, active := range []bool{false, true} {
		running := active
		value := ""
		listen := func(on bool) error { running = on; return nil }
		save := func(command string) error { value = command; return nil }
		if err := configurePaste(installedCommand, running, listen, save); err != nil || !running || value != installedCommand {
			t.Fatalf("enabling: running=%t value=%q error=%v", running, value, err)
		}
		running = active // The process may already have stopped at sign-out.
		if err := configurePaste("", running, listen, save); err != nil || running || value != "" {
			t.Fatalf("disabling: running=%t value=%q error=%v", running, value, err)
		}
	}
}

func TestPastePreferenceFailures(t *testing.T) {
	fail := errors.New("access denied")
	saveError := func(string) error { return fail }
	for _, active := range []bool{false, true} {
		running := active
		listen := func(on bool) error { running = on; return nil }
		if err := configurePaste(installedCommand, running, listen, saveError); !errors.Is(err, fail) || running != active {
			t.Fatalf("listener state changed after failed registration: running=%t, %v", running, err)
		}
		if err := configurePaste("", running, listen, saveError); !errors.Is(err, fail) || running {
			t.Fatalf("listener not stopped after failed removal: running=%t, %v", running, err)
		}
	}
	saved := false
	if err := configurePaste(installedCommand, false, func(bool) error { return fail },
		func(string) error { saved = true; return nil }); !errors.Is(err, fail) || saved {
		t.Fatalf("saved registration after a failed start: saved=%t, %v", saved, err)
	}
}
