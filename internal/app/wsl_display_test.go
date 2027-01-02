package app

import "testing"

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
