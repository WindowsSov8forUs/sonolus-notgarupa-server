package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/WindowsSov8forUs/sonolus-core-go/core"
	"github.com/WindowsSov8forUs/sonolus-core-go/database"
	sonolusserver "github.com/WindowsSov8forUs/sonolus-server-go"
)

// Combination search: the skin and particle generators write axesFile into
// their packs, the live settings of every listed item with their original
// names. The server offers a search form with one select per setting (and
// keywords), so a player can pick the item of a combination.

const axesFile = "garupa-axes.json"

// searchForm is the query type of the combination search.
const searchForm = "combination"

type itemAxis struct {
	Axis   string            `json:"axis"`
	Bundle string            `json:"bundle"`
	Name   map[string]string `json:"name"` // per Sonolus locale
}

type itemAxes struct {
	Name string     `json:"name"`
	Axes []itemAxis `json:"axes"`
}

// axisWords name the live settings (en, zhs, zht, ja): the original
// live-settings wording of the EN, CN, TW and JP masters
// (dialog_liveSettings_directionalFlickIcon, dialog_liveSettings_touchEffect,
// the lane & judge line of dialog_limited_specialSkinDetailSetting_*); the
// masters have no label for the note skin.
var axisWords = map[string][4]string{
	"notes":            {"Notes", "音符", "音符", "ノーツ"},
	"directionalFlick": {"Directional Flick Note", "左右flick标志", "左右滑動圖案", "左右フリックアイコン"},
	"lane":             {"Lane & Judge Line", "按键条・判定线", "軌跡・判定線", "レーン・判定ライン"},
	"effect":           {"Tap Effects", "TAP EFFECT", "點擊特效", "タップエフェクト"},
}

func axisLabel(axis string) database.LocalizationText {
	w, ok := axisWords[axis]
	if !ok {
		return localized(axis, axis, axis, axis)
	}
	return localized(w[0], w[1], w[2], w[3])
}

// loadAxes reads the axes files of the packs: item type → items in pack order.
func loadAxes(packs []string) (map[string][]itemAxes, error) {
	out := map[string][]itemAxes{}
	for _, pack := range packs {
		data, err := os.ReadFile(filepath.Join(pack, axesFile))
		if errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		var file map[string][]itemAxes
		if err := json.Unmarshal(data, &file); err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Join(pack, axesFile), err)
		}
		for typ, items := range file {
			out[typ] = append(out[typ], items...)
		}
	}
	return out, nil
}

// setupSearch adds the combination search to an item group: a select per
// setting, its values in pack order ("any" first), and a list handler that
// keeps the items matching every chosen setting.
func setupSearch[T sonolusserver.ItemModel, R any](group *sonolusserver.ItemGroup[T, R], items []itemAxes) {
	if len(items) == 0 {
		return
	}
	byName := map[string]map[string]string{} // item → axis → bundle
	var axes []string
	values := map[string][]sonolusserver.SelectOptionValue{}
	seen := map[string]bool{}
	for _, it := range items {
		byName[it.Name] = map[string]string{}
		for _, a := range it.Axes {
			byName[it.Name][a.Axis] = a.Bundle
			if _, ok := values[a.Axis]; !ok {
				axes = append(axes, a.Axis)
				values[a.Axis] = []sonolusserver.SelectOptionValue{{Name: "any", Title: localized("Any", "任意", "任意", "指定なし")}}
			}
			if k := a.Axis + "/" + a.Bundle; !seen[k] {
				seen[k] = true
				title := database.LocalizationText{}
				for locale, name := range a.Name {
					title[locale] = core.Text(name)
				}
				values[a.Axis] = append(values[a.Axis], sonolusserver.SelectOptionValue{Name: a.Bundle, Title: title})
			}
		}
	}
	options := sonolusserver.OptionsModel{
		"keywords": sonolusserver.TextOption{
			OptionBase:  sonolusserver.OptionBase{Name: localized("Keywords", "关键词", "關鍵字", "キーワード")},
			Placeholder: localized("Keywords", "关键词", "關鍵字", "キーワード"),
		},
	}
	for _, axis := range axes {
		options[axis] = sonolusserver.SelectOption{OptionBase: sonolusserver.OptionBase{Name: axisLabel(axis)}, Default: "any", Values: values[axis]}
	}
	group.Searches[searchForm] = sonolusserver.FormModel{
		Title:   localized("Combination", "组合", "組合", "組み合わせ"),
		Icon:    core.IconAdvanced,
		Options: options,
		Order:   append([]string{"keywords"}, axes...),
	}
	group.ListHandler = func(ctx sonolusserver.Context, search sonolusserver.FormValue, page int, cursor string) (sonolusserver.ItemListModel[T], *sonolusserver.ServerError) {
		keywords, _ := search.Options["keywords"].(string)
		list := group.Filter(group.Items, keywords)
		if search.Type == searchForm {
			var kept []T
			for _, item := range list {
				settings, ok := byName[item.ItemName()]
				match := ok
				for _, axis := range axes {
					if want, _ := search.Options[axis].(string); match && want != "" && want != "any" {
						match = settings[axis] == want
					}
				}
				if match {
					kept = append(kept, item)
				}
			}
			list = kept
		}
		pageCount, pageItems := sonolusserver.PaginateItems(list, page, 20)
		return sonolusserver.ItemListModel[T]{PageCount: pageCount, Items: pageItems, Searches: pickAll(group.Searches)}, nil
	}
}
