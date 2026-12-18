package dap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/chinmay-sawant/own-code/internal/remote"
)

// ErrClosed is returned for calls on a closed or exited DAP client.
var ErrClosed = errors.New("dap: client closed")

// Options configures a Client.
type Options struct {
	// OnEvent receives adapter-initiated events in wire order on an asynchronous
	// dispatch goroutine so callbacks may safely issue Client requests.
	OnEvent func(Event)
	// EventBuffer sets the capacity of the Events() channel (defaults to 128).
	EventBuffer int
	// Log receives protocol traces and adapter stderr lines. May be nil.
	Log func(format string, args ...any)
}

// Client is a Debug Adapter Protocol client bound to one debug adapter stream.
type Client struct {
	conn   *Conn
	closer io.Closer
	cmd    *remote.Cmd
	logf   func(format string, args ...any)

	mu           sync.Mutex
	nextSeq      int64
	pending      map[int64]chan *Response
	closed       bool
	readErr      error
	onEvent      func(Event)
	capabilities Capabilities

	events      chan Event
	eventMu     sync.Mutex
	eventQueue  []Event
	eventNotify chan struct{}
	eventClosed bool
	eventDone   chan struct{}

	done      chan struct{}
	closeOnce sync.Once
}

// NewClient builds a DAP client over an existing stream pair.
func NewClient(r io.Reader, w io.WriteCloser, opt Options) *Client {
	bufSize := opt.EventBuffer
	if bufSize <= 0 {
		bufSize = 128
	}
	c := &Client{
		conn:        NewConn(r, w),
		closer:      w,
		logf:        opt.Log,
		pending:     map[int64]chan *Response{},
		onEvent:     opt.OnEvent,
		events:      make(chan Event, bufSize),
		eventNotify: make(chan struct{}, 1),
		eventDone:   make(chan struct{}),
		done:        make(chan struct{}),
	}
	if c.logf == nil {
		c.logf = func(string, ...any) {}
	}
	go c.eventLoop()
	go c.readLoop()
	return c
}

// StartAdapter spawns a stdio DAP adapter command and returns an uninitialized Client.
func StartAdapter(ctx context.Context, command string, args []string, dir string, env []string, opts ...Options) (*Client, error) {
	var opt Options
	if len(opts) > 0 {
		opt = opts[0]
	}
	cmd := remote.CommandContext(ctx, command, args...)
	cmd.Dir = dir
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("dap: stdin pipe: %w", err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		_ = in.Close()
		return nil, fmt.Errorf("dap: stdout pipe: %w", err)
	}
	errPipe, err := cmd.StderrPipe()
	if err != nil {
		_ = in.Close()
		_ = out.Close()
		return nil, fmt.Errorf("dap: stderr pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		_ = in.Close()
		_ = out.Close()
		_ = errPipe.Close()
		return nil, fmt.Errorf("dap: start %s: %w", command, err)
	}
	c := NewClient(out, in, opt)
	c.cmd = cmd
	go func() {
		buf := make([]byte, 4096)
		for {
			n, rerr := errPipe.Read(buf)
			if n > 0 {
				c.logf("[%s stderr] %s", command, strings.TrimRight(string(buf[:n]), "\n"))
			}
			if rerr != nil {
				return
			}
		}
	}()
	return c, nil
}

// OnEvent registers or replaces the asynchronous event callback.
func (c *Client) OnEvent(fn func(Event)) {
	c.mu.Lock()
	c.onEvent = fn
	c.mu.Unlock()
}

// Events returns a buffered channel receiving adapter events. The channel is
// closed after the read loop exits and queued callbacks drain. Unread events
// are dropped when the buffer is full so the transport read loop never blocks.
func (c *Client) Events() <-chan Event { return c.events }

// Capabilities returns the adapter capabilities captured from Initialize.
func (c *Client) Capabilities() Capabilities {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.capabilities
}

// Done is closed when the read loop ends (adapter exit or Close).
func (c *Client) Done() <-chan struct{} { return c.done }

func (c *Client) readLoop() {
	defer close(c.done)
	defer close(c.events)
	for {
		m, err := c.conn.Read()
		if err != nil {
			c.mu.Lock()
			c.readErr = err
			c.closed = true
			for seq, ch := range c.pending {
				close(ch)
				delete(c.pending, seq)
			}
			c.mu.Unlock()
			c.stopEvents()
			return
		}
		switch {
		case m.IsResponse():
			resp := m.AsResponse()
			c.logf("<- response %s #%d (ok=%v)", resp.Command, resp.RequestSeq, resp.Success)
			c.mu.Lock()
			ch := c.pending[resp.RequestSeq]
			delete(c.pending, resp.RequestSeq)
			c.mu.Unlock()
			if ch != nil {
				ch <- &resp
			}
		case m.IsEvent():
			ev := m.AsEvent()
			c.logf("<- event %s", ev.Event)
			c.enqueueEvent(ev)
		case m.IsRequest():
			go c.handleAdapterRequest(m.AsRequest())
		}
	}
}

func (c *Client) enqueueEvent(ev Event) {
	select {
	case c.events <- ev:
	default:
	}
	c.eventMu.Lock()
	if !c.eventClosed {
		c.eventQueue = append(c.eventQueue, ev)
		select {
		case c.eventNotify <- struct{}{}:
		default:
		}
	}
	c.eventMu.Unlock()
}

func (c *Client) stopEvents() {
	c.eventMu.Lock()
	c.eventClosed = true
	select {
	case c.eventNotify <- struct{}{}:
	default:
	}
	c.eventMu.Unlock()
	<-c.eventDone
}

func (c *Client) eventLoop() {
	defer close(c.eventDone)
	for {
		c.eventMu.Lock()
		q := c.eventQueue
		c.eventQueue = nil
		closed := c.eventClosed
		c.eventMu.Unlock()

		if len(q) > 0 {
			c.mu.Lock()
			fn := c.onEvent
			c.mu.Unlock()
			if fn != nil {
				for _, ev := range q {
					fn(ev)
				}
			}
			continue
		}
		if closed {
			return
		}
		<-c.eventNotify
	}
}

// handleAdapterRequest responds cleanly to reverse requests so adapters do not hang.
func (c *Client) handleAdapterRequest(req Request) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.nextSeq++
	seq := c.nextSeq
	c.mu.Unlock()

	resp := &Response{
		ProtocolMessage: ProtocolMessage{Seq: seq, Type: MessageTypeResponse},
		RequestSeq:      req.Seq,
		Success:         false,
		Command:         req.Command,
		Message:         "unsupported adapter request: " + req.Command,
	}
	_ = c.conn.Write(resp)
}

