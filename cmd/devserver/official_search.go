package main

import (
	"sort"
	"strconv"

	"github.com/WindowsSov8forUs/sonolus-core-go/core"
	"github.com/WindowsSov8forUs/sonolus-core-go/core/resource"
	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/bestdori"
	sonolusserver "github.com/WindowsSov8forUs/sonolus-server-go"
)

// The official levels' search: keywords plus the original's music filter
// and sort (MusicFilterSortController: band, difficulty, level range,
// "other" and sort; the account-specific play state, high score and
// acquisition order are left out, and so are the master-only 3D live,
// special notes and categories). The song tag gives the older category
// filter (original / cover / EXTRA); it and its label
// (dialog_musicSortFilter_category) use each server's master wording (en EN,
// zhs CN, zht TW, ja JP). Other option wording follows the CN master where it
// exists (zhs); the other locales are our own wording.

const officialFilterForm = "filter"

var (
	wordAll   = localized("All", "全部", "全部", "すべて")
	wordOther = localized("Other", "其他", "其他", "その他")
	wordNone  = localized("None", "不指定", "不指定", "指定なし")
)

// levelGroup is a Sonolus server's level group.
type levelGroup = sonolusserver.ItemGroup[sonolusserver.LevelItemModel, resource.LevelItem]

func (o *official) setupSearch(group *levelGroup) {
	o.mu.RLock()
	cat, minLv, maxLv := o.cat, o.minLv, o.maxLv
	o.mu.RUnlock()

	bands := []sonolusserver.SelectOptionValue{{Name: "all", Title: wordAll}}
	for _, id := range bestdori.MainBands {
		bands = append(bands, sonolusserver.SelectOptionValue{Name: strconv.Itoa(id), Title: o.bandName(cat, id)})
	}
	bands = append(bands, sonolusserver.SelectOptionValue{Name: "other", Title: wordOther})
	diffs := []sonolusserver.SelectOptionValue{{Name: "all", Title: wordAll}}
	for i, n := range bestdori.DifficultyNames {
		diffs = append(diffs, sonolusserver.SelectOptionValue{Name: n, Title: localized(difficultyTitles[i], difficultyTitles[i], difficultyTitles[i], difficultyTitles[i])})
	}
	categories := []sonolusserver.SelectOptionValue{{Name: "all", Title: wordAll}}
	for _, c := range songCategories {
		categories = append(categories, sonolusserver.SelectOptionValue{Name: c.tag, Title: c.title})
	}
	keywords := localized("Keywords", "关键词", "關鍵字", "キーワード")
	group.Searches[officialFilterForm] = sonolusserver.FormModel{
		Title: localized("Filter", "筛选", "篩選", "楽曲絞り込み"),
		Icon:  core.IconFilter,
		Options: sonolusserver.OptionsModel{
			"keywords":   sonolusserver.TextOption{OptionBase: sonolusserver.OptionBase{Name: keywords}, Placeholder: keywords},
			"band":       sonolusserver.SelectOption{OptionBase: sonolusserver.OptionBase{Name: localized("Band", "乐队", "樂團", "バンド")}, Default: "all", Values: bands},
			"difficulty": sonolusserver.SelectOption{OptionBase: sonolusserver.OptionBase{Name: localized("Difficulty", "难易度", "難易度", "難易度")}, Default: "all", Values: diffs},
			"minLevel": sonolusserver.SliderOption{OptionBase: sonolusserver.OptionBase{Name: localized("Level (min)", "乐曲等级（最低）", "樂曲等級（最低）", "楽曲レベル（下限）")},
				Default: float64(minLv), Min: float64(minLv), Max: float64(maxLv), Step: 1},
			"maxLevel": sonolusserver.SliderOption{OptionBase: sonolusserver.OptionBase{Name: localized("Level (max)", "乐曲等级（最高）", "樂曲等級（最高）", "楽曲レベル（上限）")},
				Default: float64(maxLv), Min: float64(minLv), Max: float64(maxLv), Step: 1},
			"category": sonolusserver.SelectOption{OptionBase: sonolusserver.OptionBase{Name: localized("Category", "范围", "分類", "カテゴリ")}, Default: "all", Values: categories},
			"other": sonolusserver.SelectOption{OptionBase: sonolusserver.OptionBase{Name: wordOther}, Default: "none", Values: []sonolusserver.SelectOptionValue{
				{Name: "none", Title: wordNone},
				{Name: "mv", Title: localized("With MV", "附MV", "附MV", "MV付き")},
				{Name: "full", Title: localized("FULL songs", "FULL乐曲", "FULL樂曲", "FULL楽曲")},
			}},
			"sort": sonolusserver.SelectOption{OptionBase: sonolusserver.OptionBase{Name: localized("Sort", "种类顺序", "排序", "ソート順")}, Default: "default", Values: []sonolusserver.SelectOptionValue{
				{Name: "default", Title: localized("Default (newest first)", "默认（新到旧）", "預設（新到舊）", "デフォルト（新しい順）")},
				{Name: "name", Title: localized("Song name", "按歌曲名排序", "依歌曲名排序", "曲名順")},
				{Name: "release", Title: localized("Release", "按歌曲追加时间排序", "依歌曲追加時間排序", "公開順")},
				{Name: "level", Title: localized("Level", "按歌曲难度排序", "依歌曲難度排序", "レベル順")},
			}},
		},
		Order: []string{"keywords", "band", "difficulty", "minLevel", "maxLevel", "category", "other", "sort"},
	}
}

