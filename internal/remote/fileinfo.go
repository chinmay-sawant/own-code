package remote

import (
	"io/fs"
	"sort"
	"time"
)

// fileInfo adapts FileStat to fs.FileInfo.
type fileInfo struct{ st FileStat }

func (f fileInfo) Name() string       { return f.st.Name }
func (f fileInfo) Size() int64        { return f.st.Size }
func (f fileInfo) Mode() fs.FileMode  { return fs.FileMode(f.st.Mode) }
func (f fileInfo) ModTime() time.Time { return time.Unix(0, f.st.ModNano) }
func (f fileInfo) IsDir() bool        { return f.st.Dir }
func (f fileInfo) Sys() any           { return nil }

// dirEntry adapts FileStat to fs.DirEntry. IsDir follows the entry itself,
// like os.DirEntry: a symlink to a directory is not a directory entry.
type dirEntry struct{ fileInfo }

func (d dirEntry) IsDir() bool                { return d.st.Dir && !d.st.Link }
func (d dirEntry) Type() fs.FileMode          { return d.Mode().Type() }
func (d dirEntry) Info() (fs.FileInfo, error) { return d.fileInfo, nil }

func sortEntries(e []fs.DirEntry) {
	sort.Slice(e, func(i, j int) bool { return e[i].Name() < e[j].Name() })
}
