package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/WindowsSov8forUs/sonolus-core-go/core"
	coreserver "github.com/WindowsSov8forUs/sonolus-core-go/core/server"
	"github.com/WindowsSov8forUs/sonolus-core-go/database"
	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/bestdori"
	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/notgarupa"
	sonolusserver "github.com/WindowsSov8forUs/sonolus-server-go"
)

// The NotGarupa! server (the root, https://host) lists the levels uploaded to
// the center notgarupa-server from GarupaEditor. devserver has no database or
// upload endpoints; it reads published levels from -center over HTTP.

const (
	uploadForm                        = "filter"
	illustBackgroundDataFile          = "illust-background-data.json.gz"
	illustBackgroundConfigurationFile = "illust-background-configuration.json.gz"
)

// illustBackgroundTitle names a level's custom background item.
var illustBackgroundTitle = localized("Custom Background", "自定义背景", "自訂背景", "カスタム背景")

type centerLevels struct {
	engine string
	center string
	client *http.Client
}

func newCenterLevels(engine, center string) *centerLevels {
	return &centerLevels{
		engine: engine,
		center: strings.TrimRight(strings.TrimSpace(center), "/"),
		client: &http.Client{Timeout: 10 * time.Second},
	}
}

func (u *centerLevels) routes(*http.ServeMux) {}

func (u *centerLevels) fetchList(ctx context.Context, keywords string, page int) (notgarupa.UploadedLevelList, int, error) {
	q := url.Values{}
	if keywords != "" {
		q.Set("keywords", keywords)
	}
	q.Set("page", strconv.Itoa(page))
	endpoint := u.center + "/api/levels?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return notgarupa.UploadedLevelList{}, 0, err
	}
	resp, err := u.client.Do(req)
	if err != nil {
		return notgarupa.UploadedLevelList{}, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return notgarupa.UploadedLevelList{}, resp.StatusCode, fmt.Errorf("GET %s: HTTP %d", endpoint, resp.StatusCode)
	}
	var out notgarupa.UploadedLevelList
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return notgarupa.UploadedLevelList{}, resp.StatusCode, err
	}
	return out, http.StatusOK, nil
}

func (u *centerLevels) fetchLevel(ctx context.Context, id string) (notgarupa.UploadedLevel, int, error) {
	endpoint := u.center + "/api/levels/" + url.PathEscape(id)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return notgarupa.UploadedLevel{}, 0, err
	}
	resp, err := u.client.Do(req)
	if err != nil {
		return notgarupa.UploadedLevel{}, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return notgarupa.UploadedLevel{}, http.StatusNotFound, nil
	}
	if resp.StatusCode != http.StatusOK {
		return notgarupa.UploadedLevel{}, resp.StatusCode, fmt.Errorf("GET %s: HTTP %d", endpoint, resp.StatusCode)
	}
	var out notgarupa.UploadedLevel
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return notgarupa.UploadedLevel{}, resp.StatusCode, err
	}
	return out, http.StatusOK, nil
}

func (u *centerLevels) levelItem(ctx sonolusserver.Context, l notgarupa.UploadedLevel) sonolusserver.LevelItemModel {
	same := func(s string) database.LocalizationText { return localized(s, s, s, s) }
	link := func(f notgarupa.UploadedFile) core.Srl {
		return srl("/api/levels/"+l.ID+"/"+f.File, f.Hash)
	}
	// the difficulty and FULL first, as the official levels have them
	tags := make([]database.DatabaseTag, 0, len(l.Tags)+2)
	if i := slices.Index(bestdori.DifficultyNames, l.Difficulty); i >= 0 {
		tags = append(tags, database.DatabaseTag{Title: same(difficultyTitles[i])})
	}
	if l.FullLength {
		tags = append(tags, database.DatabaseTag{Title: same("FULL")})
	}
	for _, tag := range l.Tags {
		tags = append(tags, database.DatabaseTag{Title: same(tag)})
	}
	bgm := link(l.Files["bgm"])
	preview := bgm // without a preview clip the song is the preview
	if pf, ok := l.Files["preview"]; ok && pf.File != "" {
		preview = link(pf)
	}
	item := database.DatabaseLevelItem{
		Name: l.ID, Version: 1, Rating: float64(l.Rating),
		Title: same(l.Title), Artists: same(l.Artists), Author: same(l.Author),
		Tags: tags, Engine: u.engine,
		UseSkin: database.DatabaseUseItem{UseDefault: true}, UseBackground: database.DatabaseUseItem{UseDefault: true},
		UseEffect: database.DatabaseUseItem{UseDefault: true}, UseParticle: database.DatabaseUseItem{UseDefault: true},
		Cover: link(l.Files["cover"]), BGM: bgm, Data: link(l.Files["data"]),
		Preview: ptr(preview),
	}
	if l.Description != "" {
		item.Description = same(l.Description)
	}
	model := sonolusserver.LevelItemModel{DatabaseLevelItem: item}
	if ib, ok := l.Files["illustBackground"]; ok && ib.File != "" {
		// the level's own background item, given inline (it is in no list)
		image := link(ib)
		ibData := l.Files["illustBackgroundData"]
		if ibData.File == "" {
			ibData.File = illustBackgroundDataFile
		}
		ibCfg := l.Files["illustBackgroundConfiguration"]
		if ibCfg.File == "" {
			ibCfg.File = illustBackgroundConfigurationFile
		}
		background := database.DatabaseBackgroundItem{
			Name: l.ID + "-illust-background", Version: 2,
			Title: illustBackgroundTitle, Subtitle: same(l.Title), Author: same(l.Author), Tags: []database.DatabaseTag{},
			Thumbnail: image, Image: image,
			Data:          link(ibData),
			Configuration: link(ibCfg),
		}
		model.UseBackground = database.DatabaseUseItem{Item: background.Name}
		model.UseBackgroundItem = &sonolusserver.BackgroundItemModel{DatabaseBackgroundItem: background}
	}
	if l.Habahiro {
		habahiroLevels.Store(l.ID, true)
	}
	return forRequest(ctx, model)
}

