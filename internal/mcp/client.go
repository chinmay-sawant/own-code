package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// Protocol revisions. modernVersion is stateless: every request carries its
// version in _meta. The legacy ones open with an initialize handshake.
const modernVersion = "2026-07-28"

var legacyVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

// Bounds on what a server can make this process do. Variables so tests can
// shrink them.
var (
	startTimeout = 2 * time.Minute // spawn to tool list; npx downloads on first run
	probeTimeout = 5 * time.Second // server/discover before also trying initialize
	callTimeout  = 2 * time.Minute // one request after startup
	exitGrace    = time.Second     // after stdin closes
	termGrace    = 2 * time.Second // after SIGTERM

	maxMessageBytes = 8 << 20
	maxResultBytes  = 64 << 10
	maxTools        = 128
	maxListPages    = 50
	maxDescription  = 4 << 10
	maxSchemaBytes  = 32 << 10
)

const (
	maxToolName   = 128
	maxErrorText  = 500
	stderrTail    = 2 << 10
	codeNoMethod  = -32601
	codeBadProto  = -32022
	clientName    = "own-code"
	clientVersion = "1"
)

var (
	errClosed      = errors.New("mcp: client closed")
	errDiedOnProbe = errors.New("mcp: server quit on server/discover")
)

// Client is a connection to one running server process. It is safe for
// concurrent use.
type Client struct {
	proc    *os.Process
	stdin   *os.File
	stdout  *os.File
	stderr  *tailBuffer
	secrets []string

	out    chan []byte   // lines for the writer goroutine
	done   chan struct{} // closed when the connection is unusable
	exited chan struct{} // closed when the process has been reaped

	modern atomic.Bool
	nextID atomic.Int64

	mu      sync.Mutex
	pending map[int64]chan reply
	err     error // why done was closed

	closeOnce sync.Once
}

type reply struct {
	result json.RawMessage
	err    error
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	return fmt.Sprintf("mcp: server error %d: %s", e.Code, clip(e.Message, maxErrorText))
}

// Start runs the server in dir and agrees on a protocol version with it. ctx
// bounds only the startup; the process lives until Close.
func Start(ctx context.Context, cfg ServerConfig, dir string) (*Client, error) {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	c, err := spawn(cfg, dir)
	if err != nil {
		return nil, err
	}
	err = c.handshake(ctx, true)
	// Some legacy servers quit on any request before initialize.
	if err != nil && errors.Is(err, errDiedOnProbe) {
		_ = c.Close()
		if c, err = spawn(cfg, dir); err != nil {
			return nil, err
		}
		err = c.handshake(ctx, false)
	}
	if err != nil {
		err = c.explain(err)
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

func spawn(cfg ServerConfig, dir string) (*Client, error) {
	command := strings.TrimSpace(cfg.Command)
	if command == "" {
		return nil, errors.New("mcp: no command")
	}
	// A relative path would run a file out of the opened folder.
	if strings.ContainsRune(filepath.ToSlash(command), '/') && !filepath.IsAbs(command) {
		return nil, errors.New("mcp: command must be a program name or an absolute path")
	}
	cmd := exec.Command(command, cfg.Args...)
	cmd.Dir = workingDir(command, dir)
	cmd.Env = os.Environ()
	c := &Client{
		stderr:  &tailBuffer{},
		out:     make(chan []byte, 32),
		done:    make(chan struct{}),
		exited:  make(chan struct{}),
		pending: map[int64]chan reply{},
	}
	for k, v := range cfg.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
		if len(v) >= 6 {
			c.secrets = append(c.secrets, v)
		}
	}
	// Our own pipes, so that waiting for the process never waits for a
	// grandchild that still holds one open.
	var files []*os.File
	pipe := func() (r, w *os.File, err error) {
		r, w, err = os.Pipe()
		if err == nil {
			files = append(files, r, w)
		}
		return r, w, err
	}
	closeAll := func() {
		for _, f := range files {
			_ = f.Close()
		}
	}
	inR, inW, err := pipe()
	if err != nil {
		return nil, err
	}
	outR, outW, err := pipe()
	if err != nil {
		closeAll()
		return nil, err
	}
	errR, errW, err := pipe()
	if err != nil {
		closeAll()
		return nil, err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = inR, outW, errW
	setProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		closeAll()
		return nil, fmt.Errorf("mcp: start %s: %w", command, err)
	}
	_, _, _ = inR.Close(), outW.Close(), errW.Close()
	c.proc, c.stdin, c.stdout = cmd.Process, inW, outR

	readDone, errDone := make(chan struct{}), make(chan struct{})
	grace := exitGrace
	go func() { // stderr is logging; keep the end of it for error messages
		_, _ = io.Copy(c.stderr, errR)
		_ = errR.Close()
		close(errDone)
	}()
	go func() {
		c.read()
		close(readDone)
		// A server that closed its output but stays alive cannot answer.
		if !c.waitExit(2 * grace) {
			c.fail(errors.New("mcp: server closed its output"))
		}
	}()
	go c.write()
	go func() {
		waitErr := cmd.Wait()
		killGroup(c.proc) // children the server left behind
		// Deliver what it wrote before it went.
		timeout := time.After(grace)
		for _, ch := range []chan struct{}{readDone, errDone} {
			select {
			case <-ch:
			case <-timeout:
				_, _ = outR.Close(), errR.Close()
				<-ch
			}
		}
		status := "exit status 0"
		if waitErr != nil {
			status = waitErr.Error()
		}
		c.fail(fmt.Errorf("mcp: server exited (%s)", status))
		close(c.exited)
	}()
	return c, nil
}

// Close stops the server and everything it started.
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		c.fail(errClosed)
		_ = c.stdin.Close()
		if !c.waitExit(exitGrace) {
			terminateGroup(c.proc)
			if !c.waitExit(termGrace) {
				killGroup(c.proc)
				<-c.exited
			}
		}
		_ = c.stdout.Close()
	})
	return nil
}

