package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/yuggr/transpane/internal/domain"
	"github.com/yuggr/transpane/internal/monitor"
)

func appAtSize(t *testing.T, width, height int, views ...monitor.View) *App {
	t.Helper()
	app := newTestApp()
	app.Update(tea.WindowSizeMsg{Width: width, Height: height})
	app.Update(resetMsg{views: views})
	app.Update(statusMsg{status: monitor.Status{
		Server: "接続成功", Pending: 1, LastUpdate: "12:34:56",
		Note:    "status note with a long English description and 日本語 status text",
		Session: "Codex / 12345678…",
	}})
	return app
}

func TestViewLinesNeverExceedTerminalWidth(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"english", "This is a long English sentence that must wrap at word boundaries without losing any visible words or characters at the right edge."},
		{"japanese", "これは非常に長い日本語の文章で、端末の表示幅に応じて正しく折り返され、右端で欠落してはいけません。"},
		{"mixed", "Mixed 日本語 and English 1234567890 plus a verylongidentifierwithoutspaces and https://example.com/very/long/path/check.yml"},
		{"emoji", "Emoji 👩‍👩‍👧‍👦 family, combining e\u0301 and fullwidth ＡＢＣ must remain intact."},
	}
	for _, width := range []int{40, 60, 80, 120} {
		for _, item := range cases {
			t.Run(item.name, func(t *testing.T) {
				view := makeView("a1", item.body, domain.MessageKindAssistant, domain.TranslationStateOriginal, nil)
				app := appAtSize(t, width, 24, view)
				content := app.View().Content
				for _, line := range strings.Split(content, "\n") {
					if w := ansi.StringWidth(line); w > width {
						t.Fatalf("width %d: rendered width %d for %q", width, w, line)
					}
				}
				normalized := strings.Join(strings.Fields(content), "")
				original := strings.Join(strings.Fields(item.body), "")
				if !strings.Contains(normalized, original) {
					t.Fatalf("width %d: body characters lost: %q", width, item.body)
				}
			})
		}
	}
}

func assertLinesFit(t *testing.T, lines []string, width int) {
	t.Helper()
	for _, line := range lines {
		if got := ansi.StringWidth(line); got > width {
			t.Fatalf("line width %d > %d: %q", got, width, line)
		}
	}
}

func TestWrapEnglishAtWordBoundaries(t *testing.T) {
	text := "This is a long English sentence that should wrap at word boundaries without breaking ordinary words."
	for _, width := range []int{40, 60, 80} {
		lines := wrapDisplayLine(text, width)
		assertLinesFit(t, lines, width)
		if strings.Join(strings.Fields(strings.Join(lines, " ")), " ") != text {
			t.Fatalf("width %d: words changed: %#v", width, lines)
		}

	}
}

func TestWrapJapaneseUsesCellWidth(t *testing.T) {
	text := "これは非常に長い日本語の文章で、端末の表示セル幅に応じて折り返される必要があります。"
	for _, width := range []int{40, 60} {
		lines := wrapDisplayLine(text, width)
		assertLinesFit(t, lines, width)
		if strings.Join(strings.Fields(strings.Join(lines, "")), "") != text {
			t.Fatalf("width %d: Japanese text lost", width)
		}
	}
}

func TestWrapMixedAndLongTokens(t *testing.T) {
	text := "Mixed 日本語 and English with averylongidentifierwithoutspaces and https://example.com/very/long/path/check.yml"
	lines := wrapDisplayLine(text, 40)
	assertLinesFit(t, lines, 40)
	joined := strings.Join(strings.Fields(strings.Join(lines, " ")), "")
	original := strings.Join(strings.Fields(text), "")
	if joined != original {
		t.Fatalf("mixed text changed:\n%q\n%q", joined, original)
	}
}

