//go:build windows

package benchdump

import (
	"fmt"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
)

// DefaultDir is a new timestamped folder inside the user's Windows Downloads
// folder, resolved through the shell's known-folder API so a relocated or
// OneDrive-redirected Downloads folder is honoured.
func DefaultDir() (string, error) {
	downloads, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, 0)
	if err != nil {
		return "", fmt.Errorf("benchdump: find the Downloads folder: %w", err)
	}
	return filepath.Join(downloads, "own-code-bench-"+time.Now().Format("20060102-150405")), nil
}
