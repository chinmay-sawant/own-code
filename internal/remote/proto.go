// Package remote lets a Windows UI process drive a headless own-code host
// running inside a WSL distro. The host owns Linux paths and every workspace
// tool (files, git, search, language servers, file watching, terminals); the
// UI only renders. They talk over the stdio of `wsl.exe -d <distro> -- own-code
// -wsl-host`, the same client/server split VS Code Remote WSL uses. No WSLg
// is involved: the window and GPU rendering stay on Windows.
//
// The UI keeps workspace paths in their \\wsl$\<distro>\... form so ordinary
// path manipulation keeps working; the vfs functions in this package translate
// at the boundary and route the I/O to the right host. Local paths pass
// straight through to the os package.
package remote

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

// ProtocolVersion is bumped whenever the wire format changes incompatibly.
const ProtocolVersion = 1

const (
	maxHeaderBytes = 4 << 20
	maxBodyBytes   = 256 << 20
	// chunkBytes is the largest body the stream ops send in one frame.
	chunkBytes = 32 << 10
)

// Op names. Unary ops get exactly one reply frame with Fin set. Stream ops
// (proc.start, watch.start) get an acknowledgement and then Out/Event frames
// until a frame with Fin.
const (
	OpHello       = "hello"
	OpRead        = "fs.read"
	OpWrite       = "fs.write"
	OpStat        = "fs.stat"
	OpLstat       = "fs.lstat"
	OpReadDir     = "fs.readdir"
	OpRename      = "fs.rename"
	OpRemove      = "fs.remove"
	OpRemoveAll   = "fs.removeall"
	OpMkdirAll    = "fs.mkdirall"
	OpLookPath    = "lookpath"
	OpEvalLinks   = "fs.evalsymlinks"
	OpChmod       = "fs.chmod"
	OpProcStart   = "proc.start"
	OpProcIn      = "proc.in"
	OpProcCloseIn = "proc.closein"
	OpProcResize  = "proc.resize"
	OpProcKill    = "proc.kill"
	OpProcOut     = "proc.out"
	OpWatchStart  = "watch.start"
	OpWatchAdd    = "watch.add"
	OpWatchRemove = "watch.remove"
	OpWatchClose  = "watch.close"
	OpWatchEvent  = "watch.event"
	OpWatchError  = "watch.error"
)

// Frame is the wire envelope: a JSON header plus an optional raw body.
type Frame struct {
	ID   uint64          `json:"id"`
	Op   string          `json:"op,omitempty"`
	Args json.RawMessage `json:"a,omitempty"`
	Err  string          `json:"err,omitempty"`
	Code string          `json:"code,omitempty"`
	Fin  bool            `json:"fin,omitempty"`
	Body []byte          `json:"-"`
}

// Error codes carried in Frame.Code so the client can rebuild sentinel errors.
const (
	CodeNotExist   = "notexist"
	CodeExist      = "exist"
	CodePermission = "permission"
	CodeNotEmpty   = "notempty"
	CodeOverflow   = "overflow"
)

// codec reads and writes frames. Writes are serialized; reads are expected
// from a single goroutine.
type codec struct {
	r  *bufio.Reader
	w  io.Writer
	wm sync.Mutex
}

func newCodec(r io.Reader, w io.Writer) *codec {
	return &codec{r: bufio.NewReaderSize(r, 64<<10), w: w}
}

func (c *codec) write(f *Frame) error {
	hdr, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if len(f.Body) > maxBodyBytes {
		return fmt.Errorf("remote: body of %d bytes exceeds limit", len(f.Body))
	}
	var pre [8]byte
	binary.BigEndian.PutUint32(pre[0:4], uint32(len(hdr)))
	binary.BigEndian.PutUint32(pre[4:8], uint32(len(f.Body)))
	c.wm.Lock()
	defer c.wm.Unlock()
	buf := make([]byte, 0, len(pre)+len(hdr)+len(f.Body))
	buf = append(buf, pre[:]...)
	buf = append(buf, hdr...)
	buf = append(buf, f.Body...)
	_, err = c.w.Write(buf)
	return err
}

func (c *codec) read() (*Frame, error) {
	var pre [8]byte
	if _, err := io.ReadFull(c.r, pre[:]); err != nil {
		return nil, err
	}
	hl := binary.BigEndian.Uint32(pre[0:4])
	bl := binary.BigEndian.Uint32(pre[4:8])
	if hl > maxHeaderBytes || bl > maxBodyBytes {
		return nil, errors.New("remote: oversized frame")
	}
	hdr := make([]byte, hl)
	if _, err := io.ReadFull(c.r, hdr); err != nil {
		return nil, err
	}
	f := &Frame{}
	if err := json.Unmarshal(hdr, f); err != nil {
		return nil, fmt.Errorf("remote: bad frame header: %w", err)
	}
	if bl > 0 {
		f.Body = make([]byte, bl)
		if _, err := io.ReadFull(c.r, f.Body); err != nil {
			return nil, err
		}
	}
	return f, nil
}

func mustArgs(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// Request and reply payloads.
type (
	// HelloReply is the first frame a host sends.
	HelloReply struct {
		Version int    `json:"version"`
		OS      string `json:"os"`
		Home    string `json:"home"`
		Distro  string `json:"distro,omitempty"`
	}
	pathArgs struct {
		Path string `json:"path"`
		Max  int64  `json:"max,omitempty"`
		Perm uint32 `json:"perm,omitempty"`
	}
	twoPathArgs struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	// FileStat is the wire form of fs.FileInfo.
	FileStat struct {
		Name    string `json:"name"`
		Size    int64  `json:"size"`
		Mode    uint32 `json:"mode"`
		ModNano int64  `json:"mod"`
		Dir     bool   `json:"dir"`
		Link    bool   `json:"link,omitempty"`
		// LinkDir reports that a symlink resolves to a directory.
		LinkDir bool `json:"linkdir,omitempty"`
	}
	procArgs struct {
		Argv []string `json:"argv"`
		Dir  string   `json:"dir,omitempty"`
		Env  []string `json:"env,omitempty"`
		PTY  bool     `json:"pty,omitempty"`
		Cols int      `json:"cols,omitempty"`
		Rows int      `json:"rows,omitempty"`
		// Merge routes stderr into stdout (CombinedOutput semantics).
		Merge bool `json:"merge,omitempty"`
		// NoStdin gives the process an empty stdin instead of a pipe.
		NoStdin bool `json:"nostdin,omitempty"`
	}
	procOut struct {
		Stream int `json:"s"` // 1 stdout, 2 stderr
	}
	procExit struct {
		Exit int    `json:"exit"`
		Msg  string `json:"msg,omitempty"`
	}
	resizeArgs struct {
		Cols int `json:"cols"`
		Rows int `json:"rows"`
	}
	watchArgs struct {
		Watch uint64 `json:"watch,omitempty"`
		Path  string `json:"path,omitempty"`
		Buf   int    `json:"buf,omitempty"`
	}
	watchEvent struct {
		Path string `json:"path"`
		Op   uint32 `json:"op"`
	}
	lookArgs struct {
		Name string `json:"name"`
	}
)
