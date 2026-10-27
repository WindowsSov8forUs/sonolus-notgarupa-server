package main

import (
	"sort"
	"strings"
	"sync"

	"github.com/WindowsSov8forUs/sonolus-core-go/core"
	coreserver "github.com/WindowsSov8forUs/sonolus-core-go/core/server"
	"github.com/WindowsSov8forUs/sonolus-core-go/database"
	sonolusserver "github.com/WindowsSov8forUs/sonolus-server-go"
)

// HABAHIRO resources are not ordinary items: the original forces the habahiro
// note skin, lane, judge skin, tap effect and background on #HABAHIRO charts
// and keeps only the player's directional flick skin and effect. The server
// therefore hides the HABAHIRO items from the item lists and gives every
// #HABAHIRO level the HABAHIRO items of the configuration option's
// directional flick skin (the directional effect setting is an engine option;
// every particle item has both).

const habahiroPrefix = "garupa-habahiro-"

// habahiroBackground is the HABAHIRO background item (one per bundle, no
// directional variants).
const habahiroBackground = "garupa-habahiro"

// optHabahiroDirectional is the configuration option query.
const optHabahiroDirectional = "habahiroDirectional"

func isHabahiroItem(name string) bool {
	return name == habahiroBackground || strings.HasPrefix(name, habahiroPrefix)
}

// habahiroLevels are the levels of #HABAHIRO charts (level name → true;
// official levels are added when their chart is converted, during requests).
var habahiroLevels sync.Map

// habahiroNames are the HABAHIRO items for a directional flick skin.
func habahiroNames(directional string) (skin, particle, background string) {
	return habahiroPrefix + directional, habahiroPrefix + directional, habahiroBackground
}

// localized is an English / Simplified Chinese / Traditional Chinese /
// Japanese text.
func localized(en, zhs, zht, ja string) database.LocalizationText {
	return database.LocalizationText{"en": core.Text(en), "zhs": core.Text(zhs), "zht": core.Text(zht), "ja": core.Text(ja)}
}

// setupHabahiro declares the configuration options, hides the HABAHIRO items
// and makes the level handlers resolve the HABAHIRO items per request.
func setupHabahiro(server *sonolusserver.Sonolus) {
	var directionals []sonolusserver.SelectOptionValue
	for _, s := range server.Skin.Items {
		if dir, ok := strings.CutPrefix(s.Name, habahiroPrefix); ok {
			// the item title is "HABAHIRO / <directional skin name>" per locale
			title := database.LocalizationText{}
			for locale, text := range s.Title {
				title[locale] = core.Text(strings.TrimPrefix(string(text), "HABAHIRO / "))
			}
			directionals = append(directionals, sonolusserver.SelectOptionValue{Name: dir, Title: title})
		}
	}
	sort.SliceStable(directionals, func(i, j int) bool { return directionals[i].Name < directionals[j].Name })
	if server.Configuration.Options == nil {
		server.Configuration.Options = sonolusserver.OptionsModel{}
	}
	server.Configuration.Options[optHabahiroDirectional] = sonolusserver.SelectOption{
		OptionBase: sonolusserver.OptionBase{Name: localized("HABAHIRO: "+axisWords["directionalFlick"][0], "HABAHIRO："+axisWords["directionalFlick"][1],
			"HABAHIRO："+axisWords["directionalFlick"][2], "HABAHIRO："+axisWords["directionalFlick"][3]),
			Description: localized("#HABAHIRO charts use the HABAHIRO notes, lane and tap effects and keep this directional flick skin.",
				"#HABAHIRO 谱面使用 HABAHIRO 的音符、轨道与打击特效，左右flick标志取这里的设置。",
				"#HABAHIRO 譜面使用 HABAHIRO 的音符、軌跡與點擊特效，左右滑動圖案取這裡的設定。",
				"#HABAHIRO の譜面は HABAHIRO のノーツ・レーン・タップエフェクトを使い、左右フリックアイコンはここの設定に従います。")},
		Default: "skin00",
		Values:  directionals,
	}
	hideHabahiro(server, server.Skin)
	hideHabahiro(server, server.Particle)
	hideHabahiro(server, server.Background)
	levelHandlers(server)
}

