package tui

import (
	"sort"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

var codeBlockParser = goldmark.DefaultParser()

// markdownCodeLines returns the physical lines that belong to Markdown code
// blocks, including blocks inside blockquotes and list items. Goldmark
// supplies the block ranges; the fence lines around a fenced block are added
// so their backticks are never treated as inline delimiters. The boolean
// slice has one entry per physical line.
func markdownCodeLines(source string) []bool {
	code := make([]bool, strings.Count(source, "\n")+1)
	if !mayContainCodeBlock(source) {
		return code
	}
	starts := lineStarts(source)
	document := codeBlockParser.Parse(text.NewReader([]byte(source)))
	_ = ast.Walk(document, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch node.(type) {
		case *ast.FencedCodeBlock:
			lines := node.Lines()
			if lines == nil || lines.Len() == 0 {
				return ast.WalkContinue, nil
			}
			first := lineIndexAt(starts, lines.At(0).Start)
			last := lineIndexAt(starts, segmentEnd(lines.At(lines.Len()-1)))
			for line := max(first-1, 0); line <= min(last+1, len(code)-1); line++ {
				code[line] = true
			}
		case *ast.CodeBlock:
			lines := node.Lines()
			for index := 0; index < lines.Len(); index++ {
				segment := lines.At(index)
				first := lineIndexAt(starts, segment.Start)
				last := lineIndexAt(starts, segmentEnd(segment))
				for line := first; line <= last; line++ {
					code[line] = true
				}
			}
		}
		return ast.WalkContinue, nil
	})
	return code
}

// mayContainCodeBlock keeps the common prose case out of the Markdown parser.
// Every code block needs either a fence or four leading spaces (a tab counts).
func mayContainCodeBlock(source string) bool {
	return strings.Contains(source, "```") ||
		strings.Contains(source, "~~~") ||
		strings.Contains(source, "    ") ||
		strings.ContainsRune(source, '\t')
}

func lineStarts(source string) []int {
	starts := []int{0}
	for index := 0; index < len(source); index++ {
		if source[index] == '\n' {
			starts = append(starts, index+1)
		}
	}
	return starts
}

func lineIndexAt(starts []int, offset int) int {
	index := sort.SearchInts(starts, offset+1) - 1
	if index < 0 {
		return 0
	}
	return index
}

func segmentEnd(segment text.Segment) int {
	if segment.Stop > segment.Start {
		return segment.Stop - 1
	}
	return segment.Stop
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
	next := inlineCodeClosers(runs)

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
		if !validInlineCodeContent(content) {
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

// inlineCodeClosers maps each run to the nearest later unescaped run with the
// same delimiter length. Computing it once keeps pathological lines linear.
func inlineCodeClosers(runs []backtickRun) []int {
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
	return next
}

func validInlineCodeContent(content string) bool {
	return content != "" && !strings.HasPrefix(content, " ") && !strings.HasSuffix(content, " ")
}