func TestWrapGraphemeClusters(t *testing.T) {
	text := "emoji 👩‍👩‍👧‍👦 family, combining e\u0301 and fullwidth ＡＢＣ."
	lines := wrapDisplayLine(text, 20)
	assertLinesFit(t, lines, 20)
	joined := strings.Join(lines, "")
	if !strings.Contains(joined, "👩‍👩‍👧‍👦") || !strings.Contains(joined, "e\u0301") || !strings.Contains(joined, "ＡＢＣ") {
		t.Fatalf("grapheme cluster damaged: %q", joined)
	}
}

func TestResizeRewrapsAtNewWidth(t *testing.T) {
	body := "This is a long English sentence that must rewrap after a terminal resize without losing characters."
	view := makeView("a1", body, domain.MessageKindAssistant, domain.TranslationStateOriginal, nil)
	app := appAtSize(t, 40, 24, view)
	before := strings.Split(app.buildContent(), "\n")
	assertLinesFit(t, before, 40)
	app.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	after := strings.Split(app.buildContent(), "\n")
	assertLinesFit(t, after, 80)
	normalized := strings.Join(strings.Fields(strings.Join(after, " ")), "")
	original := strings.Join(strings.Fields(body), "")
	if !strings.Contains(normalized, original) {
		t.Fatalf("resize lost body text: %#v", after)
	}
}

func TestResizeKeepsMessageAnchor(t *testing.T) {
	app := newTestApp()
	app.Update(tea.WindowSizeMsg{Width: 40, Height: 10})
	views := []monitor.View{
		makeView("a1", strings.Repeat("first long sentence ", 20), domain.MessageKindAssistant, domain.TranslationStateTranslated, map[int]string{0: "訳 " + strings.Repeat("first long sentence ", 20)}),
		makeView("a2", strings.Repeat("second long sentence ", 20), domain.MessageKindAssistant, domain.TranslationStateTranslated, map[int]string{0: "訳 " + strings.Repeat("second long sentence ", 20)}),
		makeView("a3", "third body", domain.MessageKindAssistant, domain.TranslationStateTranslated, map[int]string{0: "third"}),
	}
	app.Update(resetMsg{views: views})
	app.autoScroll = false
	for _, item := range app.ranges {
		if item.key.ID == "a2" {
			app.viewport.SetYOffset(item.start + 2)
			break
		}
	}
	beforeKey, _, ok := app.topAnchor()
	if !ok || beforeKey.ID != "a2" {
		t.Fatalf("anchor setup failed: %+v", beforeKey)
	}
	app.Update(tea.WindowSizeMsg{Width: 70, Height: 10})
	afterKey, _, ok := app.topAnchor()
	if !ok || afterKey.ID != beforeKey.ID {
		t.Fatalf("resize moved off message: %+v -> %+v", beforeKey, afterKey)
	}
}

func TestTranslationUpdateKeepsAnchor(t *testing.T) {
	app := newTestApp()
	app.Update(tea.WindowSizeMsg{Width: 40, Height: 10})
	views := []monitor.View{
		makeView("a1", strings.Repeat("first sentence with words. ", 8), domain.MessageKindAssistant, domain.TranslationStateTranslated, map[int]string{0: "訳 " + strings.Repeat("first sentence with words. ", 8)}),
		makeView("a2", strings.Repeat("second sentence with words. ", 8), domain.MessageKindAssistant, domain.TranslationStateTranslated, map[int]string{0: "訳 " + strings.Repeat("second sentence with words. ", 8)}),
		makeView("a3", "third body", domain.MessageKindAssistant, domain.TranslationStateTranslated, map[int]string{0: "third"}),
	}
	app.Update(resetMsg{views: views})
	app.autoScroll = false
	// Put the top of the viewport inside a2.
	for _, item := range app.ranges {
		if item.key.ID == "a2" {
			app.viewport.SetYOffset(item.start + 1)
			break
		}
	}
	beforeKey, beforeInner, ok := app.topAnchor()
	if !ok || beforeKey.ID != "a2" {
		t.Fatalf("anchor setup failed: %+v %d", beforeKey, beforeInner)
	}
	updated := makeView("a2", strings.Repeat("second sentence with words. ", 8), domain.MessageKindAssistant, domain.TranslationStateTranslated, map[int]string{0: "訳 " + strings.Repeat("second sentence with words. ", 16)})
	app.Update(updatedMsg{view: updated})
	afterKey, afterInner, ok := app.topAnchor()
	if !ok || afterKey != beforeKey || afterInner != beforeInner {
		t.Fatalf("anchor moved %+v/%d -> %+v/%d", beforeKey, beforeInner, afterKey, afterInner)
	}
}

