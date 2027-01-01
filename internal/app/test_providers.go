package app

import (
	"context"
	"encoding/json"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/remote"
)

// Tests outside Go. Go keeps the Tests view, Debug and Coverage; the other
// languages are a small table here: how to find a test in a file and which
// command runs one test, a file or a folder. Commands are argument lists run
// without a shell, so a test name from file content cannot inject anything.

type testLang struct {
	isFile func(file, text string) bool
	// decl matches a line that opens a test or a group of tests. The last
	// capture group that matched is its name.
	decl *regexp.Regexp
	// manifests mark the project directory the runner starts in.
	manifests []string
}

const (
	testLangGo     = "go"
	testLangPython = "python"
	testLangJS     = "javascript"
	testLangRust   = "rust"
)

var (
	jsTestFile   = regexp.MustCompile(`(\.(test|spec)\.[cm]?[jt]sx?$)|(^|/)(__tests__|tests?)/[^/]+\.[cm]?[jt]sx?$`)
	rustTestAttr = regexp.MustCompile(`(?m)^\s*#\[\s*(\w+::)*(test|rstest)\b`)
	pyClass      = regexp.MustCompile(`^\s*class\s+(\w+)\s*(\((.*)\))?\s*:`)
)

var testLangs = map[string]testLang{
	testLangGo: {
		isFile:    func(f, _ string) bool { return strings.HasSuffix(f, "_test.go") },
		manifests: []string{"go.mod"},
	},
	testLangPython: {
		isFile: func(f, _ string) bool {
			b := path.Base(f)

			return strings.HasSuffix(b, ".py") && (strings.HasPrefix(b, "test_") || strings.HasSuffix(b, "_test.py"))
		},
		decl:      regexp.MustCompile(`^\s*(?:(?:async\s+)?def\s+(test\w*)\s*\(|class\s+(\w+)\s*[(:])`),
		manifests: []string{"pyproject.toml", "pytest.ini", "setup.py", "setup.cfg", "tox.ini"},
	},
	testLangJS: {
		isFile: func(f, _ string) bool { return jsTestFile.MatchString(f) },
		decl: regexp.MustCompile("^\\s*(?:it|test|describe)(?:\\.(?:only|skip|concurrent))?\\s*\\(\\s*" +
			`(?:'((?:\\.|[^'\\])*)'|"((?:\\.|[^"\\])*)"|` + "`((?:\\\\.|[^`\\\\$])*)`)"),
		manifests: []string{"package.json"},
	},
	testLangRust: {
		isFile:    func(f, text string) bool { return strings.HasSuffix(f, ".rs") && rustTestAttr.MatchString(text) },
		decl:      regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?(?:async\s+)?fn\s+(\w+)`),
		manifests: []string{"Cargo.toml"},
	},
}

// testLangOf is the test language of a file by its extension, or "".
func testLangOf(file string) string {
	switch path.Ext(file) {
	case ".go":
		return testLangGo
	case ".py":
		return testLangPython
	case ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs":
		return testLangJS
	case ".rs":
		return testLangRust
	}

	return ""
}

// isTestFile reports whether the file holds tests this editor can run.
func isTestFile(file, text string) bool {
	l, ok := testLangs[testLangOf(file)]

	return ok && l.isFile(filepath.ToSlash(file), text)
}

// foundTest is one test, or group of tests, of a non-Go file.
type foundTest struct {
	name string
	// class is the enclosing test class of a Python method.
	class string
	group bool
	line  int // zero based line of the declaration
}

func indentOf(line string) int { return len(line) - len(strings.TrimLeft(line, " \t")) }

func isCloser(line string) bool {
	t := strings.TrimSpace(line)

	return t != "" && strings.ContainsRune(")]}", rune(t[0]))
}

// headersAbove returns the line and the lines that open the blocks around it,
// nearest first, judged by indentation.
func headersAbove(lines []string, line int) []int {
	for line < len(lines) && strings.TrimSpace(lines[line]) == "" {
		line++
	}

	if line >= len(lines) {
		return nil
	}

	var out []int

	least := indentOf(lines[line]) + 1

	for i := line; i >= 0; i-- {
		t := strings.TrimSpace(lines[i])
		if t == "" || isCloser(lines[i]) || strings.HasPrefix(t, "//") || (strings.HasPrefix(t, "#") && !strings.HasPrefix(t, "#[")) {
			continue
		}

		if n := indentOf(lines[i]); n < least {
			least = n

			out = append(out, i)
		}
	}

	return out
}

// testAt is the Python, JavaScript or Rust test that encloses a zero-based
// line. Go is resolved from its parse tree instead.
func testAt(file string, lines []string, line int) (foundTest, bool) {
	lang := testLangOf(file)
	l := testLangs[lang]

	// Rust needs no file check: only a fn under a test attribute resolves. This
	// keeps the gutter from joining the whole file on every repaint.
	if l.decl == nil || line < 0 || line >= len(lines) || (lang != testLangRust && !l.isFile(filepath.ToSlash(file), "")) {
		return foundTest{}, false
	}

	// A click on a decorator or attribute belongs to what it decorates.
	for line+1 < len(lines) {
		t := strings.TrimSpace(lines[line])
		if !strings.HasPrefix(t, "@") && !strings.HasPrefix(t, "#[") {
			break
		}

		line++
	}

	name := func(i int) string {
		m := l.decl.FindStringSubmatch(lines[i])
		if m == nil {
			return ""
		}

		for _, g := range m[1:] {
			if g != "" {
				return g
			}
		}

		return ""
	}

	heads := headersAbove(lines, line)

	switch lang {
	case testLangPython:
		return pythonTest(lines, heads, name)
	case testLangRust:
		for _, i := range heads {
			n := name(i)
			if n == "" {
				continue
			}

			for j := i - 1; j >= 0; j-- {
				t := strings.TrimSpace(lines[j])
				if rustTestAttr.MatchString(t) {
					return foundTest{name: n, line: i}, true
				}

				if !strings.HasPrefix(t, "#[") && !strings.HasPrefix(t, "//") {
					break
				}
			}
		}
	case testLangJS:
		for _, i := range heads {
			if n := name(i); n != "" {
				return foundTest{
					name:  strings.NewReplacer(`\'`, `'`, `\"`, `"`, "\\`", "`", `\\`, `\`).Replace(n),
					group: strings.HasPrefix(strings.TrimSpace(lines[i]), "describe"),
					line:  i,
				}, true
			}
		}
	}

	return foundTest{}, false
}

func pythonTest(lines []string, heads []int, name func(int) string) (foundTest, bool) {
	var found foundTest

	ok := false

	for _, i := range heads {
		if c := pyClass.FindStringSubmatch(lines[i]); c != nil {
			if !strings.HasPrefix(c[1], "Test") && !strings.Contains(c[3], "TestCase") {
				return foundTest{}, false
			}

			if ok {
				found.class = c[1]

				return found, true
			}

			return foundTest{name: c[1], group: true, line: i}, true
		}

		if n := name(i); n != "" {
			found, ok = foundTest{name: n, line: i}, true
		} else if ok && strings.Contains(lines[i], "def ") {
			// A test function nested in another function is not collected.
			return foundTest{}, false
		}
	}

	return found, ok
}

type testScope int

const (
	scopeOneTest testScope = iota
	scopeTestFile
	scopeTestFolder
)

// testRun is a command and the workspace directory it starts in.
type testRun struct {
	dir  string
	argv []string
}

// projectDir walks up from dir to the first directory holding a manifest.
func (a *App) projectDir(dir string, manifests []string) (string, bool) {
	for {
		for _, m := range manifests {
			if _, err := a.ws.readFile(path.Join(dir, m)); err == nil {
				return dir, true
			}
		}

		up := path.Dir(dir)
		if up == dir || dir == "." {
			return "", false
		}

		dir = up
	}
}

func relTo(dir, p string) string {
	if dir != "." {
		p = strings.TrimPrefix(strings.TrimPrefix(p, dir), "/")
	}

	if p == "" {
		return "."
	}

	// A leading dash would read as a flag.
	if strings.HasPrefix(p, "-") {
		return "./" + p
	}

	return p
}

// testCommandFor builds the command for one non-Go test, file or folder.
// target is the file or folder; test is used by scopeOneTest only.
func (a *App) testCommandFor(lang, target string, scope testScope, test foundTest) (testRun, bool) {
	from := target
	if scope != scopeTestFolder {
		from = path.Dir(target)
	}

	dir, ok := a.projectDir(from, testLangs[lang].manifests)
	if !ok {
		// A script folder without a manifest runs where the file is.
		if lang == testLangRust {
			return testRun{}, false
		}

		dir = from
	}

	rel := relTo(dir, target)

	switch lang {
	case testLangPython:
		return a.pythonCommand(dir, target, rel, scope, test), true
	case testLangJS:
		return a.jsCommand(dir, rel, scope, test)
	case testLangRust:
		return rustCommand(dir, rel, scope, test)
	}

	return testRun{}, false
}

var pyModule = regexp.MustCompile(`^[A-Za-z_]\w*(/[A-Za-z_]\w*)*\.py$`)

func (a *App) pythonCommand(dir, target, rel string, scope testScope, test foundTest) testRun {
	python := "python3"
	if runtime.GOOS == "windows" && !remote.IsRemotePath(a.ws.Abs(dir)) {
		python = "python"
	}

	for _, venv := range []string{".venv/bin/python", ".venv/Scripts/python.exe"} {
		abs := a.ws.Abs(path.Join(dir, venv))
		if _, err := remote.Stat(abs); err == nil {
			python = abs
		}
	}

	argv := []string{python, "-m"}

	unit := false
	if scope != scopeTestFolder {
		if raw, err := a.ws.readFile(target); err == nil {
			text := string(raw)
			unit = strings.Contains(text, "TestCase") && strings.Contains(text, "unittest") && !strings.Contains(text, "pytest")
		}
	}

	if unit && pyModule.MatchString(rel) {
		name := strings.ReplaceAll(strings.TrimSuffix(rel, ".py"), "/", ".")

		if scope == scopeOneTest {
			if test.class != "" {
				name += "." + test.class
			}

			name += "." + test.name
		}

		return testRun{dir, append(argv, "unittest", name)}
	}

	if scope == scopeOneTest {
		if test.class != "" {
			rel += "::" + test.class
		}

		rel += "::" + test.name
	}

	return testRun{dir, append(argv, "pytest", rel)}
}

// jsRunner picks the runner of the package at dir.
func (a *App) jsRunner(dir string) string {
	raw, err := a.ws.readFile(path.Join(dir, "package.json"))
	if err != nil {
		return "node"
	}

	var pkg struct {
		Scripts         map[string]string `json:"scripts"`
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}

	if json.Unmarshal(raw, &pkg) != nil {
		return ""
	}

	// The test script says what really runs; dependencies are the fallback.
	script := pkg.Scripts["test"]
	if strings.Contains(script, "node --test") {
		return "node"
	}

	for _, runner := range []string{"vitest", "jest", "mocha"} {
		if strings.Contains(script, runner) {
			return runner
		}
	}

	for _, runner := range []string{"vitest", "jest", "mocha"} {
		if pkg.Dependencies[runner] != "" || pkg.DevDependencies[runner] != "" {
			return runner
		}
	}

	return "node"
}

func (a *App) jsCommand(dir, rel string, scope testScope, test foundTest) (testRun, bool) {
	runner := a.jsRunner(dir)
	pattern := regexp.QuoteMeta(test.name)

	if !test.group {
		pattern += "$"
	}

	var argv []string

	switch runner {
	case "vitest":
		argv = []string{"npx", "--no-install", "vitest", "run"}
		if rel != "." {
			argv = append(argv, rel)
		}

		if scope == scopeOneTest {
			argv = append(argv, "--testNamePattern="+pattern)
		}
	case "jest":
		argv = []string{"npx", "--no-install", "jest"}

		switch {
		case scope != scopeTestFolder:
			argv = append(argv, "--runTestsByPath", rel)
		case rel != ".":
			argv = append(argv, regexp.QuoteMeta(rel)+"/")
		}

		if scope == scopeOneTest {
			argv = append(argv, "--testNamePattern="+pattern)
		}
	case "mocha":
		argv = []string{"npx", "--no-install", "mocha"}
		if scope == scopeTestFolder {
			argv = append(argv, "--recursive")
		}

		argv = append(argv, rel)

		if scope == scopeOneTest {
			argv = append(argv, "--grep="+pattern)
		}
	case "node":
		// node --test cannot read TypeScript or JSX without extra setup.
		if scope != scopeTestFolder && !strings.HasSuffix(rel, "js") {
			return testRun{}, false
		}

		argv = []string{"node", "--test"}
		if scope == scopeOneTest {
			argv = append(argv, "--test-name-pattern="+pattern)
		}

		switch {
		case scope != scopeTestFolder:
			argv = append(argv, rel)
		case rel != ".":
			argv = append(argv, rel+"/**/*.{test,spec}.{js,mjs,cjs}")
		}
	default:
		return testRun{}, false
	}

	return testRun{dir, argv}, true
}

var rustModulePath = regexp.MustCompile(`^[A-Za-z_]\w*(/[A-Za-z_]\w*)*$`)

func rustCommand(dir, rel string, scope testScope, test foundTest) (testRun, bool) {
	argv := []string{"cargo", "test"}

	if scope == scopeOneTest {
		return testRun{dir, append(argv, test.name)}, true
	}

	if name, ok := strings.CutPrefix(rel, "tests/"); ok && scope == scopeTestFile && !strings.Contains(name, "/") {
		return testRun{dir, append(argv, "--test="+strings.TrimSuffix(name, ".rs"))}, true
	}

	if mod, ok := strings.CutPrefix(rel, "src/"); ok {
		mod = strings.TrimSuffix(strings.TrimSuffix(mod, ".rs"), "/mod")
		if mod != "lib" && mod != "main" && mod != "mod" && rustModulePath.MatchString(mod) {
			argv = append(argv, strings.ReplaceAll(mod, "/", "::")+"::")
		}
	}

	return testRun{dir, argv}, true
}

// batchSafe reports whether arguments survive a Windows batch file, which
// hands them to cmd.exe again.
func batchSafe(argv []string) bool {
	return !strings.ContainsAny(strings.Join(argv, ""), "&|<>^%!\"\r\n")
}

// startTestCommand runs a test command in its own terminal, without a shell.
func (a *App) startTestCommand(ctx context.Context, run testRun) {
	dir := a.ws.Abs(run.dir)
	if run.dir == "." {
		dir = a.ws.Root
	}

	program, args := run.argv[0], run.argv[1:]

	switch {
	case remote.IsRemotePath(dir):
		// The remote host only takes an absolute program; env finds it.
		program, args = "/usr/bin/env", run.argv
	case runtime.GOOS == "windows" && (program == "npx" || program == "node") && !batchSafe(args):
		a.showToast("info", "Cannot run", "The test name has characters Windows cannot pass safely.")

		return
	}

	a.startTerminalCommand(ctx, program, args, dir)
}

// runFileTests runs one non-Go test (scopeOneTest), a file or a folder.
func (a *App) runFileTests(ctx context.Context, lang, target string, scope testScope, test foundTest) {
	if a.ws == nil || a.ws.Sample || a.ws.Root == "" {
		a.showToast("info", "Nothing to run", "Open a project on disk.")

		return
	}

	if a.isDirty(target) {
		a.showToast("info", "Save first", "The test runner reads the file on disk.")

		return
	}

	run, ok := a.testCommandFor(lang, target, scope, test)
	if !ok {
		a.showToast("info", "Nothing to run", "No test runner is known for "+path.Base(target)+".")

		return
	}

	a.startTestCommand(ctx, run)
}

// testNameOnLine is the test declared on a zero-based line, or "".
func testNameOnLine(file string, lines []string, line int) string {
	if line < 0 || line >= len(lines) {
		return ""
	}

	if testLangOf(file) == testLangGo {
		return testFuncName(file, lines[line])
	}

	l := testLangs[testLangOf(file)]
	if l.decl == nil || !l.decl.MatchString(lines[line]) {
		return ""
	}

	t, ok := testAt(file, lines, line)
	if !ok || t.line != line {
		return ""
	}

	return t.name
}

// runTestOnLine runs the test declared on a zero-based line.
func (a *App) runTestOnLine(ctx context.Context, file string, lines []string, line int) {
	if testLangOf(file) == testLangGo {
		a.runGutterTest(ctx, file, testNameOnLine(file, lines, line))

		return
	}

	if t, ok := testAt(file, lines, line); ok {
		a.runFileTests(ctx, testLangOf(file), file, scopeOneTest, t)
	}
}

// folderTestLang picks what "Run Tests in Folder" runs: the language of the
// first test file below the folder, else of the project around it.
func (a *App) folderTestLang(dir string) string {
	budget := 500

	var walk func(string) string

	walk = func(d string) string {
		entries, err := remote.ReadDir(a.ws.Abs(d))
		if err != nil {
			return ""
		}

		var below []string

		for _, e := range entries {
			if budget--; budget < 0 {
				return ""
			}

			p := path.Join(d, e.Name())

			switch {
			case e.IsDir():
				if !skipDir(e.Name()) && e.Name() != "target" && e.Name() != "venv" {
					below = append(below, p)
				}
			case testLangOf(p) == testLangRust:
				if raw, err := a.ws.readFile(p); err == nil && isTestFile(p, string(raw)) {
					return testLangRust
				}
			case isTestFile(p, ""):
				return testLangOf(p)
			}
		}

		for _, p := range below {
			if lang := walk(p); lang != "" {
				return lang
			}
		}

		return ""
	}

	if lang := walk(dir); lang != "" {
		return lang
	}

	for _, lang := range []string{testLangGo, testLangRust, testLangJS, testLangPython} {
		if _, ok := a.projectDir(dir, testLangs[lang].manifests); ok {
			return lang
		}
	}

	return testLangGo
}