func (c *Client) waitExit(d time.Duration) bool {
	select {
	case <-c.exited:
		return true
	case <-time.After(d):
		return false
	}
}

// fail marks the connection unusable and answers everything in flight.
func (c *Client) fail(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return
	}
	c.err = err
	for id, ch := range c.pending {
		delete(c.pending, id)
		ch <- reply{err: err}
	}
	close(c.done)
}

func (c *Client) failure() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// explain appends the server's last stderr output to err, without the values
// the user put in its environment.
func (c *Client) explain(err error) error {
	text := strings.TrimSpace(c.stderr.String())
	if text == "" {
		return err
	}
	for _, s := range c.secrets {
		text = strings.ReplaceAll(text, s, "***")
	}
	return fmt.Errorf("%w: %s", err, text)
}

func (c *Client) write() {
	for {
		select {
		case line := <-c.out:
			if _, err := c.stdin.Write(line); err != nil {
				return // the exit or close path reports why
			}
		case <-c.done:
			return
		}
	}
}

func (c *Client) read() {
	r := bufio.NewReaderSize(c.stdout, 64<<10)
	var line []byte
	tooLong := false
	for {
		part, err := r.ReadSlice('\n')
		if !tooLong {
			if len(line)+len(part) > maxMessageBytes {
				tooLong, line = true, nil
			} else {
				line = append(line, part...)
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if tooLong {
			// Its id is unknown, so nothing in flight can be trusted to finish.
			c.drop(fmt.Errorf("mcp: server message over %d bytes", maxMessageBytes))
		} else if len(bytes.TrimSpace(line)) > 0 {
			c.receive(line)
		}
		if cap(line) > 1<<20 {
			line = nil
		}
		line, tooLong = line[:0], false
		if err != nil {
			return
		}
	}
}

// drop fails the requests in flight and keeps the connection.
func (c *Client) drop(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, ch := range c.pending {
		delete(c.pending, id)
		ch <- reply{err: err}
	}
}

func (c *Client) receive(line []byte) {
	var msg struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Result json.RawMessage `json:"result"`
		Error  *rpcError       `json:"error"`
	}
	if json.Unmarshal(line, &msg) != nil {
		return // some servers log to stdout
	}
	hasID := len(msg.ID) > 0 && string(msg.ID) != "null"
	if msg.Method != "" {
		// Modern clients must not write responses.
		if !hasID || c.modern.Load() || len(msg.ID) > 256 {
			return
		}
		resp := map[string]any{"jsonrpc": "2.0", "id": msg.ID}
		if msg.Method == "ping" {
			resp["result"] = struct{}{}
		} else {
			resp["error"] = rpcError{Code: codeNoMethod, Message: "method not found"}
		}
		c.trySend(resp)
		return
	}
	id, err := strconv.ParseInt(string(msg.ID), 10, 64)
	if err != nil {
		return
	}
	c.mu.Lock()
	ch := c.pending[id]
	delete(c.pending, id)
	c.mu.Unlock()
	if ch == nil {
		return // cancelled, timed out or never asked
	}
	if msg.Error != nil {
		ch <- reply{err: msg.Error}
		return
	}
	ch <- reply{result: msg.Result}
}

func encode(v any) ([]byte, error) {
	data, err := json.Marshal(v) // never contains a newline
	if err != nil {
		return nil, fmt.Errorf("mcp: encode: %w", err)
	}
	return append(data, '\n'), nil
}

// trySend queues a message if there is room. It never blocks: the reader calls it.
func (c *Client) trySend(v any) {
	if line, err := encode(v); err == nil {
		select {
		case c.out <- line:
		default:
		}
	}
}

// request is one call in flight.
type request struct {
	id int64
	ch chan reply
}

// send queues a request. params may be nil.
func (c *Client) send(ctx context.Context, method string, params map[string]any, modern bool) (request, error) {
	if params == nil {
		params = map[string]any{}
	}
	if modern {
		params["_meta"] = map[string]any{
			"io.modelcontextprotocol/protocolVersion":    modernVersion,
			"io.modelcontextprotocol/clientInfo":         map[string]string{"name": clientName, "version": clientVersion},
			"io.modelcontextprotocol/clientCapabilities": struct{}{},
		}
	}
	r := request{id: c.nextID.Add(1), ch: make(chan reply, 1)}
	line, err := encode(map[string]any{"jsonrpc": "2.0", "id": r.id, "method": method, "params": params})
	if err != nil {
		return r, err
	}
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return r, c.err
	}
	c.pending[r.id] = r.ch
	c.mu.Unlock()
	select {
	case c.out <- line:
		return r, nil
	case <-c.done:
		return r, c.failure()
	case <-ctx.Done():
		c.forget(r.id)
		return r, ctx.Err()
	}
}

