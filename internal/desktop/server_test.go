package desktop

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ostc/internal/transfer"
)

func TestSession(t *testing.T) {
	s := &session{host: "127.0.0.1:40001", token: "test-session"}
	handler := s.handler()
	request := func(cmd command, host, origin, key string, want int) transfer.Stats {
		t.Helper()
		body, err := json.Marshal(cmd)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "http://"+host+"/api", bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("Origin", "http://"+origin)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s returned %d (%s)", cmd.Action, w.Code, w.Body)
		}
		var stats transfer.Stats
		if want == 200 {
			if err := json.NewDecoder(w.Body).Decode(&stats); err != nil {
				t.Fatal(err)
			}
		}
		return stats
	}
	root := t.TempDir()
	src, dst := filepath.Join(root, "source.dat"), filepath.Join(root, "out")
	if err := os.WriteFile(src, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	start := command{Action: "start", Options: transfer.Options{Sources: []string{src}, Destination: dst, Verify: true}}
	request(start, s.host, s.host, "", 403)
	request(start, s.host, "example.org", s.token, 403)
	request(start, "example.org", s.host, s.token, 403)
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatal("unauthorized transfer")
	}
	request(start, s.host, s.host, s.token, 200)
	deadline := time.Now().Add(15 * time.Second)
	for {
		state := request(command{Action: "status"}, s.host, s.host, s.token, 200)
		if state.Done {
			if state.Bytes != 5 || state.Files != 1 || state.Failed != 0 {
				t.Fatalf("bad status %+v", state)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timeout")
		}
		time.Sleep(time.Millisecond)
	}
	if data, err := os.ReadFile(filepath.Join(dst, "source.dat")); err != nil || string(data) != "hello" {
		t.Fatal("incorrect destination")
	}
	request(command{Action: "reset"}, s.host, s.host, s.token, 200)
	if s.job != nil {
		t.Fatal("job was not cleared")
	}
}

func TestConflictAndClose(t *testing.T) {
	s := &session{}
	src := filepath.Join(t.TempDir(), "file.txt")
	// Compare the reported name with the long path, even for an 8.3 TEMP.
	dst, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	original, copyName := filepath.Join(dst, "file.txt"), filepath.Join(dst, "file (2).txt")
	for path, data := range map[string]string{src: "new", original: "old"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(c command) any {
		t.Helper()
		v, err := s.command(c)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	start := command{Action: "start", Options: transfer.Options{Sources: []string{src}, Destination: dst, Conflict: "ask"}}
	run(start)
	defer s.cancel()
	deadline := time.Now().Add(10 * time.Second)
	for {
		v := run(command{Action: "status"}).(state)
		if v.Prompt != nil {
			decision := command{Action: "resolve", ID: v.Prompt.ID, Decision: transfer.Decision{Action: "keep"}}
			run(decision)
			if _, err := s.command(decision); err == nil {
				t.Fatal("accepted a duplicate decision")
			}
		}
		if v.Done {
			if v.Failed != 0 || v.Skipped != 0 || v.Written != 1 {
				t.Fatalf("unexpected stats: %+v", v)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("conflict did not resolve")
		}
		time.Sleep(time.Millisecond)
	}
	entries := run(command{Action: "rows"}).([]transfer.Entry)
	if len(entries) != 1 || entries[0].Destination != copyName {
		t.Fatalf("missing file report: %+v", entries)
	}
	for path, data := range map[string]string{copyName: "new", original: "old"} {
		if got, err := os.ReadFile(path); err != nil || string(got) != data {
			t.Fatalf("unexpected content at %s: %s, %v", path, got, err)
		}
	}
	if _, err := s.command(start); err == nil {
		t.Fatal("accepted a duplicate start")
	}
	run(command{Action: "closed"})
	if s.closed.IsZero() || s.expired() {
		t.Fatal("missing grace period after close")
	}
	s.closed = time.Now().Add(-3 * time.Second)
	if !s.expired() {
		t.Fatal("session didn't end after close")
	}
}
