package tui

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/yuggr/transpane/internal/config"
	"github.com/yuggr/transpane/internal/domain"
	"github.com/yuggr/transpane/internal/monitor"
)

// ansiStateAtLineEnds fails when a line leaves an SGR attribute open. Each
// rendered line must be self-contained so styles cannot leak into following
// lines or messages.
func assertStylesClosed(t *testing.T, content string) {
	t.Helper()
	for index, line := range strings.Split(content, "\n") {
		open := false
		rest := line
		for {
			start := strings.Index(rest, "\x1b[")
			if start < 0 {
				break
			}
			end := strings.IndexByte(rest[start:], 'm')
			if end < 0 {
				break
			}
			sequence := rest[start : start+end+1]
			switch sequence {
			case "\x1b[m", "\x1b[0m":
				open = false
			default:
				open = true
			}
			rest = rest[start+end+1:]
		}
		if open {
			t.Fatalf("line %d leaves an SGR attribute open: %q", index, line)
		}
	}
}

func TestHeaderIsOrangeBoldAndInlineCodeIsHighlighted(t *testing.T) {
	body := "Run `go test` and keep the body readable."
	view := makeView("a1", body, domain.MessageKindFinal, domain.TranslationStateOriginal, nil)
	app := appAtSize(t, 80, 24, view)
	content := app.View().Content
	lines := strings.Split(content, "\n")
	assertLinesFit(t, lines, 80)
	assertStylesClosed(t, content)

	headerLine := ""
	bodyLine := ""
	for _, line := range lines {
		plain := ansi.Strip(line)
		if strings.Contains(plain, "最終回答") {
			headerLine = line
		}
		if strings.Contains(plain, "Run go test") {
			bodyLine = line
		}
	}
	if headerLine == "" || bodyLine == "" {
		t.Fatalf("header or body missing: %q", content)
	}
	if !strings.Contains(headerLine, "38;5;208") {
		t.Fatalf("header is not orange: %q", headerLine)
	}
	if !strings.Contains(headerLine, "\x1b[1;") && !strings.Contains(headerLine, ";1m") {
		t.Fatalf("header is not bold: %q", headerLine)
	}
	headerPlain := ansi.Strip(headerLine)
	if leading := len(headerPlain) - len(strings.TrimLeft(headerPlain, " ")); leading != 1 {
		t.Fatalf("header margin %d, want 1: %q", leading, headerPlain)
	}
	if !strings.HasPrefix(ansi.Strip(bodyLine), "   Run go test") {
		t.Fatalf("body lost its indent: %q", bodyLine)
	}
	plain := ansi.Strip(content)
	if strings.Contains(plain, "`") {
		t.Fatalf("inline code delimiters were rendered literally: %q", plain)
	}
	if !strings.Contains(content, "38;5;214") || !strings.Contains(content, "48;5;237") {
		t.Fatalf("inline code is not highlighted: %q", content)
	}
}

func TestInlineCodeSpansKeepEveryContentCharacter(t *testing.T) {
	code := "very-long-identifier-without-spaces-abcdefghijklmnopqrstuvwxyz"
	body := "See `" + code + "` and 日本語の本文 with https://example.com/a/long/path."
	view := makeView("a1", body, domain.MessageKindAssistant, domain.TranslationStateOriginal, nil)
	app := appAtSize(t, 40, 24, view)
	content := app.View().Content
	lines := strings.Split(content, "\n")
	assertLinesFit(t, lines, 40)
	assertStylesClosed(t, content)

	plain := strings.Join(strings.Fields(ansi.Strip(content)), "")
	if !strings.Contains(plain, code) {
		t.Fatalf("inline code content lost or changed: %q", plain)
	}
	if !strings.Contains(plain, "https://example.com/a/long/path.") {
		t.Fatalf("url lost or changed: %q", plain)
	}
	if !strings.Contains(plain, "日本語の本文") {
		t.Fatalf("Japanese body lost or changed: %q", plain)
	}
}

func TestUnmatchedInlineCodeStaysVisible(t *testing.T) {
	body := "An unmatched `backtick and an empty `` pair."
	view := makeView("a1", body, domain.MessageKindAssistant, domain.TranslationStateOriginal, nil)
	app := appAtSize(t, 80, 24, view)
	plain := ansi.Strip(app.View().Content)
	if !strings.Contains(plain, "unmatched `backtick") || !strings.Contains(plain, "`` pair") {
		t.Fatalf("uncertain inline syntax was rewritten: %q", plain)
	}
}

func TestNewHonorsNOColorEnvironment(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	app := New(context.Background(), config.Config{}, nil, "", nil)
	if app.styles.colored {
		t.Fatal("NO_COLOR did not disable colours in New")
	}
	app.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	app.Update(resetMsg{views: []monitor.View{
		makeView("a1", "Body with `code` text.", domain.MessageKindFinal, domain.TranslationStateOriginal, nil),
	}})
	content := app.View().Content
	if strings.Contains(content, "38;5;") || strings.Contains(content, "48;5;") {
		t.Fatalf("palette leaked through New with NO_COLOR: %q", content)
	}
	if !strings.Contains(content, "\x1b[4") {
		t.Fatalf("inline code is not underlined with NO_COLOR: %q", content)
	}
	if !strings.Contains(content, "\x1b[1m") {
		t.Fatalf("header is not bold with NO_COLOR: %q", content)
	}
}

