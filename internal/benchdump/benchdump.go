// Package benchdump records what a benchmarking run of the desktop app did:
// every distinct display list, rolling pprof CPU and heap profiles, and a
// periodic frame/runtime sample. It is opt-in (the -bench flag) and, in the
// app, writes only to the Windows Downloads folder (see DefaultDir).
//
// The display list is read through the debug listener that an
// `ownframe_debug` build serves on loopback, because that listener reads an
// immutable snapshot published by the window thread. Reading the page's
// display directly from another goroutine is not safe.
package benchdump

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime/pprof"
	"sync"
	"time"
)

// Config selects where the recorder writes and how often it samples. Zero
// values take the defaults noted per field.
type Config struct {
	// Dir receives every file. It is created if missing.
	Dir string
	// BaseURL is the debug listener, for example "http://127.0.0.1:8145".
	BaseURL string
	// OpsEvery is how often the display list is read (default 500ms, the
	// rate the window publishes snapshots).
	OpsEvery time.Duration
	// StateEvery is the frame/runtime sample period (default 5s).
	StateEvery time.Duration
	// Segment is the length of one CPU profile (default 60s).
	Segment time.Duration
	// NoCPU skips the pprof CPU profiles (heap profiles still run). Go's
	// CPU profiler suspends threads on Windows, so this isolates its cost.
	NoCPU bool
	// MaxOpsBytes stops the ops file growing past this size (default 1 GiB).
	MaxOpsBytes int64
	// Logf receives progress and errors (default: a line on stderr).
	Logf func(format string, args ...any)
}

func (c *Config) defaults() {
	if c.OpsEvery <= 0 {
		c.OpsEvery = 500 * time.Millisecond
	}
	if c.StateEvery <= 0 {
		c.StateEvery = 5 * time.Second
	}
	if c.Segment <= 0 {
		c.Segment = time.Minute
	}
	if c.MaxOpsBytes <= 0 {
		c.MaxOpsBytes = 1 << 30
	}
	if c.Logf == nil {
		c.Logf = func(format string, args ...any) { fmt.Fprintf(os.Stderr, format+"\n", args...) }
	}
}

// maxBody bounds one HTTP response so a bad listener cannot exhaust memory.
const maxBody = 64 << 20

// Start begins recording and returns a stop function that ends every loop,
// finishes the open CPU profile and closes the files. It fails only when the
// directory or a file cannot be created; an unreachable listener is retried.
func Start(ctx context.Context, cfg Config) (stop func(), err error) {
	cfg.defaults()
	if cfg.Dir == "" || cfg.BaseURL == "" {
		return nil, fmt.Errorf("benchdump: Dir and BaseURL are required")
	}
	if err := os.MkdirAll(cfg.Dir, 0o755); err != nil {
		return nil, fmt.Errorf("benchdump: %w", err)
	}
	opsFile, err := os.Create(filepath.Join(cfg.Dir, "ops.jsonl"))
	if err != nil {
		return nil, fmt.Errorf("benchdump: %w", err)
	}
	stateFile, err := os.Create(filepath.Join(cfg.Dir, "frames.jsonl"))
	if err != nil {
		_ = opsFile.Close()
		return nil, fmt.Errorf("benchdump: %w", err)
	}

	ctx, cancel := context.WithCancel(ctx)
	r := &recorder{cfg: cfg, client: &http.Client{Timeout: 10 * time.Second}, started: time.Now()}
	var wg sync.WaitGroup
	wg.Add(3)
	go func() { defer wg.Done(); r.opsLoop(ctx, opsFile) }()
	go func() { defer wg.Done(); r.stateLoop(ctx, stateFile) }()
	go func() { defer wg.Done(); r.profileLoop(ctx) }()
	cfg.Logf("benchdump: recording to %s", cfg.Dir)

	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			wg.Wait()
			_ = opsFile.Close()
			_ = stateFile.Close()
		})
	}, nil
}

type recorder struct {
	cfg     Config
	client  *http.Client
	started time.Time
}

// get reads one debug route into memory.
func (r *recorder) get(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.cfg.BaseURL+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", path, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBody))
}

// sleep waits d or until ctx ends; it reports whether to keep going.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// startupGrace is how long after Start a failed read stays unlogged: the
// debug listener comes up a moment after the recorder, so the first requests
// are refused even in a correct build.
const startupGrace = 10 * time.Second

// failures throttles the error log of a loop to one line per 30 seconds and
// stays quiet during the startup grace.
type failures struct{ last time.Time }

func (f *failures) log(started time.Time, logf func(string, ...any), what string, err error) {
	if time.Since(started) < startupGrace || time.Since(f.last) < 30*time.Second {
		return
	}
	f.last = time.Now()
	logf("benchdump: %s: %v (is this an -tags ownframe_debug build?)", what, err)
}

