package config

var forms = map[string]bool{"polite": true, "plain": true}

// supportedTargetLangs lists the 52 non-English target language codes supported
// by PLaMo 3 Translate (source_lang is fixed to "en").
var supportedTargetLangs = map[string]bool{
	"ar":      true,
	"az":      true,
	"be":      true,
	"bg":      true,
	"bn":      true,
	"ca":      true,
	"ceb":     true,
	"de":      true,
	"es":      true,
	"et":      true,
	"eu":      true,
	"fa":      true,
	"fr":      true,
	"gu":      true,
	"he":      true,
	"hi":      true,
	"hr":      true,
	"hu":      true,
	"hy":      true,
	"id":      true,
	"it":      true,
	"ja":      true,
	"jv":      true,
	"ka":      true,
	"kk":      true,
	"km":      true,
	"ko":      true,
	"lt":      true,
	"lv":      true,
	"ml":      true,
	"mr":      true,
	"ms":      true,
	"my":      true,
	"ne":      true,
	"nl":      true,
	"pa":      true,
	"pl":      true,
	"ru":      true,
	"si":      true,
	"sk":      true,
	"sl":      true,
	"sr":      true,
	"sw":      true,
	"ta":      true,
	"te":      true,
	"th":      true,
	"tl":      true,
	"ur":      true,
	"uz":      true,
	"vi":      true,
	"zh-hans": true,
	"zh-hant": true,
}

// IsSupportedTargetLang reports whether code is an accepted PLaMo 3 Translate
// target language code (excluding en, because source_lang is fixed to en).
func IsSupportedTargetLang(code string) bool {
	return supportedTargetLangs[code]
}

// EffectiveForm returns form when targetLang is Japanese and form is a known
// Japanese style. For all other target languages it returns "".
func EffectiveForm(targetLang, form string) string {
	if targetLang == DefaultTargetLang && forms[form] {
		return form
	}
	return ""
}
