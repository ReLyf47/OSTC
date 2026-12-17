package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"notteracopy/internal/transfer"
)

var version = "dev"

const usage = `NotTeraCopy • fast file transfers
  ntc copy [options] SOURCE... DESTINATION_FOLDER
  ntc move [options] SOURCE... DESTINATION_FOLDER
  ntc version

Each source keeps its name inside the destination. Use -- before
paths beginning with a hyphen. Existing directories merge by default.
  --conflict skip|keep|replace|fail   Existing names (default skip)
  --workers N                         Parallel files, 0 = auto (1–128)
  --verify                            Compare copied files byte for byte
  --quiet                             Hide progress and final summary
  --json                              Write a single JSON result
`

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Print(usage)
		return 0
	case "version", "--version":
		fmt.Println("NotTeraCopy", version)
		return 0
	case "copy", "move":
	default:
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	opts := transfer.Options{Move: args[0] == "move"}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	flags.IntVar(&opts.Workers, "workers", 0, "")
	flags.StringVar(&opts.Conflict, "conflict", "skip", "")
	flags.BoolVar(&opts.Verify, "verify", false, "")
	quiet := flags.Bool("quiet", false, "")
	machine := flags.Bool("json", false, "")
	if err := flags.Parse(args[1:]); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	paths := flags.Args()
	if len(paths) < 2 {
		flags.Usage()
		return 2
	}
	opts.Destination = paths[len(paths)-1]
	opts.Sources = paths[:len(paths)-1]
	job, err := transfer.New(opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- job.Run(ctx) }()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	wrote := false
loop:
	for {
		select {
		case err = <-done:
			break loop
		case <-ticker.C:
			if *quiet || *machine {
				continue
			}
			s := job.Snapshot()
			fmt.Fprintf(os.Stderr, "\r%6d / %d files  %9.1f MiB  %8.1f MiB/s   %-35.35q", s.Files+s.Renamed+s.Skipped, s.Found, float64(s.Bytes)/(1<<20), float64(s.Bytes)/(1<<20)/max(.001, s.Elapsed), filepath.Base(s.Current))
			wrote = true
		}
	}
	if wrote {
		fmt.Fprintln(os.Stderr)
	}
	s := job.Snapshot()
	if *machine {
		if e := json.NewEncoder(os.Stdout).Encode(s); e != nil {
			fmt.Fprintln(os.Stderr, e)
			return 1
		}
	} else {
		for _, msg := range s.Errors {
			fmt.Fprintln(os.Stderr, msg)
		}
		if !*quiet {
			fmt.Fprintf(os.Stderr, "%d copied, %d renamed, %d skipped, %d errors · %.2f MiB in %.3fs (%.1f MiB/s)\n", s.Files, s.Renamed, s.Skipped, s.Failed, float64(s.Bytes)/(1<<20), s.Elapsed, float64(s.Bytes)/(1<<20)/max(.000001, s.Elapsed))
		}
	}
	if errors.Is(err, context.Canceled) {
		return 130
	}
	if err != nil {
		return 1
	}
	return 0
}
