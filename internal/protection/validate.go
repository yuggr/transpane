package protection

import (
	"strings"
	"unicode"
)

// Violation identifies why a translated segment was rejected. The zero value
// means the segment passed validation.
type Violation string

const (
	ViolationNone            Violation = ""
	ViolationEmpty           Violation = "empty"
	ViolationNewline         Violation = "newline"
	ViolationControl         Violation = "control"
	ViolationMarkerMissing   Violation = "marker_missing"
	ViolationMarkerDuplicate Violation = "marker_duplicate"
	ViolationMarkerUnknown   Violation = "marker_unknown"
	ViolationMarkerOrder     Violation = "marker_order"
	ViolationStructure       Violation = "structure"
)

// Label is the user-facing name of the observed violation.
func (v Violation) Label() string {
	switch v {
	case ViolationEmpty:
		return "空の翻訳結果"
	case ViolationNewline:
		return "改行混入"
	case ViolationControl:
		return "制御文字混入"
	case ViolationMarkerMissing:
		return "マーカー欠落"
	case ViolationMarkerDuplicate:
		return "マーカー重複"
	case ViolationMarkerUnknown:
		return "未知のマーカー"
	case ViolationMarkerOrder:
		return "マーカー順序不一致"
	case ViolationStructure:
		return "構造変化"
	default:
		return string(v)
	}
}

// ValidateSegmentTranslation returns the first violation in a fixed order:
// empty, newline, control character, marker problem, added structure. Marker
// problems are reported as unknown, duplicate, missing or order. It accepts
// exactly the segments that the previous boolean check accepted.
func ValidateSegmentTranslation(text string, markers []string) Violation {
	if strings.TrimSpace(text) == "" {
		return ViolationEmpty
	}
	if strings.ContainsAny(text, "\r\n") {
		return ViolationNewline
	}
	for _, r := range text {
		if r < 32 {
			return ViolationControl
		}
	}
	if violation := validateMarkers(text, markers); violation != ViolationNone {
		return violation
	}
	if addedStructure.MatchString(strings.TrimLeftFunc(text, unicode.IsSpace)) {
		return ViolationStructure
	}
	return ViolationNone
}

// validateMarkers classifies marker mismatches without weakening the exact
// count and order requirement.
func validateMarkers(text string, markers []string) Violation {
	found := markerPattern.FindAllString(text, -1)
	expected := make(map[string]int, len(markers))
	for _, marker := range markers {
		expected[marker]++
	}
	actual := make(map[string]int, len(found))
	for _, marker := range found {
		if _, ok := expected[marker]; !ok {
			return ViolationMarkerUnknown
		}
		actual[marker]++
	}
	for _, marker := range markers {
		if actual[marker] > expected[marker] {
			return ViolationMarkerDuplicate
		}
	}
	for _, marker := range markers {
		if actual[marker] < expected[marker] {
			return ViolationMarkerMissing
		}
	}
	for index := range markers {
		if found[index] != markers[index] {
			return ViolationMarkerOrder
		}
	}
	return ViolationNone
}

// RestoreMarkers replaces every marker exactly once, in original order.
func RestoreMarkers(text string, markers []string) (string, bool) {
	positions := make([]int, 0, len(markers))
	for index := range markers {
		marker := MarkerFor(index)
		if strings.Count(text, marker) != 1 {
			return "", false
		}
		positions = append(positions, strings.Index(text, marker))
	}
	for index := 1; index < len(positions); index++ {
		if positions[index] <= positions[index-1] {
			return "", false
		}
	}
	expected := map[string]bool{}
	for index := range markers {
		expected[MarkerFor(index)] = true
	}
	for _, found := range markerPattern.FindAllString(text, -1) {
		if !expected[found] {
			return "", false
		}
	}
	restored := text
	for index, value := range markers {
		restored = strings.Replace(restored, MarkerFor(index), value, 1)
	}
	if markerPattern.MatchString(restored) {
		return "", false
	}
	return restored, true
}
