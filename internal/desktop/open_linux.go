package desktop

import (
	"fmt"
	"os"
	"os/exec"
)

func open(link string, _ bool) error {
	cmd := exec.Command("xdg-open", link)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("cannot open a browser: %w (use ostc-cli for headless transfers)", err)
	}
	go cmd.Wait()
	return nil
}
func Alert(err error) { fmt.Fprintln(os.Stderr, err) }
