package app

import (
	"context"
	"slices"
	"strings"
	"testing"
)

const pyTests = `import pytest


class TestAuth:
    @pytest.mark.slow
    def test_logout(
        self,
    ):
        helper()


def test_login():
    def test_nested():
        pass

    assert True


def helper():
    pass
`

const pyUnit = `import unittest


class AuthCase(unittest.TestCase):
    def test_logout(self):
        pass
`

const jsTests = `import { x } from './x'

describe('auth', () => {
  it('logs in', () => {
    x()
  })

  it("$(touch pwned); ` + "`id`" + ` | rm -rf ~ \"q\"", () => {
    x()
  })
})
`

const rsTests = `pub fn helper() {}

#[cfg(test)]
mod tests {
    #[tokio::test]
    async fn logs_out() {
        helper();
    }
}
`

func providerApp(t *testing.T) *App {
	t.Helper()

	root := t.TempDir()
	writeTestFiles(t, root, map[string]string{
		"py/pyproject.toml":  "[project]\n",
		"py/tests/test_a.py": pyTests,
		"py/tests/test_u.py": pyUnit,
		"web/package.json":   `{"devDependencies":{"vitest":"1"}}`,
		"web/src/x.ts":       "export const x = () => {}\n",
		"web/src/a.test.ts":  jsTests,
		"jest/package.json":  `{"scripts":{"test":"jest --ci"}}`,
		"jest/a.spec.js":     jsTests,
		"mocha/package.json": `{"devDependencies":{"mocha":"1"}}`,
		"mocha/test/a.js":    jsTests,
		"node/package.json":  `{"scripts":{"test":"node --test"}}`,
		"node/a.test.mjs":    jsTests,
		"rs/Cargo.toml":      "[package]\nname = \"a\"\n",
		"rs/src/auth/s.rs":   rsTests,
	})

	a, err := New(root)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(a.Close)

	return a
}

func lineWith(t *testing.T, text, sub string) int {
	t.Helper()

	i := strings.Index(text, sub)
	if i < 0 {
		t.Fatalf("%q not found", sub)
	}

	return strings.Count(text[:i], "\n")
}

