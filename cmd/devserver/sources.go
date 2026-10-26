package main

import (
	"github.com/WindowsSov8forUs/sonolus-core-go/database"
)

// Level sources, as GarupaEditor separates them: official charts, Bestdori
// community charts and the Ayachan test server. Each source is its own
// Sonolus server under /<key> (a player adds e.g. https://host/official),
// with the shared resource packs and only that source's levels (main.go).

type levelSource struct {
	key   string
	title database.LocalizationText
}

var levelSources = []levelSource{
	{"official", localized("Official", "官方", "官方", "公式")},
	{"bestdori", localized("Bestdori", "Bestdori", "Bestdori", "Bestdori")},
	{"test", localized("Test server", "测试服", "測試服", "テストサーバー")},
}
