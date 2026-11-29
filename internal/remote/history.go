package remote

import (
	"encoding/json"

	"github.com/chinmay-sawant/own-code/internal/agentstore"
)

// OpHistory reads OpenCode chat history from the SQLite store that lives in
// the distro's own profile (the one a Linux own-code writes), so a WSL
// folder's earlier chats show up in the Windows window.
const OpHistory = "history"

type historyArgs struct {
	Kind    string `json:"kind"`
	Root    string `json:"root,omitempty"`
	Session string `json:"session,omitempty"`
}

// HistoryData is the raw transcript material for one session.
type HistoryData struct {
	History []agentstore.HistoryMessage
	Turns   []agentstore.Turn
	Inspect []agentstore.ToolCall
}

// HistorySessions lists the sessions the distro's profile holds for a UI
// workspace path. It returns nil, nil for a local path or a missing store.
func HistorySessions(uiRoot string) ([]agentstore.Session, error) {
	cl, hp, ok := routePath(uiRoot)
	if !ok {
		return nil, nil
	}
	f, err := cl.callUnary(OpHistory, historyArgs{Kind: "sessions", Root: hp}, nil)
	if err != nil {
		return nil, err
	}
	var out []agentstore.Session
	if err := json.Unmarshal(f.Body, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// HistoryLoad fetches the transcript data for one session of the distro's
// profile. found is false when the session is not there.
func HistoryLoad(uiRoot, sessionID string) (data HistoryData, found bool, err error) {
	cl, hp, ok := routePath(uiRoot)
	if !ok {
		return data, false, nil
	}
	f, err := cl.callUnary(OpHistory, historyArgs{Kind: "load", Root: hp, Session: sessionID}, nil)
	if err != nil {
		return data, false, err
	}
	if len(f.Body) == 0 {
		return data, false, nil
	}
	if err := json.Unmarshal(f.Body, &data); err != nil {
		return data, false, err
	}
	return data, true, nil
}
