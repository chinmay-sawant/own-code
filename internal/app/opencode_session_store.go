package app

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/chinmay-sawant/own-code/internal/agentstore"
	"github.com/chinmay-sawant/own-code/internal/opencode"
	"github.com/chinmay-sawant/own-code/internal/remote"
)

func newOpenCodeLocalSessionID() (string, error) {
	raw := make([]byte, 18)
	if _, err := rand.Read(raw); err != nil {
		return "", errors.New("could not create a local OpenCode session ID")
	}
	return "local-" + base64.RawURLEncoding.EncodeToString(raw), nil
}

func listLocalOpenCodeSessions(ctx context.Context, store *agentstore.Store, workspaceRoot string) ([]opencode.Session, error) {
	if store == nil {
		return nil, errors.New("OpenCode local session store is unavailable")
	}
	root, err := canonicalWorkspaceRoot(workspaceRoot)
	if err != nil {
		return nil, err
	}
	stored, err := store.ListSessions(ctx, root)
	if err != nil {
		return nil, err
	}
	sessions := make([]opencode.Session, 0, len(stored))
	for _, local := range stored {
		if !sameWorkspacePath(local.WorkspaceRoot, root) {
			continue
		}
		sessions = append(sessions, opencode.Session{
			ID:    local.ID,
			Title: local.Title,
			Time: opencode.SessionTime{
				Created: float64(local.CreatedAt.UnixMilli()),
				Updated: float64(local.UpdatedAt.UnixMilli()),
			},
			Location: opencode.LocationRef{Directory: root},
		})
	}
	return sessions, nil
}

// openCodeTranscriptMessage is the safe text-only transcript projection shared
// by session history and the native panel. Unknown, tool, and cross-session
// messages are omitted rather than exposed to a renderer.
type openCodeTranscriptMessage struct {
	ID        string
	Role      string
	Text      string
	Ordinal   int64
	CreatedAt time.Time
	// TurnID, Kind ("text", "tool", "notice") and Note come from the Console
	// runtime projection; legacy rows leave them empty.
	TurnID string
	Kind   string
	Note   string
	// Detail is the full tool input/result, rendered only when expanded.
	Detail string
}

// canonicalRootTTL bounds how long a resolved workspace root is reused. The
// panel asks for the same few roots on every refresh, and resolving one
// follows the symlinks with filesystem calls (a round trip to the WSL host for
// a WSL path). Measured on Windows, that was 60% of the UI thread's update
// time. A symlink changed under a root is picked up after this long.
const canonicalRootTTL = 5 * time.Second

// canonicalRootMax keeps the cache from growing with every directory a long
// session list has ever named; past it the whole cache starts over.
const canonicalRootMax = 512

type canonicalRootEntry struct {
	root    string
	expires time.Time
}

var canonicalRoots = struct {
	sync.Mutex
	byInput map[string]canonicalRootEntry
}{byInput: map[string]canonicalRootEntry{}}

func canonicalWorkspaceRoot(root string) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", errors.New("workspace root is required for OpenCode session history")
	}
	now := time.Now()
	canonicalRoots.Lock()
	entry, ok := canonicalRoots.byInput[root]
	canonicalRoots.Unlock()
	if ok && now.Before(entry.expires) {
		return entry.root, nil
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return "", errors.New("could not resolve the OpenCode workspace root")
	}
	absolute = filepath.Clean(absolute)
	if resolved, err := remote.EvalSymlinks(absolute); err == nil {
		absolute = filepath.Clean(resolved)
	}
	// A file is never a root: a multi-root manifest path must not scope tools
	// or history.
	if info, err := remote.Stat(absolute); err == nil && !info.IsDir() {
		return "", errors.New("the OpenCode workspace root is not a folder")
	}
	canonicalRoots.Lock()
	if len(canonicalRoots.byInput) >= canonicalRootMax {
		clear(canonicalRoots.byInput)
	}
	canonicalRoots.byInput[root] = canonicalRootEntry{root: absolute, expires: now.Add(canonicalRootTTL)}
	canonicalRoots.Unlock()
	return absolute, nil
}

func sameWorkspacePath(left, right string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(left), filepath.Clean(right))
	}
	return filepath.Clean(left) == filepath.Clean(right)
}
