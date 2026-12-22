package main

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/WindowsSov8forUs/sonolus-core-go/core"
	coreserver "github.com/WindowsSov8forUs/sonolus-core-go/core/server"
	"github.com/WindowsSov8forUs/sonolus-core-go/database"
	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/ayachan"
	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/bestdori"
	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/levelconv"
	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/notgarupa"
	sonolusserver "github.com/WindowsSov8forUs/sonolus-server-go"
)

// The /test server lists the uploads of the Ayachan test server. Nothing is
// stored with the server: every list page is the Ayachan list page, in its
// order (newest upload first; its notice item is left out); a level is named
// test-{upload id}. The upload's Bestdori v2 chart is converted Bestdori v2 →
// Garupa chart → level data like a /bestdori chart. Resources are links to
// /ayachan/… routes of this server, which download on first use into a disk
// cache keyed by the Ayachan file hashes (upload ids are reused after
// expiry), expired by last use. Uploads have no preview clip: the song is the
// preview, so listening to the preview caches the level's BGM.

const (
	// testConverterVersion names the cached level data; bump it when the
	// conversion changes.
	testConverterVersion = "v1"
	testForm             = "id"
	// how long a list page and an upload stay in memory before Ayachan is
	// asked again (uploads are added and expire within hours)
	testPageTTL  = time.Minute
	testLevelTTL = 2 * time.Minute
)

type testServer struct {
	ay     *ayachan.Client
	cache  *bestdori.Client // the disk cache only
	engine string

	mu     sync.Mutex
	pages  map[int]testPage
	levels map[int]testLevel

	hashes sync.Map // cache file → sha1
}

type testPage struct {
	at   time.Time
	page *ayachan.Page
}

type testLevel struct {
	at      time.Time
	details *ayachan.Details
}

// newTest keeps the memory and disk caches of the Ayachan test server's
// uploads; install makes each Sonolus server the site builds list them.
func newTest(engine, cacheDir string, ttl time.Duration) *testServer {
	t := &testServer{ay: ayachan.NewClient(), cache: bestdori.NewClient(cacheDir), engine: engine,
		pages: map[int]testPage{}, levels: map[int]testLevel{}}
	t.ay.Log = log.Printf
	go func() {
		for range time.Tick(time.Hour) {
			t.cache.Expire(ttl)
			t.forget()
		}
	}()
	return t
}

func (t *testServer) routes(mux *http.ServeMux) { mux.HandleFunc("/ayachan/", t.serveResource) }

// install makes the server list the Ayachan test server's uploads.
func (t *testServer) install(server *sonolusserver.Sonolus) {
	server.Title = localized("Ayachan Custom Chart Test", "Ayachan 自制谱测试", "Ayachan 自製譜測試", "Ayachan 自作譜面テスト")
	server.Description = localized("An Ayachan custom chart test server based on the Ex-Garupa engine",
		"基于 Ex-Garupa 引擎的 Ayachan 自制谱测试服务器",
		"基於 Ex-Garupa 引擎的 Ayachan 自製譜測試伺服器",
		"Ex-Garupa エンジンによる Ayachan 自作譜面テストサーバー")
	server.Banner = nil
	t.setupHandlers(server)
}

// forget drops the expired memory caches.
func (t *testServer) forget() {
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, p := range t.pages {
		if now.Sub(p.at) > testPageTTL {
			delete(t.pages, k)
		}
	}
	for k, l := range t.levels {
		if now.Sub(l.at) > testLevelTTL {
			delete(t.levels, k)
		}
	}
}

// page returns a list page (memory-cached for testPageTTL).
func (t *testServer) page(ctx context.Context, n int) (*ayachan.Page, error) {
	t.mu.Lock()
	if p, ok := t.pages[n]; ok && time.Since(p.at) < testPageTTL {
		t.mu.Unlock()
		return p.page, nil
	}
	t.mu.Unlock()
	page, err := t.ay.List(ctx, n)
	if err != nil {
		return nil, err
	}
	t.mu.Lock()
	t.pages[n] = testPage{at: time.Now(), page: page}
	t.mu.Unlock()
	return page, nil
}

