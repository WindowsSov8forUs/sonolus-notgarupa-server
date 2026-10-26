package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/WindowsSov8forUs/sonolus-core-go/core"
	"github.com/WindowsSov8forUs/sonolus-core-go/crypto"
	"github.com/WindowsSov8forUs/sonolus-core-go/database"
	sonolusserver "github.com/WindowsSov8forUs/sonolus-server-go"
)

type engineNames struct {
	Name, Skin, Background, Effect, Particle string
}

func text(value string) database.LocalizationText {
	return database.LocalizationText{"en": core.Text(value)}
}

// engineSubtitle and engineDescription are the engine item's subtitle and
// description in each locale.
var (
	engineSubtitle = localized(
		"BanG Dream! Girls Band Party! Extension",
		"BanG Dream! 少女乐团派对！扩展",
		"BanG Dream! 少女樂團派對！擴充",
		"バンドリ！ ガールズバンドパーティ！拡張",
	)
	engineDescription = localized(
		"An extension engine based on BanG Dream! Girls Band Party!, expanding on its original mechanics.",
		"基于 BanG Dream! 少女乐团派对！的扩展引擎，对原有机制进行了扩充。",
		"基於 BanG Dream! 少女樂團派對！的擴充引擎，對原有機制進行了擴充。",
		"バンドリ！ ガールズバンドパーティ！をベースにした拡張エンジン。元の仕組みを拡充しています。",
	)
)

// addEngine registers the gzipped EngineData files written by sonolus-go
// build. It returns the item name and the files by repository hash.
func addEngine(server *sonolusserver.Sonolus, dist string, names engineNames) (string, map[string][]byte, error) {
	files := map[string][]byte{}
	read := func(file string) (core.Srl, error) {
		data, err := os.ReadFile(filepath.Join(dist, file))
		if err != nil {
			return core.Srl{}, err
		}
		hash := crypto.Hash(data)
		files[hash] = data
		return server.AddBytes(data, hash), nil
	}
	item := database.DatabaseEngineItem{
		Name: names.Name, Version: 13,
		Title: text("Ex-Garupa"), Subtitle: engineSubtitle, Author: text("notgarupa"),
		Description: engineDescription,
		Tags:        []database.DatabaseTag{},
		Skin:        names.Skin, Background: names.Background, Effect: names.Effect, Particle: names.Particle,
	}
	var err error
	for _, field := range []struct {
		file string
		dst  *core.Srl
	}{
		{"EngineConfiguration", &item.Configuration},
		{"EnginePlayData", &item.PlayData},
		{"EngineWatchData", &item.WatchData},
		{"EnginePreviewData", &item.PreviewData},
		{"EngineTutorialData", &item.TutorialData},
	} {
		if *field.dst, err = read(field.file); err != nil {
			return "", nil, err
		}
	}
	if rom, err := read("EngineRom"); err == nil {
		item.ROM = &rom
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", nil, err
	}
	item.Thumbnail = server.AddBytes(engineThumbnailPNG, "")
	server.Engine.Items = append(server.Engine.Items, sonolusserver.EngineItemModel{DatabaseEngineItem: item})
	return item.Name, files, nil
}

func gzipJSON(value any) ([]byte, error) {
	payload, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var buffer bytes.Buffer
	writer, _ := gzip.NewWriterLevel(&buffer, gzip.BestCompression)
	if _, err := writer.Write(payload); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}
