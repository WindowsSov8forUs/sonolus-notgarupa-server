package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/notgarupa"
	sonolusserver "github.com/WindowsSov8forUs/sonolus-server-go"
)

const (
	testIllustBackgroundDataFile          = "illust-background-data.json.gz"
	testIllustBackgroundConfigurationFile = "illust-background-configuration.json.gz"
)

func loadTestSiteWithNotGarupa(t *testing.T, u levels) *site {
	t.Helper()
	dir := t.TempDir()
	pack := filepath.Join(dir, "pack")
	writePack(t, pack, "A")
	dist := filepath.Join(dir, "engine")
	writeEngine(t, dist, "cfg", "A")
	s := testSite()
	s.sources["notgarupa"] = u
	if err := s.load(contentConfig{
		Dist:          dist,
		Resources:     filepath.Join(dist, "resources.json"),
		Packs:         []string{pack},
		EngineVersion: "local",
		PackVersions:  map[string]string{},
	}); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestExistingRoutesUnchanged(t *testing.T) {
	s := loadTestSiteWithNotGarupa(t, newCenterLevels(testNames.Name, ""))
	handler := withSonolusVersion(newMux(s, "1.1.4"), "1.1.4")

	cases := []struct {
		method         string
		path           string
		wantCode       int
		wantTypePrefix string
		wantVersion    string
	}{
		{http.MethodGet, "/healthz", http.StatusOK, "text/plain", ""},
		{http.MethodGet, "/internal/status", http.StatusOK, "application/json", ""},
		{http.MethodGet, "/sonolus/info", http.StatusOK, "application/json", "1.1.4"},
		{http.MethodGet, "/official/sonolus/levels/list", http.StatusOK, "application/json", "1.1.4"},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(tc.method, "http://example.com"+tc.path, nil))
		if w.Code != tc.wantCode {
			t.Errorf("%s %s: code %d, want %d (body: %s)", tc.method, tc.path, w.Code, tc.wantCode, w.Body.String())
		}
		if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, tc.wantTypePrefix) {
			t.Errorf("%s %s: Content-Type=%q, want prefix %q", tc.method, tc.path, ct, tc.wantTypePrefix)
		}
		if got := w.Header().Get("Sonolus-Version"); got != tc.wantVersion {
			t.Errorf("%s %s: Sonolus-Version=%q, want %q", tc.method, tc.path, got, tc.wantVersion)
		}
	}
}

// TestIllustBackgroundItem renders an uploaded level with a custom background
// through a Sonolus server: the level carries its own background item, which
// a #HABAHIRO chart keeps.
func TestIllustBackgroundItem(t *testing.T) {
	dir := t.TempDir()
	server := sonolusserver.New(sonolusserver.Options{})
	writePack(t, filepath.Join(dir, "pack"), "A")
	if err := server.Load(filepath.Join(dir, "pack")); err != nil {
		t.Fatal(err)
	}
	writeEngine(t, filepath.Join(dir, "engine"), "one", "A")
	if _, _, err := addEngine(server, filepath.Join(dir, "engine"), testNames); err != nil {
		t.Fatal(err)
	}
	u := newCenterLevels(testNames.Name, "")
	level := notgarupa.UploadedLevel{
		ID: "illustbg1", Title: "T", Author: "A", Rating: 1,
		Tags: []string{},
		Files: map[string]notgarupa.UploadedFile{
			"cover":                         {File: "cover.png", Hash: "v"},
			"bgm":                           {File: "bgm.mp3", Hash: "b"},
			"data":                          {File: "level.json.gz", Hash: "d"},
			"illustBackground":              {File: "illust-background.png", Hash: "i"},
			"illustBackgroundData":          {File: testIllustBackgroundDataFile, Hash: "id"},
			"illustBackgroundConfiguration": {File: testIllustBackgroundConfigurationFile, Hash: "ic"},
		},
	}
	server.Level.Items = append(server.Level.Items, u.levelItem(sonolusserver.Context{}, level))
	w := httptest.NewRecorder()
	server.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/sonolus/levels/list", nil))
	var list struct {
		Items []struct {
			UseBackground struct {
				UseDefault bool
				Item       struct {
					Name                       string
					Image, Data, Configuration struct{ Hash, URL string }
				}
			}
		}
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list.Items) != 1 {
		t.Fatalf("list: %d %.300s", w.Code, w.Body)
	}
	bg := list.Items[0].UseBackground
	if bg.UseDefault || bg.Item.Name != "illustbg1-illust-background" ||
		bg.Item.Image.URL != "/api/levels/illustbg1/illust-background.png" || bg.Item.Image.Hash != "i" ||
		bg.Item.Data.URL != "/api/levels/illustbg1/"+testIllustBackgroundDataFile || bg.Item.Configuration.Hash != "ic" {
		t.Errorf("background %+v", bg)
	}

	// #HABAHIRO: the HABAHIRO skin and particle, the level's own background
	level.ID, level.Habahiro = "illustbg2", true
	item := u.levelItem(sonolusserver.Context{Options: map[string]any{optHabahiroDirectional: "skin01"}}, level)
	if item.UseSkin.Item != habahiroPrefix+"skin01" || item.UseBackground.Item != "illustbg2-illust-background" || item.UseBackgroundItem == nil {
		t.Errorf("#HABAHIRO level: skin %q, background %q", item.UseSkin.Item, item.UseBackground.Item)
	}
}

