package main

import (
	"reflect"
	"testing"
)

func TestNormalizeLocale(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"", "en"},
		{"en", "en"},
		{"en-US", "en"},
		{"fr-FR", "en"},
		{"ja", "ja"},
		{"ja-JP", "ja"},
		{"zh", "zhs"},
		{"zh-CN", "zhs"},
		{"zh-Hans", "zhs"},
		{"zh-Hans-SG", "zhs"},
		{"zh-TW", "zht"},
		{"zh-HK", "zht"},
		{"zh-MO", "zht"},
		{"zh-Hant", "zht"},
		{"zh-Hant-TW", "zht"},
		{"zh-CN;q=0.9", "zhs"},
	}
	for _, tc := range cases {
		if got := NormalizeLocale(tc.in); got != tc.want {
			t.Errorf("NormalizeLocale(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestResolveResourceURL(t *testing.T) {
	cases := []struct {
		sourcePath, raw, want string
	}{
		{"", "/api/levels/abc/cover.png", "/api/levels/abc/cover.png"},
		{"", "/sonolus/repository/hash", "/sonolus/repository/hash"},
		{"/official", "/garupa/835/cover", "/official/garupa/835/cover"},
		{"/bestdori", "/community/123/audio", "/bestdori/community/123/audio"},
		{"/test", "/ayachan/1/cover/abc", "/test/ayachan/1/cover/abc"},
		{"/official", "/sonolus/repository/banner", "/official/sonolus/repository/banner"},
		{"/official", "garupa/835/cover", "/official/garupa/835/cover"},
		{"", "api/levels/abc/cover.png", "/api/levels/abc/cover.png"},
		{"/official", "https://cdn.example.com/a.png", "https://cdn.example.com/a.png"},
		{"/test", "http://cdn.example.com/a.mp3", "http://cdn.example.com/a.mp3"},
		{"/official", "", ""},
		{"", "", ""},
	}
	for _, tc := range cases {
		if got := ResolveResourceURL(tc.sourcePath, tc.raw); got != tc.want {
			t.Errorf("ResolveResourceURL(%q, %q) = %q, want %q", tc.sourcePath, tc.raw, got, tc.want)
		}
	}
}

func TestDeepLinkURL(t *testing.T) {
	cases := []struct {
		host, uri, want string
	}{
		{"", "/official/levels/835-easy", ""},
		{"notgarupa.sov8.cn", "/", "sonolus://notgarupa.sov8.cn/"},
		{"notgarupa.sov8.cn", "", "sonolus://notgarupa.sov8.cn/"},
		{"notgarupa.sov8.cn", "/official", "sonolus://notgarupa.sov8.cn/official"},
		{"notgarupa.sov8.cn", "/official/levels/835-easy", "sonolus://notgarupa.sov8.cn/official/levels/835-easy"},
		{"localhost:8080", "levels/abc", "sonolus://localhost:8080/levels/abc"},
		{"notgarupa.sov8.cn", "/official/levels/list?type=filter&band=1", "sonolus://notgarupa.sov8.cn/official/levels/list?type=filter&band=1"},
	}
	for _, tc := range cases {
		if got := DeepLinkURL(tc.host, tc.uri); got != tc.want {
			t.Errorf("DeepLinkURL(%q, %q) = %q, want %q", tc.host, tc.uri, got, tc.want)
		}
	}
}

func TestListQueryRoundTrip(t *testing.T) {
	opts := map[string]string{
		"keywords": "星",
		"band":     "1",
		"minLevel": "25",
		"empty":    "",
	}
	encoded := BuildListQuery("filter", opts, 2)
	formType, gotOpts, page := ParseListQuery(encoded)
	wantOpts := map[string]string{
		"keywords": "星",
		"band":     "1",
		"minLevel": "25",
	}
	if formType != "filter" || page != 2 || !reflect.DeepEqual(gotOpts, wantOpts) {
		t.Fatalf("round-trip %q => (%q, %v, %d), want (filter, %v, 2)", encoded, formType, gotOpts, page, wantOpts)
	}

	// page 0 should be omitted, localization stripped
	encoded0 := BuildListQuery("quick", map[string]string{"keywords": "test", "localization": "zhs"}, 0)
	if encoded0 != "keywords=test&type=quick" {
		t.Errorf("BuildListQuery page 0 = %q, want keywords=test&type=quick", encoded0)
	}

	// negative or invalid page defaults to 0
	ft, o, p := ParseListQuery("?type=search&page=-1&keywords=abc&localization=ja")
	if ft != "search" || p != 0 || !reflect.DeepEqual(o, map[string]string{"keywords": "abc"}) {
		t.Errorf("ParseListQuery negative page = (%q, %v, %d)", ft, o, p)
	}
}

func TestFormatSliderValue(t *testing.T) {
	if got := FormatSliderValue(26, 1); got != "26" {
		t.Errorf("FormatSliderValue(26, 1) = %q", got)
	}
	if got := FormatSliderValue(26.5, 0.5); got != "26.5" {
		t.Errorf("FormatSliderValue(26.5, 0.5) = %q", got)
	}
}
