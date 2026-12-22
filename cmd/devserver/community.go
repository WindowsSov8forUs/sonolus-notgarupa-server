package main

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/WindowsSov8forUs/sonolus-core-go/core"
	coreserver "github.com/WindowsSov8forUs/sonolus-core-go/core/server"
	"github.com/WindowsSov8forUs/sonolus-core-go/database"
	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/bestdori"
	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/levelconv"
	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/notgarupa"
	sonolusserver "github.com/WindowsSov8forUs/sonolus-server-go"
)

// The /bestdori server lists Bestdori's community charts. Nothing is stored
// with the server: every list page is Bestdori's post/list page of the same
// search, in Bestdori's order; a level is named bestdori-{post id}. The chart
// (Bestdori v2) is converted Bestdori v2 → Garupa chart → level data, as the
// GarupaEditor importer does. Resources are links to /community/… routes of
// this server, which download on first use into the disk cache shared with
// /official (expired by last use). The song audio is also the preview, so
// listening to the preview caches the level's BGM.

const (
	// communityConverterVersion names the cached level data; bump it when
	// the conversion changes.
	communityConverterVersion = "v1"
	communityPageSize         = 20
	communityForm             = "filter"
	// how long a list page and a post stay in memory before Bestdori is
	// asked again
	communityPageTTL = 2 * time.Minute
	communityPostTTL = 10 * time.Minute
)

type community struct {
	bd     *bestdori.Client
	engine string

	mu    sync.Mutex
	pages map[string]communityPage
	posts map[int]communityPost
	data  map[int]string // post id → cache file of its converted chart
	cat   *bestdori.Catalog
	catAt time.Time

	hashes sync.Map // cache file → sha1
}

type communityPage struct {
	at   time.Time
	page *bestdori.PostPage
}

type communityPost struct {
	at   time.Time
	post *bestdori.Post // with the chart when details is set
	full bool
}

// newCommunity keeps the memory and disk caches of Bestdori's community
// charts; install makes each Sonolus server the site builds list them.
func newCommunity(engine, cacheDir string, ttl time.Duration) *community {
	c := &community{bd: bestdori.NewClient(cacheDir), engine: engine,
		pages: map[string]communityPage{}, posts: map[int]communityPost{}, data: map[int]string{}}
	c.bd.Log = log.Printf
	go func() {
		for range time.Tick(time.Hour) {
			c.bd.Expire(ttl)
			c.forget()
		}
	}()
	return c
}

func (c *community) routes(mux *http.ServeMux) { mux.HandleFunc("/community/", c.serveResource) }

// install makes the server list Bestdori's community charts.
func (c *community) install(server *sonolusserver.Sonolus) {
	server.Title = localized("Bestdori! Community Charts", "Bestdori! 社区自制谱", "Bestdori! 社群自製譜", "Bestdori! コミュニティ譜面")
	server.Description = localized("A server for playing Bestdori! community charts, based on the Ex-Garupa engine",
		"基于 Ex-Garupa 引擎的 Bestdori! 社区自制谱游玩服务器",
		"基於 Ex-Garupa 引擎的 Bestdori! 社群自製譜遊玩伺服器",
		"Ex-Garupa エンジンで Bestdori! のコミュニティ譜面を遊べるサーバー")
	banner := server.AddBytes(bestdoriBannerPNG, "")
	server.Banner = &banner
	c.setupHandlers(server)
}

// forget drops the expired memory caches.
func (c *community) forget() {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, p := range c.pages {
		if now.Sub(p.at) > communityPageTTL {
			delete(c.pages, k)
		}
	}
	for k, p := range c.posts {
		if now.Sub(p.at) > communityPostTTL {
			delete(c.posts, k)
		}
	}
}

