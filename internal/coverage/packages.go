package coverage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/remote"
	"github.com/chinmay-sawant/own-code/internal/wsl"
)

// PackageDir says where one package of a run lives. It is the only source of
// file paths: nothing a profile names is opened unless it resolves here.
type PackageDir struct {
	Root       string // workspace folder
	ModuleDir  string // the target's ModuleDir
	ImportPath string
	Dir        string
	Files      []string // Go file base names the package compiles
}

// ListPackages asks go list, from moduleDir, where the matched packages live.
// Replacements, go.work and nested modules resolve as the go command does it.
func ListPackages(ctx context.Context, root, moduleDir string, patterns []string, tags string, env []string) ([]PackageDir, error) {
	args := []string{"list", "-e", "-json=ImportPath,Dir,GoFiles,CgoFiles"}
	if tags != "" {
		args = append(args, "-tags="+tags)
	}
	cmd := remote.CommandContext(ctx, "go", append(args, patterns...)...)
	cmd.Dir = moduleDir
	if env != nil {
		cmd.Env = append(os.Environ(), env...)
	}
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("go list in %s: %w: %s", moduleDir, err, strings.TrimSpace(stderr.String()))
	}
	toUI, err := uiPaths(moduleDir)
	if err != nil {
		return nil, err
	}
	var dirs []PackageDir
	for dec := json.NewDecoder(&out); ; {
		var p struct {
			ImportPath, Dir   string
			GoFiles, CgoFiles []string
		}
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			return dirs, nil
		} else if err != nil {
			return nil, fmt.Errorf("go list output: %w", err)
		}
		if p.Dir == "" {
			continue
		}
		dirs = append(dirs, PackageDir{
			Root: root, ModuleDir: moduleDir, ImportPath: p.ImportPath,
			Dir: toUI(p.Dir), Files: append(p.GoFiles, p.CgoFiles...),
		})
	}
}

// uiPaths maps host paths back to the form the UI uses for dir.
func uiPaths(dir string) (func(string) string, error) {
	same := func(p string) string { return p }
	if !remote.IsRemotePath(dir) {
		return same, nil
	}
	var cl *remote.Client
	var err error
	if target, _, ok := remote.ParseSSHPath(dir); ok {
		cl, err = remote.ConnectSSH(target)
	} else if distro, _, ok := wsl.ParseWSLRoot(dir); ok {
		cl, err = remote.Connect(distro)
	} else {
		return same, nil
	}
	if err != nil {
		return nil, err
	}
	return cl.UIPath, nil
}

// joinDir keeps the separator style of dir, so Windows and ssh:// paths stay
// intact whatever system the UI runs on.
func joinDir(dir, base string) string {
	sep := "/"
	if strings.Contains(dir, `\`) {
		sep = `\`
	}
	return strings.TrimRight(dir, `/\`) + sep + base
}

// Digest identifies source content. CRLF and LF text digest the same, so a
// disk file matches the editor buffer that was loaded from it.
type Digest [sha256.Size]byte

// DigestOf digests source content.
func DigestOf(content []byte) Digest { return sha256.Sum256(normalize(content)) }

func normalize(content []byte) []byte {
	return bytes.ReplaceAll(content, []byte("\r\n"), []byte("\n"))
}

// MaxSourceBytes is the largest source file that gets coverage.
const MaxSourceBytes = 16 << 20

func readSource(path string) ([]byte, error) {
	b, err := remote.ReadFileCapped(path, MaxSourceBytes+1)
	if err == nil && len(b) > MaxSourceBytes {
		err = errors.New("file is too large for coverage")
	}
	return b, err
}

// Snapshot holds the digest of every source file as it was when a run started.
type Snapshot map[string]Digest

// Capture digests the files of dirs. Call it before the run starts. Files that
// cannot be read are left out and get no coverage.
func Capture(ctx context.Context, dirs []PackageDir) (Snapshot, error) {
	s := Snapshot{}
	for _, d := range dirs {
		for _, name := range d.Files {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			path := joinDir(d.Dir, name)
			if b, err := readSource(path); err == nil {
				s[path] = DigestOf(b)
			}
		}
	}
	return s, nil
}
