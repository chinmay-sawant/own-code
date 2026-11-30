package app

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Match-OS theme mode. ownframe exposes no system color scheme, so the app
// asks the platform itself: the registry on Windows (also from WSL, through
// reg.exe), `defaults` on macOS, gsettings on Linux. The answer is polled on a
// slow timer from tickWatch, off the UI loop, and only a change of answer
// moves the theme. a.theme always holds the theme in effect, so nothing else
// in the app needs to know about the mode.

const (
	themeModeOS         = "os"
	defaultThemeLight   = "light"
	defaultThemeDark    = "midnight"
	osThemePollInterval = 5 * time.Second
	osThemeProbeTimeout = 2 * time.Second
)

// osSchemeProbe reports whether the OS is in dark mode; ok is false when the
// platform gave no answer. A variable so tests can stand in for the OS.
var osSchemeProbe = detectOSDark

type osSchemeResult struct {
	dark, ok bool
}

// osThemeState is the poller's memory.
type osThemeState struct {
	next     time.Time
	inFlight bool
	results  chan osSchemeResult
	known    bool
	dark     bool
}

// themeIsDark says whether a catalog theme has a dark background.
func themeIsDark(id string) bool {
	for _, t := range themeCatalog() {
		if t.ID != id {
			continue
		}

		hex := strings.TrimPrefix(t.Background, "#")
		if len(hex) != 6 {
			return true
		}

		var sum float64

		for i, w := range []float64{0.2126, 0.7152, 0.0722} {
			v, err := strconv.ParseUint(hex[i*2:i*2+2], 16, 8)
			if err != nil {
				return true
			}

			sum += w * float64(v)
		}

		return sum < 128
	}

	return true
}

func (a *App) themeSlot(dark bool) string {
	if dark {
		if a.themeDark != "" {
			return validTheme(a.themeDark)
		}

		return defaultThemeDark
	}

	if a.themeLight != "" {
		return validTheme(a.themeLight)
	}

	return defaultThemeLight
}

// pollOSTheme runs from tickWatch. It starts a probe at most every few
// seconds and applies a finished one.
func (a *App) pollOSTheme() {
	if !a.themeOS {
		return
	}

	st := &a.osTheme
	if st.results == nil {
		st.results = make(chan osSchemeResult, 1)
	}

	select {
	case r := <-st.results:
		st.inFlight = false

		if r.ok && (!st.known || r.dark != st.dark) {
			st.known, st.dark = true, r.dark
			a.applyOSScheme(r.dark)
		}
	default:
	}

	if st.inFlight || time.Now().Before(st.next) {
		return
	}

	st.inFlight = true
	st.next = time.Now().Add(osThemePollInterval)

	probe, results := osSchemeProbe, st.results

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), osThemeProbeTimeout)
		defer cancel()

		dark, ok := probe(ctx)
		results <- osSchemeResult{dark: dark, ok: ok}
	}()
}

// applyOSScheme puts the theme for the given scheme in effect.
func (a *App) applyOSScheme(dark bool) {
	want := a.themeSlot(dark)
	if want == a.theme {
		return
	}

	a.theme = want

	if a.page != nil {
		_ = a.page.SetTheme(a.activeThemeCSS())
	}

	a.persistSession()
	a.refresh()
}

// setThemeMode switches between a fixed theme and following the OS.
func (a *App) setThemeMode(mode string) {
	on := mode == themeModeOS
	if on == a.themeOS {
		return
	}

	a.themeOS = on

	if on {
		// The theme in effect fills the slot of its own kind, so turning the
		// mode on changes nothing until the OS answers.
		if themeIsDark(a.theme) {
			a.themeDark = a.theme
		} else {
			a.themeLight = a.theme
		}

		a.osTheme = osThemeState{results: a.osTheme.results}
	}

	a.persistSettings()
	a.refresh()
}

// chooseTheme is a click on a theme row. It shows the theme at once; with
// match-OS on it also becomes the theme for its own kind (light or dark).
func (a *App) chooseTheme(id string) error {
	id = validTheme(id)
	a.theme = id

	if a.themeOS {
		if themeIsDark(id) {
			a.themeDark = id
		} else {
			a.themeLight = id
		}
	}

	if err := a.page.SetTheme(a.activeThemeCSS()); err != nil {
		return err
	}

	a.persistSession()
	a.persistSettings()
	a.refresh()

	return nil
}

// detectOSDark asks the platform for its color scheme.
func detectOSDark(ctx context.Context) (dark, ok bool) {
	run := func(name string, args ...string) (string, bool) {
		out, err := exec.CommandContext(ctx, name, args...).Output()

		return strings.TrimSpace(string(out)), err == nil
	}

	const regKey = `HKCU\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`

	fromReg := func(exe string) (bool, bool) {
		out, good := run(exe, "query", regKey, "/v", "AppsUseLightTheme")
		if !good {
			return false, false
		}

		// "    AppsUseLightTheme    REG_DWORD    0x0"
		fields := strings.Fields(out)
		if len(fields) == 0 {
			return false, false
		}

		return strings.HasSuffix(fields[len(fields)-1], "0x0"), true
	}

	switch runtime.GOOS {
	case "windows":
		return fromReg("reg")
	case "darwin":
		// Prints "Dark" in dark mode and fails when the style is light.
		out, good := run("defaults", "read", "-g", "AppleInterfaceStyle")
		if good {
			return strings.EqualFold(out, "dark"), true
		}

		return false, true
	default:
		if out, good := run("gsettings", "get", "org.gnome.desktop.interface", "color-scheme"); good && out != "" {
			switch {
			case strings.Contains(out, "prefer-dark"):
				return true, true
			case strings.Contains(out, "prefer-light"):
				return false, true
			}
		}

		if out, good := run("gsettings", "get", "org.gnome.desktop.interface", "gtk-theme"); good && out != "" {
			return strings.Contains(strings.ToLower(out), "dark"), true
		}

		// WSL has no desktop settings of its own; ask the Windows side.
		if os.Getenv("WSL_DISTRO_NAME") != "" {
			return fromReg("reg.exe")
		}

		return false, false
	}
}
