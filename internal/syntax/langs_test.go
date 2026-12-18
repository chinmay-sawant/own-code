package syntax

import (
	"strings"
	"testing"
)

func classAt(lines [][]Segment, word string) string {
	for _, line := range lines {
		for _, seg := range line {
			if strings.TrimSpace(seg.Text) == word {
				return seg.Class
			}
		}
	}

	return ""
}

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
		{"rust", "src/main.rs", LangRust, []string{
			"// note", "pub fn parse<'a>(input: &'a str) -> Result<Config, Error> {", "    let n: u32 = 42;", "    \"text\"", "}", "struct Config {}",
		}, []want{{"// note", ClassCom}, {"fn", ClassKw}, {"parse", ClassFn}, {"let", ClassKw}, {"u32", ClassType}, {"42", ClassNum}, {"\"text\"", ClassStr}, {"Config", ClassType}}},
		{"c", "src/main.c", LangC, []string{
			"#include <stdio.h>", "/* block", "still */", "static int main(void) {", "  return 0; // done", "}",
		}, []want{{"#include <stdio.h>", ClassMeta}, {"static", ClassKw}, {"int", ClassType}, {"return", ClassKw}, {"0", ClassNum}, {"// done", ClassCom}}},
		{"cpp", "src/a.cpp", LangCpp, []string{"namespace app {", "class Widget : public Base {", "  std::string name = nullptr;", "};"},
			[]want{{"namespace", ClassKw}, {"app", ClassType}, {"class", ClassKw}, {"Widget", ClassType}, {"public", ClassKw}, {"nullptr", ClassLit}}},
		{"java", "A.java", LangJava, []string{"@Override", "public class Main extends Base {", "  private String name = \"x\";", "  boolean ok = true;", "}"},
			[]want{{"@Override", ClassDec}, {"class", ClassKw}, {"Main", ClassType}, {"private", ClassKw}, {"\"x\"", ClassStr}, {"true", ClassLit}}},
		{"csharp", "A.cs", LangCSharp, []string{"using System;", "namespace Demo {", "  public async Task Run() { await Foo(); }", "}"},
			[]want{{"using", ClassKw}, {"namespace", ClassKw}, {"Demo", ClassType}, {"async", ClassKw}, {"Task", ClassType}, {"await", ClassKw}}},
		{"ruby", "a.rb", LangRuby, []string{"# comment", "class Greeter", "  def hello(name)", "    @count = 1", "    puts \"hi\"", "  end", "end"},
			[]want{{"# comment", ClassCom}, {"class", ClassKw}, {"Greeter", ClassType}, {"def", ClassKw}, {"hello", ClassFn}, {"@count", ClassVar}, {"\"hi\"", ClassStr}}},
		{"php", "a.php", LangPHP, []string{"<?php", "function add($a, $b) {", "  return $a + $b; # sum", "}"},
			[]want{{"function", ClassKw}, {"add", ClassFn}, {"$a", ClassVar}, {"return", ClassKw}, {"# sum", ClassCom}}},
		{"sql", "q.sql", LangSQL, []string{"-- report", "SELECT id, name FROM users", "WHERE active = TRUE AND age > 21;", "/* multi", "line */"},
			[]want{{"-- report", ClassCom}, {"SELECT", ClassKw}, {"FROM", ClassKw}, {"WHERE", ClassKw}, {"TRUE", ClassLit}, {"21", ClassNum}}},
		{"toml", "Cargo.toml", LangTOML, []string{"# cfg", "[package]", "name = \"demo\"", "debug = true", "n = 5"},
			[]want{{"# cfg", ClassCom}, {"[package]", ClassType}, {"\"demo\"", ClassStr}, {"true", ClassLit}, {"5", ClassNum}}},
		{"dockerfile", "Dockerfile", LangDockerfile, []string{"# base", "FROM golang:1.22 AS build", "ENV HOME=$HOME", "RUN echo \"hi\""},
			[]want{{"# base", ClassCom}, {"FROM", ClassKw}, {"AS", ClassKw}, {"ENV", ClassKw}, {"$HOME", ClassVar}, {"RUN", ClassKw}, {"\"hi\"", ClassStr}}},
		{"makefile", "Makefile", LangMakefile, []string{"# rules", "ifeq ($(OS),Windows_NT)", "CC := gcc", "build:", "\t$(CC) -o app main.c"},
			[]want{{"# rules", ClassCom}, {"ifeq", ClassKw}, {"$(OS)", ClassVar}, {"$(CC)", ClassVar}}},
		{"lua", "init.lua", LangLua, []string{"-- note", "local function add(a, b)", "  return a + b", "end", "local s = 'x'", "x = nil"},
			[]want{{"-- note", ClassCom}, {"local", ClassKw}, {"function", ClassKw}, {"add", ClassFn}, {"return", ClassKw}, {"'x'", ClassStr}, {"nil", ClassLit}}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			if got := LanguageOf(c.path); got != c.lang {
				t.Fatalf("LanguageOf(%s) = %s, want %s", c.path, got, c.lang)
			}

			if info := LanguageInfo(c.lang); info.Label == "Plain text" || info.Badge == "" {
				t.Fatalf("no label for %s: %+v", c.lang, info)
			}

			lines := Tokenize(c.lang, c.src)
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

	lines := Tokenize(LangC, []string{"int a; /* open", "int hidden;", "close */ int b;"})

	if len(lines[1]) != 1 || lines[1][0].Class != ClassCom {
		t.Fatalf("comment body highlighted as code: %+v", lines[1])
	}

	if classAt(lines[2:], "int") != ClassType {
		t.Fatalf("code after the comment lost its class: %+v", lines[2])
	}
}

