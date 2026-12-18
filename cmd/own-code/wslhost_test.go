//go:build !js

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/remote"
)

// TestWSLHostBinary builds the real binary, starts it in -wsl-host and
// -remote-server modes, and drives it through the client: it proves stdout
// stays a clean protocol stream in the shipped binary.
func TestWSLHostBinary(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := filepath.Join(t.TempDir(), "own-code-host")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	for _, flagName := range []string{"-wsl-host", "-remote-server"} {
		t.Run(flagName, func(t *testing.T) {
			cmd := exec.Command(bin, flagName)
			in, _ := cmd.StdinPipe()
			out, _ := cmd.StdoutPipe()
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			cl, err := remote.NewClient(out, in, func() error { _ = in.Close(); return cmd.Wait() })
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cl.Close() }()
			dir := t.TempDir()
			if err := cl.WriteFile(dir+"/a.txt", []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			if b, err := os.ReadFile(dir + "/a.txt"); err != nil || string(b) != "x" {
				t.Fatalf("host write: %q %v", b, err)
			}
			if _, err := cl.LookPath("sh"); err != nil {
				t.Fatal(err)
			}
		})
	}
}
