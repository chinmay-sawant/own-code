package remote

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// The functions below are drop-in replacements for their os namesakes. A path
// under \\wsl$\<distro> goes to that distro's host; anything else (and any
// path whose host cannot start) goes to the os package unchanged.

// ReadFile is os.ReadFile.
func ReadFile(path string) ([]byte, error) {
	if cl, hp, ok := routePath(path); ok {
		b, err := cl.ReadFile(hp, 0)
		return b, uiErr(err, path)
	}
	return os.ReadFile(path)
}

// ReadFileCapped reads at most max bytes.
func ReadFileCapped(path string, max int64) ([]byte, error) {
	if cl, hp, ok := routePath(path); ok {
		b, err := cl.ReadFile(hp, max)
		return b, uiErr(err, path)
	}
	fh, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = fh.Close() }()
	return readAllLimit(fh, max)
}

// WriteFile is os.WriteFile.
func WriteFile(path string, data []byte, perm fs.FileMode) error {
	if cl, hp, ok := routePath(path); ok {
		return uiErr(cl.WriteFile(hp, data, perm), path)
	}
	return os.WriteFile(path, data, perm)
}

// Stat is os.Stat.
func Stat(path string) (fs.FileInfo, error) {
	if cl, hp, ok := routePath(path); ok {
		fi, err := cl.Stat(hp)
		return fi, uiErr(err, path)
	}
	return os.Stat(path)
}

// Lstat is os.Lstat.
func Lstat(path string) (fs.FileInfo, error) {
	if cl, hp, ok := routePath(path); ok {
		fi, err := cl.Lstat(hp)
		return fi, uiErr(err, path)
	}
	return os.Lstat(path)
}

// ReadDir is os.ReadDir.
func ReadDir(path string) ([]fs.DirEntry, error) {
	if cl, hp, ok := routePath(path); ok {
		e, err := cl.ReadDir(hp)
		return e, uiErr(err, path)
	}
	return os.ReadDir(path)
}

// Rename is os.Rename. Both paths must live on the same host.
func Rename(oldpath, newpath string) error {
	c1, h1, ok1 := routePath(oldpath)
	c2, h2, ok2 := routePath(newpath)
	switch {
	case ok1 && ok2 && c1 == c2:
		return uiErr(c1.Rename(h1, h2), oldpath)
	case ok1 || ok2:
		return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: errCrossHost}
	}
	return os.Rename(oldpath, newpath)
}

var errCrossHost = errors.New("cannot rename across the Windows/WSL boundary")

// Remove is os.Remove.
func Remove(path string) error {
	if cl, hp, ok := routePath(path); ok {
		return uiErr(cl.Remove(hp), path)
	}
	return os.Remove(path)
}

// RemoveAll is os.RemoveAll.
func RemoveAll(path string) error {
	if cl, hp, ok := routePath(path); ok {
		return uiErr(cl.RemoveAll(hp), path)
	}
	return os.RemoveAll(path)
}

// MkdirAll is os.MkdirAll.
func MkdirAll(path string, perm fs.FileMode) error {
	if cl, hp, ok := routePath(path); ok {
		return uiErr(cl.MkdirAll(hp, perm), path)
	}
	return os.MkdirAll(path, perm)
}

// uiErr shows the UI path in a PathError instead of the host path.
func uiErr(err error, uiPath string) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return &fs.PathError{Op: pe.Op, Path: uiPath, Err: pe.Err}
	}
	return err
}

func readAllLimit(r interface{ Read([]byte) (int, error) }, max int64) ([]byte, error) {
	var out []byte
	buf := make([]byte, 32<<10)
	for max <= 0 || int64(len(out)) < max {
		n, err := r.Read(buf)
		out = append(out, buf[:n]...)
		if err != nil {
			if err == io.EOF {
				break
			}
			return out, err
		}
	}
	if max > 0 && int64(len(out)) > max {
		out = out[:max]
	}
	return out, nil
}

// EvalSymlinks is filepath.EvalSymlinks; on a WSL path the host resolves the
// links, since Windows cannot follow Linux absolute symlinks.
func EvalSymlinks(path string) (string, error) {
	if cl, hp, ok := routePath(path); ok {
		real, err := cl.EvalSymlinks(hp)
		if err != nil {
			return "", uiErr(err, path)
		}
		return cl.UIPath(real), nil
	}
	return filepath.EvalSymlinks(path)
}

// Chmod is os.Chmod.
func Chmod(path string, mode fs.FileMode) error {
	if cl, hp, ok := routePath(path); ok {
		return uiErr(cl.Chmod(hp, mode), path)
	}
	return os.Chmod(path, mode)
}

// WriteFileAtomic writes data to a sibling temp file and renames it over path,
// so a reader never sees a half-written file. mode applies to the result.
func WriteFileAtomic(path string, data []byte, mode fs.FileMode) error {
	dir := filepath.Dir(path)
	if IsRemotePath(path) {
		tmp := filepath.Join(dir, fmt.Sprintf(".own-code-tmp-%d-%d", os.Getpid(), time.Now().UnixNano()))
		if err := WriteFile(tmp, data, mode); err != nil {
			return err
		}
		if err := Chmod(tmp, mode); err != nil {
			_ = Remove(tmp)
			return err
		}
		if err := Rename(tmp, path); err != nil {
			_ = Remove(tmp)
			return err
		}
		return nil
	}
	f, err := os.CreateTemp(dir, ".own-code-tmp-*")
	if err != nil {
		return err
	}
	name := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Chmod(name, mode); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

// WalkDir is filepath.WalkDir over local or WSL paths, in lexical order.
func WalkDir(root string, fn fs.WalkDirFunc) error {
	if !IsRemotePath(root) {
		return filepath.WalkDir(root, fn)
	}
	info, err := Lstat(root)
	if err != nil {
		err = fn(root, nil, err)
	} else {
		err = walkDir(root, dirEntry{fileInfo{statOfInfo(info)}}, fn)
	}
	if errors.Is(err, fs.SkipDir) || errors.Is(err, fs.SkipAll) {
		return nil
	}
	return err
}

func statOfInfo(info fs.FileInfo) FileStat {
	return FileStat{Name: info.Name(), Size: info.Size(), Mode: uint32(info.Mode()), ModNano: info.ModTime().UnixNano(), Dir: info.IsDir(), Link: info.Mode()&fs.ModeSymlink != 0}
}

func walkDir(path string, d fs.DirEntry, fn fs.WalkDirFunc) error {
	if err := fn(path, d, nil); err != nil || !d.IsDir() {
		if errors.Is(err, fs.SkipDir) && d.IsDir() {
			err = nil
		}
		return err
	}
	ents, err := ReadDir(path)
	if err != nil {
		err = fn(path, d, err)
		if err != nil {
			if errors.Is(err, fs.SkipDir) {
				err = nil
			}
			return err
		}
	}
	for _, e := range ents {
		if err := walkDir(filepath.Join(path, e.Name()), e, fn); err != nil {
			if errors.Is(err, fs.SkipDir) {
				break
			}
			return err
		}
	}
	return nil
}
