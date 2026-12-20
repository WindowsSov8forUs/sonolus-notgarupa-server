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

	"github.com/WindowsSov8forUs/sonolus-core-go/core/resource"
	coreserver "github.com/WindowsSov8forUs/sonolus-core-go/core/server"
	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/internal/webshare"
)

type listResult[T any] struct {
	PageCount int
	Items     []T
	Searches  []coreserver.ServerForm
}

type resourceDetailsResult struct {
	Item        webshare.ItemSummary
	Description string
	Sections    []coreserver.ServerItemSection
}

var errHTTPNotFound = errors.New("not found")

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

func fetchStatus(ctx context.Context) (webshare.StatusResponse, error) {
	return fetchJSON[webshare.StatusResponse](ctx, "/api/status")
}

func fetchServerInfo(ctx context.Context, sourcePath, locale string) (coreserver.ServerInfo, error) {
	return fetchJSON[coreserver.ServerInfo](ctx, sourcePath+"/sonolus/info?"+appendLocalization("", locale))
}

func fetchItemInfo(ctx context.Context, sourcePath, kind, locale string) (coreserver.ServerItemInfo, error) {
	return fetchJSON[coreserver.ServerItemInfo](ctx, sourcePath+"/sonolus/"+kind+"/info?"+appendLocalization("", locale))
}

func fetchLevelList(ctx context.Context, sourcePath, rawQuery, locale string) (listResult[resource.LevelItem], error) {
	raw, err := fetchJSON[coreserver.ServerItemList[resource.LevelItem]](ctx, sourcePath+"/sonolus/levels/list?"+appendLocalization(rawQuery, locale))
	if err != nil {
		return listResult[resource.LevelItem]{}, err
	}
	return listResult[resource.LevelItem]{PageCount: raw.PageCount, Items: raw.Items, Searches: raw.Searches}, nil
}

func fetchLevelDetails(ctx context.Context, sourcePath, name, locale string) (coreserver.ServerItemDetails[resource.LevelItem], error) {
	return fetchJSON[coreserver.ServerItemDetails[resource.LevelItem]](ctx, sourcePath+"/sonolus/levels/"+url.PathEscape(name)+"?"+appendLocalization("", locale))
}

func fetchResourceList(ctx context.Context, sourcePath, kind, rawQuery, locale string) (listResult[webshare.ItemSummary], error) {
	raw, err := fetchJSON[coreserver.ServerItemList[json.RawMessage]](ctx, sourcePath+"/sonolus/"+kind+"/list?"+appendLocalization(rawQuery, locale))
	if err != nil {
		return listResult[webshare.ItemSummary]{}, err
	}
	items := make([]webshare.ItemSummary, 0, len(raw.Items))
	for _, entry := range raw.Items {
		sum, err := webshare.DecodeItemSummary(kind, entry)
		if err != nil {
			return listResult[webshare.ItemSummary]{}, err
		}
		items = append(items, sum)
	}
	return listResult[webshare.ItemSummary]{PageCount: raw.PageCount, Items: items, Searches: raw.Searches}, nil
}

func fetchResourceDetails(ctx context.Context, sourcePath, kind, name, locale string) (resourceDetailsResult, error) {
	raw, err := fetchJSON[coreserver.ServerItemDetails[json.RawMessage]](ctx, sourcePath+"/sonolus/"+kind+"/"+url.PathEscape(name)+"?"+appendLocalization("", locale))
	if err != nil {
		return resourceDetailsResult{}, err
	}
	sum, err := webshare.DecodeItemSummary(kind, raw.Item)
	if err != nil {
		return resourceDetailsResult{}, err
	}
	return resourceDetailsResult{Item: sum, Description: string(raw.Description), Sections: raw.Sections}, nil
}

func levelPreviewURL(sourcePath string, item resource.LevelItem) string {
	if item.Preview != nil {
		if u := webshare.SrlURL(*item.Preview); u != "" {
			return webshare.ResolveResourceURL(sourcePath, u)
		}
	}
	if u := webshare.SrlURL(item.BGM); u != "" {
		return webshare.ResolveResourceURL(sourcePath, u)
	}
	return ""
}