func TestHistoryPrependKeepsAnchor(t *testing.T) {
	app := newTestApp()
	app.Update(tea.WindowSizeMsg{Width: 40, Height: 10})
	views := []monitor.View{}
	for index := 0; index < 10; index++ {
		views = append(views, makeView("a"+string(rune('0'+index)), strings.Repeat("line words ", 30), domain.MessageKindAssistant, domain.TranslationStateTranslated, map[int]string{0: "訳 " + strings.Repeat("line words ", 30)}))
	}
	app.Update(resetMsg{views: views})
	app.autoScroll = false
	for _, item := range app.ranges {
		if item.key.ID == "a5" {
			app.viewport.SetYOffset(item.start + 2)
			break
		}
	}
	beforeKey, beforeInner, ok := app.topAnchor()
	if !ok || beforeKey.ID != "a5" {
		t.Fatalf("anchor setup failed: %+v", beforeKey)
	}
	older := []monitor.View{
		makeView("a9", strings.Repeat("older words ", 20), domain.MessageKindAssistant, domain.TranslationStateTranslated, map[int]string{0: "訳 " + strings.Repeat("older words ", 20)}),
		makeView("a8", strings.Repeat("older words ", 20), domain.MessageKindAssistant, domain.TranslationStateTranslated, map[int]string{0: "訳 " + strings.Repeat("older words ", 20)}),
	}
	app.Update(prependedMsg{views: older})
	afterKey, afterInner, ok := app.topAnchor()
	if !ok || afterKey.ID != beforeKey.ID || afterInner != beforeInner {
		t.Fatalf("prepend moved anchor %+v/%d -> %+v/%d", beforeKey, beforeInner, afterKey, afterInner)
	}
}

func TestOriginalToggleKeepsAnchor(t *testing.T) {
	app := newTestApp()
	app.Update(tea.WindowSizeMsg{Width: 40, Height: 10})
	view := makeView("a1", strings.Repeat("original English words ", 20), domain.MessageKindAssistant, domain.TranslationStateTranslated, map[int]string{0: "訳 " + strings.Repeat("translated Japanese words ", 20)})
	app.Update(resetMsg{views: []monitor.View{view}})
	app.autoScroll = false
	app.viewport.SetYOffset(2)
	beforeKey, beforeInner, _ := app.topAnchor()
	app.Update(tea.KeyPressMsg{Code: 'o', Text: "o"})
	afterKey, afterInner, _ := app.topAnchor()
	if afterKey != beforeKey || afterInner != beforeInner {
		t.Fatalf("original toggle moved anchor %+v/%d -> %+v/%d", beforeKey, beforeInner, afterKey, afterInner)
	}
}

func TestWrapDoesNotMutateData(t *testing.T) {
	original := strings.Repeat("A very long line with 日本語 and https://example.com/path. ", 10)
	view := makeView("a1", original, domain.MessageKindAssistant, domain.TranslationStateTranslated, map[int]string{0: "訳 " + original})
	app := appAtSize(t, 40, 24, view)
	beforeOriginal := app.views[0].Message.Original
	beforeTranslation := app.views[0].Translations[0]
	_ = app.buildContent()
	_ = app.View()
	if app.views[0].Message.Original != beforeOriginal || app.views[0].Translations[0] != beforeTranslation {
		t.Fatal("display wrapping mutated message data")
	}
}

