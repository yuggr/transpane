package config

import (
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

var rfc1918 = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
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
