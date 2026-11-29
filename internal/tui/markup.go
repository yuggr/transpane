package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// markupState tracks the Markdown block context the viewer needs: fenced code
// blocks and indented code blocks. Inline code recognition uses the same
// backtick scanner, so literal code block content and escaped backticks are
// never rewritten by the display styles.
type markupState struct {
	fenceChar  byte
	fenceLen   int
	indented   bool
	afterBlank bool
}

// codeLine reports whether one physical line belongs to a code block. Call it
// once per line, in order. A blank line is code only while an indented block
// is open; fenced blocks keep every line until their closing fence.
func (m *markupState) codeLine(line string) bool {
	blank := strings.TrimSpace(line) == ""
	if m.fenceChar != 0 {
		if closingFence(line, m.fenceChar, m.fenceLen) {
			m.fenceChar = 0
			m.fenceLen = 0
			m.afterBlank = true
		}
		return true
	}
	if m.indented {
		if blank || indentedCodeLine(line) {
			m.afterBlank = blank
			return true
		}
		m.indented = false
	}
	if char, length, ok := openingFence(line); ok {
		m.fenceChar = char
		m.fenceLen = length
		m.afterBlank = false
		return true
	}
	if blank {
		m.afterBlank = true
		return false
	}
	if m.afterBlank && indentedCodeLine(line) {
		m.indented = true
		m.afterBlank = false
		return true
	}
	m.afterBlank = false
	return false
}

// leadingWhitespace returns the byte offset and display width of the leading
// spaces and tabs. Tabs use the viewer's tab stops.
func leadingWhitespace(line string) (int, int) {
	index, width := 0, 0
	for index < len(line) {
		switch line[index] {
		case ' ':
			width++
		case '\t':
			width += displayTabWidth - width%displayTabWidth
		default:
			return index, width
		}
		index++
	}
	return index, width
}

func openingFence(line string) (byte, int, bool) {
	index, width := leadingWhitespace(line)
	if width > 3 || index >= len(line) {
		return 0, 0, false
	}
	char := line[index]
	if char != '`' && char != '~' {
		return 0, 0, false
	}
	length := 0
	for index+length < len(line) && line[index+length] == char {
		length++
	}
	if length < 3 {
		return 0, 0, false
	}
	// A backtick fence cannot carry backticks in its info string.
	if char == '`' && strings.ContainsRune(line[index+length:], '`') {
		return 0, 0, false
	}
	return char, length, true
}

func closingFence(line string, char byte, openLength int) bool {
	index, width := leadingWhitespace(line)
	if width > 3 || index >= len(line) {
		return false
	}
	length := 0
	for index+length < len(line) && line[index+length] == char {
		length++
	}
	if length < openLength {
		return false
	}
	return strings.Trim(line[index+length:], " \t") == ""
}

func indentedCodeLine(line string) bool {
	_, width := leadingWhitespace(line)
	return width >= 4
}

type backtickRun struct {
	start   int
	end     int
	escaped bool
}

func backtickRuns(line string) []backtickRun {
	runs := []backtickRun{}
	for index := 0; index < len(line); {
		if line[index] != '`' {
			index++
			continue
		}
		start := index
		for index < len(line) && line[index] == '`' {
			index++
		}
		runs = append(runs, backtickRun{
			start:   start,
			end:     index,
			escaped: backslashEscaped(line, start),
		})
	}
	return runs
}

// backslashEscaped reports whether the byte at index is escaped by an odd
// number of preceding backslashes. Escaped backticks stay literal in display.
func backslashEscaped(line string, index int) bool {
	count := 0
	for position := index - 1; position >= 0 && line[position] == '\\'; position-- {
		count++
	}
	return count%2 == 1
}

// highlightInlineCode removes well-formed single-line backtick delimiters and
// wraps the content in the code style. Escaped backticks, unmatched runs and
// spans with leading or trailing whitespace keep their original characters.
func highlightInlineCode(line, open string) string {
	if open == "" {
		return line
	}
	runs := backtickRuns(line)
	if len(runs) == 0 {
		return line
	}
	// next[i] is the nearest later unescaped run with the same delimiter
	// length. Computing it once keeps pathological lines linear.
	next := make([]int, len(runs))
	last := map[int]int{}
	for index := len(runs) - 1; index >= 0; index-- {
		next[index] = -1
		run := runs[index]
		if run.escaped {
			continue
		}
		length := run.end - run.start
		if later, ok := last[length]; ok {
			next[index] = later
		}
		last[length] = index
	}

	var builder strings.Builder
	used := make([]bool, len(runs))
	written := 0
	for index, run := range runs {
		if used[index] {
			continue
		}
		if run.escaped {
			builder.WriteString(line[written:run.end])
			written = run.end
			continue
		}
		closeIndex := next[index]
		if closeIndex < 0 {
			builder.WriteString(line[written:run.end])
			written = run.end
			continue
		}
		closeRun := runs[closeIndex]
		content := line[run.end:closeRun.start]
		if content == "" || strings.HasPrefix(content, " ") || strings.HasSuffix(content, " ") {
			// Ambiguous span: keep the opening delimiter literal and let the
			// closing run be considered as a later opener.
			builder.WriteString(line[written:run.end])
			written = run.end
			continue
		}
		builder.WriteString(line[written:run.start])
		builder.WriteString(open)
		builder.WriteString(content)
		builder.WriteString(ansi.ResetStyle)
		for inner := index; inner <= closeIndex; inner++ {
			used[inner] = true
		}
		written = closeRun.end
	}
	builder.WriteString(line[written:])
	return builder.String()
}
