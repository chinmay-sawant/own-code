package dap

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
)

// maxMessageSize bounds a single Content-Length framed DAP message.
const maxMessageSize = 64 << 20

// RawMessage is a decoded DAP wire envelope (request, response, or event).
type RawMessage struct {
	Seq        int64           `json:"seq"`
	Type       string          `json:"type"`
	Command    string          `json:"command,omitempty"`
	Arguments  json.RawMessage `json:"arguments,omitempty"`
	RequestSeq int64           `json:"request_seq,omitempty"`
	Success    bool            `json:"success,omitempty"`
	Message    string          `json:"message,omitempty"`
	Event      string          `json:"event,omitempty"`
	Body       json.RawMessage `json:"body,omitempty"`
}

// IsRequest reports whether m is a DAP request envelope.
func (m *RawMessage) IsRequest() bool { return m.Type == MessageTypeRequest }

// IsResponse reports whether m is a DAP response envelope.
func (m *RawMessage) IsResponse() bool { return m.Type == MessageTypeResponse }

// IsEvent reports whether m is a DAP event envelope.
func (m *RawMessage) IsEvent() bool { return m.Type == MessageTypeEvent }

// AsRequest converts m into a Request envelope.
func (m *RawMessage) AsRequest() Request {
	return Request{
		ProtocolMessage: ProtocolMessage{Seq: m.Seq, Type: m.Type},
		Command:         m.Command,
		Arguments:       m.Arguments,
	}
}

// AsResponse converts m into a Response envelope.
func (m *RawMessage) AsResponse() Response {
	return Response{
		ProtocolMessage: ProtocolMessage{Seq: m.Seq, Type: m.Type},
		RequestSeq:      m.RequestSeq,
		Success:         m.Success,
		Command:         m.Command,
		Message:         m.Message,
		Body:            m.Body,
	}
}

// AsEvent converts m into an Event envelope.
func (m *RawMessage) AsEvent() Event {
	return Event{
		ProtocolMessage: ProtocolMessage{Seq: m.Seq, Type: m.Type},
		Event:           m.Event,
		Body:            m.Body,
	}
}

// Conn reads and writes Content-Length framed DAP messages.
type Conn struct {
	r  *bufio.Reader
	mu sync.Mutex // guards writes
	w  io.Writer
}

// NewConn wraps a reader/writer pair for DAP framing.
func NewConn(r io.Reader, w io.Writer) *Conn {
	return &Conn{r: bufio.NewReader(r), w: w}
}

// Write marshals msg and writes one Content-Length framed DAP message.
func (c *Conn) Write(msg any) error {
	body, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	if len(body) > maxMessageSize {
		return fmt.Errorf("dap: outgoing message too large (%d bytes)", len(body))
	}
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "Content-Length: %d\r\n\r\n", len(body))
	buf.Write(body)
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err = c.w.Write(buf.Bytes())
	return err
}

// Read blocks for the next framed DAP message. It returns io.EOF on a clean
// stream boundary.
func (c *Conn) Read() (*RawMessage, error) {
	length := -1
	sawHeader := false
	for {
		line, err := c.r.ReadString('\n')
		if err != nil {
			if err == io.EOF && !sawHeader && line == "" {
				return nil, io.EOF
			}
			if err == io.EOF {
				return nil, io.ErrUnexpectedEOF
			}
			return nil, err
		}
		sawHeader = true
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		name, val, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("dap: malformed header %q", line)
		}
		if strings.EqualFold(strings.TrimSpace(name), "Content-Length") {
			n, err := strconv.Atoi(strings.TrimSpace(val))
			if err != nil || n < 0 {
				return nil, fmt.Errorf("dap: bad Content-Length %q", val)
			}
			length = n
		}
	}
	if length < 0 {
		return nil, errors.New("dap: missing Content-Length")
	}
	if length > maxMessageSize {
		return nil, fmt.Errorf("dap: message too large (%d bytes)", length)
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(c.r, body); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	var m RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("dap: bad JSON: %w", err)
	}
	return &m, nil
}
