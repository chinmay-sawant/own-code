package remote

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/chinmay-sawant/own-code/internal/agentstore"
)

// historyDBPath is where a Linux own-code keeps its chat database.
func historyDBPath() (string, error) {
	dir, err := agentstore.DataDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "sessions.sqlite")
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	// Chats saved by older builds live below the config directory.
	if base, cerr := os.UserConfigDir(); cerr == nil {
		legacy := agentstore.LegacyPath(filepath.Join(base, "ownframe", "code-view"))
		if _, err := os.Stat(legacy); err == nil {
			return legacy, nil
		}
	}
	return path, nil
}

func (s *server) history(f *Frame) {
	var a historyArgs
	if err := json.Unmarshal(f.Args, &a); err != nil {
		s.reply(f.ID, nil, nil, err)
		return
	}
	path, err := historyDBPath()
	if err != nil {
		s.reply(f.ID, nil, nil, err)
		return
	}
	if _, err := os.Stat(path); err != nil {
		// No chats were ever saved in this distro.
		if a.Kind == "sessions" {
			s.reply(f.ID, nil, []byte("[]"), nil)
		} else {
			s.reply(f.ID, nil, nil, nil)
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	store, err := agentstore.Open(ctx, path)
	if err != nil {
		s.reply(f.ID, nil, nil, err)
		return
	}
	defer func() { _ = store.Close() }()

	root := a.Root
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	switch a.Kind {
	case "sessions":
		list, err := store.ListSessions(ctx, root)
		body, merr := json.Marshal(list)
		s.reply(f.ID, nil, body, errors.Join(err, merr))
	case "load":
		list, err := store.ListSessions(ctx, root)
		if err != nil {
			s.reply(f.ID, nil, nil, err)
			return
		}
		found := false
		for _, sess := range list {
			if sess.ID == a.Session {
				found = true
			}
		}
		if !found {
			s.reply(f.ID, nil, nil, nil)
			return
		}
		var d HistoryData
		if d.History, err = store.LoadHistory(ctx, a.Session); err != nil {
			s.reply(f.ID, nil, nil, err)
			return
		}
		if d.Turns, err = store.ListTurns(ctx, a.Session); err != nil {
			s.reply(f.ID, nil, nil, err)
			return
		}
		d.Inspect, _ = store.ListCallsNeedingInspection(ctx, a.Session)
		body, err := json.Marshal(d)
		s.reply(f.ID, nil, body, err)
	default:
		s.reply(f.ID, nil, nil, errors.New("remote: unknown history kind"))
	}
}
