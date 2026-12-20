package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/WindowsSov8forUs/sonolus-core-go/core"
	coreserver "github.com/WindowsSov8forUs/sonolus-core-go/core/server"
	"github.com/WindowsSov8forUs/sonolus-core-go/database"
	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/bestdori"
	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/levelconv"
	sonolusserver "github.com/WindowsSov8forUs/sonolus-server-go"
)

// The /official server lists every official chart from Bestdori: one level
// per song difficulty, named {id}-{difficulty}, newest release first (the
// release date of the song's first server in jp, en, tw, cn, kr order), then
// id descending, then EASY → SPECIAL. Nothing is stored with the server: the
// resources are links to /garupa/… routes of this server, which download
// from Bestdori on first use and keep the files in a disk cache. The chart
// is the official BMS, converted BMS → Garupa JSON → level data.

// officialConverterVersion names the cached level data; bump it when the
// BMS or level data conversion changes.
const officialConverterVersion = "v2"

var officialPublisher = localized("BanG Dream! Girls Band Party!", "BanG Dream! 少女乐团派对！", "BanG Dream! 少女樂團派對！", "バンドリ！ ガールズバンドパーティ！")

var difficultyTitles = []string{"EASY", "NORMAL", "HARD", "EXPERT", "SPECIAL"}

// songCategories are Bestdori's song tags with the original's category
// wording: dialog_musicSortFilter_original / cover / tie-up of each server's
// master (en EN 9.4.0, zhs CN 10.1.3, zht TW 10.1.0, ja JP 10.2.0; the
// masters are downloaded without an account).
var songCategories = []struct {
	tag   string
	title database.LocalizationText
}{
	{"normal", localized("Original", "原创", "原創", "オリジナル")},
	{"anime", localized("Cover", "翻唱", "COVER", "カバー")},
	{"tie_up", localized("Tie-up", "EXTRA", "EXTRA", "エクストラ")},
}

type officialLevel struct {
	name    string
	id      int
	diff    int
	song    *bestdori.Song
	release int64
	item    sonolusserver.LevelItemModel // without resource hashes
}

type official struct {
	bd     *bestdori.Client
	engine string

	mu     sync.RWMutex
	cat    *bestdori.Catalog
	levels []*officialLevel
	byName map[string]*officialLevel
	minLv  int
	maxLv  int

	hashes sync.Map // cache file → sha1
}

// newOfficial loads the Bestdori catalog and keeps it and the disk cache
// fresh; install adds the levels to each Sonolus server the site builds.
func newOfficial(engine, cacheDir string, ttl time.Duration) (*official, error) {
	o := &official{bd: bestdori.NewClient(cacheDir), engine: engine}
	o.bd.Log = log.Printf
	if err := o.refresh(context.Background()); err != nil {
		return nil, err
	}
	go func() {
		for range time.Tick(time.Hour) {
			if err := o.refresh(context.Background()); err != nil {
				log.Printf("official: refresh: %v", err)
			}
			o.bd.Expire(ttl)
		}
	}()
	o.bd.Expire(ttl)
	return o, nil
}

func (o *official) routes(mux *http.ServeMux) { mux.HandleFunc("/garupa/", o.serveResource) }

// install replaces the server's levels with the Bestdori catalog.
func (o *official) install(server *sonolusserver.Sonolus) {
	server.Title = localized("BanG Dream! Girls Band Party!", "BanG Dream! 少女乐团派对！",
		"BanG Dream! 少女樂團派對！", "バンドリ！ ガールズバンドパーティ！")
	server.Description = localized("BanG Dream! Girls Band Party! official level server, based on the Ex-Garupa engine",
		"BanG Dream! 少女乐团派对！官方关卡服务器，基于 Ex-Garupa 引擎",
		"BanG Dream! 少女樂團派對！官方關卡伺服器，基於 Ex-Garupa 引擎",
		"バンドリ！ ガールズバンドパーティ！公式譜面サーバー（Ex-Garupa エンジン使用）")
	banner := server.AddBytes(officialBannerPNG, "")
	server.Banner = &banner
	o.setupHandlers(server)
}

