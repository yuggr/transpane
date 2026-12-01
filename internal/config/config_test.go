package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfig(t *testing.T, body string) (env map[string]string, root string) {
	t.Helper()
	root = t.TempDir()
	dir := filepath.Join(root, "config", "transpane")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		"CODEX_HOME":        filepath.Join(root, "codex"),
		"CLAUDE_CONFIG_DIR": filepath.Join(root, "claude"),
		"XDG_CONFIG_HOME":   filepath.Join(root, "config"),
		"XDG_CACHE_HOME":    filepath.Join(root, "cache"),
	}, root
}

func TestLoadReadsAllValues(t *testing.T) {
	env, root := writeConfig(t, "[translation]\nbase_url = \"http://192.168.1.9:1234/v1\"\nmodel = \"plamo-3-translate-2b\"\nform = \"plain\"\n")
	cfg, err := LoadFrom(env, root)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BaseURL != "http://192.168.1.9:1234/v1" || cfg.Model != "plamo-3-translate-2b" || cfg.TargetLang != DefaultTargetLang || cfg.Form != "plain" {
		t.Fatalf("unexpected %+v", cfg)
	}
	if cfg.SessionsRoot != filepath.Join(root, "codex", "sessions") || cfg.ClaudeProjectsRoot != filepath.Join(root, "claude", "projects") {
		t.Fatalf("unexpected roots %+v", cfg)
	}
	if cfg.CachePath != filepath.Join(root, "cache", "transpane", "translations.sqlite3") {
		t.Fatalf("cache %s", cfg.CachePath)
	}
}

func TestEmptyClaudeDirFallsBackToHome(t *testing.T) {
	env, root := writeConfig(t, "[translation]\nmodel = \"m\"\n")
	delete(env, "CLAUDE_CONFIG_DIR")
	env["CLAUDE_CONFIG_DIR"] = ""
	cfg, err := LoadFrom(env, root)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ClaudeHome != filepath.Join(root, ".claude") {
		t.Fatalf("claude home = %s", cfg.ClaudeHome)
	}
}

func TestMissingModel(t *testing.T) {
	env, root := writeConfig(t, "[translation]\nform = 'polite'\n")
	if _, err := LoadFrom(env, root); err == nil {
		t.Fatal("expected error")
	}
}

func TestUnknownKeys(t *testing.T) {
	for _, body := range []string{
		"[translation]\nmodel = \"m\"\nworker_count = 4\n",
		"model = \"m\"\n",
	} {
		env, root := writeConfig(t, body)
		if _, err := LoadFrom(env, root); err == nil {
			t.Fatalf("expected unknown key error for %q", body)
		}
	}
}

func TestInvalidForm(t *testing.T) {
	env, root := writeConfig(t, "[translation]\nmodel = \"m\"\nform = \"casual\"\n")
	if _, err := LoadFrom(env, root); err == nil {
		t.Fatal("expected error")
	}
}

func TestBrokenTOML(t *testing.T) {
	env, root := writeConfig(t, "[translation\n")
	if _, err := LoadFrom(env, root); err == nil {
		t.Fatal("expected error")
	}
}

func TestMissingConfigUsesDefaults(t *testing.T) {
	root := t.TempDir()
	env := map[string]string{
		"XDG_CONFIG_HOME":   filepath.Join(root, "config"),
		"XDG_CACHE_HOME":    filepath.Join(root, "cache"),
		"CODEX_HOME":        filepath.Join(root, "codex"),
		"CLAUDE_CONFIG_DIR": filepath.Join(root, "claude"),
	}
	cfg, err := LoadFrom(env, root)
	if err == nil {
		t.Fatal("model is required even without a config file")
	}
	_ = cfg
}

func TestEmptyStringValuesAreNotDefaults(t *testing.T) {
	for _, body := range []string{
		"[translation]\nmodel = \"m\"\nbase_url = \"\"\n",
		"[translation]\nmodel = \"m\"\ntarget_lang = \"\"\n",
		"[translation]\nmodel = \"m\"\nform = \"\"\n",
	} {
		env, root := writeConfig(t, body)
		if _, err := LoadFrom(env, root); err == nil {
			t.Fatalf("empty value accepted: %q", body)
		}
	}
}

