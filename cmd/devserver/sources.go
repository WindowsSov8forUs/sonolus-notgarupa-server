package main

import (
	"net/http"

	"github.com/WindowsSov8forUs/sonolus-core-go/database"
	sonolusserver "github.com/WindowsSov8forUs/sonolus-server-go"
)

// Level sources, as GarupaEditor separates them: official charts, Bestdori
// community charts and the Ayachan test server, plus the levels uploaded
// from GarupaEditor (uploads.go). Each source is its own Sonolus server at
// its path (a player adds e.g. https://host/official; the uploads are at the
// root, https://host), with the shared resource packs and only that source's
// levels (content.go).

// levels is a level source. It lives as long as the process (catalogs,
// caches and their timers); install adds its levels to every Sonolus server
// that a content set builds for it.
type levels interface {
	install(server *sonolusserver.Sonolus)
	// routes adds the source's own routes (levels' covers, audio and data;
	// uploads), relative to the source's path, in front of the Sonolus
	// server.
	routes(mux *http.ServeMux)
}

type levelSource struct {
	key   string
	path  string // "" for the root
	title database.LocalizationText
}

var levelSources = []levelSource{
	{"official", "/official", localized("Official", "官方", "官方", "公式")},
	{"bestdori", "/bestdori", localized("Bestdori", "Bestdori", "Bestdori", "Bestdori")},
	{"test", "/test", localized("Test server", "测试服", "測試服", "テストサーバー")},
	{"notgarupa", "", localized("NotGarupa!", "NotGarupa!", "NotGarupa!", "NotGarupa!")},
}
