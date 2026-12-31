//go:build !windows

package coverage

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/remote"
	"github.com/chinmay-sawant/own-code/internal/testexplorer"
)

// 7.02: a profile written on an SSH host is allocated, read back, mapped to
// ssh:// sources and removed. The host is served from this process.
func TestCoverageOverSSH(t *testing.T) {
	previous := remote.DialSSH
	t.Cleanup(func() { remote.CloseAll(); remote.DialSSH = previous })
	remote.DialSSH = func(target string) (*remote.Client, error) {
		cr, sw := io.Pipe()
		sr, cw := io.Pipe()
		go func() {
			_ = remote.Serve(sr, sw)
			_ = sw.Close()
		}()
		client, err := remote.NewClient(cr, cw, cw.Close)
		if client != nil {
			client.SSHTarget = target
		}
		return client, err
	}
	dir := t.TempDir()
	for name, body := range map[string]string{
		"go.mod":    "module far\n\ngo 1.22\n",
		"a.go":      "package far\n\nfunc A() int {\n\treturn 1\n}\n",
		"a_test.go": "package far\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { A() }\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	root := "ssh://tests.invalid" + dir
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dirs, err := ListPackages(ctx, root, root, []string{"./..."}, "", nil)
	if err != nil || len(dirs) != 1 || dirs[0].Dir != root {
		t.Fatalf("packages = %+v, %v", dirs, err)
	}
	artifact, err := store.Allocate(ctx, 1, root, root)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := Capture(ctx, dirs)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, "go", "test", "-coverprofile", artifact.Path, "./...")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	data, err := artifact.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	target := testexplorer.Target{Root: root, ModuleDir: root}
	b := NewBuilder(testexplorer.RunSpec{ID: 1, Targets: []testexplorer.Target{target}}, dirs, snapshot)
	if err := b.Add(target, profile); err != nil {
		t.Fatal(err)
	}
	report, err := b.Report(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if f := report.File(root, root+"/a.go"); f == nil || f.Total != (Ratio{1, 1}) {
		t.Fatalf("report = %+v unresolved %v", report.Total, report.Unresolved)
	}
	if err := artifact.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(artifact.Path); !os.IsNotExist(err) {
		t.Fatalf("profile left on the host: %v", err)
	}
}
