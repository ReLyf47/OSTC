package desktop

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"notteracopy/internal/transfer"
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
