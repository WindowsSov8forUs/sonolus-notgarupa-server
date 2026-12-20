//go:build js && wasm

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/WindowsSov8forUs/sonolus-core-go/core"
	"github.com/WindowsSov8forUs/sonolus-core-go/core/resource"
	coreserver "github.com/WindowsSov8forUs/sonolus-core-go/core/server"
)

type apiStatusSource struct {
	Key  string `json:"key"`
	Path string `json:"path"`
}

type apiStatus struct {
	ServerVersion  string            `json:"serverVersion"`
	SonolusVersion string            `json:"sonolusVersion"`
	EngineVersion  string            `json:"engineVersion"`
	Packs          map[string]string `json:"packs"`
	UploadsEnabled bool              `json:"uploadsEnabled"`
	Sources        []apiStatusSource `json:"sources"`
}

type resourceSummary struct {
	Name      string
	Title     string
	Subtitle  string
	Author    string
	Tags      []core.Tag
	Thumbnail core.Srl
}

type resourceListResult struct {
	PageCount int
	Items     []resourceSummary
	Searches  []coreserver.ServerForm
}

type resourceDetailsResult struct {
	Item        resourceSummary
	Description string
	Sections    []coreserver.ServerItemSection
}

var errHTTPNotFound = errors.New("not found")

func itemTypeForKind(kind string) core.ItemType {
	switch kind {
	case "levels":
		return core.ItemTypeLevel
	case "skins":
		return core.ItemTypeSkin
	case "backgrounds":
		return core.ItemTypeBackground
	case "effects":
		return core.ItemTypeEffect
	case "particles":
		return core.ItemTypeParticle
	case "engines":
		return core.ItemTypeEngine
	default:
		return ""
	}
}

func appendLocalization(rawQuery, locale string) string {
	vals, err := url.ParseQuery(rawQuery)
	if err != nil {
		vals = url.Values{}
	}
	if locale != "" {
		vals.Set("localization", locale)
	}
	return vals.Encode()
}

func fetchJSON[T any](ctx context.Context, target string) (T, error) {
	var zero T
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return zero, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return zero, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return zero, errHTTPNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return zero, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return zero, err
	}
	if err := json.Unmarshal(body, &zero); err != nil {
		return zero, err
	}
	return zero, nil
}

func fetchStatus(ctx context.Context) (apiStatus, error) {
	return fetchJSON[apiStatus](ctx, "/api/status")
}

func fetchServerInfo(ctx context.Context, sourcePath, locale string) (coreserver.ServerInfo, error) {
	q := appendLocalization("", locale)
	return fetchJSON[coreserver.ServerInfo](ctx, sourcePath+"/sonolus/info?"+q)
}

func fetchItemInfo(ctx context.Context, sourcePath, kind, locale string) (coreserver.ServerItemInfo, error) {
	q := appendLocalization("", locale)
	return fetchJSON[coreserver.ServerItemInfo](ctx, sourcePath+"/sonolus/"+kind+"/info?"+q)
}

func fetchLevelList(ctx context.Context, sourcePath, rawQuery, locale string) (coreserver.ServerItemList[resource.LevelItem], error) {
	q := appendLocalization(rawQuery, locale)
	return fetchJSON[coreserver.ServerItemList[resource.LevelItem]](ctx, sourcePath+"/sonolus/levels/list?"+q)
}

func fetchLevelDetails(ctx context.Context, sourcePath, name, locale string) (coreserver.ServerItemDetails[resource.LevelItem], error) {
	q := appendLocalization("", locale)
	return fetchJSON[coreserver.ServerItemDetails[resource.LevelItem]](ctx, sourcePath+"/sonolus/levels/"+url.PathEscape(name)+"?"+q)
}

func summarizeResource(decoded any) (resourceSummary, error) {
	switch it := decoded.(type) {
	case resource.SkinItem:
		return resourceSummary{Name: it.Name, Title: string(it.Title), Subtitle: string(it.Subtitle), Author: it.Author, Tags: it.Tags, Thumbnail: it.Thumbnail}, nil
	case resource.BackgroundItem:
		return resourceSummary{Name: it.Name, Title: string(it.Title), Subtitle: string(it.Subtitle), Author: it.Author, Tags: it.Tags, Thumbnail: it.Thumbnail}, nil
	case resource.EffectItem:
		return resourceSummary{Name: it.Name, Title: string(it.Title), Subtitle: string(it.Subtitle), Author: it.Author, Tags: it.Tags, Thumbnail: it.Thumbnail}, nil
	case resource.ParticleItem:
		return resourceSummary{Name: it.Name, Title: string(it.Title), Subtitle: string(it.Subtitle), Author: it.Author, Tags: it.Tags, Thumbnail: it.Thumbnail}, nil
	case resource.EngineItem:
		return resourceSummary{Name: it.Name, Title: string(it.Title), Subtitle: string(it.Subtitle), Author: it.Author, Tags: it.Tags, Thumbnail: it.Thumbnail}, nil
	default:
		return resourceSummary{}, fmt.Errorf("unexpected item type %T", decoded)
	}
}

func fetchResourceList(ctx context.Context, sourcePath, kind, rawQuery, locale string) (resourceListResult, error) {
	itemType := itemTypeForKind(kind)
	q := appendLocalization(rawQuery, locale)
	raw, err := fetchJSON[coreserver.ServerItemList[json.RawMessage]](ctx, sourcePath+"/sonolus/"+kind+"/list?"+q)
	if err != nil {
		return resourceListResult{}, err
	}
	items := make([]resourceSummary, 0, len(raw.Items))
	for _, entry := range raw.Items {
		decoded, err := resource.DecodeItem(itemType, entry)
		if err != nil {
			return resourceListResult{}, err
		}
		sum, err := summarizeResource(decoded)
		if err != nil {
			return resourceListResult{}, err
		}
		items = append(items, sum)
	}
	return resourceListResult{PageCount: raw.PageCount, Items: items, Searches: raw.Searches}, nil
}

func fetchResourceDetails(ctx context.Context, sourcePath, kind, name, locale string) (resourceDetailsResult, error) {
	itemType := itemTypeForKind(kind)
	q := appendLocalization("", locale)
	raw, err := fetchJSON[coreserver.ServerItemDetails[json.RawMessage]](ctx, sourcePath+"/sonolus/"+kind+"/"+url.PathEscape(name)+"?"+q)
	if err != nil {
		return resourceDetailsResult{}, err
	}
	decoded, err := resource.DecodeItem(itemType, raw.Item)
	if err != nil {
		return resourceDetailsResult{}, err
	}
	sum, err := summarizeResource(decoded)
	if err != nil {
		return resourceDetailsResult{}, err
	}
	return resourceDetailsResult{Item: sum, Description: string(raw.Description), Sections: raw.Sections}, nil
}

func srlURL(s core.Srl) string {
	if s.URL == nil {
		return ""
	}
	v, ok := s.URL.Value()
	if !ok {
		return ""
	}
	return v
}

func levelPreviewURL(sourcePath string, item resource.LevelItem) string {
	if item.Preview != nil {
		if u := srlURL(*item.Preview); u != "" {
			return ResolveResourceURL(sourcePath, u)
		}
	}
	if u := srlURL(item.BGM); u != "" {
		return ResolveResourceURL(sourcePath, u)
	}
	return ""
}
