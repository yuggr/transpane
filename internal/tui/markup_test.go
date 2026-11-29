package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/yuggr/transpane/internal/domain"
)

func styledLineContaining(t *testing.T, content, want string) string {
	t.Helper()
	for _, line := range strings.Split(content, "\n") {
		if strings.Contains(ansi.Strip(line), want) {
			return line
		}
	}
	t.Fatalf("line containing %q missing in %q", want, content)
	return ""
}

func collapsed(content string) string {
	return strings.Join(strings.Fields(ansi.Strip(content)), "")
}

func TestFencedCodeBlockKeepsGoRawStringLiteral(t *testing.T) {
	body := "Example:\n\n```go\nraw := `name`\nlong := `a-very-long-raw-string-literal-with-many-characters`\n```\n\nAfter `inline` text."
	for _, width := range []int{40, 80} {
		view := makeView("a1", body, domain.MessageKindAssistant, domain.TranslationStateOriginal, nil)
		app := appAtSize(t, width, 30, view)
		content := app.View().Content
		lines := strings.Split(content, "\n")
		assertLinesFit(t, lines, width)
		assertStylesClosed(t, content)

		plain := ansi.Strip(content)
		if !strings.Contains(plain, "raw := `name`") {
			t.Fatalf("width %d: raw string literal changed: %q", width, plain)
		}
		if !strings.Contains(collapsed(content), "long:=`a-very-long-raw-string-literal-with-many-characters`") {
			t.Fatalf("width %d: wrapped raw string literal changed: %q", width, plain)
		}
		if !strings.Contains(plain, "```go") {
			t.Fatalf("width %d: fence line lost: %q", width, plain)
		}

		rawLine := styledLineContaining(t, content, "raw :=")
		if strings.Contains(rawLine, "\x1b[") {
			t.Fatalf("width %d: code block received inline styling: %q", width, rawLine)
		}
		afterLine := styledLineContaining(t, content, "After ")
		if strings.Contains(ansi.Strip(afterLine), "`inline`") {
			t.Fatalf("width %d: inline code delimiter kept: %q", width, afterLine)
		}
		if !strings.Contains(afterLine, "38;5;214") {
			t.Fatalf("width %d: inline code lost its emphasis: %q", width, afterLine)
		}
	}
}

func TestCodeBlockKeepsShellCommandSubstitution(t *testing.T) {
	body := "```sh\necho `pwd` and `date`\n```"
	view := makeView("a1", body, domain.MessageKindAssistant, domain.TranslationStateOriginal, nil)
	app := appAtSize(t, 40, 24, view)
	content := app.View().Content
	assertLinesFit(t, strings.Split(content, "\n"), 40)
	assertStylesClosed(t, content)
	if !strings.Contains(ansi.Strip(content), "echo `pwd` and `date`") {
		t.Fatalf("command substitution changed: %q", ansi.Strip(content))
	}
	if strings.Contains(styledLineContaining(t, content, "echo `pwd`"), "\x1b[") {
		t.Fatalf("code block received inline styling: %q", styledLineContaining(t, content, "echo `pwd`"))
	}
}

func TestTildeFenceKeepsLiteralBackticks(t *testing.T) {
	body := "~~~\na `b` c\n~~~\n\n`real`"
	view := makeView("a1", body, domain.MessageKindAssistant, domain.TranslationStateOriginal, nil)
	app := appAtSize(t, 40, 24, view)
	content := app.View().Content
	assertStylesClosed(t, content)
	plain := ansi.Strip(content)
	if !strings.Contains(plain, "a `b` c") || !strings.Contains(plain, "~~~") {
		t.Fatalf("tilde code block changed: %q", plain)
	}
	if strings.Contains(styledLineContaining(t, content, "a `b` c"), "\x1b[") {
		t.Fatalf("tilde code block received inline styling")
	}
	if !strings.Contains(content, "38;5;214") || strings.Contains(plain, "`real`") {
		t.Fatalf("inline code after the fence was not emphasised: %q", plain)
	}
}

func TestIndentedCodeBlockKeepsLiteralBackticks(t *testing.T) {
	body := "Intro\n\n    raw := `name`\n    echo `pwd`\n\nAfter `inline`."
	view := makeView("a1", body, domain.MessageKindAssistant, domain.TranslationStateOriginal, nil)
	app := appAtSize(t, 40, 24, view)
	content := app.View().Content
	assertStylesClosed(t, content)
	plain := ansi.Strip(content)
	if !strings.Contains(plain, "raw := `name`") || !strings.Contains(plain, "echo `pwd`") {
		t.Fatalf("indented code block changed: %q", plain)
	}
	if strings.Contains(styledLineContaining(t, content, "raw :="), "\x1b[") {
		t.Fatalf("indented code block received inline styling")
	}
	if strings.Contains(plain, "`inline`") {
		t.Fatalf("inline code after the block was not rendered: %q", plain)
	}
}

func TestIndentedParagraphContinuationStillHighlightsCode(t *testing.T) {
	body := "Paragraph text\n    with `code` inside."
	view := makeView("a1", body, domain.MessageKindAssistant, domain.TranslationStateOriginal, nil)
	app := appAtSize(t, 80, 24, view)
	content := app.View().Content
	plain := ansi.Strip(content)
	if !strings.Contains(plain, "with code inside.") {
		t.Fatalf("paragraph continuation was treated as code: %q", plain)
	}
	if !strings.Contains(styledLineContaining(t, content, "inside."), "38;5;214") {
		t.Fatalf("paragraph continuation lost inline code emphasis")
	}
}