// opsLoop appends one JSON line per distinct display list.
func (r *recorder) opsLoop(ctx context.Context, f *os.File) {
	w := bufio.NewWriter(f)
	var (
		last    uint64
		seq     int
		written int64
		fail    failures
	)
	for {
		body, err := r.get(ctx, "/debug/ops/all")
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			fail.log(r.started, r.cfg.Logf, "ops", err)
		} else if sum, rec, ok := r.opsRecord(body, seq+1); ok && sum != last {
			if written+int64(len(rec)) > r.cfg.MaxOpsBytes {
				r.cfg.Logf("benchdump: ops file reached %d bytes, no more display lists will be written", written)
				return
			}
			last = sum
			seq++
			n, _ := w.Write(rec)
			written += int64(n)
			_ = w.Flush() // a killed app must not lose the list it was lagging on
		}
		if !sleep(ctx, r.cfg.OpsEvery) {
			return
		}
	}
}

// opsRecord wraps one /debug/ops/all body as a line and hashes only the ops,
// so an unchanged list is skipped even though the surrounding fields move.
func (r *recorder) opsRecord(body []byte, seq int) (uint64, []byte, bool) {
	var in struct {
		Ops    json.RawMessage `json:"ops"`
		Total  int             `json:"total_ops"`
		Counts map[string]int  `json:"counts"`
	}
	if err := json.Unmarshal(body, &in); err != nil || len(in.Ops) == 0 {
		return 0, nil, false
	}
	h := fnv.New64a()
	_, _ = h.Write(in.Ops)
	sum := h.Sum64()
	rec, err := json.Marshal(struct {
		Seq    int             `json:"seq"`
		Time   time.Time       `json:"time"`
		Hash   string          `json:"hash"`
		Total  int             `json:"total_ops"`
		Counts map[string]int  `json:"counts"`
		Ops    json.RawMessage `json:"ops"`
	}{seq, time.Now(), fmt.Sprintf("%016x", sum), in.Total, in.Counts, in.Ops})
	if err != nil {
		return 0, nil, false
	}
	return sum, append(rec, '\n'), true
}

// stateLoop appends one small frame/runtime sample per period. The full
// /debug/state also lists every box (over a megabyte), which is dropped.
func (r *recorder) stateLoop(ctx context.Context, f *os.File) {
	w := bufio.NewWriter(f)
	var fail failures
	for {
		body, err := r.get(ctx, "/debug/state")
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			fail.log(r.started, r.cfg.Logf, "state", err)
		} else {
			var in struct {
				Generation uint64          `json:"generation"`
				Stats      json.RawMessage `json:"stats"`
				Ops        json.RawMessage `json:"ops"`
				Runtime    json.RawMessage `json:"runtime"`
				Frame      json.RawMessage `json:"frame"`
			}
			if json.Unmarshal(body, &in) == nil {
				rec, _ := json.Marshal(struct {
					Time       time.Time       `json:"time"`
					Generation uint64          `json:"generation"`
					Frame      json.RawMessage `json:"frame"`
					Runtime    json.RawMessage `json:"runtime"`
					Stats      json.RawMessage `json:"stats"`
					Ops        json.RawMessage `json:"ops"`
				}{time.Now(), in.Generation, in.Frame, in.Runtime, in.Stats, in.Ops})
				_, _ = w.Write(append(rec, '\n'))
				_ = w.Flush()
			}
		}
		if !sleep(ctx, r.cfg.StateEvery) {
			return
		}
	}
}

// profileLoop writes cpu-NNN.pprof and heap-NNN.pprof for each segment. The
// CPU profile of a segment cut short by stop is still written and valid.
func (r *recorder) profileLoop(ctx context.Context) {
	for i := 1; ; i++ {
		if r.cfg.NoCPU {
			more := sleep(ctx, r.cfg.Segment)
			r.writeHeap(i)
			if !more {
				return
			}
			continue
		}
		cpu, err := os.Create(filepath.Join(r.cfg.Dir, fmt.Sprintf("cpu-%03d.pprof", i)))
		if err != nil {
			r.cfg.Logf("benchdump: cpu profile: %v", err)
			return
		}
		if err := pprof.StartCPUProfile(cpu); err != nil {
			// Another profile (for example /debug/pprof/profile) is running.
			_ = cpu.Close()
			_ = os.Remove(cpu.Name())
			r.cfg.Logf("benchdump: cpu profile: %v", err)
			if !sleep(ctx, 5*time.Second) {
				return
			}
			continue
		}
		more := sleep(ctx, r.cfg.Segment)
		pprof.StopCPUProfile()
		_ = cpu.Close()
		r.writeHeap(i)
		if !more {
			return
		}
	}
}

func (r *recorder) writeHeap(i int) {
	f, err := os.Create(filepath.Join(r.cfg.Dir, fmt.Sprintf("heap-%03d.pprof", i)))
	if err != nil {
		r.cfg.Logf("benchdump: heap profile: %v", err)
		return
	}
	defer func() { _ = f.Close() }()
	if err := pprof.Lookup("heap").WriteTo(f, 0); err != nil {
		r.cfg.Logf("benchdump: heap profile: %v", err)
	}
}