// refresh reloads the catalog and rebuilds the level list.
func (o *official) refresh(ctx context.Context) error {
	cat, err := o.bd.FetchCatalog(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	var levels []*officialLevel
	minLv, maxLv := math.MaxInt, 0
	for key, song := range cat.Songs {
		id, err := strconv.Atoi(key)
		if err != nil || !song.Released(now) {
			continue
		}
		p := song.Primary()
		release, _ := song.PublishedAt.Time(p)
		for d := range bestdori.DifficultyNames {
			if !song.DifficultyAvailable(strconv.Itoa(d), now) {
				continue
			}
			l := &officialLevel{name: fmt.Sprintf("%d-%s", id, bestdori.DifficultyNames[d]), id: id, diff: d, song: song, release: release.UnixMilli()}
			l.item = o.levelItem(cat, l)
			levels = append(levels, l)
			lv := song.Difficulty[strconv.Itoa(d)].PlayLevel
			minLv, maxLv = min(minLv, lv), max(maxLv, lv)
		}
	}
	sort.Slice(levels, func(i, j int) bool {
		a, b := levels[i], levels[j]
		if a.release != b.release {
			return a.release > b.release
		}
		if a.id != b.id {
			return a.id > b.id
		}
		return a.diff < b.diff
	})
	byName := make(map[string]*officialLevel, len(levels))
	for _, l := range levels {
		byName[l.name] = l
	}
	o.mu.Lock()
	o.cat, o.levels, o.byName, o.minLv, o.maxLv = cat, levels, byName, minLv, maxLv
	o.mu.Unlock()
	log.Printf("official: %d level(s) from %d song(s)", len(levels), len(cat.Songs))
	return nil
}

func text4(m map[string]string) database.LocalizationText {
	out := database.LocalizationText{}
	for locale, v := range m {
		out[locale] = core.Text(v)
	}
	return out
}

func (o *official) bandName(cat *bestdori.Catalog, id int) database.LocalizationText {
	band, ok := cat.Bands[strconv.Itoa(id)]
	if !ok || band.BandName.First() == "" {
		return localized("Unknown Artist", "未知艺术家", "未知藝術家", "不明なアーティスト")
	}
	return text4(band.BandName.Localized())
}

func (o *official) levelItem(cat *bestdori.Catalog, l *officialLevel) sonolusserver.LevelItemModel {
	s := l.song
	tags := []database.DatabaseTag{{Title: localized(difficultyTitles[l.diff], difficultyTitles[l.diff], difficultyTitles[l.diff], difficultyTitles[l.diff])}}
	for _, c := range songCategories {
		if c.tag == s.Tag {
			tags = append(tags, database.DatabaseTag{Title: c.title})
		}
	}
	if s.Full() {
		tags = append(tags, database.DatabaseTag{Title: localized("FULL", "FULL", "FULL", "FULL")})
	}
	if len(s.MusicVideos) > 0 {
		tags = append(tags, database.DatabaseTag{Title: localized("MV", "MV", "MV", "MV"), Icon: core.IconPlayer})
	}
	// description: lyricist / composer / arranger per locale
	desc := database.LocalizationText{}
	labels := map[string][3]string{"en": {"Lyrics", "Composition", "Arrangement"}, "ja": {"作詞", "作曲", "編曲"},
		"zhs": {"作词", "作曲", "编曲"}, "zht": {"作詞", "作曲", "編曲"}}
	ly, co, ar := s.Lyricist.Localized(), s.Composer.Localized(), s.Arranger.Localized()
	for locale, lb := range labels {
		desc[locale] = core.Text(fmt.Sprintf("%s: %s\n%s: %s\n%s: %s", lb[0], ly[locale], lb[1], co[locale], lb[2], ar[locale]))
	}
	return sonolusserver.LevelItemModel{DatabaseLevelItem: database.DatabaseLevelItem{
		Name: l.name, Version: 1, Rating: float64(s.Difficulty[strconv.Itoa(l.diff)].PlayLevel),
		Title: text4(s.MusicTitle.Localized()), Artists: o.bandName(cat, s.BandID), Author: officialPublisher,
		Tags: tags, Description: desc, Engine: o.engine,
		UseSkin: database.DatabaseUseItem{UseDefault: true}, UseBackground: database.DatabaseUseItem{UseDefault: true},
		UseEffect: database.DatabaseUseItem{UseDefault: true}, UseParticle: database.DatabaseUseItem{UseDefault: true},
	}}
}

// resourceURL is the link of a level resource (relative to the server).
func (l *officialLevel) resourceURL(kind string) string {
	if kind == "data" {
		return fmt.Sprintf("/garupa/%s/data", l.name)
	}
	return fmt.Sprintf("/garupa/%d/%s", l.id, kind)
}

func ptr[T any](v T) *T { return &v }

// srl is a resource link; the hash is omitted until the file is cached.
func srl(url, hash string) core.Srl {
	s := core.Srl{URL: ptr(core.Value(url))}
	if hash != "" {
		s.Hash = ptr(core.Value(hash))
	}
	return s
}

// cacheFile is the cache file of a resource path ("cover", "bgm", "preview"
// of a song, "data" of a level).
func (o *official) cacheFile(l *officialLevel, kind string) string {
	switch kind {
	case "cover":
		return fmt.Sprintf("jackets/%d.png", l.id)
	case "bgm":
		return fmt.Sprintf("bgm/%d.mp3", l.id)
	case "preview":
		return fmt.Sprintf("preview/%d.mp3", l.id)
	}
	return fmt.Sprintf("levels/%s/%s.json.gz", officialConverterVersion, l.name)
}

// hashOf is the sha1 of a cached file ("" when not cached yet).
func (o *official) hashOf(rel string) string {
	if h, ok := o.hashes.Load(rel); ok {
		return h.(string)
	}
	data, err := os.ReadFile(filepath.Join(o.bd.CacheDir, filepath.FromSlash(rel)))
	if err != nil {
		return ""
	}
	sum := sha1.Sum(data)
	h := hex.EncodeToString(sum[:])
	o.hashes.Store(rel, h)
	return h
}

// withHashes is a level item for a request: the resource links with the
// hashes of the cached files, and the HABAHIRO items of a #HABAHIRO chart.
func (o *official) withHashes(ctx sonolusserver.Context, l *officialLevel) sonolusserver.LevelItemModel {
	item := l.item
	link := func(kind string) core.Srl { return srl(l.resourceURL(kind), o.hashOf(o.cacheFile(l, kind))) }
	item.Cover, item.BGM, item.Data = link("cover"), link("bgm"), link("data")
	item.Preview = ptr(link("preview"))
	return forRequest(ctx, item)
}

// resource returns a resource's bytes, downloading / converting on first use.
func (o *official) resource(ctx context.Context, l *officialLevel, kind string) ([]byte, error) {
	switch kind {
	case "cover":
		return o.bd.Jacket(ctx, l.id, l.song)
	case "bgm":
		return o.bd.BGM(ctx, l.id, l.song)
	case "preview":
		return o.bd.Preview(ctx, l.id, l.song)
	}
	return o.bd.Cached(o.cacheFile(l, "data"), func() ([]byte, error) {
		bms, err := o.bd.BMS(ctx, l.id, l.song, bestdori.DifficultyNames[l.diff])
		if err != nil {
			return nil, err
		}
		chart, warnings, err := levelconv.BMSToGarupaJSON(bms)
		if err != nil {
			return nil, fmt.Errorf("%s: BMS: %w", l.name, err)
		}
		for _, w := range warnings {
			log.Printf("official: %s: %s", l.name, w)
		}
		parsed, err := levelconv.ParseGarupaJSON(chart)
		if err != nil {
			return nil, fmt.Errorf("%s: Garupa JSON: %w", l.name, err)
		}
		data, _, err := levelconv.Convert(parsed, levelconv.Options{FullLength: l.song.Full() || levelconv.FullLengthMusic(l.id)})
		if err != nil {
			return nil, fmt.Errorf("%s: level data: %w", l.name, err)
		}
		return gzipJSON(data)
	})
}

// prepare makes a level playable: the level data (and its HABAHIRO flag) and
// the cover now, the audio in the background.
func (o *official) prepare(ctx context.Context, l *officialLevel) error {
	data, err := o.resource(ctx, l, "data")
	if err != nil {
		return err
	}
	if habahiroData(data) {
		habahiroLevels.Store(l.name, true)
	}
	if _, err := o.resource(ctx, l, "cover"); err != nil {
		log.Printf("official: %s cover: %v", l.name, err)
	}
	for _, kind := range []string{"bgm", "preview"} {
		go func() {
			if _, err := o.resource(context.Background(), l, kind); err != nil {
				log.Printf("official: %s %s: %v", l.name, kind, err)
			}
		}()
	}
	return nil
}

// habahiroData reports a #HABAHIRO chart from gzipped level data.
func habahiroData(gz []byte) bool {
	r, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return false
	}
	var level levelconv.LevelData
	if json.NewDecoder(r).Decode(&level) != nil {
		return false
	}
	for _, e := range level.Entities {
		if e.Archetype == "Initialization" {
			for _, d := range e.Data {
				if d.Name == "habahiro" && d.Value != 0 {
					return true
				}
			}
		}
	}
	return false
}