func TestTargetLangDefaultsAndSupportedCodes(t *testing.T) {
	env, root := writeConfig(t, "[translation]\nmodel = \"m\"\n")
	cfg, err := LoadFrom(env, root)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TargetLang != "ja" || cfg.Form != "polite" {
		t.Fatalf("default target_lang/form = %+v", cfg)
	}

	official := []string{
		"ar", "az", "be", "bg", "bn", "ca", "ceb", "de", "es", "et",
		"eu", "fa", "fr", "gu", "he", "hi", "hr", "hu", "hy", "id",
		"it", "ja", "jv", "ka", "kk", "km", "ko", "lt", "lv", "ml",
		"mr", "ms", "my", "ne", "nl", "pa", "pl", "ru", "si", "sk",
		"sl", "sr", "sw", "ta", "te", "th", "tl", "ur", "uz", "vi",
		"zh-hans", "zh-hant",
	}
	if len(official) != 52 || len(supportedTargetLangs) != 52 {
		t.Fatalf("expected 52 official target languages, got list=%d map=%d", len(official), len(supportedTargetLangs))
	}
	for _, code := range official {
		if !IsSupportedTargetLang(code) {
			t.Fatalf("IsSupportedTargetLang(%q) = false", code)
		}
		env, root := writeConfig(t, fmt.Sprintf("[translation]\nmodel = \"m\"\ntarget_lang = %q\n", code))
		cfg, err := LoadFrom(env, root)
		if err != nil {
			t.Fatalf("target_lang=%q failed: %v", code, err)
		}
		wantForm := ""
		if code == DefaultTargetLang {
			wantForm = DefaultForm
		}
		if cfg.TargetLang != code || cfg.Form != wantForm {
			t.Fatalf("code=%q got target=%q form=%q want form=%q", code, cfg.TargetLang, cfg.Form, wantForm)
		}
	}
}

func TestTargetLangRejections(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		contains string
	}{
		{"empty", "[translation]\nmodel = \"m\"\ntarget_lang = \"\"\n", "空"},
		{"source-en", "[translation]\nmodel = \"m\"\ntarget_lang = \"en\"\n", "source_lang=en"},
		{"auto", "[translation]\nmodel = \"m\"\ntarget_lang = \"auto\"\n", "auto"},
		{"zh-ambiguous", "[translation]\nmodel = \"m\"\ntarget_lang = \"zh\"\n", "未対応"},
		{"zh-CN", "[translation]\nmodel = \"m\"\ntarget_lang = \"zh-CN\"\n", "未対応"},
		{"zh-TW", "[translation]\nmodel = \"m\"\ntarget_lang = \"zh-TW\"\n", "未対応"},
		{"uppercase-JA", "[translation]\nmodel = \"m\"\ntarget_lang = \"JA\"\n", "未対応"},
		{"whitespace", "[translation]\nmodel = \"m\"\ntarget_lang = \" ko \"\n", "未対応"},
		{"ja-easy", "[translation]\nmodel = \"m\"\ntarget_lang = \"ja-easy\"\n", "未対応"},
		{"unsupported-pt", "[translation]\nmodel = \"m\"\ntarget_lang = \"pt\"\n", "未対応"},
		{"injection-divider", "[translation]\nmodel = \"m\"\ntarget_lang = \"ja\\n---\\ninject\"\n", "未対応"},
		{"injection-form", "[translation]\nmodel = \"m\"\ntarget_lang = \"ko\\nform=polite\"\n", "未対応"},
		{"non-string", "[translation]\nmodel = \"m\"\ntarget_lang = 123\n", "文字列"},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			env, root := writeConfig(t, item.body)
			_, err := LoadFrom(env, root)
			var cfgErr *ConfigError
			if !errors.As(err, &cfgErr) {
				t.Fatalf("expected ConfigError, got %v", err)
			}
			if !strings.Contains(cfgErr.Error(), item.contains) {
				t.Fatalf("error %q does not contain %q", cfgErr.Error(), item.contains)
			}
		})
	}
	for _, invalid := range []string{"", "en", "auto", "JA", "zh", "zh-CN", "pt", "ko\nform=polite"} {
		if IsSupportedTargetLang(invalid) {
			t.Fatalf("IsSupportedTargetLang(%q) = true", invalid)
		}
	}
}

func TestFormRejectedForNonJapaneseTargets(t *testing.T) {
	for _, form := range []string{"polite", "plain", ""} {
		body := fmt.Sprintf("[translation]\nmodel = \"m\"\ntarget_lang = \"ko\"\nform = %q\n", form)
		env, root := writeConfig(t, body)
		_, err := LoadFrom(env, root)
		var cfgErr *ConfigError
		if !errors.As(err, &cfgErr) {
			t.Fatalf("form=%q expected ConfigError, got %v", form, err)
		}
		if !strings.Contains(cfgErr.Error(), "target_lang") || !strings.Contains(cfgErr.Error(), "ja") {
			t.Fatalf("unexpected error for form=%q: %q", form, cfgErr.Error())
		}
	}
}

func TestEffectiveForm(t *testing.T) {
	cases := []struct {
		target string
		form   string
		want   string
	}{
		{"ja", "polite", "polite"},
		{"ja", "plain", "plain"},
		{"ja", "", ""},
		{"ja", "casual", ""},
		{"ko", "polite", ""},
		{"ko", "plain", ""},
		{"ko", "", ""},
		{"zh-hans", "polite", ""},
		{"zh-hant", "plain", ""},
		{"de", "polite", ""},
		{"", "polite", ""},
	}
	for _, item := range cases {
		if got := EffectiveForm(item.target, item.form); got != item.want {
			t.Fatalf("EffectiveForm(%q, %q) = %q, want %q", item.target, item.form, got, item.want)
		}
	}
}
