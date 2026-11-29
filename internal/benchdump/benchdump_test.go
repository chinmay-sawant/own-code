package benchdump

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func lines(t *testing.T, path string) []map[string]any {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []map[string]any
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("bad line %q: %v", sc.Text(), err)
		}
		out = append(out, m)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRecorderWritesOnlyChangedDisplayLists(t *testing.T) {
	var version atomic.Int32
	version.Store(1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/debug/ops/all":
			fmt.Fprintf(w, `{"ops":[{"index":0,"kind":"text","text":"v%d"}],"total_ops":1,"counts":{"text":1}}`, version.Load())
		case "/debug/state":
			fmt.Fprint(w, `{"generation":7,"frame":{"p95_ns":1},"runtime":{},"stats":{},"ops":{"total":1},"boxes":[1,2,3]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := filepath.Join(t.TempDir(), "bench")
	stop, err := Start(context.Background(), Config{
		Dir: dir, BaseURL: srv.URL, OpsEvery: 10 * time.Millisecond,
		StateEvery: 10 * time.Millisecond, Segment: 50 * time.Millisecond, Logf: t.Logf,
	})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond) // the same list many times: one record
	version.Store(2)
	time.Sleep(150 * time.Millisecond)
	stop()
	stop() // idempotent

	ops := lines(t, filepath.Join(dir, "ops.jsonl"))
	if len(ops) != 2 {
		t.Fatalf("want 2 distinct display lists, got %d", len(ops))
	}
	if ops[0]["hash"] == ops[1]["hash"] || ops[1]["seq"].(float64) != 2 {
		t.Fatalf("records not distinct/sequenced: %v %v", ops[0]["hash"], ops[1]["hash"])
	}
	frames := lines(t, filepath.Join(dir, "frames.jsonl"))
	if len(frames) == 0 || frames[0]["generation"].(float64) != 7 {
		t.Fatalf("frame samples missing: %v", frames)
	}
	if _, has := frames[0]["boxes"]; has {
		t.Fatal("boxes must be dropped from frame samples")
	}
	for _, name := range []string{"cpu-001.pprof", "heap-001.pprof"} {
		if st, err := os.Stat(filepath.Join(dir, name)); err != nil || st.Size() == 0 {
			t.Fatalf("%s missing or empty: %v", name, err)
		}
	}
}

func TestOpsFileIsCapped(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"ops":[{"text":"%d"}],"total_ops":1}`, n.Add(1))
	}))
	defer srv.Close()
	dir := t.TempDir()
	stop, err := Start(context.Background(), Config{
		Dir: dir, BaseURL: srv.URL, OpsEvery: 5 * time.Millisecond, StateEvery: time.Hour,
		Segment: time.Hour, MaxOpsBytes: 400, Logf: t.Logf,
	})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	stop()
	st, _ := os.Stat(filepath.Join(dir, "ops.jsonl"))
	if st.Size() > 400 {
		t.Fatalf("ops.jsonl is %d bytes, cap is 400", st.Size())
	}
}

func TestStartRequiresDirAndURL(t *testing.T) {
	if _, err := Start(context.Background(), Config{}); err == nil {
		t.Fatal("want an error without Dir and BaseURL")
	}
}

func TestStartupFailuresAreNotLogged(t *testing.T) {
	var f failures
	var got []string
	logf := func(format string, args ...any) { got = append(got, fmt.Sprintf(format, args...)) }
	f.log(time.Now(), logf, "ops", fmt.Errorf("refused"))
	if len(got) != 0 {
		t.Fatalf("logged during the startup grace: %v", got)
	}
	f.log(time.Now().Add(-startupGrace-time.Second), logf, "ops", fmt.Errorf("refused"))
	f.log(time.Now().Add(-startupGrace-time.Second), logf, "ops", fmt.Errorf("refused"))
	if len(got) != 1 {
		t.Fatalf("want one throttled line after the grace, got %d: %v", len(got), got)
	}
}
