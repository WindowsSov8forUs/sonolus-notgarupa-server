// Package webshare holds routing, localization, URL, status, and item summary
// helpers shared by cmd/devserver and cmd/web.
package webshare

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/WindowsSov8forUs/sonolus-core-go/core"
	"github.com/WindowsSov8forUs/sonolus-core-go/core/resource"
)

// SourceSpec describes a Sonolus server mounted by devserver.
type SourceSpec struct {
	Key   string
	Path  string // "" for the root server
	Title map[string]string
}

// TitleFor returns the localized title of s, falling back to English.
func (s SourceSpec) TitleFor(locale string) string {
	if t := s.Title[locale]; t != "" {
		return t
	}
	return s.Title["en"]
}

// Sources lists the server sources in canonical display order.
var Sources = []SourceSpec{
	{Key: "notgarupa", Path: "", Title: map[string]string{"en": "NotGarupa!", "zhs": "NotGarupa!", "zht": "NotGarupa!", "ja": "NotGarupa!"}},
	{Key: "official", Path: "/official", Title: map[string]string{"en": "Official", "zhs": "官方", "zht": "官方", "ja": "公式"}},
	{Key: "bestdori", Path: "/bestdori", Title: map[string]string{"en": "Bestdori", "zhs": "Bestdori", "zht": "Bestdori", "ja": "Bestdori"}},
	{Key: "test", Path: "/test", Title: map[string]string{"en": "Test server", "zhs": "测试服", "zht": "測試服", "ja": "テストサーバー"}},
}

// ItemKinds lists the Sonolus item kinds exposed as web pages.
var ItemKinds = []string{"levels", "skins", "backgrounds", "effects", "particles", "engines"}

// IsRootItemPath reports whether p belongs to the root source (notgarupa).
func IsRootItemPath(p string) bool {
	if p == "/" {
		return true
	}
	for _, kind := range ItemKinds {
		prefix := "/" + kind
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return true
		}
	}
	return false
}

// ItemTypeForKind maps a URL item kind segment to its Sonolus ItemType.
func ItemTypeForKind(kind string) core.ItemType {
	switch kind {
	case "levels":
		return core.ItemTypeLevel
	case "skins":
		return core.ItemTypeSkin
	case "backgrounds":
		return core.ItemTypeBackground
	case "effects":
		return core.ItemTypeEffect
	case "particles":
		return core.ItemTypeParticle
	case "engines":
		return core.ItemTypeEngine
	default:
		return ""
	}
}

// MatchLocale returns the first supported locale ("zht", "zhs", "ja", or "en")
// matching tags in priority order, defaulting to "en" if none match.
func MatchLocale(tags ...string) string {
	for _, raw := range tags {
		s := strings.ToLower(strings.TrimSpace(raw))
		if semi := strings.IndexByte(s, ';'); semi >= 0 {
			s = strings.TrimSpace(s[:semi])
		}
		if s == "" {
			continue
		}
		switch {
		case strings.HasPrefix(s, "zh-hant"), strings.HasPrefix(s, "zh-tw"), strings.HasPrefix(s, "zh-hk"), strings.HasPrefix(s, "zh-mo"):
			return "zht"
		case strings.HasPrefix(s, "zh"):
			return "zhs"
		case strings.HasPrefix(s, "ja"):
			return "ja"
		case strings.HasPrefix(s, "en"):
			return "en"
		}
	}
	return "en"
}

// AcceptLanguageLocale selects a supported locale from an HTTP Accept-Language
// header by stably sorting tags by descending q value and calling MatchLocale.
func AcceptLanguageLocale(header string) string {
	type langPref struct {
		tag string
		q   float64
	}
	var prefs []langPref
	for part := range strings.SplitSeq(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		tag, params, hasParams := strings.Cut(part, ";")
		tag = strings.TrimSpace(tag)
		if tag == "" {
			continue
		}
		q := 1.0
		if hasParams {
			for p := range strings.SplitSeq(params, ";") {
				k, v, ok := strings.Cut(strings.TrimSpace(p), "=")
				if ok && strings.EqualFold(strings.TrimSpace(k), "q") {
					if parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
						q = parsed
					}
				}
			}
		}
		if q <= 0 {
			continue
		}
		prefs = append(prefs, langPref{tag: tag, q: q})
	}
	sort.SliceStable(prefs, func(i, j int) bool {
		return prefs[i].q > prefs[j].q
	})
	tags := make([]string, len(prefs))
	for i, p := range prefs {
		tags[i] = p.tag
	}
	return MatchLocale(tags...)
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

