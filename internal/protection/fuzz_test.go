package protection

import "testing"

func FuzzProtect(f *testing.F) {
	for _, seed := range []string{"", "hello", "# h\n", "- item\n", "`x`", "a\r\nb", "日本語", "@@CJ0@@", "```\nx\n```\n"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, source string) {
		doc := ProtectDocument(source)
		if got := doc.Render(nil); got != source {
			t.Fatalf("empty render changed source")
		}
		for _, unit := range doc.Units {
			if unit.SkipReason != "" && len(unit.Segments) != 0 {
				t.Fatalf("skipped unit has segments")
			}
			for _, segment := range unit.Segments {
				if len([]rune(segment.Text)) > 1000 {
					t.Fatalf("segment over limit")
				}
			}
		}
	})
}

func FuzzValidate(f *testing.F) {
	f.Add("@@CJ0@@", "@@CJ0@@")
	f.Add("@@CJ1@@ @@CJ0@@", "@@CJ0@@")
	f.Add("line\nbreak", "")
	f.Fuzz(func(t *testing.T, text, marker string) {
		markers := []string{}
		if marker != "" {
			markers = []string{marker}
		}
		accepted := ValidateSegmentTranslation(text, markers) == ViolationNone
		if want := legacyAcceptSegment(text, markers); accepted != want {
			t.Fatalf("acceptance changed for %q %v: got %v want %v", text, markers, accepted, want)
		}
	})
}