func isMainBand(id int) bool {
	for _, b := range bestdori.MainBands {
		if b == id {
			return true
		}
	}
	return false
}

// search lists the levels of a quick (keywords) or filter search.
func (o *official) search(group *levelGroup, search sonolusserver.FormValue) []*officialLevel {
	o.mu.RLock()
	levels := o.levels
	o.mu.RUnlock()
	opt := func(key string) string { v, _ := search.Options[key].(string); return v }
	if kw := opt("keywords"); kw != "" {
		items := make([]sonolusserver.LevelItemModel, len(levels))
		byName := make(map[string]*officialLevel, len(levels))
		for i, l := range levels {
			items[i] = l.item
			byName[l.name] = l
		}
		matched := group.Filter(items, kw)
		levels = make([]*officialLevel, len(matched))
		for i, it := range matched {
			levels[i] = byName[it.Name]
		}
	}
	if search.Type != officialFilterForm {
		return levels
	}
	minLv, _ := search.Options["minLevel"].(float64)
	maxLv, _ := search.Options["maxLevel"].(float64)
	var out []*officialLevel
	for _, l := range levels {
		s := l.song
		switch band := opt("band"); {
		case band == "other" && isMainBand(s.BandID):
			continue
		case band != "" && band != "all" && band != "other" && band != strconv.Itoa(s.BandID):
			continue
		}
		if d := opt("difficulty"); d != "" && d != "all" && d != bestdori.DifficultyNames[l.diff] {
			continue
		}
		if lv := float64(s.Difficulty[strconv.Itoa(l.diff)].PlayLevel); lv < minLv || (maxLv > 0 && lv > maxLv) {
			continue
		}
		if c := opt("category"); c != "" && c != "all" && c != s.Tag {
			continue
		}
		switch opt("other") {
		case "mv":
			if len(s.MusicVideos) == 0 {
				continue
			}
		case "full":
			if !s.Full() {
				continue
			}
		}
		out = append(out, l)
	}
	switch opt("sort") {
	case "name":
		sort.SliceStable(out, func(i, j int) bool {
			a, b := out[i].song.Phonetic.First(), out[j].song.Phonetic.First()
			if a == "" {
				a = out[i].song.MusicTitle.First()
			}
			if b == "" {
				b = out[j].song.MusicTitle.First()
			}
			return a < b
		})
	case "release":
		sort.SliceStable(out, func(i, j int) bool { return out[i].release < out[j].release })
	case "level":
		sort.SliceStable(out, func(i, j int) bool {
			return out[i].song.Difficulty[strconv.Itoa(out[i].diff)].PlayLevel > out[j].song.Difficulty[strconv.Itoa(out[j].diff)].PlayLevel
		})
	}
	return out
}
