package app

import "testing"

func TestShortViewPathsShortensMessages(t *testing.T) {
	const full = `\\wsl.localhost\Ubuntu\home\u\a.go`
	v := View{Alert: "open " + full + ": denied", ExtraPanes: []secondaryView{{EmptyBody: full}}}
	v.Debug.LastError, v.CommitDialog.Error, v.Active = full, full, full
	shortViewPaths(&v)
	for _, got := range []string{v.ExtraPanes[0].EmptyBody, v.Debug.LastError, v.CommitDialog.Error} {
		if got != "/home/u/a.go" {
			t.Errorf("message = %q, want the Linux path", got)
		}
	}
	if v.Alert != "open /home/u/a.go: denied" {
		t.Errorf("Alert = %q", v.Alert)
	}
	// Active is what actions open, so it keeps the full path.
	if v.Active != full {
		t.Errorf("Active = %q, want %q", v.Active, full)
	}
}

func TestShortPathShowsLinuxPaths(t *testing.T) {
	for in, want := range map[string]string{
		`\\wsl$\Ubuntu\home\u\proj`:                     "/home/u/proj",
		`\\WSL.LOCALHOST\Ubuntu-24.04\home\u`:           "/home/u",
		`//wsl$/Ubuntu/srv`:                             "/srv",
		`\\wsl$\Ubuntu`:                                 "/",
		`in \\wsl$\Ubuntu\home\u\my proj`:               "in /home/u/my proj",
		`Git is unavailable at \\wsl$\Ubuntu\a: denied`: "Git is unavailable at /a: denied",
		`C:\work\wsl`:                                   `C:\work\wsl`,
		`/home/u/wsl`:                                   "/home/u/wsl",
		`\\wsl$`:                                        `\\wsl$`,
	} {
		if got := shortPath(in); got != want {
			t.Errorf("shortPath(%q) = %q, want %q", in, got, want)
		}
	}
}
