//go:build windows

package benchdump

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

// stop must return promptly even while a CPU profile is mid-segment and the
// loops are busy; a hang here keeps the process alive after its window closes.
func TestStopReturnsPromptlyMidSegment(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"ops":[{"text":"x"}],"total_ops":1,"generation":1,"frame":{},"runtime":{},"stats":{}}`))
	}))
	defer srv.Close()
	stop, err := Start(context.Background(), Config{Dir: filepath.Join(t.TempDir(), "b"), BaseURL: srv.URL,
		OpsEvery: 5 * time.Millisecond, StateEvery: 5 * time.Millisecond, Segment: time.Minute, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	busy := make(chan struct{})
	go func() { // keep several threads running so the profiler has work
		for {
			select {
			case <-busy:
				return
			default:
				_ = make([]byte, 1<<16)
			}
		}
	}()
	time.Sleep(3 * time.Second)
	done := make(chan struct{})
	start := time.Now()
	go func() { stop(); close(done) }()
	select {
	case <-done:
		t.Logf("stop took %v", time.Since(start))
	case <-time.After(10 * time.Second):
		t.Fatal("stop did not return within 10s")
	}
	close(busy)
}
