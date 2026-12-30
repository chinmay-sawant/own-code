// Package filelock provides nonblocking advisory locks released on process exit.
package filelock

import "errors"

var ErrBusy = errors.New("file is already locked by another process")
