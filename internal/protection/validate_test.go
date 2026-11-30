package protection

import (
	"strings"
	"testing"
	"unicode"
)

func TestValidationPriority(t *testing.T) {
	cases := []struct {
		name    string
		text    string
		markers []string
		want    Violation
	}{
		{"empty before newline", "\n", []string{"@@CJ0@@"}, ViolationEmpty},
		{"newline before control", "\n\x07", nil, ViolationNewline},
		{"control before marker", "\x07 @@CJ9@@", []string{"@@CJ0@@"}, ViolationControl},
		{"unknown before duplicate", "@@CJ9@@ @@CJ0@@ @@CJ0@@", []string{"@@CJ0@@"}, ViolationMarkerUnknown},
		{"duplicate before missing", "@@CJ0@@ @@CJ0@@", []string{"@@CJ0@@", "@@CJ1@@"}, ViolationMarkerDuplicate},
		{"missing before structure", "- text", []string{"@@CJ0@@"}, ViolationMarkerMissing},
		{"order before structure", "@@CJ1@@ @@CJ0@@ - x", []string{"@@CJ0@@", "@@CJ1@@"}, ViolationMarkerOrder},
		{"structure last", "- @@CJ0@@", []string{"@@CJ0@@"}, ViolationStructure},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			if got := ValidateSegmentTranslation(item.text, item.markers); got != item.want {
				t.Fatalf("%q: got %v want %v", item.text, got, item.want)
			}
		})
	}
}

func TestViolationLabels(t *testing.T) {
	want := map[Violation]string{
		ViolationEmpty:           "空の翻訳結果",
		ViolationNewline:         "改行混入",
		ViolationControl:         "制御文字混入",
		ViolationMarkerMissing:   "マーカー欠落",
		ViolationMarkerDuplicate: "マーカー重複",
		ViolationMarkerUnknown:   "未知のマーカー",
		ViolationMarkerOrder:     "マーカー順序不一致",
		ViolationStructure:       "構造変化",
	}
	seen := map[string]bool{}
	for violation, label := range want {
		if got := violation.Label(); got != label {
			t.Fatalf("%v: got %q want %q", violation, got, label)
		}
		if seen[label] {
			t.Fatalf("duplicate label %q", label)
		}
		seen[label] = true
	}
	if ViolationNone.Label() != "" {
		t.Fatalf("none label %q", ViolationNone.Label())
	}
}

func TestValidationAcceptanceUnchanged(t *testing.T) {
	markerSets := [][]string{
		nil,
		{},
		{"@@CJ0@@"},
		{"@@CJ0@@", "@@CJ1@@"},
		{"@@CJ1@@", "@@CJ0@@"},
		{"@@CJ0@@", "@@CJ0@@"},
	}
	texts := []string{
		"",
		" ",
		"訳",
		"訳 @@CJ0@@ です",
		"@@CJ0@@",
		"@@CJ0@@ @@CJ0@@",
		"@@CJ0@@ @@CJ1@@",
		"@@CJ1@@ @@CJ0@@",
		"@@CJ9@@",
		"@@CJ0@@ @@CJ9@@",
		"line\nbreak",
		"line\rbreak",
		"\x07bell",
		"\t",
		"- list",
		"1. list",
		"> quote",
		"| table",
		"```code",
		"   - list",
		"@@CJ0@@ - list",
	}
	for _, markers := range markerSets {
		for _, text := range texts {
			accepted := ValidateSegmentTranslation(text, markers) == ViolationNone
			if want := legacyAcceptSegment(text, markers); accepted != want {
				t.Fatalf("acceptance changed for %q %v: got %v want %v", text, markers, accepted, want)
			}
		}
	}
}

// legacyAcceptSegment is the pre-#14 boolean predicate. It is kept only as a
// test oracle so that classifying the reason cannot change which segments pass.
func legacyAcceptSegment(text string, markers []string) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	if strings.ContainsAny(text, "\r\n") {
		return false
	}
	for _, r := range text {
		if r < 32 {
			return false
		}
	}
	found := markerPattern.FindAllString(text, -1)
	if len(found) != len(markers) {
		return false
	}
	for index := range markers {
		if found[index] != markers[index] {
			return false
		}
	}
	return !addedStructure.MatchString(strings.TrimLeftFunc(text, unicode.IsSpace))
}
