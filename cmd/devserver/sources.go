package main

import (
	"net/http"

	"github.com/WindowsSov8forUs/sonolus-core-go/database"
	sonolusserver "github.com/WindowsSov8forUs/sonolus-server-go"
)

// Level sources, as GarupaEditor separates them: official charts, Bestdori
// community charts and the Ayachan test server. Each source is its own
// Sonolus server under /<key> (a player adds e.g. https://host/official),
// with the shared resource packs and only that source's levels (content.go).

// levels is a level source. It lives as long as the process (catalogs,
// caches and their timers); install adds its levels to every Sonolus server
// that a content set builds for it.
type levels interface {
	install(server *sonolusserver.Sonolus)
	// resourceRoute is the path prefix of the source's own resource routes
	// (levels' covers, audio and data), served by serveResource.
	resourceRoute() string
	serveResource(w http.ResponseWriter, r *http.Request)
}

type levelSource struct {
	key   string
	title database.LocalizationText
}

var levelSources = []levelSource{
	{"official", localized("Official", "官方", "官方", "公式")},
	{"bestdori", localized("Bestdori", "Bestdori", "Bestdori", "Bestdori")},
	{"test", localized("Test server", "测试服", "測試服", "テストサーバー")},
}
