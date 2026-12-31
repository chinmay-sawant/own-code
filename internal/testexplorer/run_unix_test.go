//go:build !windows

package testexplorer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/remote"
)

func alive(pid int) bool {
	if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		return false
	}
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ESRCH)
	}
	return !strings.Contains(string(stat), ") Z ")
}

// overSSH serves ssh:// paths from this process, so host execution runs for
// real without a network.
func overSSH(t *testing.T) {
	t.Helper()
	previous := remote.DialSSH
	t.Cleanup(func() { remote.CloseAll(); remote.DialSSH = previous })
	remote.DialSSH = func(target string) (*remote.Client, error) {
		cr, sw := io.Pipe()
		sr, cw := io.Pipe()
		go func() {
			_ = remote.Serve(sr, sw)
			_ = sw.Close()
		}()
		cl, err := remote.NewClient(cr, cw, cw.Close)
		if cl != nil {
			cl.SSHTarget = target
		}
		return cl, err
	}
}

func TestRunOverSSH(t *testing.T) {
	overSSH(t)
	dir := runTree(t, map[string]string{
		"go.mod":      "module far\n\ngo 1.24\n",
		"p/p_test.go": "package p\nimport \"testing\"\nfunc TestFar(t *testing.T) { t.Error(\"over there\") }\n",
	})
	root := "ssh://tests.invalid" + dir
	cat := Discover(context.Background(), []string{root}, DiscoverOptions{})
	var r Runner
	s := runAll(t, &r, cat, plan(t, cat, ScopeModule, Selection{Dir: root}))
	got := byName(s.Results)["far/p TestFar"]
	want := Position{File: root + "/p/p_test.go", Line: 3}
	if got.Status != StatusFailed || len(got.Failures) == 0 || got.Failures[0] != want || s.Spec.SourceRevision == "" {
		t.Fatalf("snapshot = %+v", s)
	}
}

func TestRunCancelKillsProcessTreeAndSupersede(t *testing.T) {
	for _, host := range []string{"local", "ssh"} {
		t.Run(host, func(t *testing.T) {
			prefix := ""
			if host == "ssh" {
				overSSH(t)
				prefix = "ssh://tests.invalid"
			}
			cancelAndSupersede(t, prefix)
		})
	}
}

func cancelAndSupersede(t *testing.T, prefix string) {
	pids := filepath.Join(t.TempDir(), "pids")
	root := runTree(t, map[string]string{
		"go.mod": "module slow\n\ngo 1.24\n",
		"slow_test.go": `package slow

import (
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestSlow(t *testing.T) {
	child := exec.Command("sleep", "120")
	child.Stdout = os.Stdout
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(` + strconv.Quote(pids+".tmp") + `, []byte(fmt.Sprint(os.Getpid(), " ", child.Process.Pid)), 0o644)
	os.Rename(` + strconv.Quote(pids+".tmp") + `, ` + strconv.Quote(pids) + `)
	time.Sleep(2 * time.Minute)
}

func TestQuick(t *testing.T) {}
`,
	})
	target := Target{Root: prefix + root, ModuleDir: prefix + root, ModulePath: "slow", Patterns: []string{"."}, Run: "^TestSlow$"}
	var r Runner
	var notified atomic.Int64
	start := func() (*Run, []int) {
		_ = os.Remove(pids)
		run := r.Start(context.Background(), Catalog{}, RunSpec{Targets: []Target{target}}, func() { notified.Add(1) })
		for deadline := time.Now().Add(2 * time.Minute); ; time.Sleep(50 * time.Millisecond) {
			if b, err := os.ReadFile(pids); err == nil {
				var a, b2 int
				if _, err := fmt.Sscan(string(b), &a, &b2); err != nil {
					t.Fatal(err)
				}
				return run, []int{a, b2}
			}
			if time.Now().After(deadline) || run.Snapshot().Done {
				run.Cancel()
				t.Fatalf("test never started: %+v", run.Snapshot())
			}
		}
	}
	check := func(run *Run, procs []int) {
		t.Helper()
		select {
		case <-run.Done():
		case <-time.After(30 * time.Second):
			t.Fatal("canceled run did not finish")
		}
		for _, pid := range procs {
			stillAlive := pid != 0 && alive(pid)
			for i := 0; stillAlive && i < 100; i++ {
				time.Sleep(20 * time.Millisecond)
				stillAlive = alive(pid)
			}
			if pid == 0 || stillAlive {
				t.Errorf("process %d survived", pid)
			}
		}
		s := run.Snapshot()
		got := byName(s.Results)
		if !s.Canceled || got["slow TestSlow"].Status != StatusCanceled || got["slow "].Status != StatusCanceled {
			t.Errorf("snapshot = %+v", s)
		}
	}

	run, procs := start()
	if got := byName(run.Snapshot().Results); got["slow TestSlow"].Status != StatusRunning && len(got) != 0 {
		t.Errorf("while running = %+v", got)
	}
	run.Cancel()
	check(run, procs)

	old, procs := start()
	quick := target
	quick.Run = "^TestQuick$"
	next := r.Start(context.Background(), Catalog{}, RunSpec{Targets: []Target{quick}}, nil)
	before := notified.Load()
	check(old, procs)
	<-next.Done()
	if notified.Load() > before+1 { // at most one in flight when superseded
		t.Error("superseded run kept notifying")
	}
	if r.Current() != next || byName(next.Snapshot().Results)["slow TestQuick"].Status != StatusPassed {
		t.Errorf("next = %+v", next.Snapshot())
	}
}