// level returns an upload's details (memory-cached for testLevelTTL).
func (t *testServer) level(ctx context.Context, id int) (*ayachan.Details, error) {
	t.mu.Lock()
	if l, ok := t.levels[id]; ok && time.Since(l.at) < testLevelTTL {
		t.mu.Unlock()
		return l.details, nil
	}
	t.mu.Unlock()
	d, err := t.ay.Level(ctx, id)
	if err != nil {
		return nil, err
	}
	t.mu.Lock()
	t.levels[id] = testLevel{at: time.Now(), details: d}
	t.mu.Unlock()
	return d, nil
}

func testName(id int) string { return fmt.Sprintf("test-%d", id) }

func testID(name string) (int, bool) {
	id, err := strconv.Atoi(strings.TrimPrefix(name, "test-"))
	return id, err == nil && id > 0 && name == testName(id)
}

// sourceHash is the Ayachan hash of an upload's resource: it keys the cache.
func sourceHash(l *ayachan.Level, kind string) string {
	switch kind {
	case "cover":
		return l.Cover.Hash
	case "audio":
		return l.BGM.Hash
	}
	return l.Data.Hash
}

var sha1Hex = regexp.MustCompile(`^[0-9a-f]{40}$`)

// cacheFile is the cache file of a resource by its Ayachan hash ("" when
// the hash is unusable).
func testCacheFile(kind, key string) string {
	if !sha1Hex.MatchString(key) {
		return ""
	}
	switch kind {
	case "cover":
		return "covers/" + key
	case "audio":
		return "bgm/" + key + ".mp3"
	case "data":
		return fmt.Sprintf("levels/%s/%s.json.gz", testConverterVersion, key)
	}
	return ""
}

func (t *testServer) hashOf(rel string) string {
	if rel == "" {
		return ""
	}
	if h, ok := t.hashes.Load(rel); ok {
		return h.(string)
	}
	data, err := t.cached(rel)
	if err != nil {
		return ""
	}
	sum := sha1.Sum(data)
	h := hex.EncodeToString(sum[:])
	t.hashes.Store(rel, h)
	return h
}

// cached reads a cache file without downloading.
func (t *testServer) cached(rel string) ([]byte, error) {
	if rel == "" || !t.cache.IsCached(rel) {
		return nil, ayachan.ErrNotFound
	}
	return t.cache.Cached(rel, func() ([]byte, error) { return nil, ayachan.ErrNotFound })
}

// levelItem is an upload's level item with resource links: name test-{id},
// and title, rating, artists (the expiry time) and author (public / hidden)
// as the Ayachan server shows them.
func (t *testServer) levelItem(ctx sonolusserver.Context, l *ayachan.Level, description string) sonolusserver.LevelItemModel {
	same := func(s string) database.LocalizationText { return localized(s, s, s, s) }
	id := l.ID()
	link := func(kind string) core.Srl {
		key := sourceHash(l, kind)
		hash := t.hashOf(testCacheFile(kind, key))
		if hash == "" && kind != "data" {
			hash = key // the SHA-1 of the uploaded song / stock cover
		}
		return srl(fmt.Sprintf("/ayachan/%d/%s/%s", id, kind, key), hash)
	}
	cover := link("cover")
	if _, missing := missingCovers.Load(testCacheFile("cover", l.Cover.Hash)); missing || l.Cover.URL == "" {
		cover = srl(fmt.Sprintf("/ayachan/%d/cover/%s", id, l.Cover.Hash), defaultJacketHash)
	}
	audio := link("audio")
	item := database.DatabaseLevelItem{
		Name: testName(id), Version: 1, Rating: float64(l.Rating),
		Title: same(l.Title), Artists: same(l.Artists), Author: same(l.Author),
		Tags: []database.DatabaseTag{}, Engine: t.engine,
		UseSkin: database.DatabaseUseItem{UseDefault: true}, UseBackground: database.DatabaseUseItem{UseDefault: true},
		UseEffect: database.DatabaseUseItem{UseDefault: true}, UseParticle: database.DatabaseUseItem{UseDefault: true},
		Cover: cover, BGM: audio, Data: link("data"),
		Preview: ptr(audio), // the song itself: no preview clip exists
	}
	if description != "" {
		item.Description = same(description)
	}
	return forRequest(ctx, sonolusserver.LevelItemModel{DatabaseLevelItem: item})
}

