// Package config loads the strict TOML configuration and validates the
// loopback-only translation endpoint.
package config

import (
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

const (
	DefaultBaseURL    = "http://127.0.0.1:1234/v1"
	DefaultTargetLang = "ja"
	DefaultForm       = "polite"

	SourceLang = "en"

	CacheSchemaVersion       = 1
	TranslationPolicyVersion = 1

	PollIntervalSeconds        = 0.25
	SessionListIntervalSeconds = 2.0
	ConnectTimeoutSeconds      = 3.0
	ReadTimeoutSeconds         = 60.0
	TotalTimeoutSeconds        = 90.0
	MaxSegmentChars            = 1000
	InitialMessageCount        = 50
	HistoryPageSize            = 50
	MaxPendingJobs             = 32
	MaxLineBytes               = 8 * 1024 * 1024
	MaxPollBytes               = 1024 * 1024
	InitialScanChunkBytes      = 1024 * 1024
	MetaReadLimit              = 1024 * 1024
	TitleReadLimit             = 256 * 1024
	TitleTailLimit             = 64 * 1024
	TitleMaxLines              = 1024
	TitlePreviewRunes          = 80
)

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

var translationKeys = []string{"base_url", "model", "target_lang", "form"}

var allowedTranslationKeys = map[string]bool{
	"base_url":    true,
	"model":       true,
	"target_lang": true,
	"form":        true,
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

var rfc1918 = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
}

// Config is the resolved runtime configuration.
type Config struct {
	CodexHome          string
	SessionsRoot       string
	ClaudeHome         string
	ClaudeProjectsRoot string
	BaseURL            string
	Model              string
	TargetLang         string
	Form               string
	CachePath          string
	ConfigPath         string // empty when no config file exists
}

// ConfigError reports an invalid or missing configuration value.
type ConfigError struct{ Message string }

func (e *ConfigError) Error() string { return e.Message }

func errorf(format string, args ...any) error {
	return &ConfigError{Message: fmt.Sprintf(format, args...)}
}

// Load resolves configuration from the process environment.
func Load() (Config, error) {
	env := make(map[string]string)
	for _, item := range os.Environ() {
		key, value, ok := strings.Cut(item, "=")
		if ok {
			env[key] = value
		}
	}
	home, _ := os.UserHomeDir()
	return LoadFrom(env, home)
}

// LoadFrom resolves configuration from an explicit environment and home
// directory. It never reads a home directory from the process when one is
// supplied, which keeps tests hermetic.
func LoadFrom(env map[string]string, home string) (Config, error) {
	home = resolveHome(env, home)
	paths := resolveConfigPaths(env, home)
	data, existing, err := loadConfigData(paths.configPath)
	if err != nil {
		return Config{}, err
	}
	if err := validateTopLevelKeys(data); err != nil {
		return Config{}, err
	}
	translation, err := translationTable(data)
	if err != nil {
		return Config{}, err
	}
	if err := validateTranslationEntries(translation); err != nil {
		return Config{}, err
	}
	resolved, err := resolveTranslation(translation)
	if err != nil {
		return Config{}, err
	}
	return Config{
		CodexHome:          paths.codexHome,
		SessionsRoot:       filepath.Join(paths.codexHome, "sessions"),
		ClaudeHome:         paths.claudeHome,
		ClaudeProjectsRoot: filepath.Join(paths.claudeHome, "projects"),
		BaseURL:            resolved.baseURL,
		Model:              resolved.model,
		TargetLang:         resolved.targetLang,
		Form:               resolved.form,
		CachePath:          filepath.Join(paths.cacheHome, "transpane", "translations.sqlite3"),
		ConfigPath:         existing,
	}, nil
}

func resolveHome(env map[string]string, home string) string {
	if home == "" {
		home = env["HOME"]
	}
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return home
}

type configPaths struct {
	codexHome  string
	claudeHome string
	configPath string
	cacheHome  string
}

func resolveConfigPaths(env map[string]string, home string) configPaths {
	codexHome := expandPath(valueOr(env, "CODEX_HOME", "~/.codex"), home)
	claudeHome := expandPath(valueOr(env, "CLAUDE_CONFIG_DIR", "~/.claude"), home)
	configHome := expandPath(valueOr(env, "XDG_CONFIG_HOME", "~/.config"), home)
	cacheHome := expandPath(valueOr(env, "XDG_CACHE_HOME", "~/.cache"), home)
	return configPaths{
		codexHome:  codexHome,
		claudeHome: claudeHome,
		configPath: filepath.Join(configHome, "transpane", "config.toml"),
		cacheHome:  cacheHome,
	}
}

func loadConfigData(configPath string) (map[string]any, string, error) {
	data := map[string]any{}
	existing := ""
	if _, err := os.Stat(configPath); err == nil {
		raw, err := os.ReadFile(configPath) //nolint:gosec // the config path is user-selected by design
		if err != nil {
			return nil, "", errorf("設定ファイルを読み込めません: %s", configPath)
		}
		if err := toml.Unmarshal(raw, &data); err != nil {
			return nil, "", errorf("設定ファイルを読み込めません: %s", configPath)
		}
		existing = configPath
	}
	return data, existing, nil
}

func validateTopLevelKeys(data map[string]any) error {
	unknown := make([]string, 0)
	for key := range data {
		if key != "translation" {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sort.Strings(unknown)
	return errorf("不明な設定項目です: %s", strings.Join(unknown, ", "))
}

func translationTable(data map[string]any) (map[string]any, error) {
	raw, ok := data["translation"]
	if !ok {
		return map[string]any{}, nil
	}
	translation, typeOK := raw.(map[string]any)
	if !typeOK {
		return nil, errorf("[translation] はテーブルである必要があります")
	}
	return translation, nil
}

func validateTranslationEntries(translation map[string]any) error {
	unknown := make([]string, 0)
	for key := range translation {
		if !allowedTranslationKeys[key] {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return errorf("不明な設定項目です: %s", strings.Join(unknown, ", "))
	}
	for _, key := range translationKeys {
		if value, ok := translation[key]; ok {
			if _, isString := value.(string); !isString {
				return errorf("translation.%s は文字列である必要があります", key)
			}
		}
	}
	return nil
}

type resolvedTranslation struct {
	baseURL    string
	model      string
	targetLang string
	form       string
}

func resolveTranslation(translation map[string]any) (resolvedTranslation, error) {
	model := strings.TrimSpace(stringValue(translation, "model"))
	if model == "" {
		return resolvedTranslation{}, errorf("translation.model は必須です（/v1/models の実IDを設定してください）")
	}
	targetLang, err := resolveTargetLang(translation)
	if err != nil {
		return resolvedTranslation{}, err
	}
	form, err := resolveForm(translation, targetLang)
	if err != nil {
		return resolvedTranslation{}, err
	}
	baseURL, err := resolveBaseURL(translation)
	if err != nil {
		return resolvedTranslation{}, err
	}
	return resolvedTranslation{
		baseURL:    baseURL,
		model:      model,
		targetLang: targetLang,
		form:       form,
	}, nil
}

func resolveTargetLang(translation map[string]any) (string, error) {
	value, present := translation["target_lang"]
	if !present {
		return DefaultTargetLang, nil
	}
	targetLang := value.(string)
	switch {
	case targetLang == "":
		return "", errorf("translation.target_lang が空です")
	case targetLang == SourceLang:
		return "", errorf("translation.target_lang に %q は指定できません（source_lang=%s 固定のため）", SourceLang, SourceLang)
	case targetLang == "auto":
		return "", errorf("translation.target_lang に \"auto\" は指定できません（翻訳先言語コードを明示してください）")
	case !supportedTargetLangs[targetLang]:
		return "", errorf("translation.target_lang が未対応です: %q（PLaMo 3 Translate 対応の小文字言語コードを指定してください）", targetLang)
	default:
		return targetLang, nil
	}
}

func resolveForm(translation map[string]any, targetLang string) (string, error) {
	value, present := translation["form"]
	if targetLang != DefaultTargetLang {
		if present {
			return "", errorf("translation.form は target_lang = %q のときのみ指定できます（他の言語では削除してください）", DefaultTargetLang)
		}
		return "", nil
	}
	form := DefaultForm
	if present {
		form = value.(string)
	}
	if !forms[form] {
		return "", errorf("translation.form は polite または plain を指定してください")
	}
	return form, nil
}

func resolveBaseURL(translation map[string]any) (string, error) {
	base := DefaultBaseURL
	if value, present := translation["base_url"]; present {
		base = value.(string)
	}
	return ValidateBaseURL(base)
}

func valueOr(env map[string]string, key, fallback string) string {
	if value := env[key]; value != "" {
		return value
	}
	return fallback
}

func stringValue(values map[string]any, key string) string {
	value, _ := values[key].(string)
	return value
}

func expandPath(path, home string) string {
	if path == "~" {
		return home
	}
	if strings.HasPrefix(path, "~/") {
		return filepath.Join(home, path[2:])
	}
	return path
}

// ValidateBaseURL accepts only http, an IP literal, loopback or RFC1918, and
// the /v1 path. Names, userinfo, query, fragment, public addresses, zones and
// IPv4-mapped IPv6 are rejected.
func ValidateBaseURL(raw string) (string, error) {
	if raw == "" {
		return "", errorf("translation.base_url が空です")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", errorf("translation.base_url を解析できません")
	}
	if parsed.Scheme != "http" {
		return "", errorf("translation.base_url は http:// で始まる必要があります")
	}
	if parsed.User != nil {
		return "", errorf("translation.base_url に userinfo を含められません")
	}
	if parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return "", errorf("translation.base_url に query/fragment を含められません")
	}
	if err := validateBaseURLPath(parsed); err != nil {
		return "", err
	}
	address, err := validateBaseURLAddress(parsed)
	if err != nil {
		return "", err
	}
	port, err := normalizedPort(parsed)
	if err != nil {
		return "", err
	}
	hostPart := address.String()
	if address.Is6() {
		hostPart = "[" + hostPart + "]"
	}
	return fmt.Sprintf("http://%s:%s/v1", hostPart, port), nil
}

func validateBaseURLPath(parsed *url.URL) error {
	path := strings.TrimRight(parsed.EscapedPath(), "/")
	if path == "" {
		path = "/"
	}
	if path != "/v1" {
		return errorf("translation.base_url のパスは /v1 に限定されます")
	}
	return nil
}

func validateBaseURLAddress(parsed *url.URL) (netip.Addr, error) {
	host := parsed.Hostname()
	if host == "" {
		return netip.Addr{}, errorf("translation.base_url にホストがありません")
	}
	address, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, errorf("translation.base_url は IP リテラルである必要があります")
	}
	if address.Zone() != "" {
		return netip.Addr{}, errorf("translation.base_url に zone を含められません")
	}
	if !localOrPrivate(address) {
		return netip.Addr{}, errorf("translation.base_url は loopback または RFC1918 のみ許可されます")
	}
	return address, nil
}

func normalizedPort(parsed *url.URL) (string, error) {
	port := parsed.Port()
	if port == "" {
		return "80", nil
	}
	number, err := strconv.Atoi(port)
	if err != nil || number <= 0 || number > 65535 {
		return "", errorf("translation.base_url のポートが不正です")
	}
	return port, nil
}

func localOrPrivate(address netip.Addr) bool {
	if address.Is4In6() || !address.IsValid() {
		return false
	}
	if address.IsLoopback() {
		return true
	}
	if !address.Is4() {
		return false
	}
	for _, prefix := range rfc1918 {
		if prefix.Contains(address) {
			return true
		}
	}
	return false
}
