package desktop

import (
	"fmt"
	"os"
	"os/exec"
)

func open(link string, _ bool) (bool, error) {
	cmd := exec.Command("xdg-open", link)
	if err := cmd.Start(); err != nil {
		return false, fmt.Errorf("cannot open a browser: %w (use ostc-cli for headless transfers)", err)
	}
	go cmd.Wait()
	return false, nil
}
func Alert(err error) { fmt.Fprintln(os.Stderr, err) }