func TestEscapedBackticksStayLiteral(t *testing.T) {
	body := "Literal \\`tick\\` and real `code` here."
	view := makeView("a1", body, domain.MessageKindAssistant, domain.TranslationStateOriginal, nil)
	app := appAtSize(t, 80, 24, view)
	content := app.View().Content
	plain := ansi.Strip(content)
	if !strings.Contains(plain, "\\`tick\\`") {
		t.Fatalf("escaped backticks changed: %q", plain)
	}
	if !strings.Contains(plain, "real code here.") || strings.Contains(plain, "`code`") {
		t.Fatalf("valid inline code was not emphasised: %q", plain)
	}
	if !strings.Contains(styledLineContaining(t, content, "real "), "38;5;214") {
		t.Fatalf("valid inline code lost emphasis")
	}
}

func TestAmbiguousAndValidInlineCodeMix(t *testing.T) {
	body := "Ambiguous ` a ` and valid `code`."
	view := makeView("a1", body, domain.MessageKindAssistant, domain.TranslationStateOriginal, nil)
	app := appAtSize(t, 80, 24, view)
	content := app.View().Content
	plain := ansi.Strip(content)
	if !strings.Contains(plain, "Ambiguous ` a ` and valid code.") {
		t.Fatalf("ambiguous or valid inline code changed: %q", plain)
	}
	if !strings.Contains(styledLineContaining(t, content, "valid "), "38;5;214") {
		t.Fatalf("valid inline code lost emphasis in mixed content")
	}
}

func TestInlineCodeSurvivesUnmatchedEarlierBacktick(t *testing.T) {
	body := "Unmatched ` opener and valid `code`."
	view := makeView("a1", body, domain.MessageKindAssistant, domain.TranslationStateOriginal, nil)
	app := appAtSize(t, 80, 24, view)
	content := app.View().Content
	plain := ansi.Strip(content)
	if !strings.Contains(plain, "Unmatched ` opener and valid code.") {
		t.Fatalf("unmatched opener or valid code changed: %q", plain)
	}
	if !strings.Contains(styledLineContaining(t, content, "valid "), "38;5;214") {
		t.Fatalf("valid inline code after an unmatched opener lost emphasis")
	}
}

func TestContainerCodeBlocksKeepLiteralBackticks(t *testing.T) {
	cases := []struct {
		name string
		body string
		code string
	}{
		{"blockquote fence raw string", "> ```go\n> raw := `name`\n> ```", "raw := `name`"},
		{"list fence raw string", "- item\n\n  ```go\n  raw := `name`\n  ```", "raw := `name`"},
		{"blockquote shell", "> ~~~sh\n> echo `pwd` and `date`\n> ~~~", "echo `pwd` and `date`"},
		{"list shell", "1. ```sh\n   echo `pwd` and `date`\n   ```", "echo `pwd` and `date`"},
		{"blockquote indented", ">     raw := `name`\n>     echo `pwd`", "raw := `name`"},
		{"list indented", "- item\n\n      raw := `name`", "raw := `name`"},
		{"nested blockquote", "> > ```go\n> > raw := `name`\n> > ```", "raw := `name`"},
		{"leading indented", "    raw := `name`", "raw := `name`"},
	}
	for _, item := range cases {
		for _, width := range []int{40, 80} {
			body := item.body + "\n\nAfter `inline` text."
			view := makeView("a1", body, domain.MessageKindAssistant, domain.TranslationStateOriginal, nil)
			app := appAtSize(t, width, 40, view)
			content := app.View().Content
			lines := strings.Split(content, "\n")
			assertLinesFit(t, lines, width)
			assertStylesClosed(t, content)

			plain := ansi.Strip(content)
			if !strings.Contains(plain, item.code) {
				t.Fatalf("%s width %d: code content changed: %q", item.name, width, plain)
			}
			codeLine := styledLineContaining(t, content, item.code)
			if strings.Contains(codeLine, "\x1b[") {
				t.Fatalf("%s width %d: code block received inline styling: %q", item.name, width, codeLine)
			}
			afterLine := styledLineContaining(t, content, "After ")
			if strings.Contains(ansi.Strip(afterLine), "`inline`") {
				t.Fatalf("%s width %d: inline code after the block was not rendered: %q", item.name, width, afterLine)
			}
			if !strings.Contains(afterLine, "38;5;214") {
				t.Fatalf("%s width %d: inline code after the block lost emphasis: %q", item.name, width, afterLine)
			}
		}
	}
}

func TestCodeBlockPreservedInOriginalAndTranslationModes(t *testing.T) {
	original := "Translate `me`.\n\n    raw := `name`"
	translated := "訳 @@CJ0@@ です。"
	view := makeView("a1", original, domain.MessageKindAssistant, domain.TranslationStateTranslated, map[int]string{0: translated})
	app := appAtSize(t, 40, 24, view)

	content := app.View().Content
	plain := ansi.Strip(content)
	if !strings.Contains(plain, "訳 me です。") || !strings.Contains(plain, "raw := `name`") {
		t.Fatalf("translation mode changed content: %q", plain)
	}
	if !strings.Contains(styledLineContaining(t, content, "訳 "), "38;5;214") {
		t.Fatalf("translation inline code lost emphasis: %q", content)
	}

	app.originalMode = true
	app.rebuild(true)
	content = app.View().Content
	plain = ansi.Strip(content)
	if !strings.Contains(plain, "Translate me.") || !strings.Contains(plain, "raw := `name`") {
		t.Fatalf("original mode changed content: %q", plain)
	}
	if !strings.Contains(styledLineContaining(t, content, "Translate "), "38;5;214") {
		t.Fatalf("original inline code lost emphasis: %q", content)
	}
}