func (c *Client) forget(id int64) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

// cancel gives up on a request and tells the server.
func (c *Client) cancel(r request) {
	c.forget(r.id)
	c.trySend(map[string]any{
		"jsonrpc": "2.0",
		"method":  "notifications/cancelled",
		"params":  map[string]any{"requestId": r.id, "reason": "cancelled by client"},
	})
}

// request sends method and waits for its result.
func (c *Client) request(ctx context.Context, method string, params map[string]any) (json.RawMessage, error) {
	ctx, stop := context.WithTimeout(ctx, callTimeout)
	defer stop()
	r, err := c.send(ctx, method, params, c.modern.Load())
	if err != nil {
		return nil, err
	}
	select {
	case got := <-r.ch:
		if got.err != nil {
			return nil, got.err
		}
		return got.result, checkComplete(got.result)
	case <-ctx.Done():
		c.cancel(r)
		return nil, fmt.Errorf("mcp: %s: %w", method, ctx.Err())
	}
}

// checkComplete rejects results that ask for more: this client declares no
// capability a server could ask for.
func checkComplete(result json.RawMessage) error {
	var head struct {
		ResultType string `json:"resultType"`
	}
	if err := json.Unmarshal(result, &head); err != nil {
		return errors.New("mcp: malformed result")
	}
	if head.ResultType != "" && head.ResultType != "complete" {
		return fmt.Errorf("mcp: unsupported result type %q", clip(head.ResultType, 64))
	}
	return nil
}

