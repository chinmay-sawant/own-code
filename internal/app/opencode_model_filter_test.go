package app

import (
	"context"
	"errors"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/agent"

	"github.com/chinmay-sawant/own-code/internal/opencode"
)

func TestOpenCodeModelFilterAndReload(t *testing.T) {
	// No saved key and no CLIs, so Reload stays off the network.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	for _, name := range openCodeEnvKeyNames {
		t.Setenv(name, "")
	}
	a := newRunTestApp(t)
	ctx := context.Background()
	a.openCode.panelOpen = true
	a.openCode.connected = true
	a.openCode.consoleModels = []opencode.ConsoleModel{
		menuModel("a", "Alpha", "apple", true), menuModel("b", "Beta", "berry", true),
	}

	redraw := func() {
		t.Helper()
		if err := a.page.Redraw(ctx); err != nil {
			t.Fatal(err)
		}
		if err := a.applyPendingFocus(ctx); err != nil {
			t.Fatal(err)
		}
		if err := a.page.Redraw(ctx); err != nil {
			t.Fatal(err)
		}
	}
	has := func(id string) bool {
		_, ok := findBoxID(a.page.Boxes(), id)
		return ok
	}
	click := func(id string) {
		t.Helper()
		box, ok := a.page.BoxByID(id)
		if !ok {
			t.Fatalf("no %s on screen", id)
		}
		if err := a.page.Click(ctx, box.X+box.W/2, box.Y+box.H/2); err != nil {
			t.Fatal(err)
		}
		redraw()
	}
	typeText := func(s string) {
		t.Helper()
		if err := a.page.Edit().Type(ctx, s); err != nil {
			t.Fatal(err)
		}
		redraw()
	}
	a.refresh()
	redraw()

	for _, menu := range []struct{ toggle, rowPrefix string }{
		{"opencode-model-btn", "opencode-model-"},
		{"opencode-subagent-btn", "opencode-subagent-"},
	} {
		apple, berry := menu.rowPrefix+"a/apple", menu.rowPrefix+"b/berry"
		click(menu.toggle)
		if got := a.page.Form().FocusID(); got != openCodeModelFilterID {
			t.Fatalf("focus after opening %s = %q", menu.toggle, got)
		}
		typeText("BERR")
		if has(apple) || !has(berry) {
			t.Fatalf("%s: filter BERR: apple=%v berry=%v", menu.toggle, has(apple), has(berry))
		}
		typeText("zzz")
		if has(apple) || has(berry) || !has("opencode-model-no-match") || has("opencode-model-empty") {
			t.Fatalf("%s: no-match view is wrong", menu.toggle)
		}
		// Clicking the box keeps the menu; Escape closes it and drops the text.
		click(openCodeModelFilterID)
		if !a.openCode.modelMenuOpen {
			t.Fatal("clicking the filter closed the menu")
		}
		if err := a.onKeyDown(ctx, "escape"); err != nil {
			t.Fatal(err)
		}
		redraw()
		if a.openCode.modelMenuOpen || a.openCode.modelFilter != "" || a.page.Form().FocusID() != "" {
			t.Fatalf("after escape: open=%v filter=%q focus=%q", a.openCode.modelMenuOpen, a.openCode.modelFilter, a.page.Form().FocusID())
		}
		click(menu.toggle)
		if !has(apple) || !has(berry) || a.view.ModelFilter != "" {
			t.Fatalf("%s: reopened menu is still filtered", menu.toggle)
		}
		click(menu.toggle)
	}

	click("opencode-model-btn")
	typeText("alpha") // provider heading
	if !has("opencode-model-a/apple") || has("opencode-model-b/berry") {
		t.Fatal("filtering by provider name failed")
	}
	click("opencode-model-refresh")
	if !a.openCode.modelMenuOpen || a.openCode.modelFilter != "alpha" {
		t.Fatalf("reload: open=%v filter=%q", a.openCode.modelMenuOpen, a.openCode.modelFilter)
	}
	if !a.openCodeModelsReloading() || !a.view.OpenCodePanel.ModelReloading {
		t.Fatal("reload did not start a catalog probe")
	}
	if len(a.openCode.consoleModels) != 2 {
		t.Fatal("reload emptied the list while loading")
	}
}

func TestOpenCodeFailedReloadKeepsCatalog(t *testing.T) {
	a := newRunTestApp(t)
	ctx := context.Background()
	a.openCode.connected = true
	a.openCode.consoleModels = []opencode.ConsoleModel{menuModel("a", "Alpha", "apple", true)}

	fail := func(err error) {
		t.Helper()
		a.openCode.operation = openCodeOperationCheck
		a.openCode.results <- openCodeReply{token: a.openCode.token, operation: openCodeOperationCheck, err: err}
		a.receiveOpenCode(ctx)
	}
	for _, err := range []error{errors.New("offline"), context.DeadlineExceeded, &opencode.ConsoleHTTPError{StatusCode: 503}} {
		a.toast = toastView{}
		fail(err)
		if !a.openCode.connected || len(a.openCode.consoleModels) != 1 {
			t.Fatalf("%v emptied the catalog", err)
		}
		if a.toast.Title != "Model reload failed" {
			t.Fatalf("%v: toast = %+v", err, a.toast)
		}
	}
	fail(&opencode.ConsoleHTTPError{StatusCode: 401})
	if a.openCode.connected || len(a.openCode.consoleModels) != 0 {
		t.Fatal("a rejected key stayed connected")
	}

	// CLI providers: a failed re-check keeps the list, a sign-out drops it.
	in := agent.AuthStatus{Installed: true, SignedIn: true}
	id := cliBackendIDs()[0]
	a.applyProviderUpdate(&openCodeProviderReply{backendID: id, auth: in, models: []opencode.ConsoleModel{menuModel(id, "CLI", "m", true)}})
	st := a.openCode.backends[id]
	if !st.Connected {
		t.Fatalf("setup: %+v", st)
	}
	a.applyProviderUpdate(&openCodeProviderReply{backendID: id, auth: agent.AuthStatus{Installed: true}, err: context.DeadlineExceeded})
	if !st.Connected || len(st.Models) != 1 {
		t.Fatalf("failed re-check dropped the provider: %+v", st)
	}
	a.applyProviderUpdate(&openCodeProviderReply{backendID: id, auth: agent.AuthStatus{Installed: true}})
	if st.Connected || len(st.Models) != 0 {
		t.Fatalf("sign-out kept the provider: %+v", st)
	}
}
