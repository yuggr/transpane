package tui

import (
	"os"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// The viewer palette is intentionally small: one accent for headers, one
// inline-code chip and one panel tone for the status and footer bars.
const (
	headerAccentColor = "208"
	codeTextColor     = "214"
	codeBackground    = "237"
	barTextColor      = "252"
	barBackground     = "236"

	bodyIndentCells = 2
)

// displayStyles owns every viewer style and the layout metrics that depend on
// decoration. Colours are disabled as a set so NO_COLOR keeps bold and
// underline but never emits a palette.
type displayStyles struct {
	colored  bool
	header   lipgloss.Style
	code     lipgloss.Style
	bar      lipgloss.Style
	codeOpen string
}

func newDisplayStyles(colored bool) displayStyles {
	styles := displayStyles{colored: colored}
	if colored {
		styles.header = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(headerAccentColor))
		styles.code = lipgloss.NewStyle().Foreground(lipgloss.Color(codeTextColor)).Background(lipgloss.Color(codeBackground))
		styles.bar = lipgloss.NewStyle().Foreground(lipgloss.Color(barTextColor)).Background(lipgloss.Color(barBackground))
	} else {
		styles.header = lipgloss.NewStyle().Bold(true)
		styles.code = lipgloss.NewStyle().Underline(true)
	}
	styles.codeOpen = styleOpener(styles.code)
	return styles
}

func colorEnabled() bool {
	return os.Getenv("NO_COLOR") == ""
}

// styleOpener extracts the SGR prefix lipgloss uses for a style. It lets
// inline code spans be wrapped and then rebalanced line by line.
func styleOpener(style lipgloss.Style) string {
	const marker = "x"
	rendered := style.Render(marker)
	prefix, _, ok := strings.Cut(rendered, marker)
	if !ok {
		return ""
	}
	return prefix
}

// displayMargin keeps text away from the terminal edges when there is room.
// Narrow panes give the cells to the body instead.
func displayMargin(width int) int {
	switch {
	case width >= 100:
		return 2
	case width >= 60:
		return 1
	default:
		return 0
	}
}

func bodyIndent(width int) int {
	if width >= 30 {
		return bodyIndentCells
	}
	return 0
}

// barPadding is the inner horizontal padding of the status and footer bars.
// Very narrow terminals keep the cells for the text itself.
func barPadding(width int) int {
	if width >= 20 {
		return 1
	}
	return 0
}

func (s displayStyles) headerLines(text string, width, margin int) []string {
	lines := wrapDisplayLine(text, width)
	prefix := strings.Repeat(" ", margin)
	for index, line := range lines {
		lines[index] = prefix + s.header.Render(line)
	}
	return lines
}

// bodyLines wraps one message body at the width left after the indent and
// styles inline code without changing the content characters. Every returned
// line carries its own closing reset so a style cannot leak into the next line.
func (s displayStyles) bodyLines(text string, width, indent int) []string {
	prefix := strings.Repeat(" ", indent)
	lines := []string{}
	markup := markupState{afterBlank: true}
	for _, physical := range strings.Split(text, "\n") {
		code := markup.codeLine(physical)
		if physical == "" {
			lines = append(lines, "")
			continue
		}
		physical = expandTabsForDisplay(physical)
		if !code {
			physical = highlightInlineCode(physical, s.codeOpen)
		}
		wrapped := strings.Split(ansi.Wrap(physical, max(width, 1), " "), "\n")
		wrapped = closeStylePerLine(wrapped, s.codeOpen)
		for _, line := range wrapped {
			lines = append(lines, prefix+line)
		}
	}
	if len(lines) == 0 {
		return []string{""}
	}
	return lines
}

// closeStylePerLine reopens an inline-code span that continues on the next
// wrapped line and closes it before the newline.
func closeStylePerLine(lines []string, open string) []string {
	if open == "" {
		return lines
	}
	active := false
	for index, line := range lines {
		if active {
			line = open + line
		}
		active = styleActiveAtEnd(line, open)
		if active {
			line += ansi.ResetStyle
		}
		lines[index] = line
	}
	return lines
}

func styleActiveAtEnd(line, open string) bool {
	active := false
	for {
		openAt := strings.Index(line, open)
		resetAt := strings.Index(line, ansi.ResetStyle)
		switch {
		case openAt < 0 && resetAt < 0:
			return active
		case openAt >= 0 && (resetAt < 0 || openAt < resetAt):
			active = true
			line = line[openAt+len(open):]
		default:
			active = false
			line = line[resetAt+len(ansi.ResetStyle):]
		}
	}
}

// barLines wraps one status or footer message and, when colour is available,
// paints every line across the full terminal width.
func (s displayStyles) barLines(text string, width int) []string {
	padding := barPadding(width)
	inner := width - 2*padding
	if inner < 1 {
		inner = 1
		padding = 0
	}
	lines := wrapDisplayLine(text, inner)
	if !s.colored {
		return lines
	}
	style := s.bar.Width(width).Padding(0, padding)
	for index, line := range lines {
		lines[index] = style.Render(line)
	}
	return lines
}