// page returns a post/list page (memory-cached for communityPageTTL).
func (c *community) page(ctx context.Context, q bestdori.PostQuery) (*bestdori.PostPage, error) {
	keyBytes, _ := json.Marshal(q)
	key := string(keyBytes)
	c.mu.Lock()
	if p, ok := c.pages[key]; ok && time.Since(p.at) < communityPageTTL {
		c.mu.Unlock()
		return p.page, nil
	}
	c.mu.Unlock()
	page, err := c.bd.Posts(ctx, q)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	c.mu.Lock()
	c.pages[key] = communityPage{at: now, page: page}
	for _, p := range page.Posts {
		// list entries have no chart: keep a fuller cached post
		if old, ok := c.posts[p.ID]; !ok || !old.full || now.Sub(old.at) >= communityPostTTL {
			c.posts[p.ID] = communityPost{at: now, post: p}
		}
	}
	c.mu.Unlock()
	return page, nil
}

// post returns a post with its chart (memory-cached for communityPostTTL).
func (c *community) post(ctx context.Context, id int) (*bestdori.Post, error) {
	c.mu.Lock()
	if p, ok := c.posts[id]; ok && p.full && time.Since(p.at) < communityPostTTL {
		c.mu.Unlock()
		return p.post, nil
	}
	c.mu.Unlock()
	p, err := c.bd.PostDetails(ctx, id)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.posts[id] = communityPost{at: time.Now(), post: p, full: true}
	c.mu.Unlock()
	return p, nil
}

// catalog is the official song list for posts that use an official song
// (refreshed hourly).
func (c *community) catalog(ctx context.Context) (*bestdori.Catalog, error) {
	c.mu.Lock()
	cat, at := c.cat, c.catAt
	c.mu.Unlock()
	if cat != nil && time.Since(at) < time.Hour {
		return cat, nil
	}
	cat, err := c.bd.FetchCatalog(ctx)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.cat, c.catAt = cat, time.Now()
	c.mu.Unlock()
	return cat, nil
}

func communityName(id int) string { return fmt.Sprintf("bestdori-%d", id) }

func communityID(name string) (int, bool) {
	id, err := strconv.Atoi(strings.TrimPrefix(name, "bestdori-"))
	return id, err == nil && id > 0 && name == communityName(id)
}

// levelItem is a post's level item (without resource links).
func (c *community) levelItem(p *bestdori.Post) sonolusserver.LevelItemModel {
	same := func(s string) database.LocalizationText { return localized(s, s, s, s) }
	tags := []database.DatabaseTag{{Title: same(fmt.Sprintf("♥%d", p.Likes))}}
	if p.Diff >= 0 && p.Diff < len(difficultyTitles) {
		tags = append(tags, database.DatabaseTag{Title: same(difficultyTitles[p.Diff])})
	}
	for _, t := range p.Tags {
		if t.Type == "text" && strings.TrimSpace(t.Data) != "" {
			tags = append(tags, database.DatabaseTag{Title: same(t.Data)})
		}
	}
	author := p.Author.Nickname
	if author == "" {
		author = p.Author.Username
	}
	item := database.DatabaseLevelItem{
		Name: communityName(p.ID), Version: 1, Rating: float64(p.Level),
		Title: same(p.Title), Artists: same(p.Artists), Author: same(fmt.Sprintf("%s (@%s)", author, p.Author.Username)),
		Tags: tags, Engine: c.engine,
		UseSkin: database.DatabaseUseItem{UseDefault: true}, UseBackground: database.DatabaseUseItem{UseDefault: true},
		UseEffect: database.DatabaseUseItem{UseDefault: true}, UseParticle: database.DatabaseUseItem{UseDefault: true},
	}
	if text := p.Text(); text != "" {
		item.Description = same(text)
	}
	return sonolusserver.LevelItemModel{DatabaseLevelItem: item}
}

// songKey identifies a post's song for the cache: the official song id, or a
// hash of the uploaded / LLSIF song.
func songKey(s *bestdori.PostSong) string {
	if s == nil {
		return ""
	}
	switch s.Type {
	case "bandori":
		return fmt.Sprintf("bandori-%d", s.ID)
	case "llsif":
		return fmt.Sprintf("llsif-%d", s.ID)
	case "custom":
		sum := sha1.Sum([]byte(s.Audio + "\x00" + s.Cover))
		return "custom-" + hex.EncodeToString(sum[:8])
	}
	return ""
}

