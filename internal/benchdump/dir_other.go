//go:build !windows

package benchdump

import "errors"

// DefaultDir reports that the dump only runs on Windows, where it writes to
// the Downloads folder.
func DefaultDir() (string, error) {
	return "", errors.New("benchdump: -bench writes to the Windows Downloads folder and is Windows only")
}