// serveResource serves /garupa/{id}/{cover|bgm|preview} and
// /garupa/{level}/data.
func (o *official) serveResource(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/garupa/"), "/")
	if len(parts) != 2 {
		http.NotFound(w, r)
		return
	}
	o.mu.RLock()
	var l *officialLevel
	if parts[1] == "data" {
		l = o.byName[parts[0]]
	} else {
		for _, d := range bestdori.DifficultyNames {
			if l = o.byName[parts[0]+"-"+d]; l != nil {
				break
			}
		}
	}
	o.mu.RUnlock()
	kind := parts[1]
	if l == nil || (kind != "cover" && kind != "bgm" && kind != "preview" && kind != "data") {
		http.NotFound(w, r)
		return
	}
	data, err := o.resource(r.Context(), l, kind)
	if err != nil {
		log.Printf("official: %s %s: %v", l.name, kind, err)
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	types := map[string]string{"cover": "image/png", "bgm": "audio/mpeg", "preview": "audio/mpeg", "data": "application/octet-stream"}
	w.Header().Set("Content-Type", types[kind])
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

// setupHandlers lists, searches and details the official levels.
func (o *official) setupHandlers(server *sonolusserver.Sonolus) {
	group := server.Level
	o.setupSearch(group)
	info := server.ServerInfoHandler
	server.ServerInfoHandler = func(ctx sonolusserver.Context) (sonolusserver.ServerInfoModel, *sonolusserver.ServerError) {
		model, err := info(ctx)
		if err != nil {
			return model, err
		}
		// the levels are not in group.Items: add the level button
		model.Buttons = append([]coreserver.ServerInfoButton{coreserver.ServerInfoItemButton{Type: core.ItemTypeLevel}}, model.Buttons...)
		return model, nil
	}
	group.InfoHandler = func(ctx sonolusserver.Context, typ string) (sonolusserver.ItemInfoModel[sonolusserver.LevelItemModel], *sonolusserver.ServerError) {
		o.mu.RLock()
		levels := o.levels[:min(len(o.levels), 10)]
		o.mu.RUnlock()
		return sonolusserver.ItemInfoModel[sonolusserver.LevelItemModel]{
			Searches: pickAll(group.Searches),
			Sections: []sonolusserver.ItemSectionModel{{
				Title: database.LocalizationText{"en": core.TextNewest}, ItemType: group.Type, Items: o.items(ctx, levels),
				Search: &sonolusserver.ItemSectionSearch{Value: sonolusserver.FormValue{Type: officialFilterForm, RawOptions: map[string]any{}}, Form: true},
			}},
			Banner: server.Banner,
		}, nil
	}
	group.ListHandler = func(ctx sonolusserver.Context, search sonolusserver.FormValue, page int, cursor string) (sonolusserver.ItemListModel[sonolusserver.LevelItemModel], *sonolusserver.ServerError) {
		levels := o.search(group, search)
		pageCount, pageLevels := sonolusserver.PaginateItems(levels, page, 20)
		return sonolusserver.ItemListModel[sonolusserver.LevelItemModel]{
			PageCount: pageCount, Items: o.items(ctx, pageLevels), Searches: pickAll(group.Searches),
		}, nil
	}
	group.DetailsHandler = func(ctx sonolusserver.Context, name string) (sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel], *sonolusserver.ServerError) {
		o.mu.RLock()
		l := o.byName[name]
		var related []*officialLevel
		for _, d := range bestdori.DifficultyNames {
			if r := o.byName[fmt.Sprintf("%d-%s", l.idOr(), d)]; r != nil && r != l {
				related = append(related, r)
			}
		}
		o.mu.RUnlock()
		if l == nil {
			return sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel]{}, sonolusserver.StatusError(404)
		}
		if err := o.prepare(context.Background(), l); err != nil {
			log.Printf("official: %s: %v", name, err)
			return sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel]{}, sonolusserver.StatusError(502)
		}
		item := o.withHashes(ctx, l)
		return sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel]{
			Item: item, Description: item.ItemDescription(), Actions: pickAll(group.Actions),
			Leaderboards: []coreserver.ServerItemLeaderboard{},
			Sections: []sonolusserver.ItemSectionModel{{
				Title: localized("Other difficulties", "其他难度", "其他難度", "ほかの難易度"), Icon: core.IconLevel, ItemType: group.Type,
				Items: o.items(ctx, related),
			}},
		}, nil
	}
}

func (l *officialLevel) idOr() int {
	if l == nil {
		return -1
	}
	return l.id
}

func (o *official) items(ctx sonolusserver.Context, levels []*officialLevel) []sonolusserver.LevelItemModel {
	out := make([]sonolusserver.LevelItemModel, len(levels))
	for i, l := range levels {
		out[i] = o.withHashes(ctx, l)
	}
	return out
}