// cacheFile is the cache file of a post's resource ("" when unknown).
func (c *community) cacheFile(p *bestdori.Post, kind string) string {
	switch kind {
	case "cover", "audio":
		s := p.Song
		if s == nil {
			return ""
		}
		if s.Type == "bandori" {
			if kind == "cover" {
				return fmt.Sprintf("jackets/%d.png", s.ID)
			}
			return fmt.Sprintf("bgm/%d.mp3", s.ID)
		}
		if key := songKey(s); key != "" {
			return fmt.Sprintf("community/%s/%s", kind, key)
		}
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.data[p.ID]
}

func (c *community) hashOf(rel string) string {
	if rel == "" {
		return ""
	}
	if h, ok := c.hashes.Load(rel); ok {
		return h.(string)
	}
	data, err := os.ReadFile(filepath.Join(c.bd.CacheDir, filepath.FromSlash(rel)))
	if err != nil {
		return ""
	}
	sum := sha1.Sum(data)
	h := hex.EncodeToString(sum[:])
	c.hashes.Store(rel, h)
	return h
}

// withLinks is a post's level item for a request: resource links (with the
// hashes of cached files) and the HABAHIRO items of a #HABAHIRO chart.
func (c *community) withLinks(ctx sonolusserver.Context, p *bestdori.Post) sonolusserver.LevelItemModel {
	item := c.levelItem(p)
	link := func(kind string) core.Srl {
		return srl(fmt.Sprintf("/community/%d/%s", p.ID, kind), c.hashOf(c.cacheFile(p, kind)))
	}
	cover := link("cover")
	if c.coverMissing(p) {
		cover = srl(fmt.Sprintf("/community/%d/cover", p.ID), defaultJacketHash)
	}
	audio := link("audio")
	item.Cover, item.BGM, item.Data = cover, audio, link("data")
	item.Preview = ptr(audio) // the song itself: no preview clip exists
	return forRequest(ctx, item)
}

// coverMissing reports a post whose cover is known to be unavailable (no
// song, or a failed download recorded as missing).
func (c *community) coverMissing(p *bestdori.Post) bool {
	if p.Song == nil || (p.Song.Type == "custom" && p.Song.Cover == "") {
		return true
	}
	_, missing := missingCovers.Load(c.cacheFile(p, "cover"))
	return missing
}

// missingCovers are cover cache files whose download failed (the default
// jacket is served instead).
var missingCovers sync.Map

var defaultJacketHash = func() string {
	sum := sha1.Sum(defaultJacketPNG)
	return hex.EncodeToString(sum[:])
}()

// songURLs are a post song's audio and cover URLs (uploads or LLSIF assets).
func (c *community) songURLs(ctx context.Context, s *bestdori.PostSong) (audio, cover string, err error) {
	switch s.Type {
	case "custom":
		return s.Audio, s.Cover, nil
	case "llsif":
		misc, err := c.bd.LLSIF(ctx)
		if err != nil {
			return "", "", err
		}
		e, ok := misc[strconv.Itoa(s.ID)]
		if !ok {
			return "", "", fmt.Errorf("llsif song %d: %w", s.ID, bestdori.ErrNotFound)
		}
		if e.Sound != "" {
			audio = bestdori.LLSIFAssetRoot + e.Sound
		}
		if e.LiveIcon != "" {
			cover = bestdori.LLSIFAssetRoot + e.LiveIcon
		}
		return audio, cover, nil
	}
	return "", "", fmt.Errorf("song type %q: %w", s.Type, bestdori.ErrNotFound)
}

// officialSong is the catalog entry of a post's official song.
func (c *community) officialSong(ctx context.Context, id int) (*bestdori.Song, error) {
	cat, err := c.catalog(ctx)
	if err != nil {
		return nil, err
	}
	s, ok := cat.Songs[strconv.Itoa(id)]
	if !ok {
		return nil, fmt.Errorf("song %d: %w", id, bestdori.ErrNotFound)
	}
	return s, nil
}

// resource returns a post's cover, audio or level data, downloading /
// converting on first use.
func (c *community) resource(ctx context.Context, p *bestdori.Post, kind string) ([]byte, error) {
	if kind == "data" {
		return c.levelData(ctx, p)
	}
	s := p.Song
	if s == nil {
		return nil, fmt.Errorf("post %d has no song: %w", p.ID, bestdori.ErrNotFound)
	}
	if s.Type == "bandori" {
		song, err := c.officialSong(ctx, s.ID)
		if err != nil {
			return nil, err
		}
		if kind == "cover" {
			return c.bd.Jacket(ctx, s.ID, song)
		}
		return c.bd.BGM(ctx, s.ID, song)
	}
	rel := c.cacheFile(p, kind)
	if rel == "" {
		return nil, fmt.Errorf("post %d song: %w", p.ID, bestdori.ErrNotFound)
	}
	return c.bd.Cached(rel, func() ([]byte, error) {
		audio, cover, err := c.songURLs(ctx, s)
		if err != nil {
			return nil, err
		}
		u := audio
		if kind == "cover" {
			u = cover
		}
		if u == "" {
			return nil, fmt.Errorf("post %d has no %s: %w", p.ID, kind, bestdori.ErrNotFound)
		}
		return c.bd.Fetch(ctx, u)
	})
}

// levelData converts a post's chart: Bestdori v2 → Garupa chart → level
// data, cached by the chart's hash (an edited post converts again).
func (c *community) levelData(ctx context.Context, p *bestdori.Post) ([]byte, error) {
	if len(p.Chart) == 0 {
		full, err := c.post(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		p = full
	}
	sum := sha1.Sum(p.Chart)
	rel := fmt.Sprintf("community/levels/%s/%d-%s.json.gz", communityConverterVersion, p.ID, hex.EncodeToString(sum[:8]))
	data, err := c.bd.Cached(rel, func() ([]byte, error) {
		opts := levelconv.Options{}
		if s := p.Song; s != nil && s.Type == "bandori" {
			if song, err := c.officialSong(ctx, s.ID); err == nil {
				opts.FullLength = song.Full() || levelconv.FullLengthMusic(s.ID)
			}
		}
		data, err := convertBestdoriV2(p.Chart, opts)
		if err != nil {
			return nil, fmt.Errorf("post %d: %w", p.ID, err)
		}
		return data, nil
	})
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.data[p.ID] = rel
	c.mu.Unlock()
	if levelconv.HabahiroData(data) {
		habahiroLevels.Store(communityName(p.ID), true)
	}
	return data, nil
}

// convertBestdoriV2 converts a Bestdori v2 chart as the GarupaEditor
// importer does — Bestdori v2 → Garupa chart (levelconv.ParseBestdoriJSON) →
// level data — and returns the gzipped level data. /bestdori and /test share
// it.
func convertBestdoriV2(chart []byte, opts levelconv.Options) ([]byte, error) {
	garupa, err := levelconv.ParseBestdoriJSON(chart)
	if err != nil {
		return nil, fmt.Errorf("Bestdori chart: %w", err)
	}
	level, _, err := levelconv.Convert(garupa, opts)
	if err != nil {
		return nil, fmt.Errorf("level data: %w", err)
	}
	return levelconv.GzipJSON(level)
}

// prepare makes a post playable: level data and cover now, the audio in the
// background.
func (c *community) prepare(ctx context.Context, p *bestdori.Post) error {
	if _, err := c.levelData(ctx, p); err != nil {
		return err
	}
	if _, err := c.resource(ctx, p, "cover"); err != nil {
		missingCovers.Store(c.cacheFile(p, "cover"), true)
		log.Printf("bestdori: %s cover: %v (default jacket)", communityName(p.ID), err)
	}
	go func() {
		if _, err := c.resource(context.Background(), p, "audio"); err != nil {
			log.Printf("bestdori: %s audio: %v", communityName(p.ID), err)
		}
	}()
	return nil
}

// serveResource serves /community/{id}/{cover|audio|data}.
func (c *community) serveResource(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/community/"), "/")
	if len(parts) != 2 {
		http.NotFound(w, r)
		return
	}
	id, err := strconv.Atoi(parts[0])
	kind := parts[1]
	if err != nil || id <= 0 || (kind != "cover" && kind != "audio" && kind != "data") {
		http.NotFound(w, r)
		return
	}
	p, err := c.post(r.Context(), id)
	if err == nil && !p.IsChart() {
		err = bestdori.ErrNotFound
	}
	var data []byte
	if err == nil {
		data, err = c.resource(r.Context(), p, kind)
	}
	if err != nil && kind == "cover" {
		if p != nil {
			missingCovers.Store(c.cacheFile(p, "cover"), true)
		}
		data, err = defaultJacketPNG, nil
	}
	if err != nil {
		log.Printf("bestdori: post %d %s: %v", id, kind, err)
		status := http.StatusBadGateway
		if errors.Is(err, bestdori.ErrNotFound) {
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

// query is the Bestdori list request of a search form and page.
func communityQuery(search sonolusserver.FormValue, page int) bestdori.PostQuery {
	opt := func(key string) string { v, _ := search.Options[key].(string); return strings.TrimSpace(v) }
	q := bestdori.PostQuery{Search: opt("keywords"), Username: strings.TrimPrefix(opt("author"), "@"),
		Order: "TIME_DESC", Limit: communityPageSize, Offset: page * communityPageSize}
	if opt("order") == "oldest" {
		q.Order = "TIME_ASC"
	}
	for _, t := range strings.FieldsFunc(opt("tags"), func(r rune) bool { return r == ',' || r == '，' || r == '、' }) {
		if t = strings.TrimSpace(t); t != "" {
			q.Tags = append(q.Tags, bestdori.PostTag{Type: "text", Data: t})
		}
	}
	return q
}

// searchID is the post id of an exact ID search (0: none; -1: invalid).
func searchID(search sonolusserver.FormValue) int {
	v, _ := search.Options["id"].(string)
	v = strings.TrimPrefix(strings.TrimSpace(v), "bestdori-")
	if v == "" {
		return 0
	}
	id, err := strconv.Atoi(v)
	if err != nil || id <= 0 {
		return -1
	}
	return id
}

func (c *community) setupHandlers(server *sonolusserver.Sonolus) {
	group := server.Level
	keywords := localized("Keywords", "关键词", "關鍵字", "キーワード")
	group.Searches[communityForm] = sonolusserver.FormModel{
		Title: localized("Search", "搜索", "搜尋", "検索"),
		Icon:  core.IconSearch,
		Options: sonolusserver.OptionsModel{
			"keywords": sonolusserver.TextOption{OptionBase: sonolusserver.OptionBase{Name: keywords}, Placeholder: keywords},
			"id": sonolusserver.TextOption{OptionBase: sonolusserver.OptionBase{Name: localized("Post ID", "帖子 ID", "貼文 ID", "投稿 ID"),
				Description: localized("Finds exactly this post; the other options are ignored.", "精准查找该帖子，忽略其他搜索项。", "精準查找該貼文，忽略其他搜尋項。", "この投稿だけを探します。ほかの条件は無視されます。")},
				Placeholder: localized("e.g. 12345", "例如 12345", "例如 12345", "例：12345")},
			"author": sonolusserver.TextOption{OptionBase: sonolusserver.OptionBase{Name: localized("Author (username)", "作者（用户名）", "作者（使用者名稱）", "投稿者（ユーザー名）")},
				Placeholder: localized("username", "用户名", "使用者名稱", "ユーザー名")},
			"tags": sonolusserver.TextOption{OptionBase: sonolusserver.OptionBase{Name: localized("Tags", "标签", "標籤", "タグ"),
				Description: localized("Separate several tags with commas.", "多个标签以逗号分隔。", "多個標籤以逗號分隔。", "複数のタグはカンマで区切ります。")},
				Placeholder: localized("tag, tag", "标签，标签", "標籤，標籤", "タグ、タグ")},
			"order": sonolusserver.SelectOption{OptionBase: sonolusserver.OptionBase{Name: localized("Order", "排序", "排序", "並び順")}, Default: "newest",
				Values: []sonolusserver.SelectOptionValue{
					{Name: "newest", Title: localized("Newest first", "从新到旧", "從新到舊", "新しい順")},
					{Name: "oldest", Title: localized("Oldest first", "从旧到新", "從舊到新", "古い順")},
				}},
		},
		Order: []string{"keywords", "id", "author", "tags", "order"},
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
		if page, err := c.page(context.Background(), communityQuery(sonolusserver.FormValue{}, 0)); err != nil {
			log.Printf("bestdori: newest: %v", err)
		} else {
			items = c.items(ctx, page.Posts[:min(len(page.Posts), 10)])
		}
		return sonolusserver.ItemInfoModel[sonolusserver.LevelItemModel]{
			Searches: pickAll(group.Searches),
			Sections: []sonolusserver.ItemSectionModel{{
				Title: database.LocalizationText{"en": core.TextNewest}, ItemType: group.Type, Items: items,
				Search: &sonolusserver.ItemSectionSearch{Value: sonolusserver.FormValue{Type: communityForm, RawOptions: map[string]any{}}, Form: true},
			}},
			Banner: server.Banner,
		}, nil
	}
	group.ListHandler = func(ctx sonolusserver.Context, search sonolusserver.FormValue, page int, cursor string) (sonolusserver.ItemListModel[sonolusserver.LevelItemModel], *sonolusserver.ServerError) {
		out := sonolusserver.ItemListModel[sonolusserver.LevelItemModel]{Searches: pickAll(group.Searches), Items: []sonolusserver.LevelItemModel{}}
		switch id := searchID(search); {
		case id < 0:
			return out, nil
		case id > 0:
			if page > 0 {
				return out, nil
			}
			p, err := c.post(context.Background(), id)
			if err != nil {
				if !errors.Is(err, bestdori.ErrNotFound) {
					log.Printf("bestdori: post %d: %v", id, err)
					return out, sonolusserver.StatusError(502)
				}
				return out, nil
			}
			if p.IsChart() {
				out.PageCount, out.Items = 1, c.items(ctx, []*bestdori.Post{p})
			}
			return out, nil
		}
		result, err := c.page(context.Background(), communityQuery(search, page))
		if err != nil {
			log.Printf("bestdori: list: %v", err)
			return out, sonolusserver.StatusError(502)
		}
		out.PageCount = (result.Count + communityPageSize - 1) / communityPageSize
		out.Items = c.items(ctx, result.Posts)
		return out, nil
	}
	group.DetailsHandler = func(ctx sonolusserver.Context, name string) (sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel], *sonolusserver.ServerError) {
		id, ok := communityID(name)
		if !ok {
			return sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel]{}, sonolusserver.StatusError(404)
		}
		p, err := c.post(context.Background(), id)
		if err == nil && !p.IsChart() {
			err = bestdori.ErrNotFound
		}
		if err == nil {
			err = c.prepare(context.Background(), p)
		}
		if err != nil {
			log.Printf("bestdori: %s: %v", name, err)
			status := 502
			if errors.Is(err, bestdori.ErrNotFound) {
				status = 404
			}
			return sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel]{}, sonolusserver.StatusError(status)
		}
		item := c.withLinks(ctx, p)
		return sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel]{
			Item: item, Description: item.ItemDescription(), Actions: pickAll(group.Actions),
			Leaderboards: []coreserver.ServerItemLeaderboard{}, Sections: []sonolusserver.ItemSectionModel{},
		}, nil
	}
}

func (c *community) items(ctx sonolusserver.Context, posts []*bestdori.Post) []sonolusserver.LevelItemModel {
	out := make([]sonolusserver.LevelItemModel, 0, len(posts))
	for _, p := range posts {
		if p.IsChart() {
			out = append(out, c.withLinks(ctx, p))
		}
	}
	return out
}
