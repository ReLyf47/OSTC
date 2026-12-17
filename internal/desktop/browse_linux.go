package desktop

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

func browse(dir bool) ([]string, error) {
	var cmd *exec.Cmd
	separator := "\x1f"
	if zenity, err := exec.LookPath("zenity"); err == nil {
		if dir {
			cmd = exec.Command(zenity, "--file-selection", "--directory", "--title=Select folder")
		} else {
			cmd = exec.Command(zenity, "--file-selection", "--multiple", "--separator="+separator, "--title=Select files")
		}
	} else if kde, err := exec.LookPath("kdialog"); err == nil {
		separator = "\n"
		if dir {
			cmd = exec.Command(kde, "--getexistingdirectory", ":NotTeraCopy")
		} else {
			cmd = exec.Command(kde, "--multiple", "--separate-output", "--getopenfilename", ":NotTeraCopy")
		}
	} else {
		return nil, errors.New("enter the path manually or install zenity or kdialog to browse")
	}
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return []string{}, nil // Cancel
		}
		return nil, fmt.Errorf("file picker failed (%w), enter the path manually", err)
	}
	value := strings.TrimSuffix(string(out), "\n")
	if value == "" {
		return []string{}, nil
	}
	paths := []string{value}
	if !dir {
		paths = strings.Split(value, separator)
	}
	for _, path := range paths {
		if !filepath.IsAbs(path) || !utf8.ValidString(path) || strings.ContainsAny(path, "\n\r") {
			return nil, errors.New("unsupported file picker result, enter the path manually")
		}
	}
	return paths, nil
}