func TestNOColorDisablesPaletteButKeepsHierarchy(t *testing.T) {
	app := appAtSize(t, 80, 24,
		makeView("a1", "Body with `code` text.", domain.MessageKindFinal, domain.TranslationStateOriginal, nil),
	)
	app.styles = newDisplayStyles(false)
	app.rebuild(true)
	content := app.View().Content
	if strings.Contains(content, "38;5;") || strings.Contains(content, "48;5;") {
		t.Fatalf("palette leaked into NO_COLOR output: %q", content)
	}
	plain := ansi.Strip(content)
	for _, want := range []string{"最終回答", "Body with code text.", "PLaMo:", "s: セッション"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("missing %q in %q", want, plain)
		}
	}
	if !strings.Contains(content, "\x1b[4") {
		t.Fatalf("inline code is not distinguished without colour: %q", content)
	}
	if !strings.Contains(content, "\x1b[1m") {
		t.Fatalf("header lost bold without colour: %q", content)
	}
	if !strings.HasPrefix(plainLineContaining(plain, "Body with"), "   Body with") {
		t.Fatalf("body indent lost without colour: %q", plain)
	}
}

func plainLineContaining(text, want string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, want) {
			return line
		}
	}
	return ""
}

func TestLayoutMarginsAdaptToTerminalWidth(t *testing.T) {
	cases := []struct {
		width  int
		margin int
	}{
		{40, 0},
		{60, 1},
		{80, 1},
		{120, 2},
	}
	for _, item := range cases {
		view := makeView("a1", "Body text.", domain.MessageKindAssistant, domain.TranslationStateOriginal, nil)
		app := appAtSize(t, item.width, 24, view)
		content := app.View().Content
		lines := strings.Split(content, "\n")
		assertLinesFit(t, lines, item.width)
		assertStylesClosed(t, content)

		header := plainLineContaining(ansi.Strip(content), "応答")
		body := plainLineContaining(ansi.Strip(content), "Body text.")
		wantHeader := strings.Repeat(" ", item.margin)
		wantBody := strings.Repeat(" ", item.margin+2) + "Body text."
		if leading := len(header) - len(strings.TrimLeft(header, " ")); leading != len(wantHeader) {
			t.Fatalf("width %d: header %q want margin %d", item.width, header, len(wantHeader))
		}
		if !strings.HasPrefix(body, wantBody) {
			t.Fatalf("width %d: body %q want prefix %q", item.width, body, wantBody)
		}
	}
}

func TestStatusAndFooterBarsFillTerminalWidth(t *testing.T) {
	for _, width := range []int{40, 60, 80, 120} {
		view := makeView("a1", "Body text.", domain.MessageKindAssistant, domain.TranslationStateOriginal, nil)
		app := appAtSize(t, width, 24, view)
		status, footer := app.layoutLines()
		if len(status) == 0 || len(footer) == 0 {
			t.Fatalf("width %d: empty bars", width)
		}
		for _, line := range append(append([]string{}, status...), footer...) {
			if got := ansi.StringWidth(line); got != width {
				t.Fatalf("width %d: bar width %d: %q", width, got, line)
			}
			if !strings.Contains(line, "48;5;236") {
				t.Fatalf("width %d: bar has no background: %q", width, line)
			}
		}
		lines := strings.Split(app.View().Content, "\n")
		assertLinesFit(t, lines, width)
		assertStylesClosed(t, app.View().Content)
		if got := ansi.StringWidth(lines[0]); got != width {
			t.Fatalf("width %d: first line width %d", width, got)
		}
		if got := ansi.StringWidth(lines[len(lines)-1]); got != width {
			t.Fatalf("width %d: last line width %d", width, got)
		}
	}
}

func TestStyledContentFitsVerySmallHeights(t *testing.T) {
	for _, height := range []int{1, 2, 3, 4, 5} {
		app := appAtSize(t, 40, height,
			makeView("a1", "A long English sentence that needs wrapping.", domain.MessageKindAssistant, domain.TranslationStateOriginal, nil),
		)
		content := app.View().Content
		lines := strings.Split(content, "\n")
		if len(lines) > height {
			t.Fatalf("height %d: %d lines", height, len(lines))
		}
		assertLinesFit(t, lines, 40)
		assertStylesClosed(t, content)
	}
}

func TestStyledMessagesKeepAnchorAcrossTranslationUpdate(t *testing.T) {
	app := appAtSize(t, 40, 10,
		makeView("a1", strings.Repeat("first `code` sentence. ", 8), domain.MessageKindAssistant, domain.TranslationStateTranslated, map[int]string{0: "訳 " + strings.Repeat("first sentence. ", 8)}),
		makeView("a2", strings.Repeat("second `code` sentence. ", 8), domain.MessageKindAssistant, domain.TranslationStateTranslated, map[int]string{0: "訳 " + strings.Repeat("second sentence. ", 8)}),
		makeView("a3", "third body", domain.MessageKindAssistant, domain.TranslationStateTranslated, map[int]string{0: "third"}),
	)
	app.autoScroll = false
	for _, item := range app.ranges {
		if item.key.ID == "a2" {
			app.viewport.SetYOffset(item.start + 2)
			break
		}
	}
	beforeKey, beforeInner, ok := app.topAnchor()
	if !ok || beforeKey.ID != "a2" {
		t.Fatalf("anchor setup failed: %+v", beforeKey)
	}
	updated := makeView("a2", strings.Repeat("second `code` sentence. ", 8), domain.MessageKindAssistant, domain.TranslationStateTranslated, map[int]string{0: "訳 " + strings.Repeat("second sentence. ", 16)})
	app.Update(updatedMsg{view: updated})
	afterKey, afterInner, ok := app.topAnchor()
	if !ok || afterKey != beforeKey || afterInner != beforeInner {
		t.Fatalf("anchor moved %+v/%d -> %+v/%d", beforeKey, beforeInner, afterKey, afterInner)
	}
	app.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
	if !app.autoScroll || !app.viewport.AtBottom() {
		t.Fatal("End did not resume auto-scroll after styling")
	}
}