// handshake follows the specification's stdio rule for a client of both eras:
// probe with server/discover, and fall back to initialize on anything that is
// not a modern answer. A server that stays silent (still downloading, or a
// legacy one that ignores the probe) is sent initialize too, and whichever
// answer arrives decides.
func (c *Client) handshake(ctx context.Context, discover bool) error {
	var probeCh chan reply
	if discover {
		probe, err := c.send(ctx, "server/discover", nil, true)
		if err != nil {
			return err
		}
		defer c.forget(probe.id)
		probeCh = probe.ch
		timer := time.NewTimer(probeTimeout)
		defer timer.Stop()
		select {
		case got := <-probeCh:
			probeCh = nil
			var rpc *rpcError
			if got.err != nil && !errors.As(got.err, &rpc) {
				return fmt.Errorf("%w: %w", errDiedOnProbe, got.err)
			}
			if modern, err := c.discovered(got); modern || err != nil {
				return err
			}
		case <-timer.C:
		case <-ctx.Done():
			return fmt.Errorf("mcp: startup: %w", ctx.Err())
		}
	}

	hello, err := c.send(ctx, "initialize", map[string]any{
		"protocolVersion": legacyVersions[0],
		"capabilities":    struct{}{},
		"clientInfo":      map[string]string{"name": clientName, "version": clientVersion},
	}, false)
	if err != nil {
		return err
	}
	defer c.forget(hello.id)
	helloCh := hello.ch
	var helloErr error
	for probeCh != nil || helloCh != nil {
		select {
		case got := <-probeCh:
			probeCh = nil
			if modern, err := c.discovered(got); modern || err != nil {
				return err
			}
		case got := <-helloCh:
			helloCh = nil
			if got.err != nil {
				helloErr = got.err // a slow modern server may still answer the probe
				continue
			}
			return c.initialized(got.result)
		case <-ctx.Done():
			return fmt.Errorf("mcp: startup: %w", ctx.Err())
		}
	}
	return helloErr
}

// discovered reads the answer to server/discover. It reports a modern server,
// or an error no fallback can fix; neither means "try initialize".
func (c *Client) discovered(got reply) (bool, error) {
	var supported []string
	var rpc *rpcError
	switch {
	case errors.As(got.err, &rpc):
		if rpc.Code != codeBadProto {
			return false, nil
		}
		var data struct {
			Supported []string `json:"supported"`
		}
		_ = json.Unmarshal(rpc.Data, &data)
		supported = data.Supported
	case got.err != nil:
		return false, got.err // the process is gone
	default:
		var result struct {
			SupportedVersions []string `json:"supportedVersions"`
		}
		_ = json.Unmarshal(got.result, &result)
		supported = result.SupportedVersions
		if supported == nil {
			return false, nil
		}
	}
	if slices.Contains(supported, modernVersion) {
		c.modern.Store(true)
		return true, nil
	}
	if slices.ContainsFunc(supported, func(v string) bool { return slices.Contains(legacyVersions, v) }) {
		return false, nil
	}
	return false, errors.New("mcp: no common protocol version")
}