// resource returns an upload's cover, audio or level data, downloading /
// converting on first use.
func (t *testServer) resource(ctx context.Context, l *ayachan.Level, kind string) ([]byte, error) {
	rel := testCacheFile(kind, sourceHash(l, kind))
	if rel == "" {
		return nil, fmt.Errorf("level %s %s: no hash: %w", l.Name, kind, ayachan.ErrNotFound)
	}
	data, err := t.cache.Cached(rel, func() ([]byte, error) {
		switch kind {
		case "cover":
			return t.ay.Fetch(ctx, l.Cover.URL)
		case "audio":
			return t.ay.Fetch(ctx, l.BGM.URL)
		}
		chart, err := t.ay.Chart(ctx, l.ID())
		if err != nil {
			return nil, err
		}
		data, err := convertBestdoriV2(chart, levelconv.Options{})
		if err != nil {
			return nil, fmt.Errorf("level %s: %w", l.Name, err)
		}
		return data, nil
	})
	if err != nil {
		return nil, err
	}
	if kind == "data" && levelconv.HabahiroData(data) {
		habahiroLevels.Store(testName(l.ID()), true)
	}
	return data, nil
}

// prepare makes an upload playable: level data and cover now, the audio in
// the background.
func (t *testServer) prepare(ctx context.Context, l *ayachan.Level) error {
	if _, err := t.resource(ctx, l, "data"); err != nil {
		return err
	}
	if _, err := t.resource(ctx, l, "cover"); err != nil {
		missingCovers.Store(testCacheFile("cover", l.Cover.Hash), true)
		log.Printf("test: %s cover: %v (default jacket)", testName(l.ID()), err)
	}
	go func() {
		if _, err := t.resource(context.Background(), l, "audio"); err != nil {
			log.Printf("test: %s audio: %v", testName(l.ID()), err)
		}
	}()
	return nil
}

