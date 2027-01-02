package app

import (
	"context"
	"testing"
	"time"
)

func withOSScheme(t *testing.T, dark *bool) {
	t.Helper()

	prev := osSchemeProbe
	osSchemeProbe = func(context.Context) (bool, bool) { return *dark, true }

	t.Cleanup(func() { osSchemeProbe = prev })
}

// pollUntilTheme ticks the poller until the theme becomes want.
func pollUntilTheme(t *testing.T, a *App, want string) {
	t.Helper()

	for range 200 {
		a.osTheme.next = time.Time{}
		a.pollOSTheme()

		if a.theme == want {
			return
		}

		time.Sleep(5 * time.Millisecond)
	}

	t.Fatalf("theme = %q, want %q", a.theme, want)
}

func TestMatchOSThemeFollowsTheSystem(t *testing.T) {
	a := newTestApp(t)
	dark := true

	withOSScheme(t, &dark)

	a.theme = "nord"
	a.setThemeMode(themeModeOS)

	// Turning the mode on keeps the theme and files it under its own kind.
	if a.theme != "nord" || a.themeDark != "nord" {
		t.Fatalf("theme %q, dark slot %q after enabling", a.theme, a.themeDark)
	}

	pollUntilTheme(t, a, "nord")

	dark = false

	pollUntilTheme(t, a, defaultThemeLight)

	// Clicking a light theme fills the light slot; the dark slot is untouched.
	if err := a.chooseTheme("solarized"); err != nil {
		t.Fatal(err)
	}

	if a.themeLight != "solarized" || a.themeDark != "nord" {
		t.Fatalf("slots = %q/%q", a.themeLight, a.themeDark)
	}

	dark = true

	pollUntilTheme(t, a, "nord")

	dark = false

	pollUntilTheme(t, a, "solarized")

	// The mode and both slots survive a settings round trip.
	snap := a.settingsSnapshot()
	if snap.ThemeMode != themeModeOS || snap.ThemeLight != "solarized" || snap.ThemeDark != "nord" {
		t.Fatalf("snapshot = %+v", snap)
	}

	// Fixed mode stops following.
	a.setThemeMode("fixed")

	dark = true

	a.osTheme.next = time.Time{}
	a.pollOSTheme()
	time.Sleep(30 * time.Millisecond)
	a.pollOSTheme()

	if a.theme != "solarized" {
		t.Fatalf("fixed mode changed the theme to %q", a.theme)
	}
}

func TestThemeIsDark(t *testing.T) {
	t.Parallel()

	for id, want := range map[string]bool{"midnight": true, "light": false, "solarized": false, "nord": true, "contrast": true, "ember-light": false, "mono": true, "mono-light": false, "tide": true, "tide-light": false} {
		if got := themeIsDark(id); got != want {
			t.Fatalf("themeIsDark(%s) = %v", id, got)
		}
	}
}
