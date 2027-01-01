package app

import "testing"

func TestBypassModePick(t *testing.T) {
	a, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	for _, c := range []struct {
		mode           string
		manual, bypass bool
	}{{"bypass", false, true}, {"ask", true, false}, {"autopilot", false, false}} {
		if err := a.opencodePanelAction(t.Context(), "opencode-panel-mode-pick:"+c.mode); err != nil {
			t.Fatal(err)
		}
		st := openCodeSettingsValue(a.settings.OpenCode)
		if st.ManualApprovals != c.manual || st.BypassApprovals != c.bypass {
			t.Fatalf("%s: manual=%v bypass=%v", c.mode, st.ManualApprovals, st.BypassApprovals)
		}
	}
}