func TestVerySmallHeightsDoNotOverflow(t *testing.T) {
	body := "A long English sentence that needs wrapping even in a very small terminal."
	view := makeView("a1", body, domain.MessageKindAssistant, domain.TranslationStateOriginal, nil)
	for _, height := range []int{1, 2, 3, 4, 5} {
		app := appAtSize(t, 40, height, view)
		lines := strings.Split(app.View().Content, "\n")
		if len(lines) > height {
			t.Fatalf("height %d: %d lines", height, len(lines))
		}
		assertLinesFit(t, lines, 40)
	}
}

func TestNarrowViewerAndPickerStayInsideScreen(t *testing.T) {
	body := "A long English sentence that needs multiple wrapped display lines on a narrow terminal."
	view := makeView("a1", body, domain.MessageKindAssistant, domain.TranslationStateOriginal, nil)
	app := appAtSize(t, 40, 6, view)
	content := app.View().Content
	lines := strings.Split(content, "\n")
	if len(lines) > 6 {
		t.Fatalf("viewer height exceeded: %d lines", len(lines))
	}
	assertLinesFit(t, lines, 40)

	cwd := "/tmp/a/very/long/project/path/that/should/not/overflow/the/picker"
	app.Update(sessionsMsg{sessions: []domain.SessionInfo{{
		ThreadID: "88888888-8888-4888-8888-888888888888",
		Provider: domain.ProviderCodex,
		Cwd:      &cwd,
	}}})
	content = app.View().Content
	lines = strings.Split(content, "\n")
	if len(lines) > 6 {
		t.Fatalf("picker height exceeded: %d lines", len(lines))
	}
	assertLinesFit(t, lines, 40)
	if !strings.Contains(content, "> [Codex]") {
		t.Fatalf("selected picker row not visible: %q", content)
	}
	if !strings.Contains(content, "再検索") {
		t.Fatalf("picker footer not visible: %q", content)
	}
}

func TestPickerKeepsSelectedRowAndFooterWithFullList(t *testing.T) {
	app := newTestApp()
	app.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	sessions := []domain.SessionInfo{}
	for index := 0; index < 30; index++ {
		sessions = append(sessions, domain.SessionInfo{
			ThreadID: "session-" + string(rune('A'+index%26)),
			Provider: domain.ProviderCodex,
			Path:     "/tmp/" + string(rune('A'+index%26)),
		})
	}
	app.Update(sessionsMsg{sessions: sessions})
	content := app.View().Content
	lines := strings.Split(content, "\n")
	if len(lines) > 24 {
		t.Fatalf("picker height exceeded: %d", len(lines))
	}
	assertLinesFit(t, lines, 80)
	if !strings.Contains(content, "> [Codex]") || !strings.Contains(content, "再検索") {
		t.Fatalf("selected row/footer missing: %q", content)
	}
}

func TestPickerKeepsSelectedRowWithLongStatus(t *testing.T) {
	app := newTestApp()
	app.Update(tea.WindowSizeMsg{Width: 80, Height: 10})
	app.Update(statusMsg{status: monitor.Status{
		Server: "接続成功", Pending: 2, LastUpdate: "12:34:56",
		Note:      "long status note that wraps across multiple lines and should not hide the selected row or footer",
		CacheNote: "cache note", Session: "Codex / 12345678…",
	}})
	cwd := "/tmp/project"
	app.Update(sessionsMsg{sessions: []domain.SessionInfo{{ThreadID: "s1", Provider: domain.ProviderCodex, Cwd: &cwd}}})
	content := app.View().Content
	lines := strings.Split(content, "\n")
	if len(lines) > 10 {
		t.Fatalf("picker height exceeded: %d", len(lines))
	}
	assertLinesFit(t, lines, 80)
	if !strings.Contains(content, "> [Codex]") || !strings.Contains(content, "再検索") {
		t.Fatalf("selected row/footer missing: %q", content)
	}
}