func TestCenterLevelsUnconfigured(t *testing.T) {
	s := loadTestSiteWithNotGarupa(t, newCenterLevels(testNames.Name, ""))
	wInfo := get(s, "/sonolus/levels/info")
	if wInfo.Code != http.StatusOK || !strings.Contains(wInfo.Body.String(), `"items":[]`) {
		t.Errorf("unconfigured info: %d %.300s", wInfo.Code, wInfo.Body)
	}
	wList := get(s, "/sonolus/levels/list")
	if wList.Code != http.StatusOK || !strings.Contains(wList.Body.String(), `"items":[]`) {
		t.Errorf("unconfigured list: %d %.300s", wList.Code, wList.Body)
	}
	wDet := get(s, "/sonolus/levels/missing1")
	if wDet.Code != http.StatusNotFound {
		t.Errorf("unconfigured details: %d, want 404", wDet.Code)
	}
}

func TestCenterLevelsHTTPAndErrors(t *testing.T) {
	makeLevel := func(id, title, diff string, full bool, tags []string) notgarupa.UploadedLevel {
		return notgarupa.UploadedLevel{
			ID: id, Title: title, Artists: "Art", Author: "Auth",
			Tags: tags, Rating: 26, Difficulty: diff, FullLength: full,
			Files: map[string]notgarupa.UploadedFile{
				"cover": {File: "cover.png", Hash: "c"},
				"bgm":   {File: "bgm.mp3", Hash: "b"},
				"data":  {File: "level.json.gz", Hash: "d"},
			},
		}
	}

	var mode string
	var gotQuery string
	center := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "503":
			http.Error(w, "db connecting", http.StatusServiceUnavailable)
			return
		}
		if r.URL.Path == "/api/levels" {
			gotQuery = r.URL.RawQuery
			switch r.URL.Query().Get("page") {
			case "0", "":
				var lvls []notgarupa.UploadedLevel
				for i := range 12 {
					lvls = append(lvls, makeLevel(fmt.Sprintf("lvl%05d", i), "Song", "expert", true, []string{"test"}))
				}
				json.NewEncoder(w).Encode(notgarupa.UploadedLevelList{Total: 25, Levels: lvls})
			case "1":
				json.NewEncoder(w).Encode(notgarupa.UploadedLevelList{
					Total:  25,
					Levels: []notgarupa.UploadedLevel{makeLevel("page2one", "Page2", "hard", false, []string{})},
				})
			default:
				json.NewEncoder(w).Encode(notgarupa.UploadedLevelList{Total: 25, Levels: []notgarupa.UploadedLevel{}})
			}
			return
		}
		if r.URL.Path == "/api/levels/hidden01" {
			l := makeLevel("hidden01", "Hidden", "special", false, []string{"secret"})
			l.Files["preview"] = notgarupa.UploadedFile{File: "preview.ogg", Hash: "p"}
			json.NewEncoder(w).Encode(l)
			return
		}
		http.NotFound(w, r)
	}))
	defer center.Close()

	s := loadTestSiteWithNotGarupa(t, newCenterLevels(testNames.Name, center.URL))

	// Info caps newest section at 10 items.
	wInfo := get(s, "/sonolus/levels/info")
	var info struct {
		Sections []struct {
			Items []struct{ Name string }
		}
	}
	if wInfo.Code != http.StatusOK || json.Unmarshal(wInfo.Body.Bytes(), &info) != nil || len(info.Sections) != 1 || len(info.Sections[0].Items) != 10 {
		t.Fatalf("info: %d %.400s", wInfo.Code, wInfo.Body)
	}

	// List computes PageCount from total / 20 and forwards keywords + 0-based page, preserving tag order.
	wList := get(s, "/sonolus/levels/list?type="+uploadForm+"&keywords=again&page=1")
	var list struct {
		PageCount int
		Items     []struct {
			Name string
			Tags []struct{ Title string }
		}
	}
	if wList.Code != http.StatusOK || json.Unmarshal(wList.Body.Bytes(), &list) != nil {
		t.Fatalf("list: %d %.300s", wList.Code, wList.Body)
	}
	if list.PageCount != 2 || len(list.Items) != 1 || list.Items[0].Name != "page2one" {
		t.Errorf("list = %+v, want pageCount=2 item=page2one", list)
	}
	if !strings.Contains(gotQuery, "keywords=again") || !strings.Contains(gotQuery, "page=1") {
		t.Errorf("center query = %q", gotQuery)
	}

	// Tag ordering: difficulty, FULL, then custom tags.
	wP0 := get(s, "/sonolus/levels/list")
	if wP0.Code != http.StatusOK || json.Unmarshal(wP0.Body.Bytes(), &list) != nil || len(list.Items) == 0 {
		t.Fatalf("list p0: %d %.300s", wP0.Code, wP0.Body)
	}
	if tags := list.Items[0].Tags; len(tags) != 3 || tags[0].Title != "EXPERT" || tags[1].Title != "FULL" || tags[2].Title != "test" {
		t.Errorf("tag order = %+v", tags)
	}

	// Hidden level ID search (case-insensitive) at page 0; empty at page > 0.
	wID := get(s, "/sonolus/levels/list?type="+uploadForm+"&id=HIDDEN01")
	if wID.Code != http.StatusOK || json.Unmarshal(wID.Body.Bytes(), &list) != nil || list.PageCount != 1 || len(list.Items) != 1 || list.Items[0].Name != "hidden01" {
		t.Errorf("hidden by id: %d %+v", wID.Code, list)
	}
	wIDP1 := get(s, "/sonolus/levels/list?type="+uploadForm+"&id=HIDDEN01&page=1")
	if wIDP1.Code != http.StatusOK || json.Unmarshal(wIDP1.Body.Bytes(), &list) != nil || len(list.Items) != 0 {
		t.Errorf("hidden by id page 1: %d %+v", wIDP1.Code, list)
	}
	wMiss := get(s, "/sonolus/levels/list?type="+uploadForm+"&id=nope0000")
	if wMiss.Code != http.StatusOK || json.Unmarshal(wMiss.Body.Bytes(), &list) != nil || len(list.Items) != 0 {
		t.Errorf("missing by id: %d %+v", wMiss.Code, list)
	}

	// Details: 200 (with preview override) and 404.
	wDet := get(s, "/sonolus/levels/hidden01")
	if wDet.Code != http.StatusOK || !strings.Contains(wDet.Body.String(), "/api/levels/hidden01/preview.ogg") {
		t.Errorf("details hidden01: %d %.300s", wDet.Code, wDet.Body)
	}
	if wDet404 := get(s, "/sonolus/levels/missing0"); wDet404.Code != http.StatusNotFound {
		t.Errorf("details missing0: %d, want 404", wDet404.Code)
	}

	// Upstream 503 propagates as 502 on list/id/details; info degrades to empty 200.
	mode = "503"
	if w := get(s, "/sonolus/levels/list"); w.Code != http.StatusBadGateway {
		t.Errorf("list on center 503: %d, want 502", w.Code)
	}
	if w := get(s, "/sonolus/levels/list?type="+uploadForm+"&id=hidden01"); w.Code != http.StatusBadGateway {
		t.Errorf("id search on center 503: %d, want 502", w.Code)
	}
	if w := get(s, "/sonolus/levels/hidden01"); w.Code != http.StatusBadGateway {
		t.Errorf("details on center 503: %d, want 502", w.Code)
	}
	if w := get(s, "/sonolus/levels/info"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Errorf("info on center 503: %d %.300s", w.Code, w.Body)
	}
}
