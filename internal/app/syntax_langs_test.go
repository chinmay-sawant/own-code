package app

import (
	"strings"
	"testing"
)

// classAt returns the class the highlighter gives the first run whose text is
// exactly word, or "" when no run matches.
func classAt(lines [][]segment, word string) string {
	for _, line := range lines {
		for _, seg := range line {
			if strings.TrimSpace(seg.Text) == word {
				return seg.Class
			}
		}
	}

	return ""
}

// TestExtraLanguageHarness is the shared harness: every added language gets
// one sample and a list of word -> class expectations. A new lexer needs a row
// here, nothing else.
func TestExtraLanguageHarness(t *testing.T) {
	t.Parallel()

	type want struct{ word, class string }

	cases := []struct {
		name  string
		path  string
		lang  string
		src   []string
		wants []want
	}{
		{"rust", "src/main.rs", langRust, []string{
			"// note", "pub fn parse<'a>(input: &'a str) -> Result<Config, Error> {", "    let n: u32 = 42;", "    \"text\"", "}", "struct Config {}",
		}, []want{{"// note", classCom}, {"fn", classKw}, {"parse", classFn}, {"let", classKw}, {"u32", classType}, {"42", classNum}, {"\"text\"", classStr}, {"Config", classType}}},
		{"c", "src/main.c", langC, []string{
			"#include <stdio.h>", "/* block", "still */", "static int main(void) {", "  return 0; // done", "}",
		}, []want{{"#include <stdio.h>", classMeta}, {"static", classKw}, {"int", classType}, {"return", classKw}, {"0", classNum}, {"// done", classCom}}},
		{"cpp", "src/a.cpp", langCpp, []string{"namespace app {", "class Widget : public Base {", "  std::string name = nullptr;", "};"},
			[]want{{"namespace", classKw}, {"app", classType}, {"class", classKw}, {"Widget", classType}, {"public", classKw}, {"nullptr", classLit}}},
		{"java", "A.java", langJava, []string{"@Override", "public class Main extends Base {", "  private String name = \"x\";", "  boolean ok = true;", "}"},
			[]want{{"@Override", classDec}, {"class", classKw}, {"Main", classType}, {"private", classKw}, {"\"x\"", classStr}, {"true", classLit}}},
		{"csharp", "A.cs", langCSharp, []string{"using System;", "namespace Demo {", "  public async Task Run() { await Foo(); }", "}"},
			[]want{{"using", classKw}, {"namespace", classKw}, {"Demo", classType}, {"async", classKw}, {"Task", classType}, {"await", classKw}}},
		{"ruby", "a.rb", langRuby, []string{"# comment", "class Greeter", "  def hello(name)", "    @count = 1", "    puts \"hi\"", "  end", "end"},
			[]want{{"# comment", classCom}, {"class", classKw}, {"Greeter", classType}, {"def", classKw}, {"hello", classFn}, {"@count", classVar}, {"\"hi\"", classStr}}},
		{"php", "a.php", langPHP, []string{"<?php", "function add($a, $b) {", "  return $a + $b; # sum", "}"},
			[]want{{"function", classKw}, {"add", classFn}, {"$a", classVar}, {"return", classKw}, {"# sum", classCom}}},
		{"sql", "q.sql", langSQL, []string{"-- report", "SELECT id, name FROM users", "WHERE active = TRUE AND age > 21;", "/* multi", "line */"},
			[]want{{"-- report", classCom}, {"SELECT", classKw}, {"FROM", classKw}, {"WHERE", classKw}, {"TRUE", classLit}, {"21", classNum}}},
		{"toml", "Cargo.toml", langTOML, []string{"# cfg", "[package]", "name = \"demo\"", "debug = true", "n = 5"},
			[]want{{"# cfg", classCom}, {"[package]", classType}, {"\"demo\"", classStr}, {"true", classLit}, {"5", classNum}}},
		{"dockerfile", "Dockerfile", langDockerfile, []string{"# base", "FROM golang:1.22 AS build", "ENV HOME=$HOME", "RUN echo \"hi\""},
			[]want{{"# base", classCom}, {"FROM", classKw}, {"AS", classKw}, {"ENV", classKw}, {"$HOME", classVar}, {"RUN", classKw}, {"\"hi\"", classStr}}},
		{"makefile", "Makefile", langMakefile, []string{"# rules", "ifeq ($(OS),Windows_NT)", "CC := gcc", "build:", "\t$(CC) -o app main.c"},
			[]want{{"# rules", classCom}, {"ifeq", classKw}, {"$(OS)", classVar}, {"$(CC)", classVar}}},
		{"lua", "init.lua", langLua, []string{"-- note", "local function add(a, b)", "  return a + b", "end", "local s = 'x'", "x = nil"},
			[]want{{"-- note", classCom}, {"local", classKw}, {"function", classKw}, {"add", classFn}, {"return", classKw}, {"'x'", classStr}, {"nil", classLit}}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			if got := languageOf(c.path); got != c.lang {
				t.Fatalf("languageOf(%s) = %s, want %s", c.path, got, c.lang)
			}

			if info := languageInfo(c.lang); info.Label == "Plain text" || info.Badge == "" {
				t.Fatalf("no label for %s: %+v", c.lang, info)
			}

			lines := tokenize(c.lang, c.src)
			if len(lines) != len(c.src) {
				t.Fatalf("got %d lines, want %d", len(lines), len(c.src))
			}

			for i, line := range lines {
				if got := lineText(line); strings.TrimRight(got, " ") != strings.TrimRight(c.src[i], " ") && strings.TrimSpace(c.src[i]) != "" {
					t.Fatalf("line %d lost text: %q vs %q", i, got, c.src[i])
				}
			}

			for _, w := range c.wants {
				if got := classAt(lines, w.word); got != w.class {
					t.Errorf("%s: %q is %q, want %q", c.name, w.word, got, w.class)
				}
			}
		})
	}
}