// hideHabahiro keeps HABAHIRO items out of a group's info and lists; they stay
// reachable by name (the levels refer to them).
func hideHabahiro[T sonolusserver.ItemModel, R any](server *sonolusserver.Sonolus, group *sonolusserver.ItemGroup[T, R]) {
	visible := func(items []T) []T {
		var out []T
		for _, item := range items {
			if !isHabahiroItem(item.ItemName()) {
				out = append(out, item)
			}
		}
		return out
	}
	filter := group.Filter
	group.Filter = func(items []T, keywords string) []T { return filter(visible(items), keywords) }
	group.InfoHandler = func(ctx sonolusserver.Context, typ string) (sonolusserver.ItemInfoModel[T], *sonolusserver.ServerError) {
		items := visible(group.Items)
		return sonolusserver.ItemInfoModel[T]{
			Searches: pickAll(group.Searches),
			Sections: []sonolusserver.ItemSectionModel{{
				Title: database.LocalizationText{"en": core.TextNewest}, ItemType: group.Type, Items: items[:min(len(items), 5)],
			}},
			Banner: server.Banner,
		}, nil
	}
}

func pickAll(forms sonolusserver.FormsModel) sonolusserver.PickForms {
	pick := sonolusserver.PickForms{}
	for key := range forms {
		pick[key] = true
	}
	return pick
}

// forRequest returns a level with the HABAHIRO items the request's options
// select (other levels unchanged).
func forRequest(ctx sonolusserver.Context, level sonolusserver.LevelItemModel) sonolusserver.LevelItemModel {
	if _, ok := habahiroLevels.Load(level.Name); !ok {
		return level
	}
	directional, _ := ctx.Options[optHabahiroDirectional].(string)
	if directional == "" {
		directional = "skin00"
	}
	skin, particle, background := habahiroNames(directional)
	level.UseSkin = database.DatabaseUseItem{Item: skin}
	level.UseParticle = database.DatabaseUseItem{Item: particle}
	// a level's custom background stays: the original Light mode
	// illustration background also applies to #HABAHIRO charts
	if level.UseBackgroundItem == nil {
		level.UseBackground = database.DatabaseUseItem{Item: background}
	}
	return level
}

func forRequestAll(ctx sonolusserver.Context, levels []sonolusserver.LevelItemModel) []sonolusserver.LevelItemModel {
	out := make([]sonolusserver.LevelItemModel, len(levels))
	for i, level := range levels {
		out[i] = forRequest(ctx, level)
	}
	return out
}

// levelHandlers are the default level info / list / details with the
// per-request HABAHIRO items.
func levelHandlers(server *sonolusserver.Sonolus) {
	group := server.Level
	group.InfoHandler = func(ctx sonolusserver.Context, typ string) (sonolusserver.ItemInfoModel[sonolusserver.LevelItemModel], *sonolusserver.ServerError) {
		return sonolusserver.ItemInfoModel[sonolusserver.LevelItemModel]{
			Searches: pickAll(group.Searches),
			Sections: []sonolusserver.ItemSectionModel{{
				Title: database.LocalizationText{"en": core.TextNewest}, ItemType: group.Type,
				Items: forRequestAll(ctx, group.Items[:min(len(group.Items), 5)]),
			}},
			Banner: server.Banner,
		}, nil
	}
	group.ListHandler = func(ctx sonolusserver.Context, search sonolusserver.FormValue, page int, cursor string) (sonolusserver.ItemListModel[sonolusserver.LevelItemModel], *sonolusserver.ServerError) {
		keywords := ""
		if search.Type == "quick" {
			keywords, _ = search.Options["keywords"].(string)
		}
		pageCount, items := sonolusserver.PaginateItems(group.Filter(group.Items, keywords), page, 20)
		return sonolusserver.ItemListModel[sonolusserver.LevelItemModel]{
			PageCount: pageCount, Items: forRequestAll(ctx, items), Searches: pickAll(group.Searches),
		}, nil
	}
	group.DetailsHandler = func(ctx sonolusserver.Context, name string) (sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel], *sonolusserver.ServerError) {
		for i, level := range group.Items {
			if level.Name != name {
				continue
			}
			recommended := group.Items[i+1 : min(len(group.Items), i+6)]
			return sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel]{
				Item: forRequest(ctx, level), Description: level.ItemDescription(), Actions: pickAll(group.Actions),
				Leaderboards: []coreserver.ServerItemLeaderboard{},
				Sections: []sonolusserver.ItemSectionModel{{
					Title: database.LocalizationText{"en": core.TextRecommended}, Icon: core.IconStar, ItemType: group.Type,
					Items: forRequestAll(ctx, recommended),
				}},
			}, nil
		}
		return sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel]{}, sonolusserver.StatusError(404)
	}
}