func TestOutlineExtra(t *testing.T) {
	t.Parallel()

	cases := []struct {
		lang string
		src  []string
		want []string
	}{
		{LangRust, []string{"pub struct Config {}", "impl Config {", "    pub fn new() -> Self {}", "}", "fn main() {}"}, []string{"Config", "Config", "new", "main"}},
		{LangJava, []string{"public class Main {", "    public static void run(int x) {", "    }", "}"}, []string{"Main", "run"}},
		{LangRuby, []string{"class A", "  def go", "  end", "end"}, []string{"A", "go"}},
		{LangPHP, []string{"class A {", "  public function go() {}", "}"}, []string{"A", "go"}},
		{LangSQL, []string{"CREATE TABLE users (", "  id int", ");", "create or replace view v as select 1;"}, []string{"users", "v"}},
		{LangLua, []string{"local function add(a) end", "function M.sub() end"}, []string{"add", "M.sub"}},
		{LangMakefile, []string{"CC := gcc", "build: deps", "\tgo build", "clean:"}, []string{"build", "clean"}},
		{LangTOML, []string{"[package]", "name = \"x\"", "[[bin]]"}, []string{"package", "bin"}},
		{LangDockerfile, []string{"FROM golang AS build", "RUN go build"}, []string{"build"}},
	}

	for _, c := range cases {
		rows := OutlineExtra(c.lang, c.src)

		var got []string
		for _, row := range rows {
			got = append(got, row.Name)
		}

		if strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("%s outline = %v, want %v", c.lang, got, c.want)
		}
	}
}

func TestExtraLanguagePaths(t *testing.T) {
	t.Parallel()

	for path, want := range map[string]string{
		"build/Dockerfile.dev": LangDockerfile, "a/GNUmakefile": LangMakefile, "x/lib.hpp": LangCpp,
		"x/util.h": LangC, "Gemfile": LangRuby, "x/app.cs": LangCSharp,
	} {
		if got := LanguageOf(path); got != want {
			t.Errorf("LanguageOf(%s) = %s, want %s", path, got, want)
		}
	}
}
