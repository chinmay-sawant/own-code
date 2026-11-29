//go:build windows

package remote

import "errors"

// A Windows process is never a WSL host; the client side is all that runs
// there, so the host's process ops are unsupported.
type hostProc struct{}

func (p *hostProc) kill() {}

func (s *server) procStart(f *Frame) {
	s.reply(f.ID, nil, nil, errors.New("remote: process host requires Linux"))
}

func (s *server) procControl(_ *Frame) {}