func (c *Client) allocSeq(ch chan *Response) (int64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return 0, false
	}
	c.nextSeq++
	seq := c.nextSeq
	if ch != nil {
		c.pending[seq] = ch
	}
	return seq, true
}

func (c *Client) drop(seq int64) {
	c.mu.Lock()
	delete(c.pending, seq)
	c.mu.Unlock()
}

// Call sends a DAP request and waits for its response, context cancellation, or close.
// body may be nil to ignore the response body.
func (c *Client) Call(ctx context.Context, command string, args, body any) error {
	var rawArgs json.RawMessage
	if args != nil {
		b, err := json.Marshal(args)
		if err != nil {
			return err
		}
		rawArgs = b
	}
	ch := make(chan *Response, 1)
	seq, ok := c.allocSeq(ch)
	if !ok {
		return ErrClosed
	}

	req := &Request{
		ProtocolMessage: ProtocolMessage{Seq: seq, Type: MessageTypeRequest},
		Command:         command,
		Arguments:       rawArgs,
	}
	c.logf("-> %s #%d", command, seq)
	if err := c.conn.Write(req); err != nil {
		c.drop(seq)
		return err
	}

	select {
	case resp, ok := <-ch:
		if !ok {
			return ErrClosed
		}
		if !resp.Success {
			return &ResponseError{
				Command:    resp.Command,
				RequestSeq: resp.RequestSeq,
				Message:    resp.Message,
				Body:       resp.Body,
			}
		}
		if body != nil && len(resp.Body) > 0 {
			return json.Unmarshal(resp.Body, body)
		}
		return nil
	case <-ctx.Done():
		c.drop(seq)
		if c.Capabilities().SupportsCancelRequest {
			c.sendCancel(seq)
		}
		return ctx.Err()
	}
}

func (c *Client) sendCancel(requestSeq int64) {
	seq, ok := c.allocSeq(nil)
	if !ok {
		return
	}
	raw, err := json.Marshal(CancelArguments{RequestID: requestSeq})
	if err != nil {
		return
	}
	_ = c.conn.Write(&Request{
		ProtocolMessage: ProtocolMessage{Seq: seq, Type: MessageTypeRequest},
		Command:         "cancel",
		Arguments:       raw,
	})
}

// Close closes the transport, stops any spawned adapter process, and waits for
// background loops to drain.
func (c *Client) Close() {
	c.closeOnce.Do(func() {
		if c.closer != nil {
			_ = c.closer.Close()
		}
		if c.cmd != nil {
			exited := make(chan struct{})
			go func() {
				_ = c.cmd.Wait()
				close(exited)
			}()
			select {
			case <-exited:
			case <-time.After(2 * time.Second):
				_ = c.cmd.Kill()
				<-exited
			}
		}
		select {
		case <-c.done:
		case <-time.After(2 * time.Second):
		}
	})
}