// serveResource serves /ayachan/{id}/{cover|audio|data}/{Ayachan hash}: from
// the cache when present, otherwise from the upload when it still has that
// hash.
func (t *testServer) serveResource(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/ayachan/"), "/")
	if len(parts) != 3 {
		http.NotFound(w, r)
		return
	}
	id, err := strconv.Atoi(parts[0])
	kind, key := parts[1], parts[2]
	rel := testCacheFile(kind, key)
	if err != nil || id <= 0 || (rel == "" && kind != "cover") {
		http.NotFound(w, r)
		return
	}
	var data []byte
	if data, err = t.cached(rel); err != nil {
		var d *ayachan.Details
		if d, err = t.level(r.Context(), id); err == nil && sourceHash(&d.Item, kind) != key {
			err = fmt.Errorf("level %d %s %s: changed or expired: %w", id, kind, key, ayachan.ErrNotFound)
		}
		if err == nil {
			// detached: a preview the player leaves still fills the cache
			data, err = t.resource(context.WithoutCancel(r.Context()), &d.Item, kind)
		}
	}
	if err != nil && kind == "cover" {
		missingCovers.Store(rel, true)
		data, err = defaultJacketPNG, nil
	}
	if err != nil {
		log.Printf("test: level %d %s: %v", id, kind, err)
		status := http.StatusBadGateway
		if errors.Is(err, ayachan.ErrNotFound) {
			status = http.StatusNotFound
		}
		http.Error(w, err.Error(), status)
		return
	}
	typ := "application/octet-stream"
	if kind != "data" {
		typ = notgarupa.MediaContentType(data)
	}
	w.Header().Set("Content-Type", typ)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

// testSearchID is the upload id of an ID search (0: none; -1: invalid).
func testSearchID(search sonolusserver.FormValue) int {
	v, _ := search.Options["id"].(string)
	v = strings.TrimPrefix(strings.TrimSpace(v), "test-")
	if v == "" {
		return 0
	}
	id, err := strconv.Atoi(v)
	if err != nil || id <= 0 {
		return -1
	}
	return id
}

func (t *testServer) setupHandlers(server *sonolusserver.Sonolus) {
	group := server.Level
	group.Searches[testForm] = sonolusserver.FormModel{
		Title: localized("Search by ID", "ID 搜索", "ID 搜尋", "ID 検索"),
		Icon:  core.IconSearch,
		Options: sonolusserver.OptionsModel{
			"id": sonolusserver.TextOption{OptionBase: sonolusserver.OptionBase{Name: localized("Chart ID", "谱面 ID", "譜面 ID", "譜面 ID"),
				Description: localized("Finds exactly this upload, hidden uploads included.", "精准查找该谱面，隐藏谱面也可找到。", "精準查找該譜面，隱藏譜面也可找到。", "この譜面だけを探します。非公開の譜面も見つかります。")},
				Placeholder: localized("e.g. 123", "例如 123", "例如 123", "例：123")},
		},
		Order: []string{"id"},
	}
	info := server.ServerInfoHandler
	server.ServerInfoHandler = func(ctx sonolusserver.Context) (sonolusserver.ServerInfoModel, *sonolusserver.ServerError) {
		model, err := info(ctx)
		if err != nil {
			return model, err
		}
		model.Buttons = append([]coreserver.ServerInfoButton{coreserver.ServerInfoItemButton{Type: core.ItemTypeLevel}}, model.Buttons...)
		return model, nil
	}
	group.InfoHandler = func(ctx sonolusserver.Context, typ string) (sonolusserver.ItemInfoModel[sonolusserver.LevelItemModel], *sonolusserver.ServerError) {
		var items []sonolusserver.LevelItemModel
		if page, err := t.page(context.Background(), 0); err != nil {
			log.Printf("test: newest: %v", err)
		} else {
			items = t.items(ctx, page.Items)
			items = items[:min(len(items), 10)]
		}
		return sonolusserver.ItemInfoModel[sonolusserver.LevelItemModel]{
			Searches: pickAll(group.Searches),
			Sections: []sonolusserver.ItemSectionModel{{
				Title: database.LocalizationText{"en": core.TextNewest}, ItemType: group.Type, Items: items,
				Search: &sonolusserver.ItemSectionSearch{Value: sonolusserver.FormValue{Type: testForm, RawOptions: map[string]any{}}, Form: true},
			}},
		}, nil
	}
	group.ListHandler = func(ctx sonolusserver.Context, search sonolusserver.FormValue, page int, cursor string) (sonolusserver.ItemListModel[sonolusserver.LevelItemModel], *sonolusserver.ServerError) {
		out := sonolusserver.ItemListModel[sonolusserver.LevelItemModel]{Searches: pickAll(group.Searches), Items: []sonolusserver.LevelItemModel{}}
		switch id := testSearchID(search); {
		case id < 0:
			return out, nil
		case id > 0:
			if page > 0 {
				return out, nil
			}
			d, err := t.level(context.Background(), id)
			if err != nil {
				if !errors.Is(err, ayachan.ErrNotFound) {
					log.Printf("test: level %d: %v", id, err)
					return out, sonolusserver.StatusError(502)
				}
				return out, nil
			}
			if d.Item.IsUpload() {
				out.PageCount, out.Items = 1, t.items(ctx, []ayachan.Level{d.Item})
			}
			return out, nil
		}
		result, err := t.page(context.Background(), page)
		if err != nil {
			log.Printf("test: list: %v", err)
			return out, sonolusserver.StatusError(502)
		}
		out.PageCount = result.PageCount
		out.Items = t.items(ctx, result.Items)
		return out, nil
	}
	group.DetailsHandler = func(ctx sonolusserver.Context, name string) (sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel], *sonolusserver.ServerError) {
		id, ok := testID(name)
		if !ok {
			return sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel]{}, sonolusserver.StatusError(404)
		}
		d, err := t.level(context.Background(), id)
		if err == nil && !d.Item.IsUpload() {
			err = ayachan.ErrNotFound
		}
		if err == nil {
			err = t.prepare(context.Background(), &d.Item)
		}
		if err != nil {
			log.Printf("test: %s: %v", name, err)
			status := 502
			if errors.Is(err, ayachan.ErrNotFound) {
				status = 404
			}
			return sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel]{}, sonolusserver.StatusError(status)
		}
		item := t.levelItem(ctx, &d.Item, d.Description)
		return sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel]{
			Item: item, Description: item.ItemDescription(), Actions: pickAll(group.Actions),
			Leaderboards: []coreserver.ServerItemLeaderboard{}, Sections: []sonolusserver.ItemSectionModel{},
		}, nil
	}
}

// items are the level items of the uploads among a page's items, in order.
func (t *testServer) items(ctx sonolusserver.Context, levels []ayachan.Level) []sonolusserver.LevelItemModel {
	out := make([]sonolusserver.LevelItemModel, 0, len(levels))
	for i := range levels {
		if levels[i].IsUpload() {
			out = append(out, t.levelItem(ctx, &levels[i], ""))
		}
	}
	return out
}

// testCacheDir is the /test cache under the shared cache directory (its own
// directory: the /test expiry must not touch the other servers' files).
func testCacheDir(shared string) string { return filepath.Join(shared, "test") }
