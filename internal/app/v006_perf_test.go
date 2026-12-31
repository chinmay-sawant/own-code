package app

// V.06: the same fixture and steps build against the tree before v0.0.5, so
// the figures compare directly. Run with OWN_CODE_V006=1.

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestV006Measure(t *testing.T) {
	if os.Getenv("OWN_CODE_V006") == "" {
		t.Skip("measurement only")
	}
	ctx := context.Background()
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	dir := t.TempDir()
	line := "// " + strings.Repeat("x", 60) + "\n"
	for i := range 400 {
		name := filepath.Join(dir, "f"+itoa(i)+".go")
		if err := os.WriteFile(name, []byte("package big\n"+strings.Repeat(line, 200)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "work.go"), []byte("package big\n"+strings.Repeat(line, 8000)), 0o600); err != nil {
		t.Fatal(err)
	}
	size := func() (n int64) {
		_ = filepath.WalkDir(config, func(_ string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				if info, err := d.Info(); err == nil {
					n += info.Size()
				}
			}
			return nil
		})
		return n
	}
	report := func(what string, samples []time.Duration) {
		slices.Sort(samples)
		t.Logf("V006 %s: n=%d median=%v p95=%v", what, len(samples), samples[len(samples)/2], samples[len(samples)*95/100])
	}
	open := func() *App {
		a, err := New(dir)
		if err != nil {
			t.Fatal(err)
		}
		a.EnableSession()
		a.Page().SetSize(1280, 800)
		if err := a.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}
		return a
	}
	var startup, typing, save, cancel []time.Duration
	for range 10 {
		start := time.Now()
		a := open()
		startup = append(startup, time.Since(start))
		a.Close()
	}
	report("startup", startup)

	a := open()
	defer a.Close()
	a.openFile("work.go")
	a.toggleEdit()
	if a.edit == nil {
		t.Fatal("not editing")
	}
	a.setSingleCursor(12, 12)
	before := size()
	for i := range 300 {
		start := time.Now()
		if err := a.onType(ctx, "a"); err != nil {
			t.Fatal(err)
		}
		if err := a.tickWatch(ctx); err != nil {
			t.Fatal(err)
		}
		if err := a.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}
		typing = append(typing, time.Since(start))
		if i%15 == 14 {
			start = time.Now()
			if !a.savePath("work.go") {
				t.Fatal("save", a.toast)
			}
			save = append(save, time.Since(start))
		}
	}
	report("keystroke", typing)
	report("save", save)
	t.Logf("V006 storage growth after 300 keys and 20 saves of a %d KiB file: %d KiB", (len(line)*8000)>>10, (size()-before)>>10)

	for range 20 {
		a.searchQuery = "no such text anywhere"
		a.runWorkspaceSearch(ctx)
		start := time.Now()
		a.cancelSearch()
		cancel = append(cancel, time.Since(start))
	}
	report("search cancel", cancel)
	status, err := os.ReadFile("/proc/self/status")
	if err == nil {
		for _, l := range strings.Split(string(status), "\n") {
			if strings.HasPrefix(l, "VmHWM") {
				t.Log("V006 peak memory " + strings.Join(strings.Fields(l)[1:], " "))
			}
		}
	}
}
