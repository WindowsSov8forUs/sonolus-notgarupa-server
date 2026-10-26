// Package bestdori reads the official song catalog and assets from Bestdori
// (https://bestdori.com) with a disk cache: the song and band lists, the
// per-song details, jackets, BGM, preview clips and the official BMS charts.
package bestdori

import (
	"strconv"
	"strings"
	"time"
)

// Servers are Bestdori's server indices, in the priority order used to
// resolve one value from per-server arrays (jp, en, tw, cn, kr).
var Servers = []string{"jp", "en", "tw", "cn", "kr"}

// LocaleServers maps Sonolus locales to the server whose text each shows.
var LocaleServers = map[string]int{"ja": 0, "en": 1, "zht": 2, "zhs": 3}

// PerServer is a per-server array (jp, en, tw, cn, kr); nil where absent.
type PerServer [5]*string

// First returns the first non-empty value in server priority order.
func (p PerServer) First() string {
	for _, v := range p {
		if v != nil && strings.TrimSpace(*v) != "" {
			return strings.TrimSpace(*v)
		}
	}
	return ""
}

// At returns the trimmed value of a server ("" when absent).
func (p PerServer) At(server int) string {
	if p[server] == nil {
		return ""
	}
	return strings.TrimSpace(*p[server])
}

// Localized is the value per Sonolus locale: the locale's server, else First.
func (p PerServer) Localized() map[string]string {
	out := map[string]string{}
	first := p.First()
	for locale, server := range LocaleServers {
		if v := p.At(server); v != "" {
			out[locale] = v
		} else {
			out[locale] = first
		}
	}
	return out
}

// Time parses a server's epoch-millisecond value (ok false when absent).
func (p PerServer) Time(server int) (time.Time, bool) {
	if p[server] == nil {
		return time.Time{}, false
	}
	ms, err := strconv.ParseInt(strings.TrimSpace(*p[server]), 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	return time.UnixMilli(ms), true
}

// Difficulty is one chart of a song.
type Difficulty struct {
	PlayLevel   int        `json:"playLevel"`
	PublishedAt *PerServer `json:"publishedAt,omitempty"` // a difficulty added after the song
}

// Song is an entry of songs/all.8.json.
type Song struct {
	Tag         string                `json:"tag"` // normal, anime, tie_up
	BandID      int                   `json:"bandId"`
	JacketImage []string              `json:"jacketImage"`
	MusicTitle  PerServer             `json:"musicTitle"`
	Phonetic    PerServer             `json:"phonetic"`
	Lyricist    PerServer             `json:"lyricist"`
	Composer    PerServer             `json:"composer"`
	Arranger    PerServer             `json:"arranger"`
	PublishedAt PerServer             `json:"publishedAt"`
	ClosedAt    PerServer             `json:"closedAt"`
	Difficulty  map[string]Difficulty `json:"difficulty"` // "0".."4"
	MusicVideos map[string]any        `json:"musicVideos,omitempty"`
	Length      float64               `json:"length"`
	Notes       map[string]int        `json:"notes"`
}

// Detail is a song's songs/{id}.json (the fields not in all.8).
type Detail struct {
	BgmFile string `json:"bgmFile"`
	Seq     int    `json:"seq"`
}

// Band is an entry of bands/all.1.json.
type Band struct {
	BandName PerServer `json:"bandName"`
}

// DifficultyNames are the chart names of difficulty keys 0..4.
var DifficultyNames = []string{"easy", "normal", "hard", "expert", "special"}

// Primary is the first server that released the song (-1: none).
func (s *Song) Primary() int {
	for i := range Servers {
		if s.PublishedAt[i] != nil {
			return i
		}
	}
	return -1
}

// Released reports whether the song is out on some server at now.
func (s *Song) Released(now time.Time) bool {
	for i := range Servers {
		if t, ok := s.PublishedAt.Time(i); ok && !t.After(now) {
			return true
		}
	}
	return false
}

// DifficultyAvailable reports whether difficulty key d is playable on some
// server where the song is released: a difficulty without its own
// publishedAt came with the song.
func (s *Song) DifficultyAvailable(d string, now time.Time) bool {
	diff, ok := s.Difficulty[d]
	if !ok {
		return false
	}
	for i := range Servers {
		t, ok := s.PublishedAt.Time(i)
		if !ok || t.After(now) {
			continue
		}
		if diff.PublishedAt == nil {
			return true
		}
		if dt, ok := diff.PublishedAt.Time(i); ok && !dt.After(now) {
			return true
		}
	}
	return false
}

// Full reports a full-length song: its title carries the [FULL] marker
// (fullwidth on tw), the same 7 songs as the game master's musicDataType.
func (s *Song) Full() bool {
	for _, v := range s.MusicTitle {
		if v != nil && (strings.HasPrefix(strings.TrimSpace(*v), "[FULL]") || strings.HasPrefix(strings.TrimSpace(*v), "[ＦＵＬＬ]")) {
			return true
		}
	}
	return false
}

// MainBands are the playable bands (bands/main.1.json), in the order of the
// original band filter.
var MainBands = []int{1, 2, 4, 5, 3, 21, 18, 45}