// Initialize performs the DAP "initialize" request and caches returned capabilities.
func (c *Client) Initialize(ctx context.Context, args InitializeRequestArguments) (Capabilities, error) {
	if args.AdapterID == "" {
		args.AdapterID = "own-code"
	}
	var caps Capabilities
	if err := c.Call(ctx, "initialize", args, &caps); err != nil {
		return Capabilities{}, err
	}
	c.mu.Lock()
	c.capabilities = caps
	c.mu.Unlock()
	return caps, nil
}

// Launch starts a debuggee configured by args.
func (c *Client) Launch(ctx context.Context, args LaunchRequestArguments) error {
	return c.Call(ctx, "launch", args, nil)
}

// Attach connects the adapter to an already-running debuggee.
func (c *Client) Attach(ctx context.Context, args AttachRequestArguments) error {
	return c.Call(ctx, "attach", args, nil)
}

// ConfigurationDone signals that initial configuration (breakpoints, etc.) is complete.
func (c *Client) ConfigurationDone(ctx context.Context) error {
	return c.Call(ctx, "configurationDone", nil, nil)
}

// SetBreakpoints replaces all breakpoints for args.Source.
func (c *Client) SetBreakpoints(ctx context.Context, args SetBreakpointsArguments) ([]Breakpoint, error) {
	var body SetBreakpointsResponseBody
	if err := c.Call(ctx, "setBreakpoints", args, &body); err != nil {
		return nil, err
	}
	return body.Breakpoints, nil
}

// Threads retrieves the currently active threads or goroutines.
func (c *Client) Threads(ctx context.Context) ([]Thread, error) {
	var body ThreadsResponseBody
	if err := c.Call(ctx, "threads", nil, &body); err != nil {
		return nil, err
	}
	return body.Threads, nil
}

// StackTrace retrieves call stack frames for a thread.
func (c *Client) StackTrace(ctx context.Context, args StackTraceArguments) (StackTraceResponseBody, error) {
	var body StackTraceResponseBody
	if err := c.Call(ctx, "stackTrace", args, &body); err != nil {
		return StackTraceResponseBody{}, err
	}
	return body, nil
}

// Scopes retrieves variable scopes for a stack frame.
func (c *Client) Scopes(ctx context.Context, args ScopesArguments) ([]Scope, error) {
	var body ScopesResponseBody
	if err := c.Call(ctx, "scopes", args, &body); err != nil {
		return nil, err
	}
	return body.Scopes, nil
}

// Variables retrieves child variables for a variable container reference.
func (c *Client) Variables(ctx context.Context, args VariablesArguments) ([]Variable, error) {
	var body VariablesResponseBody
	if err := c.Call(ctx, "variables", args, &body); err != nil {
		return nil, err
	}
	return body.Variables, nil
}

// Continue resumes execution of the target thread (or all threads).
func (c *Client) Continue(ctx context.Context, args ContinueArguments) (ContinueResponseBody, error) {
	var body ContinueResponseBody
	if err := c.Call(ctx, "continue", args, &body); err != nil {
		return ContinueResponseBody{}, err
	}
	return body, nil
}

// Next steps over the current line/statement on args.ThreadID.
func (c *Client) Next(ctx context.Context, args NextArguments) error {
	return c.Call(ctx, "next", args, nil)
}

// StepIn steps into the call on args.ThreadID.
func (c *Client) StepIn(ctx context.Context, args StepInArguments) error {
	return c.Call(ctx, "stepIn", args, nil)
}

// StepOut steps out of the current frame on args.ThreadID.
func (c *Client) StepOut(ctx context.Context, args StepOutArguments) error {
	return c.Call(ctx, "stepOut", args, nil)
}

// Pause requests suspension of execution on args.ThreadID.
func (c *Client) Pause(ctx context.Context, args PauseArguments) error {
	return c.Call(ctx, "pause", args, nil)
}

// Evaluate evaluates an expression in the given frame or global context.
func (c *Client) Evaluate(ctx context.Context, args EvaluateArguments) (EvaluateResponseBody, error) {
	var body EvaluateResponseBody
	if err := c.Call(ctx, "evaluate", args, &body); err != nil {
		return EvaluateResponseBody{}, err
	}
	return body, nil
}

// Disconnect detaches or ends the debug adapter session.
func (c *Client) Disconnect(ctx context.Context, args DisconnectArguments) error {
	return c.Call(ctx, "disconnect", args, nil)
}

// Terminate asks the adapter to terminate the debuggee gracefully.
func (c *Client) Terminate(ctx context.Context, args TerminateArguments) error {
	return c.Call(ctx, "terminate", args, nil)
}