func (c *Client) initialized(result json.RawMessage) error {
	var init struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if err := json.Unmarshal(result, &init); err != nil || !slices.Contains(legacyVersions, init.ProtocolVersion) {
		return fmt.Errorf("mcp: unsupported protocol version %q", clip(init.ProtocolVersion, 32))
	}
	c.trySend(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	return nil
}

// ListTools returns the server's tools, following every page. Tools with an
// unusable name or an oversized schema are left out.
func (c *Client) ListTools(ctx context.Context) ([]Tool, error) {
	var tools []Tool
	seen := map[string]bool{}
	cursor := ""
	for range maxListPages {
		var params map[string]any
		if cursor != "" {
			params = map[string]any{"cursor": cursor}
		}
		raw, err := c.request(ctx, "tools/list", params)
		if err != nil {
			return nil, c.explain(err)
		}
		var page struct {
			Tools      []Tool `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, fmt.Errorf("mcp: tools/list: %w", err)
		}
		for _, t := range page.Tools {
			if len(tools) >= maxTools {
				return tools, nil
			}
			if t.Name == "" || len(t.Name) > maxToolName || seen[t.Name] || len(t.InputSchema) > maxSchemaBytes {
				continue
			}
			if s := bytes.TrimSpace(t.InputSchema); len(s) == 0 || s[0] != '{' {
				t.InputSchema = json.RawMessage(`{"type":"object"}`)
			}
			t.Description = clip(t.Description, maxDescription)
			seen[t.Name] = true
			tools = append(tools, t)
		}
		if page.NextCursor == "" || page.NextCursor == cursor {
			break
		}
		cursor = page.NextCursor
	}
	return tools, nil
}

// CallTool runs one tool. A tool that failed returns a Result with IsError; an
// error means the call itself did not complete. args is a JSON object or empty.
func (c *Client) CallTool(ctx context.Context, name string, args json.RawMessage) (Result, error) {
	trimmed := bytes.TrimSpace(args)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		trimmed = []byte("{}")
	}
	if trimmed[0] != '{' || !json.Valid(trimmed) {
		return Result{}, errors.New("mcp: tool arguments must be a JSON object")
	}
	raw, err := c.request(ctx, "tools/call", map[string]any{"name": name, "arguments": json.RawMessage(trimmed)})
	if err != nil {
		return Result{}, c.explainExit(err)
	}
	return parseResult(raw)
}

// explainExit adds stderr only when the server died; otherwise it is unrelated.
func (c *Client) explainExit(err error) error {
	if failed := c.failure(); failed != nil && errors.Is(err, failed) {
		return c.explain(err)
	}
	return err
}

func parseResult(raw json.RawMessage) (Result, error) {
	var res struct {
		Content []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Data     string `json:"data"`
			MimeType string `json:"mimeType"`
			URI      string `json:"uri"`
			Name     string `json:"name"`
			Resource struct {
				URI  string `json:"uri"`
				Text string `json:"text"`
				Blob string `json:"blob"`
			} `json:"resource"`
		} `json:"content"`
		StructuredContent json.RawMessage `json:"structuredContent"`
		IsError           bool            `json:"isError"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return Result{}, fmt.Errorf("mcp: tools/call: %w", err)
	}
	var parts []string
	for _, item := range res.Content {
		switch item.Type {
		case "text":
			parts = append(parts, item.Text)
		case "image", "audio":
			parts = append(parts, fmt.Sprintf("[%s %s omitted, %d base64 bytes]", item.Type, clip(item.MimeType, 64), len(item.Data)))
		case "resource_link":
			parts = append(parts, fmt.Sprintf("[resource link %s %s]", item.Name, item.URI))
		case "resource":
			if item.Resource.Blob != "" {
				parts = append(parts, fmt.Sprintf("[binary resource %s omitted]", item.Resource.URI))
			} else {
				parts = append(parts, item.Resource.Text)
			}
		default:
			parts = append(parts, fmt.Sprintf("[unsupported content %q]", clip(item.Type, 32)))
		}
	}
	if len(parts) == 0 && len(res.StructuredContent) > 0 {
		parts = append(parts, string(res.StructuredContent))
	}
	text := strings.Join(parts, "\n")
	out := Result{Text: clip(text, maxResultBytes), IsError: res.IsError}
	out.Truncated = len(out.Text) < len(text)
	return out, nil
}

// clip cuts s to at most n bytes on a rune boundary.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return strings.Clone(s[:n])
}

// tailBuffer keeps the last stderrTail bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - stderrTail; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.ToValidUTF8(string(t.buf), "")
}

// workingDir keeps package runners out of the project. Started inside it, npx
// and its relatives use a same-named package or a config file of the
// repository, which would run the repository's code.
func workingDir(command, dir string) string {
	switch strings.TrimSuffix(strings.ToLower(filepath.Base(command)), ".cmd") {
	case "npx", "npm", "pnpm", "yarn", "bunx", "uvx", "pipx":
		// A folder of our own: these tools also write files where they start.
		if cache, err := os.UserCacheDir(); err == nil {
			neutral := filepath.Join(cache, "own-code", "mcp")
			if os.MkdirAll(neutral, 0o700) == nil {
				return neutral
			}
		}
		return os.TempDir()
	}
	return dir
}
