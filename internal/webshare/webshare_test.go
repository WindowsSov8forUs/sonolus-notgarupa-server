package webshare

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/WindowsSov8forUs/sonolus-core-go/core"
)

func TestLocaleMatching(t *testing.T) {
	cases := []struct {
		tags []string
		want string
	}{
		{nil, "en"},
		{[]string{""}, "en"},
		{[]string{"fr-FR"}, "en"},
		{[]string{"fr-FR", "ja"}, "ja"},
		{[]string{"fr-FR", "zh-CN"}, "zhs"},
		{[]string{"zh-Hant-TW", "en"}, "zht"},
		{[]string{"zh-HK"}, "zht"},
		{[]string{"zh-MO"}, "zht"},
		{[]string{"zh-Hans-SG"}, "zhs"},
		{[]string{"zh-CN;q=0.9"}, "zhs"},
		{[]string{"en-US", "ja-JP"}, "en"},
	}
	for _, tc := range cases {
		if got := MatchLocale(tc.tags...); got != tc.want {
			t.Errorf("MatchLocale(%q) = %q, want %q", tc.tags, got, tc.want)
		}
	}

	headerCases := []struct {
		header, want string
	}{
		{"", "en"},
		{"fr-FR,fr;q=0.9,ja;q=0.8", "ja"},
		{"ja;q=0,zh-CN;q=0.5", "zhs"},
		{"zh-TW;q=0.7,zh-CN;q=0.9", "zhs"},
		{"fr-FR;q=1.0,de;q=0.8", "en"},
	}
	for _, tc := range headerCases {
		if got := AcceptLanguageLocale(tc.header); got != tc.want {
			t.Errorf("AcceptLanguageLocale(%q) = %q, want %q", tc.header, got, tc.want)
		}
	}
}

func TestIsRootItemPath(t *testing.T) {
	for _, p := range []string{"/", "/levels/list", "/levels/abc", "/engines/ex-garupa", "/skins/info"} {
		if !IsRootItemPath(p) {
			t.Errorf("IsRootItemPath(%q) = false, want true", p)
		}
	}
	for _, p := range []string{"/official", "/official/levels/list", "/bestdori", "/test", "/levelsx"} {
		if IsRootItemPath(p) {
			t.Errorf("IsRootItemPath(%q) = true, want false", p)
		}
	}
}

func TestResolveResourceURL(t *testing.T) {
	cases := []struct {
		sourcePath, raw, want string
	}{
		{"", "/api/levels/abc/cover.png", "/api/levels/abc/cover.png"},
		{"", "/sonolus/repository/hash", "/sonolus/repository/hash"},
		{"", "api/levels/abc/cover.png", "/api/levels/abc/cover.png"},
		{"/official", "/garupa/835/cover", "/official/garupa/835/cover"},
		{"/official", "garupa/835/cover", "/official/garupa/835/cover"},
		{"/bestdori", "/community/123/audio", "/bestdori/community/123/audio"},
		{"/test", "/ayachan/1/cover/abc", "/test/ayachan/1/cover/abc"},
		{"/official", "/sonolus/repository/banner", "/official/sonolus/repository/banner"},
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
		host, path, rawQuery, want string
	}{
		{"", "/official/levels/835-easy", "", ""},
		{"notgarupa.sov8.cn", "/", "", "sonolus://notgarupa.sov8.cn/"},
		{"notgarupa.sov8.cn", "", "", "sonolus://notgarupa.sov8.cn/"},
		{"notgarupa.sov8.cn", "/official", "", "sonolus://notgarupa.sov8.cn/official"},
		{"notgarupa.sov8.cn", "/official/levels/835-easy", "", "sonolus://notgarupa.sov8.cn/official/levels/835-easy"},
		{"localhost:8080", "levels/abc", "", "sonolus://localhost:8080/levels/abc"},
		{"notgarupa.sov8.cn", "/official/levels/list", "type=filter&band=1", "sonolus://notgarupa.sov8.cn/official/levels/list?type=filter&band=1"},
	}
	for _, tc := range cases {
		if got := DeepLinkURL(tc.host, tc.path, tc.rawQuery); got != tc.want {
			t.Errorf("DeepLinkURL(%q, %q, %q) = %q, want %q", tc.host, tc.path, tc.rawQuery, got, tc.want)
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

	encoded0 := BuildListQuery("quick", map[string]string{"keywords": "test", "localization": "zhs"}, 0)
	if encoded0 != "keywords=test&type=quick" {
		t.Errorf("BuildListQuery page 0 = %q, want keywords=test&type=quick", encoded0)
	}

	ft, o, p := ParseListQuery("?type=search&page=-1&keywords=abc&localization=ja")
	if ft != "search" || p != 0 || !reflect.DeepEqual(o, map[string]string{"keywords": "abc"}) {
		t.Errorf("ParseListQuery negative page = (%q, %v, %d)", ft, o, p)
	}
}

func TestDecodeItemSummaryAndSrlURL(t *testing.T) {
	levelRaw := json.RawMessage(`{"name":"835-easy","version":1,"rating":7,"title":"Song","artists":"Band","author":"Official","tags":[],"engine":{"name":"e","version":13,"title":"E","subtitle":"S","author":"A","tags":[],"skin":{"name":"s","version":4,"title":"S","subtitle":"S","author":"A","tags":[],"thumbnail":{},"data":{},"texture":{}},"background":{"name":"b","version":2,"title":"B","subtitle":"S","author":"A","tags":[],"thumbnail":{},"data":{},"image":{},"configuration":{}},"effect":{"name":"ef","version":5,"title":"Ef","subtitle":"S","author":"A","tags":[],"thumbnail":{},"data":{},"audio":{}},"particle":{"name":"p","version":3,"title":"P","subtitle":"S","author":"A","tags":[],"thumbnail":{},"data":{},"texture":{}},"thumbnail":{},"playData":{},"watchData":{},"previewData":{},"tutorialData":{},"configuration":{}},"useSkin":{"useDefault":true},"useBackground":{"useDefault":true},"useEffect":{"useDefault":true},"useParticle":{"useDefault":true},"cover":{"url":"/garupa/835/cover"},"bgm":{},"data":{}}`)
	sum, err := DecodeItemSummary("levels", levelRaw)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Name != "835-easy" || sum.Title != "Song" || sum.Subtitle != "Band" || sum.Author != "Official" || SrlURL(sum.Thumbnail) != "/garupa/835/cover" {
		t.Errorf("unexpected level summary: %+v", sum)
	}
	u := core.Value("/x")
	if SrlURL(core.Srl{URL: &u}) != "/x" {
		t.Errorf("SrlURL failed")
	}
	if SrlURL(core.Srl{}) != "" {
		t.Errorf("empty SrlURL should be empty")
	}
	if _, err := DecodeItemSummary("unknown", json.RawMessage(`{}`)); err == nil {
		t.Errorf("unknown kind should error")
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