// SrlURL extracts the URL string from a Sonolus resource locator.
func SrlURL(s core.Srl) string {
	if s.URL == nil {
		return ""
	}
	v, ok := s.URL.Value()
	if !ok {
		return ""
	}
	return v
}

// ResolveResourceURL prefixes relative resource URLs with sourcePath.
// Absolute http(s) URLs and empty URLs are returned unchanged.
func ResolveResourceURL(sourcePath, rawURL string) string {
	if rawURL == "" {
		return ""
	}
	if strings.HasPrefix(rawURL, "http://") || strings.HasPrefix(rawURL, "https://") {
		return rawURL
	}
	if strings.HasPrefix(rawURL, "/") {
		return sourcePath + rawURL
	}
	return sourcePath + "/" + rawURL
}

// DeepLinkURL builds a sonolus:// deep link from host, path, and rawQuery.
func DeepLinkURL(host, path, rawQuery string) string {
	if host == "" {
		return ""
	}
	if path == "" {
		path = "/"
	} else if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	u := url.URL{Scheme: "sonolus", Host: host, Path: path, RawQuery: rawQuery}
	return u.String()
}

// StatusSource identifies a server source in /api/status.
type StatusSource struct {
	Key  string `json:"key"`
	Path string `json:"path"`
}

// StatusResponse is the JSON payload of GET /api/status.
type StatusResponse struct {
	ServerVersion  string            `json:"serverVersion"`
	SonolusVersion string            `json:"sonolusVersion"`
	EngineVersion  string            `json:"engineVersion"`
	Packs          map[string]string `json:"packs"`
	UploadsEnabled bool              `json:"uploadsEnabled"`
	Sources        []StatusSource    `json:"sources"`
}

// ItemSummary holds the common display fields shared across Sonolus levels and
// resource items.
type ItemSummary struct {
	Name      string
	Title     string
	Subtitle  string
	Author    string
	Tags      []core.Tag
	Thumbnail core.Srl
}

// SummarizeItem converts a decoded Sonolus item struct into an ItemSummary.
func SummarizeItem(decoded any) (ItemSummary, error) {
	switch it := decoded.(type) {
	case resource.LevelItem:
		return ItemSummary{Name: it.Name, Title: string(it.Title), Subtitle: string(it.Artists), Author: it.Author, Tags: it.Tags, Thumbnail: it.Cover}, nil
	case resource.SkinItem:
		return ItemSummary{Name: it.Name, Title: string(it.Title), Subtitle: string(it.Subtitle), Author: it.Author, Tags: it.Tags, Thumbnail: it.Thumbnail}, nil
	case resource.BackgroundItem:
		return ItemSummary{Name: it.Name, Title: string(it.Title), Subtitle: string(it.Subtitle), Author: it.Author, Tags: it.Tags, Thumbnail: it.Thumbnail}, nil
	case resource.EffectItem:
		return ItemSummary{Name: it.Name, Title: string(it.Title), Subtitle: string(it.Subtitle), Author: it.Author, Tags: it.Tags, Thumbnail: it.Thumbnail}, nil
	case resource.ParticleItem:
		return ItemSummary{Name: it.Name, Title: string(it.Title), Subtitle: string(it.Subtitle), Author: it.Author, Tags: it.Tags, Thumbnail: it.Thumbnail}, nil
	case resource.EngineItem:
		return ItemSummary{Name: it.Name, Title: string(it.Title), Subtitle: string(it.Subtitle), Author: it.Author, Tags: it.Tags, Thumbnail: it.Thumbnail}, nil
	default:
		return ItemSummary{}, fmt.Errorf("unexpected item type %T", decoded)
	}
}

// DecodeItemSummary decodes a raw Sonolus item JSON payload for kind and
// returns its ItemSummary.
func DecodeItemSummary(kind string, raw json.RawMessage) (ItemSummary, error) {
	itemType := ItemTypeForKind(kind)
	if itemType == "" {
		return ItemSummary{}, fmt.Errorf("unknown item kind %q", kind)
	}
	decoded, err := resource.DecodeItem(itemType, raw)
	if err != nil {
		return ItemSummary{}, err
	}
	return SummarizeItem(decoded)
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
