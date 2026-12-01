package cache

import "testing"

func TestKeyV2DeterminismAndSeparation(t *testing.T) {
	base := "http://127.0.0.1:1234/v1"
	model := "plamo-3-translate-2b"
	seg := "Save @@CJ0@@ now."

	first := Key(base, model, "ja", "polite", seg)
	if len(first) != 64 {
		t.Fatalf("unexpected key length %d: %q", len(first), first)
	}
	if second := Key(base, model, "ja", "polite", seg); second != first {
		t.Fatalf("non-deterministic key: %s != %s", first, second)
	}

	if Key("http://127.0.0.1:1235/v1", model, "ja", "polite", seg) == first {
		t.Fatal("baseURL did not separate key")
	}
	if Key(base, "other-model", "ja", "polite", seg) == first {
		t.Fatal("model did not separate key")
	}
	if Key(base, model, "ja", "plain", seg) == first {
		t.Fatal("ja form did not separate key")
	}
	if Key(base, model, "ja", "polite", seg+"!") == first {
		t.Fatal("protectedSegment did not separate key")
	}

	langs := []string{"ja", "ko", "zh-hans", "zh-hant", "de", "fr"}
	seen := make(map[string]string, len(langs))
	for _, lang := range langs {
		form := ""
		if lang == "ja" {
			form = "polite"
		}
		key := Key(base, model, lang, form, seg)
		if prev, exists := seen[key]; exists {
			t.Fatalf("target_lang collision between %q and %q: %s", prev, lang, key)
		}
		seen[key] = lang
	}
}

func TestKeyNonJapaneseFormNormalization(t *testing.T) {
	base := "http://127.0.0.1:1234/v1"
	model := "plamo-3-translate-2b"
	seg := "Hello world."

	empty := Key(base, model, "ko", "", seg)
	polite := Key(base, model, "ko", "polite", seg)
	plain := Key(base, model, "ko", "plain", seg)
	if empty != polite || empty != plain {
		t.Fatalf("non-ja form not normalized: empty=%s polite=%s plain=%s", empty, polite, plain)
	}
}

func TestKeyDelimiterCollisionResistance(t *testing.T) {
	if Key("http://127.0.0.1:1234/v1", "ab", "ja", "polite", "c") ==
		Key("http://127.0.0.1:1234/v1", "a", "ja", "polite", "bc") {
		t.Fatal("adjacent field boundary collision")
	}
	if Key("http://127.0.0.1:1234/v1", "m\x001:x", "ja", "polite", "seg") ==
		Key("http://127.0.0.1:1234/v1", "m", "ja", "polite", "1:x\x00seg") {
		t.Fatal("embedded delimiter collision")
	}
	if Key("http://127.0.0.1:1234/v1", "m:2", "ko", "", "seg") ==
		Key("http://127.0.0.1:1234/v1", "m", "ko", "", "2:seg") {
		t.Fatal("colon prefix collision")
	}
}

func TestKeySeparatedFromLegacyV1(t *testing.T) {
	base := "http://127.0.0.1:1234/v1"
	model := "plamo-3-translate-2b"
	legacyV1 := map[string]string{
		"hello":                "8f1899a2a426e162b566d6a00f2e975b4da89ce0a3af98a0a67edf17563db380",
		"保存 @@CJ0@@":           "50c95c221bc5efdbe23cdaa9ef3de5a957ee8ea1eb47d4f9316b07ad70d88f8e",
		"line\u2028sep\u2029x": "e605de5fd3c41ccee5f17e56c8e83cb3e04bd9f5f059eb31ee1586e04ab4d5b6",
		"quote\" back\\ slash": "653999913894470d6e7ca13eaaeb2a40dd7253db2448186d85507920431c5491",
		"ctrl\x01\x1f del\x7f": "7564222f5c2cfea77f31429759798337ad4de30d05ceaf6fa6f4cbd3f243b1a7",
		"<>&/ é 🚀":             "9741026a931493244874bc5feaaee2b34285b7b4f690eabb0f3a4dfcfc6d133c",
	}
	for segment, oldHash := range legacyV1 {
		if got := Key(base, model, "ja", "polite", segment); got == oldHash {
			t.Fatalf("%q matched legacy v1 hash %s", segment, oldHash)
		}
	}
}

func TestKeyV2PinnedVectors(t *testing.T) {
	base := "http://127.0.0.1:1234/v1"
	model := "plamo-3-translate-2b"
	cases := []struct {
		targetLang string
		form       string
		segment    string
		want       string
	}{
		{
			targetLang: "ja",
			form:       "polite",
			segment:    "hello",
			want:       "92f0de4344755626f59b34d3993720648825f15ef2c8747e15d5394f57302fc2",
		},
		{
			targetLang: "ko",
			form:       "",
			segment:    "hello",
			want:       "6f4f8dda0ceae439d4485d1d865b91291b219978c3abb7b04e20bf78292094c8",
		},
		{
			targetLang: "zh-hans",
			form:       "",
			segment:    "Save @@CJ0@@ now.",
			want:       "19e6ef4530516244c4fa03fc9dbf20c301dcf983bb63decede8e97da37ee5b80",
		},
	}
	for _, item := range cases {
		if got := Key(base, model, item.targetLang, item.form, item.segment); got != item.want {
			t.Fatalf("Key(%q, %q, %q) = %s, want %s", item.targetLang, item.form, item.segment, got, item.want)
		}
	}
}
