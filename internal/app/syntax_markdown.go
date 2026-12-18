package app

import "github.com/chinmay-sawant/own-code/internal/syntax"

func markdownInline(text string) []segment {
	return syntax.MarkdownInline(text)
}

func headingLevel(r []rune) (int, int) {
	return syntax.HeadingLevel(r)
}

func isMarkdownHR(trimmed string) bool {
	return syntax.IsMarkdownHR(trimmed)
}

func headingClass(level int) string {
	return syntax.HeadingClass(level)
}

func markdownLine(line string) []segment {
	return syntax.MarkdownLine(line)
}