func TestEndReturnsToLatestWithWrappedContent(t *testing.T) {
	app := newTestApp()
	app.Update(tea.WindowSizeMsg{Width: 40, Height: 10})
	views := []monitor.View{}
	for index := 0; index < 5; index++ {
		views = append(views, makeView("a"+string(rune('0'+index)), strings.Repeat("long wrapped words ", 40), domain.MessageKindAssistant, domain.TranslationStateTranslated, map[int]string{0: "訳 " + strings.Repeat("long wrapped words ", 40)}))
	}
	app.Update(resetMsg{views: views})
	app.autoScroll = false
	app.viewport.GotoTop()
	app.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
	if !app.autoScroll || !app.viewport.AtBottom() {
		t.Fatal("End did not restore bottom auto-scroll")
	}
}

func TestRenderedViewPreservesBlankLinesAndIndent(t *testing.T) {
	body := "first\n\n  indented line\n\tTabbed line"
	view := makeView("a1", body, domain.MessageKindAssistant, domain.TranslationStateOriginal, nil)
	app := appAtSize(t, 80, 24, view)
	content := app.View().Content
	lines := strings.Split(content, "\n")
	foundBlank := false
	for index := 0; index+1 < len(lines); index++ {
		if strings.TrimSpace(lines[index]) == "first" && strings.TrimSpace(lines[index+1]) == "" {
			foundBlank = true
			break
		}
	}
	if !foundBlank {
		t.Fatalf("blank line missing: %q", content)
	}
	if !strings.Contains(content, "\n     indented line") {
		t.Fatalf("space indentation lost: %q", content)
	}
	if !strings.Contains(content, "\n       Tabbed line") {
		t.Fatalf("tab indentation lost: %q", content)
	}
}

