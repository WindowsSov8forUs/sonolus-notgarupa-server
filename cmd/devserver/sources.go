package main

import (
	"net/http"

	"github.com/WindowsSov8forUs/sonolus-core-go/database"
	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/notgarupa"
	sonolusserver "github.com/WindowsSov8forUs/sonolus-server-go"
)

// Level sources, as GarupaEditor separates them: official charts, Bestdori
// community charts and the Ayachan test server, plus the levels uploaded
// from GarupaEditor via the center server (notgarupa.go). Each source is its own Sonolus server at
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

var levelSources = func() []levelSource {
	out := make([]levelSource, len(notgarupa.Sources))
	for i, src := range notgarupa.Sources {
		out[i] = levelSource{
			key:   src.Key,
			path:  src.Path,
			title: localized(src.Title["en"], src.Title["zhs"], src.Title["zht"], src.Title["ja"]),
		}
	}
	return out
}()
