package explorer

import "errors"

type Paste struct {
	Sources     []string
	Destination string
	Move        bool
	Sequence    uintptr
}

func ClearCut(uintptr)           {}
func Enabled() bool              { return false }
func Enable(bool) error          { return errors.New("Explorer integration requires Windows") }
func Read(string) (Paste, error) { return Paste{}, Enable(false) }
func Listen() error              { return Enable(false) }