func TestExpandTabsForDisplay(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{name: "no-tab", input: "plain text", want: "plain text"},
		{name: "leading-tab", input: "\tX", want: "    X"},
		{name: "zwj-emoji", input: "👩‍💻\tX", want: "👩‍💻  X"},
		{name: "japanese", input: "日\tX", want: "日  X"},
		{name: "boundary-ascii", input: "abcd\tX", want: "abcd    X"},
		{name: "multiple-tabs", input: "a\t日\tX", want: "a   日  X"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := expandTabsForDisplay(tc.input); got != tc.want {
				t.Fatalf("expandTabsForDisplay(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestHeaderFailureLabelsWrapOnNarrowTerminal(t *testing.T) {
	view := makeView("a1", "Body.", domain.MessageKindAssistant, domain.TranslationStateFailed, nil)
	view.ErrorLabels["マーカー順序不一致"] = struct{}{}
	view.ErrorLabels["API応答形式不正"] = struct{}{}
	for _, width := range []int{20, 30, 40} {
		app := appAtSize(t, width, 24, view)
		content := app.View().Content
		for _, line := range strings.Split(content, "\n") {
			if got := ansi.StringWidth(line); got > width {
				t.Fatalf("width %d: rendered width %d for %q", width, got, line)
			}
		}
		normalized := strings.Join(strings.Fields(ansi.Strip(content)), "")
		for _, want := range []string{"マーカー順序不一致", "API応答形式不正"} {
			if !strings.Contains(normalized, want) {
				t.Fatalf("width %d: label %q lost in %q", width, want, content)
			}
		}
	}
}

func TestMultilingualWrapToggleResizeAndAnchor(t *testing.T) {
	cases := []struct {
		name       string
		targetLang string
		original   string
		translated string
	}{
		{
			name:       "korean",
			targetLang: "ko",
			original:   "Inspect the storage layer and verify atomic writes before merging.",
			translated: "저장소 계층을 확인하고 병합 전에 원자적 쓰기가 올바르게 동작하는지 검증하세요.",
		},
		{
			name:       "zh-hans",
			targetLang: "zh-hans",
			original:   "Inspect the storage layer and verify atomic writes before merging.",
			translated: "请检查存储层，并在合并之前验证原子写入是否按预期工作。",
		},
		{
			name:       "zh-hant",
			targetLang: "zh-hant",
			original:   "Inspect the storage layer and verify atomic writes before merging.",
			translated: "請檢查儲存層，並在合併之前驗證原子寫入是否符合預期。",
		},
		{
			name:       "european-diacritics",
			targetLang: "de",
			original:   "Verify café résumé über Größenordnung and tiếng Việt combining e\u0301.",
			translated: "Überprüfen Sie die Größenordnung, le résumé d'été et tiếng Việt e\u0301 avant la fusion.",
		},
		{
			name:       "arabic-rtl",
			targetLang: "ar",
			original:   "Inspect the storage layer and verify atomic writes before merging.",
			translated: "راجع طبقة التخزين وتحقق من الكتابة الذرية قبل دمج التغييرات في المشروع.",
		},
	}

	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			app := newTestApp()
			app.config.TargetLang = item.targetLang
			views := []monitor.View{
				makeView("a1", strings.Repeat(item.original+" ", 6), domain.MessageKindAssistant, domain.TranslationStateTranslated, map[int]string{0: strings.Repeat(item.translated+" ", 6)}),
				makeView("a2", strings.Repeat(item.original+" ", 6), domain.MessageKindAssistant, domain.TranslationStateTranslated, map[int]string{0: strings.Repeat(item.translated+" ", 6)}),
				makeView("a3", item.original, domain.MessageKindAssistant, domain.TranslationStateTranslated, map[int]string{0: item.translated}),
			}
			app.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
			app.Update(resetMsg{views: views})
			app.Update(statusMsg{status: monitor.Status{Server: "接続成功", Pending: 0, LastUpdate: "12:34:56"}})

			for _, width := range []int{32, 40, 80} {
				app.Update(tea.WindowSizeMsg{Width: width, Height: 12})
				content := app.View().Content
				lines := strings.Split(content, "\n")
				if len(lines) > 12 {
					t.Fatalf("width %d: height overflow %d", width, len(lines))
				}
				assertLinesFit(t, lines, width)
			}

			// Verify translated body appears without losing text, and original toggle restores original.
			full := app.buildContent()
			if !strings.Contains(strings.Join(strings.Fields(full), ""), strings.Join(strings.Fields(item.translated), "")) {
				t.Fatalf("translated text damaged in buildContent: %q", full)
			}

			app.autoScroll = false
			for _, entry := range app.ranges {
				if entry.key.ID == "a2" {
					app.viewport.SetYOffset(entry.start + 1)
					break
				}
			}
			beforeKey, _, ok := app.topAnchor()
			if !ok || beforeKey.ID != "a2" {
				t.Fatalf("anchor setup failed: %+v", beforeKey)
			}

			// Toggle original and back, then resize; anchor stays on a2.
			app.Update(tea.KeyPressMsg{Code: 'o', Text: "o"})
			if origContent := app.buildContent(); !strings.Contains(origContent, "[原文]") || !strings.Contains(strings.Join(strings.Fields(origContent), ""), strings.Join(strings.Fields(item.original), "")) {
				t.Fatalf("original toggle failed: %q", origContent)
			}
			if key, _, ok := app.topAnchor(); !ok || key.ID != "a2" {
				t.Fatalf("anchor lost after original toggle: %+v", key)
			}
			app.Update(tea.KeyPressMsg{Code: 'o', Text: "o"})
			app.Update(tea.WindowSizeMsg{Width: 60, Height: 12})
			if key, _, ok := app.topAnchor(); !ok || key.ID != "a2" {
				t.Fatalf("anchor lost after resize: %+v", key)
			}
		})
	}
}