func (u *centerLevels) items(ctx sonolusserver.Context, levels []notgarupa.UploadedLevel) []sonolusserver.LevelItemModel {
	out := make([]sonolusserver.LevelItemModel, len(levels))
	for i, l := range levels {
		out[i] = u.levelItem(ctx, l)
	}
	return out
}

func (u *centerLevels) install(server *sonolusserver.Sonolus) {
	server.Title = localized("NotGarupa!", "NotGarupa!", "NotGarupa!", "NotGarupa!")
	server.Description = localized("Levels uploaded from GarupaEditor, played with the Ex-Garupa engine",
		"由 GarupaEditor 上传的谱面，使用 Ex-Garupa 引擎游玩",
		"由 GarupaEditor 上傳的譜面，使用 Ex-Garupa 引擎遊玩",
		"GarupaEditor からアップロードされた譜面（Ex-Garupa エンジン）")
	server.Banner = nil
	group := server.Level
	keywords := localized("Keywords", "关键词", "關鍵字", "キーワード")
	group.Searches[uploadForm] = sonolusserver.FormModel{
		Title: localized("Search", "搜索", "搜尋", "検索"),
		Icon:  core.IconSearch,
		Options: sonolusserver.OptionsModel{
			"keywords": sonolusserver.TextOption{OptionBase: sonolusserver.OptionBase{Name: keywords,
				Description: localized("Title, artists, author or tag.", "标题、艺术家、作者或标签。", "標題、藝術家、作者或標籤。", "タイトル、アーティスト、作者、タグ。")},
				Placeholder: keywords},
			"id": sonolusserver.TextOption{OptionBase: sonolusserver.OptionBase{Name: localized("Level ID", "谱面 ID", "譜面 ID", "譜面 ID"),
				Description: localized("Finds exactly this upload, hidden uploads included.", "精准查找该谱面，隐藏谱面也可找到。", "精準查找該譜面，隱藏譜面也可找到。", "この譜面だけを探します。非公開の譜面も見つかります。")},
				Placeholder: localized("the ID GarupaEditor shows", "GarupaEditor 显示的 ID", "GarupaEditor 顯示的 ID", "GarupaEditor に表示された ID")},
		},
		Order: []string{"keywords", "id"},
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
		items := []sonolusserver.LevelItemModel{}
		if u.center != "" {
			resp, _, err := u.fetchList(context.Background(), "", 0)
			if err != nil {
				log.Printf("notgarupa: newest: %v", err)
			} else {
				n := min(len(resp.Levels), 10)
				items = u.items(ctx, resp.Levels[:n])
			}
		}
		return sonolusserver.ItemInfoModel[sonolusserver.LevelItemModel]{
			Searches: pickAll(group.Searches),
			Sections: []sonolusserver.ItemSectionModel{{
				Title: database.LocalizationText{"en": core.TextNewest}, ItemType: group.Type, Items: items,
				Search: &sonolusserver.ItemSectionSearch{Value: sonolusserver.FormValue{Type: uploadForm, RawOptions: map[string]any{}}, Form: true},
			}},
		}, nil
	}
	group.ListHandler = func(ctx sonolusserver.Context, search sonolusserver.FormValue, page int, cursor string) (sonolusserver.ItemListModel[sonolusserver.LevelItemModel], *sonolusserver.ServerError) {
		out := sonolusserver.ItemListModel[sonolusserver.LevelItemModel]{Searches: pickAll(group.Searches), Items: []sonolusserver.LevelItemModel{}}
		if u.center == "" {
			return out, nil
		}
		opt := func(key string) string { v, _ := search.Options[key].(string); return strings.TrimSpace(v) }
		if id := opt("id"); id != "" {
			if page > 0 {
				return out, nil
			}
			l, status, err := u.fetchLevel(context.Background(), strings.ToLower(id))
			if err != nil {
				log.Printf("notgarupa: lookup %s: %v", id, err)
				return out, sonolusserver.StatusError(502)
			}
			if status == http.StatusNotFound {
				return out, nil
			}
			out.PageCount, out.Items = 1, u.items(ctx, []notgarupa.UploadedLevel{l})
			return out, nil
		}
		if page < 0 {
			return out, nil
		}
		resp, _, err := u.fetchList(context.Background(), opt("keywords"), page)
		if err != nil {
			log.Printf("notgarupa: list: %v", err)
			return out, sonolusserver.StatusError(502)
		}
		out.PageCount = (resp.Total + notgarupa.LevelPageSize - 1) / notgarupa.LevelPageSize
		out.Items = u.items(ctx, resp.Levels)
		return out, nil
	}
	group.DetailsHandler = func(ctx sonolusserver.Context, name string) (sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel], *sonolusserver.ServerError) {
		if u.center == "" {
			return sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel]{}, sonolusserver.StatusError(404)
		}
		l, status, err := u.fetchLevel(context.Background(), name)
		if err != nil {
			log.Printf("notgarupa: details %s: %v", name, err)
			return sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel]{}, sonolusserver.StatusError(502)
		}
		if status == http.StatusNotFound {
			return sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel]{}, sonolusserver.StatusError(404)
		}
		item := u.levelItem(ctx, l)
		return sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel]{
			Item: item, Description: item.ItemDescription(), Actions: pickAll(group.Actions),
			Leaderboards: []coreserver.ServerItemLeaderboard{}, Sections: []sonolusserver.ItemSectionModel{},
		}, nil
	}
}
