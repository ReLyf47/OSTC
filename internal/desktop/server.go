// Package desktop serves the embedded interface on an ephemeral loopback port.
package desktop

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"notteracopy/internal/explorer"
	"notteracopy/internal/transfer"
)

//go:embed ui
var assets embed.FS

type session struct {
	host, token, version string
	initial              explorer.Paste
	mu                   sync.Mutex
	seen                 time.Time
	job                  *transfer.Job
	cancel               context.CancelFunc
	options              transfer.Options
	picking              bool
}

func (s *session) start(o transfer.Options) error {
	if s.job != nil && !s.job.Snapshot().Done {
		return errors.New("a transfer is already running")
	}
	for _, path := range append(slices.Clone(o.Sources), o.Destination) {
		if !filepath.IsAbs(path) {
			return errors.New("enter absolute paths for all files and folders")
		}
	}
	job, err := transfer.New(o)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.job, s.cancel, s.options = job, cancel, o
	seq := s.initial.Sequence
	clear := o.Move && s.initial.Move && slices.Equal(s.initial.Sources, o.Sources)
	go func() {
		defer cancel()
		if job.Run(ctx) == nil && clear && job.Snapshot().Skipped == 0 {
			explorer.ClearCut(seq)
		}
	}()
	return nil
}

type command struct {
	Action  string           `json:"action"`
	Options transfer.Options `json:"options"`
	On      bool             `json:"on"`
}

func (s *session) command(c command) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen = time.Now()
	switch c.Action {
	case "init":
		return map[string]any{"sources": s.initial.Sources, "destination": s.initial.Destination, "move": s.initial.Move, "windows": runtime.GOOS == "windows", "enabled": explorer.Enabled(), "version": s.version, "options": s.options}, nil
	case "explorer":
		return c.On, explorer.Enable(c.On)
	case "files", "directory":
		if s.picking {
			return nil, errors.New("a picker is already open")
		}
		s.picking = true
		s.mu.Unlock()
		paths, err := browse(c.Action == "directory")
		s.mu.Lock()
		s.picking = false
		return paths, err
	case "start":
		if err := s.start(c.Options); err != nil {
			return nil, err
		}
	case "pause", "resume", "cancel":
		if s.job == nil {
			return nil, errors.New("no active transfer")
		}
		if c.Action == "cancel" {
			s.cancel()
		} else {
			s.job.Pause(c.Action == "pause")
		}
	case "reset":
		if s.job != nil && s.job.Snapshot().Done {
			s.job = nil
			s.options = transfer.Options{}
			s.initial = explorer.Paste{}
		}
	case "status":
	default:
		return nil, errors.New("unknown command")
	}
	if s.job == nil {
		return nil, nil
	}
	return s.job.Snapshot(), nil
}

func (s *session) handler() http.Handler {
	root, _ := fs.Sub(assets, "ui")
	static := http.FileServer(http.FS(root))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'; object-src 'none'")
		if r.Host != s.host {
			http.Error(w, "unknown host", 403)
			return
		}
		if r.URL.Path != "/api" {
			if r.Method != "GET" {
				http.Error(w, "read only", 405)
				return
			}
			static.ServeHTTP(w, r)
			return
		}
		if r.Method != "POST" || r.Header.Get("Origin") != "http://"+s.host ||
			subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+s.token)) != 1 {
			http.Error(w, "invalid desktop session", 403)
			return
		}
		var cmd command
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<20)).Decode(&cmd) != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		result, err := s.command(cmd)
		if err != nil {
			http.Error(w, strings.TrimSpace(err.Error()), 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(result)
	})
}

// Closing the window must not abandon a partially written file. Let active
// transfers finish. Cancel a paused job after the user closes the window.
func (s *session) expired() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.picking || time.Since(s.seen) < 2*time.Minute {
		return false
	}
	if s.job != nil {
		stats := s.job.Snapshot()
		if !stats.Done {
			if stats.Paused {
				s.cancel()
			}
			return false
		}
	}
	return true
}

func Run(p explorer.Paste, version string) error {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	s := &session{host: listener.Addr().String(), token: rand.Text() + rand.Text(), initial: p, version: version, seen: time.Now()}
	server := http.Server{Handler: s.handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second}
	defer server.Close()
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	if err := open("http://" + s.host + "/#" + s.token); err != nil {
		return err
	}
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			return err
		case <-ticker.C:
			if s.expired() {
				return nil
			}
		}
	}
}
