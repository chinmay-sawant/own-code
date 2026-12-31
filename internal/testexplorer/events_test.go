package testexplorer

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

var fixtureTarget = Target{Root: "/work/fx", ModuleDir: "/work/fx", ModulePath: "fx", Patterns: []string{"./..."}}

// replay feeds text to a fresh collector in small chunks.
func replay(t *testing.T, text string, runErr error, canceled bool) *collector {
	t.Helper()
	c := newCollector(Catalog{}, func() {})
	c.begin(0, fixtureTarget)
	w := c.stdout()
	for len(text) > 0 {
		n := min(7, len(text))
		if len(text) > 1<<16 {
			n = min(1<<15, len(text))
		}
		_, _ = w.Write([]byte(text[:n]))
		text = text[n:]
	}
	c.finish(runErr, canceled)
	return c
}

func byName(results []Result) map[string]Result {
	m := map[string]Result{}
	for _, r := range results {
		m[r.ID.Package+" "+r.ID.Name] = r
	}
	return m
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/events_" + name + ".jsonl")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestEventsFixtures(t *testing.T) {
	all := fixture(t, "mix") + fixture(t, "boom") + fixture(t, "broke")
	c := replay(t, all, errors.New("exit status 1"), false)
	got := byName(c.results())
	for key, want := range map[string]Status{
		"fx/mix ": StatusFailed, "fx/mix TestPar": StatusFailed, "fx/mix TestPar/a": StatusPassed,
		"fx/mix TestPar/b": StatusFailed, "fx/mix TestSkip": StatusSkipped,
		"fx/boom ": StatusFailed, "fx/boom TestBoom": StatusFailed, "fx/broke ": StatusFailed,
	} {
		if got[key].Status != want {
			t.Errorf("%q = %q, want %q", key, got[key].Status, want)
		}
	}
	b := got["fx/mix TestPar/b"]
	if !strings.Contains(b.Output, "bad b") || strings.Contains(b.Output, "log from a") {
		t.Errorf("interleaved output mixed: %q", b.Output)
	}
	if want := (Position{File: "/work/fx/mix/m_test.go", Line: 9}); len(b.Failures) == 0 || b.Failures[0] != want {
		t.Errorf("failures = %v", b.Failures)
	}
	if got["fx/mix TestPar/a"].Failures != nil {
		t.Error("passed test has failure positions")
	}
	boom := got["fx/boom TestBoom"]
	if want := []Position{{File: "/work/fx/boom/p_test.go", Line: 5}}; !slices.Equal(boom.Failures, want) {
		t.Errorf("panic failures = %v", boom.Failures)
	}
	broke := got["fx/broke "]
	if !broke.BuildFailed || !strings.Contains(broke.Output, "undefinedThing") ||
		len(broke.Failures) != 1 || broke.Failures[0] != (Position{File: "/work/fx/broke/b_test.go", Line: 5, Column: 32}) {
		t.Errorf("build failure = %+v", broke)
	}
	s := Summarize(c.results())
	// TestPar/a, TestPar/b, TestSkip, TestBoom; TestPar is not counted again.
	if s.Total != 4 || s.Failed != 2 || s.Passed != 1 || s.Skipped != 1 || len(s.PackageErrors) != 1 || !s.PackageErrors[0].Build {
		t.Errorf("summary = %+v", s)
	}
	again := replay(t, all, errors.New("exit status 1"), false).results()
	for i, r := range c.results() {
		if again[i].ID != r.ID || again[i].Status != r.Status || again[i].Output != r.Output {
			t.Fatalf("replay differs at %d", i)
		}
	}
}