func TestExtraLanguageMultilineBlockComment(t *testing.T) {
	t.Parallel()

	lines := tokenize(langC, []string{"int a; /* open", "int hidden;", "close */ int b;"})

	if len(lines[1]) != 1 || lines[1][0].Class != classCom {
		t.Fatalf("comment body highlighted as code: %+v", lines[1])
	}

	if classAt(lines[2:], "int") != classType {
		t.Fatalf("code after the comment lost its class: %+v", lines[2])
	}
}

func TestExtraLanguageOutlines(t *testing.T) {
	t.Parallel()

	cases := []struct {
		lang string
		src  []string
		want []string
	}{
		{langRust, []string{"pub struct Config {}", "impl Config {", "    pub fn new() -> Self {}", "}", "fn main() {}"}, []string{"Config", "Config", "new", "main"}},
		{langJava, []string{"public class Main {", "    public static void run(int x) {", "    }", "}"}, []string{"Main", "run"}},
		{langRuby, []string{"class A", "  def go", "  end", "end"}, []string{"A", "go"}},
		{langPHP, []string{"class A {", "  public function go() {}", "}"}, []string{"A", "go"}},
		{langSQL, []string{"CREATE TABLE users (", "  id int", ");", "create or replace view v as select 1;"}, []string{"users", "v"}},
		{langLua, []string{"local function add(a) end", "function M.sub() end"}, []string{"add", "M.sub"}},
		{langMakefile, []string{"CC := gcc", "build: deps", "\tgo build", "clean:"}, []string{"build", "clean"}},
		{langTOML, []string{"[package]", "name = \"x\"", "[[bin]]"}, []string{"package", "bin"}},
		{langDockerfile, []string{"FROM golang AS build", "RUN go build"}, []string{"build"}},
	}

	for _, c := range cases {
		rows := outline(c.lang, c.src)

		var got []string
		for _, row := range rows {
			got = append(got, row.Name)
		}

		if strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("%s outline = %v, want %v", c.lang, got, c.want)
		}
	}
}

func TestExtraLanguageCommentAndPaths(t *testing.T) {
	t.Parallel()

	for lang, prefix := range map[string]string{langRust: "//", langRuby: "#", langSQL: "--", langLua: "--", langMakefile: "#", langTOML: "#"} {
		style, ok := commentStyleFor(lang)
		if !ok || style.prefix != prefix {
			t.Errorf("comment style for %s = %+v, %v", lang, style, ok)
		}
	}

	for path, want := range map[string]string{
		"build/Dockerfile.dev": langDockerfile, "a/GNUmakefile": langMakefile, "x/lib.hpp": langCpp,
		"x/util.h": langC, "Gemfile": langRuby, "x/app.cs": langCSharp,
	} {
		if got := languageOf(path); got != want {
			t.Errorf("languageOf(%s) = %s, want %s", path, got, want)
		}
	}
}
