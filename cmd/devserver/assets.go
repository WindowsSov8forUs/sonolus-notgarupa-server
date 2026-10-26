package main

import (
	_ "embed"
)

// officialBannerPNG is the /official server banner: a 6:1 strip (y 345–686)
// of the original's 9th anniversary key visual (text_end, 2048×1602, the last
// frame of the 10.x title animation in the APK's sharedassets0.assets) with
// the left and right 12% faded out, as the Sonolus server banner spec asks.
//
//go:embed assets/official-banner.png
var officialBannerPNG []byte

// bestdoriBannerPNG is the /bestdori server banner: Bestdori's Patreon banner
// (1600×400) cut to a 6:1 strip (y 73–339) around the logo and tagline, with
// the left and right 12% faded out.
//
//go:embed assets/bestdori-banner.png
var bestdoriBannerPNG []byte

// engineThumbnailPNG is the engine item's thumbnail, the same as every
// effect and particle item's: the game's 10.0 icon artwork without the logo
// (Gdp10.0icon_nologo.webp, 1024² scaled to 256² PNG; a copy of the
// generators' assets/thumbnail.png).
//
//go:embed assets/engine-thumbnail.png
var engineThumbnailPNG []byte

// defaultJacketPNG is the cover of a level without one: the
// game's own jacket for songs without one (musicjacket/none, 400×400, JP
// bundle from Bestdori: assets/jp/musicjacket/none_rip/
// assets-star-forassetbundle-startapp-musicjacket-none-jacket.png).
//
//go:embed assets/default-jacket.png
var defaultJacketPNG []byte
