// Package notgarupa holds shared server source definitions, audio MIME sniffing,
// and center/Sonolus wire protocol types. It depends only on the Go standard
// library and builds for js/wasm.
package notgarupa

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