func TestEventsMalformedHugeAndMissingTerminal(t *testing.T) {
	const start = `{"Action":"run","Package":"fx/p","Test":"TestA"}` + "\n" + `{"Action":"pause","Package":"fx/p","Test":"TestA"}` + "\n"
	huge := `{"Action":"output","Package":"fx/p","Test":"TestA","Output":"` + strings.Repeat("x", 2*maxEventLine) + `"}` + "\n"
	c := replay(t, "not json\n{\"Action\":\n"+start+huge+`{"Action":"cont","Package":"fx/p","Test":"TestA"}`+"\n", errors.New("exit status 2"), false)
	got := byName(c.results())
	if c.malformed != 3 || got["fx/p TestA"].Status != StatusFailed || got["fx/p "].Status != StatusFailed {
		t.Errorf("malformed=%d results=%+v", c.malformed, got)
	}
	if !strings.Contains(got["fx/p "].Output, "without a result") {
		t.Errorf("package output = %q", got["fx/p "].Output)
	}
	if n := len(got["fx/p "].Output); n > maxResultOutput+100 {
		t.Errorf("unbounded output %d", n)
	}

	c = replay(t, start, errors.New("signal: killed"), true)
	if got := byName(c.results()); got["fx/p TestA"].Status != StatusCanceled || got["fx/p "].Status != StatusCanceled || got["fx/p TestA"].Paused {
		t.Errorf("canceled = %+v", got)
	}

	// Nothing but an error on stderr.
	c = newCollector(Catalog{}, func() {})
	c.begin(0, fixtureTarget)
	_, _ = c.errStream().Write([]byte("go: cannot find main module"))
	c.finish(errors.New("exit status 1"), false)
	s := Summarize(c.results())
	if s.Total != 0 || len(s.PackageErrors) != 1 || !strings.Contains(s.PackageErrors[0].Message, "main module") {
		t.Errorf("summary = %+v", s)
	}
}

func TestEventsBoundedOutputKeepsLocationsAndIgnoresLate(t *testing.T) {
	c := newCollector(Catalog{}, func() {})
	c.begin(0, fixtureTarget)
	w := c.stdout()
	line := func(out string) {
		_, _ = w.Write([]byte(`{"Action":"output","Package":"fx/p","Test":"TestA","Output":"` + out + `\n"}` + "\n"))
	}
	line("first")
	for range 2000 {
		line(strings.Repeat("y", 100))
	}
	line("    a_test.go:7: in the middle")
	for range 2000 {
		line(strings.Repeat("z", 100))
	}
	line("last")
	_, _ = w.Write([]byte(`{"Action":"fail","Package":"fx/p","Test":"TestA","Elapsed":1.5}` + "\n"))
	r := byName(c.results())["fx/p TestA"]
	if !r.Truncated || !strings.Contains(r.Output, "output truncated") || len(r.Output) > maxResultOutput+100 ||
		!strings.HasPrefix(r.Output, "first\n") || !strings.HasSuffix(r.Output, "last\n") {
		t.Errorf("truncated=%v len=%d", r.Truncated, len(r.Output))
	}
	if len(r.Failures) != 1 || r.Failures[0].Line != 7 || r.Elapsed != 1500*time.Millisecond {
		t.Errorf("failures=%v elapsed=%v", r.Failures, r.Elapsed)
	}
	c.close()
	line("late")
	c.finish(nil, true)
	if after := byName(c.results())["fx/p TestA"]; after.Output != r.Output || after.Status != StatusFailed {
		t.Error("late event changed a closed run")
	}
}

func TestLocations(t *testing.T) {
	for line, want := range map[string]Position{
		"    x_test.go:12: boom":                  {"x_test.go", 12, 0},
		"./x.go:5:2: undefined: y":                {"./x.go", 5, 2},
		"\t/home/a b/x_test.go:12 +0x1d":          {"/home/a b/x_test.go", 12, 0},
		"my dir/x.go:5:2: oops":                   {"my dir/x.go", 5, 2},
		`        C:\Users\A B\x_test.go:9 +0x1`:   {`C:\Users\A B\x_test.go`, 9, 0},
		"\tError Trace:\t/srv/my app/x_test.go:3": {"/srv/my app/x_test.go", 3, 0},
		"ssh://u@host:22/srv/x.go:4:1: bad":       {"ssh://u@host:22/srv/x.go", 4, 1},
		"    x_test.go:2: see y.go":               {"x_test.go", 2, 0},
		"see other.go:8 for details":              {"other.go", 8, 0},
		"panic: open C:/a/b.go:6":                 {"C:/a/b.go", 6, 0},
	} {
		if got := Locations(line); len(got) != 1 || got[0] != want {
			t.Errorf("Locations(%q) = %v, want %v", line, got, want)
		}
	}
	if got := Locations("took 12:34, ratio 1.5:2"); got != nil {
		t.Errorf("false positive %v", got)
	}
	for _, c := range [][3]string{
		{"/m/p", "x.go", "/m/p/x.go"},
		{"/m", "/abs/x.go", "/abs/x.go"},
		{"/m", `C:\a\x.go`, `C:\a\x.go`},
	} {
		if got := ResolvePath(c[0], c[1]); got != c[2] {
			t.Errorf("ResolvePath(%q, %q) = %q", c[0], c[1], got)
		}
	}
}