func TestProviderCommands(t *testing.T) {
	a := providerApp(t)
	hostile := "$(touch pwned); `id` | rm -rf ~ \"q\""

	for _, tc := range []struct {
		file, text, click string
		scope             testScope
		dir               string
		want              []string
	}{
		{"py/tests/test_a.py", pyTests, "helper()", scopeOneTest, "py", []string{"python3", "-m", "pytest", "tests/test_a.py::TestAuth::test_logout"}},
		{"py/tests/test_a.py", pyTests, "@pytest", scopeOneTest, "py", []string{"python3", "-m", "pytest", "tests/test_a.py::TestAuth::test_logout"}},
		{"py/tests/test_a.py", pyTests, "assert True", scopeOneTest, "py", []string{"python3", "-m", "pytest", "tests/test_a.py::test_login"}},
		{"py/tests/test_a.py", pyTests, "class TestAuth", scopeTestFile, "py", []string{"python3", "-m", "pytest", "tests/test_a.py"}},
		{"py/tests/test_u.py", pyUnit, "pass", scopeOneTest, "py", []string{"python3", "-m", "unittest", "tests.test_u.AuthCase.test_logout"}},
		{"web/src/a.test.ts", jsTests, "it('logs in'", scopeOneTest, "web", []string{"npx", "--no-install", "vitest", "run", "src/a.test.ts", "--testNamePattern=logs in$"}},
		{"jest/a.spec.js", jsTests, "describe(", scopeOneTest, "jest", []string{"npx", "--no-install", "jest", "--runTestsByPath", "a.spec.js", "--testNamePattern=auth"}},
		{"mocha/test/a.js", jsTests, "it('logs in'", scopeTestFile, "mocha", []string{"npx", "--no-install", "mocha", "test/a.js"}},
		{"node/a.test.mjs", jsTests, "it('logs in'", scopeOneTest, "node", []string{"node", "--test", "--test-name-pattern=logs in$", "a.test.mjs"}},
		{"rs/src/auth/s.rs", rsTests, "helper();", scopeOneTest, "rs", []string{"cargo", "test", "logs_out"}},
		{"rs/src/auth/s.rs", rsTests, "mod tests", scopeTestFile, "rs", []string{"cargo", "test", "auth::s::"}},
	} {
		lines := strings.Split(tc.text, "\n")

		var found foundTest
		if tc.scope == scopeOneTest {
			var ok bool
			if found, ok = testAt(tc.file, lines, lineWith(t, tc.text, tc.click)); !ok {
				t.Errorf("%s %q: no test", tc.file, tc.click)

				continue
			}
		}

		run, ok := a.testCommandFor(testLangOf(tc.file), tc.file, tc.scope, found)
		if !ok || run.dir != tc.dir || !slices.Equal(run.argv, tc.want) {
			t.Errorf("%s %q = %q %q, want %q %q", tc.file, tc.click, run.dir, run.argv, tc.dir, tc.want)
		}
	}

	// A hostile name stays one argument; no shell ever sees it.
	lines := strings.Split(jsTests, "\n")

	found, ok := testAt("web/src/a.test.ts", lines, lineWith(t, jsTests, "$(touch")+1)
	if !ok || found.name != hostile {
		t.Fatalf("hostile name = %q, %v", found.name, ok)
	}

	run, _ := a.testCommandFor(testLangJS, "web/src/a.test.ts", scopeOneTest, found)
	if last := run.argv[len(run.argv)-1]; last != "--testNamePattern="+`\$\(touch pwned\); `+"`id`"+` \| rm -rf ~ "q"$` {
		t.Fatalf("hostile argument = %q", last)
	}

	if batchSafe(run.argv) {
		t.Fatal("hostile name accepted for a Windows batch file")
	}

	for file, click := range map[string]string{"py/tests/test_a.py": "def helper", "rs/src/auth/s.rs": "pub fn helper"} {
		raw, _ := a.ws.readFile(file)
		if got, ok := testAt(file, strings.Split(string(raw), "\n"), lineWith(t, string(raw), click)); ok {
			t.Errorf("%s: helper resolved to %q", file, got.name)
		}
	}

	for dir, want := range map[string]string{"py": testLangPython, "web": testLangJS, "rs": testLangRust} {
		if got := a.folderTestLang(dir); got != want {
			t.Errorf("folder %s = %q, want %q", dir, got, want)
		}
	}
}

func TestEditorMenuOtherLanguages(t *testing.T) {
	a := providerApp(t)
	ctx := context.Background()

	for _, tc := range []struct{ file, click string }{
		{"py/tests/test_a.py", "helper()"},
		{"web/src/a.test.ts", "x()"},
		{"rs/src/auth/s.rs", "helper();"},
	} {
		a.openFile(tc.file)

		got := menuLabels(clickOn(t, a, tc.click))
		for _, label := range []string{"Run File Tests", "Run Folder Tests"} {
			if !slices.Contains(got, label) {
				t.Errorf("%s: missing %q in %q", tc.file, label, got)
			}
		}

		if slices.Contains(got, "Debug Test") || slices.Contains(got, "Run Test with Coverage") {
			t.Errorf("%s: Go-only rows in %q", tc.file, got)
		}
	}

	a.openFile("web/src/a.test.ts")

	rows := clickOn(t, a, "'./x'")
	if err := a.runMenuItem(ctx, menuRowByLabel(t, rows, "Go to Import").ID); err != nil {
		t.Fatal(err)
	}

	if got := a.activeDocPath(); got != "web/src/x.ts" {
		t.Fatalf("Go to Import opened %q", got)
	}
}
