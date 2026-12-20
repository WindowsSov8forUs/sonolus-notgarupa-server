package main

import (
	"net/url"
	"sort"
	"strconv"
	"strings"
)

type SourceSpec struct {
	Key  string
	Path string // "" for root server
}

var WebSources = []SourceSpec{
	{Key: "notgarupa", Path: ""},
	{Key: "official", Path: "/official"},
	{Key: "bestdori", Path: "/bestdori"},
	{Key: "test", Path: "/test"},
}

var ItemKinds = []string{"levels", "skins", "backgrounds", "effects", "particles", "engines"}

// NormalizeLocale maps a browser language tag (e.g. "zh-CN", "zh-Hant-TW",
// "ja-JP", "en-US") to the localization code used by the server.
func NormalizeLocale(lang string) string {
	s := strings.ToLower(strings.TrimSpace(lang))
	if s == "" {
		return "en"
	}
	if semi := strings.IndexByte(s, ';'); semi >= 0 {
		s = strings.TrimSpace(s[:semi])
	}
	switch {
	case strings.HasPrefix(s, "zh-hant"), strings.HasPrefix(s, "zh-tw"), strings.HasPrefix(s, "zh-hk"), strings.HasPrefix(s, "zh-mo"):
		return "zht"
	case strings.HasPrefix(s, "zh"):
		return "zhs"
	case strings.HasPrefix(s, "ja"):
		return "ja"
	default:
		return "en"
	}
}

// HTMLLang returns the BCP 47 tag for <html lang="..."> from a server locale.
func HTMLLang(locale string) string {
	switch locale {
	case "zhs":
		return "zh-Hans"
	case "zht":
		return "zh-Hant"
	case "ja":
		return "ja"
	default:
		return "en"
	}
}

// ResolveResourceURL prefixes relative absolute-path URLs (such as
// "/garupa/835/cover" or "/sonolus/repository/...") with sourcePath.
// Absolute http(s) URLs and root-source URLs are returned unchanged.
func ResolveResourceURL(sourcePath, rawURL string) string {
	if rawURL == "" {
		return ""
	}
	if strings.HasPrefix(rawURL, "http://") || strings.HasPrefix(rawURL, "https://") {
		return rawURL
	}
	if strings.HasPrefix(rawURL, "/") && sourcePath != "" {
		return sourcePath + rawURL
	}
	return rawURL
}

// DeepLinkURL builds a sonolus:// deep link from host and requestURI.
func DeepLinkURL(host, requestURI string) string {
	if host == "" {
		return ""
	}
	if requestURI == "" {
		requestURI = "/"
	} else if !strings.HasPrefix(requestURI, "/") {
		requestURI = "/" + requestURI
	}
	return "sonolus://" + host + requestURI
}

// ParseListQuery parses a list route's query string into form type, option
// values, and 0-based page index.
func ParseListQuery(rawQuery string) (formType string, opts map[string]string, page int) {
	opts = map[string]string{}
	q := strings.TrimPrefix(rawQuery, "?")
	if q == "" {
		return "", opts, 0
	}
	values, err := url.ParseQuery(q)
	if err != nil {
		return "", opts, 0
	}
	formType = values.Get("type")
	if p := values.Get("page"); p != "" {
		if n, err := strconv.Atoi(p); err == nil && n >= 0 {
			page = n
		}
	}
	for k, vs := range values {
		if k == "type" || k == "page" || k == "localization" || len(vs) == 0 {
			continue
		}
		if vs[0] != "" {
			opts[k] = vs[0]
		}
	}
	return formType, opts, page
}

// BuildListQuery encodes a search form submission and page index as a URL
// query string (without leading "?"). It always includes type when formType is
// non-empty, matching sonolus-server-go's ParseSearchesValue.
func BuildListQuery(formType string, opts map[string]string, page int) string {
	values := url.Values{}
	if formType != "" {
		values.Set("type", formType)
	}
	keys := make([]string, 0, len(opts))
	for k, v := range opts {
		if k != "type" && k != "page" && k != "localization" && v != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		values.Set(k, opts[k])
	}
	if page > 0 {
		values.Set("page", strconv.Itoa(page))
	}
	return values.Encode()
}

// FormatSliderValue formats a slider value cleanly for display and query strings.
func FormatSliderValue(v, step float64) string {
	if step >= 1 || (step == 0 && v == float64(int64(v))) {
		return strconv.FormatInt(int64(v+0.5*sign(v)), 10)
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func sign(v float64) float64 {
	if v < 0 {
		return -1
	}
	return 1
}

// RawQueryOf returns the raw query string (without "?") of a route location.
func RawQueryOf(loc string) string {
	if i := strings.IndexByte(loc, '?'); i >= 0 {
		return loc[i+1:]
	}
	return ""
}
