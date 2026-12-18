package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"ostc/internal/desktop"
	"ostc/internal/explorer"
	"ostc/internal/transfer"
)

var version = "dev"

func run(args []string) error {
	var p explorer.Paste
	if len(args) > 0 {
		switch args[0] {
		case "--listen":
			return explorer.Listen()
		case "--stop":
			return explorer.Enable(false)
		case "--explorer":
			if err := json.NewDecoder(io.LimitReader(os.Stdin, 32<<20)).Decode(&p); err != nil {
				return err
			}
		case "--paste":
			if len(args) != 2 {
				return errors.New("specify a destination directory")
			}
			var err error
			p, err = explorer.Read(args[1])
			if err != nil {
				return err
			}
		case "--drop-copy", "--drop-move":
			if len(args) < 3 || !filepath.IsAbs(args[1]) {
				return errors.New("a drop requires an absolute target and at least one source")
			}
			p.Destination = filepath.Clean(args[1])
			p.Move = args[0] == "--drop-move"
			p.Sources = args[2:]
			for _, src := range p.Sources {
				if !filepath.IsAbs(src) {
					return errors.New("invalid source in drop")
				}
			}
		case "--version":
			fmt.Println("OSTC", version)
			return nil
		default:
			for _, arg := range args {
				path, err := transfer.Absolute(arg)
				if err != nil {
					return err
				}
				p.Sources = append(p.Sources, path)
			}
		}
	}
	return desktop.Run(p, version)
}
func main() {
	if err := run(os.Args[1:]); err != nil {
		desktop.Alert(err)
		os.Exit(1)
	}
}
