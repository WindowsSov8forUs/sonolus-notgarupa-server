//go:build js && wasm

package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"syscall/js"
	"time"

	"github.com/WindowsSov8forUs/sonolus-core-go/core/resource"
	coreserver "github.com/WindowsSov8forUs/sonolus-core-go/core/server"
	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/internal/webshare"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
)

type palette struct {
	bg        s.Color
	card      s.Color
	cardHover s.Color
	border    s.Color
	muted     s.Color
	accent    s.Color
	badgeBg   s.Color
	badgeText s.Color
}

var appPalette = palette{
	bg:        s.Palette.Background,
	card:      s.Palette.Surface,
	cardHover: s.Palette.SurfaceHover,
	border:    s.Palette.Border,
	muted:     s.Palette.TextMuted,
	accent:    s.Hex("#e11d48"),
	badgeBg:   s.Hex("#e11d48").Alpha(0.16),
	badgeText: s.Hex("#f43f5e"),
}

type webApp struct {
	router      *ui.Router
	locale      *ui.Signal[string]
	winWidth    *ui.Signal[int]
	audio       *audioPlayer
	status      *ui.Signal[*webshare.StatusResponse]
	copiedKey   *ui.Signal[string]
	copyTimer   *time.Timer
	post        func(func())
	shellGone   bool
	resizeBound bool
	resizeFunc  js.Func
	lastLoc     string
}

func browserLocales() []string {
	nav := js.Global().Get("navigator")
	langs := nav.Get("languages")
	if langs.Type() == js.TypeObject && !langs.IsNull() {
		if n := langs.Length(); n > 0 {
			out := make([]string, n)
			for i := range n {
				out[i] = langs.Index(i).String()
			}
			return out
		}
	}
	if lang := nav.Get("language"); lang.Type() == js.TypeString {
		return []string{lang.String()}
	}
	return nil
}

func browserLocation() string {
	loc := js.Global().Get("location")
	return loc.Get("pathname").String() + loc.Get("search").String()
}

func browserOrigin() string {
	return js.Global().Get("location").Get("origin").String()
}

func browserHost() string {
	return js.Global().Get("location").Get("host").String()
}

func setDocumentLang(locale string) {
	js.Global().Get("document").Get("documentElement").Set("lang", webshare.HTMLLang(locale))
}

func removeShell() {
	if el := js.Global().Get("document").Call("getElementById", "shell"); !el.IsNull() && !el.IsUndefined() {
		el.Call("remove")
	}
}

func openDeepLink(target string) {
	if target == "" {
		return
	}
	js.Global().Get("location").Call("assign", target)
}

func levelsFromSections(sections []coreserver.ServerItemSection) []resource.LevelItem {
	var items []resource.LevelItem
	for _, sec := range sections {
		for _, raw := range sec.Items {
			if lv, ok := raw.(resource.LevelItem); ok {
				items = append(items, lv)
			}
		}
	}
	return items
}

func newWebApp() *webApp {
	initialLocale := webshare.MatchLocale(browserLocales()...)
	setDocumentLang(initialLocale)

	initialLoc := browserLocation()
	if initialLoc == "" {
		initialLoc = "/"
	}
	router := ui.NewRouter(initialLoc)
	router.HistoryMode = ui.HistoryPath
	router.Transition = ui.PageFade

	return &webApp{
		router:    router,
		locale:    ui.NewSignal(initialLocale),
		winWidth:  ui.NewSignal(js.Global().Get("innerWidth").Int()),
		audio:     newAudioPlayer(),
		status:    ui.NewSignal[*webshare.StatusResponse](nil),
		copiedKey: ui.NewSignal(""),
		lastLoc:   router.Location(),
	}
}

func (a *webApp) t() uiStrings { return stringsFor(a.locale.Get()) }

func (a *webApp) narrow() bool { return a.winWidth.Get() < 640 }

func (a *webApp) copyText(c *ui.Context, key, text string) {
	c.WriteClipboardThen(text, func(err error) {
		if a.copyTimer != nil {
			a.copyTimer.Stop()
		}
		if err != nil {
			a.copiedKey.Set("err:" + key)
		} else {
			a.copiedKey.Set(key)
		}
		a.copyTimer = time.AfterFunc(2*time.Second, func() {
			c.Post(func() {
				if a.copiedKey.Peek() == key || a.copiedKey.Peek() == "err:"+key {
					a.copiedKey.Set("")
				}
			})
		})
	})
}

func (a *webApp) copyButtonLabel(key, defaultLabel string) string {
	t := a.t()
	switch a.copiedKey.Get() {
	case key:
		return t.copied
	case "err:" + key:
		return t.copyFailed
	default:
		return defaultLabel
	}
}

func (a *webApp) bindRouteLoad(r *ui.Route, timeout time.Duration, prepare func() (key string, reset func(), run func(ctx context.Context, apply func(func())))) {
	c := ui.Current()
	var seq uint64
	var loadedKey string
	ui.Effect(func() {
		if !r.Active() {
			return
		}
		key, reset, run := prepare()
		if key == loadedKey {
			return
		}
		loadedKey = key
		if reset != nil {
			reset()
		}
		seq++
		mySeq := seq
		apply := func(fn func()) {
			c.Post(func() {
				if seq == mySeq {
					fn()
				}
			})
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			run(ctx, apply)
		}()
	})
}

func (a *webApp) asyncView(loaded, notFound *ui.Signal[bool], errSig *ui.Signal[string], retry func(), content func()) {
	ui.Show(func() bool { return !loaded.Get() }, func() {
		ui.Text(func() string { return a.t().loading }).Style(s.TextColor(appPalette.muted))
	}, func() {
		showErrAndContent := func() {
			ui.Show(func() bool { return errSig.Get() != "" }, func() {
				a.card(func() {
					ui.Text(func() string { return a.t().loadError + errSig.Get() }).Style(s.TextColor(appPalette.badgeText))
					if retry != nil {
						ui.Row().Children(func() {
							ui.Button(func() string { return a.t().retry }).OnClick(retry)
						})
					}
				})
			}, content)
		}
		if notFound == nil {
			showErrAndContent()
			return
		}
		ui.Show(notFound.Get, func() {
			a.card(func() {
				ui.Text("404").Style(s.FontSize(28), s.FontWeight(s.Bold))
				ui.Text(func() string { return a.t().notFound }).Style(s.TextColor(appPalette.muted))
				ui.Row().Children(func() {
					ui.PrimaryButton(func() string { return a.t().backHome }).OnClick(func() { a.router.Push("/") })
				})
			})
		}, showErrAndContent)
	})
}

func (a *webApp) view() {
	c := ui.Current()
	a.post = c.Post
	a.audio.setPost(c.Post)
	if !a.resizeBound {
		a.resizeBound = true
		a.resizeFunc = js.FuncOf(func(js.Value, []js.Value) any {
			width := js.Global().Get("innerWidth").Int()
			if a.post != nil {
				a.post(func() { a.winWidth.Set(width) })
			}
			return nil
		})
		js.Global().Call("addEventListener", "resize", a.resizeFunc)
	}
	if !a.shellGone {
		a.shellGone = true
		c.Post(removeShell)
	}
	ui.Effect(func() {
		setDocumentLang(a.locale.Get())
	})
	ui.Effect(func() {
		if title := a.router.Title(); title != "" {
			js.Global().Get("document").Set("title", title)
		}
	})
	ui.Effect(func() {
		loc := a.router.Location()
		if loc != a.lastLoc {
			a.lastLoc = loc
			a.audio.Stop()
		}
	})
	ui.Effect(func() {
		if a.status.Peek() != nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if st, err := fetchStatus(ctx); err == nil {
				c.Post(func() { a.status.Set(&st) })
			}
		}()
	})

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(appPalette.bg)).Children(func() {
		a.topBar()
		ui.Box().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
			a.router.View(a.routePage)
		})
	})
}

func (a *webApp) topBar() {
	ui.Row().Style(
		s.Width(s.Fill),
		s.Wrap(true),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(10),
		s.PaddingX(16),
		s.PaddingY(10),
		s.Background(appPalette.card),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(appPalette.border),
	).Children(func() {
		ui.Row().Style(s.Wrap(true), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text("NotGarupa!").Style(
				s.FontSize(17),
				s.FontWeight(s.Bold),
				s.TextColor(appPalette.accent),
				s.Cursor(s.CursorPointer),
				s.PaddingX(4),
			).OnClick(func() { a.router.Push("/") })

			for _, src := range webshare.Sources {
				src := src
				target := src.Path
				if target == "" {
					target = "/"
				}
				active := func() bool {
					p := a.router.Path()
					if src.Path == "" {
						return webshare.IsRootItemPath(p)
					}
					return p == src.Path || strings.HasPrefix(p, src.Path+"/")
				}
				ui.Button(func() string { return a.t().sources[src.Key] }).Style(
					s.FontSize(13),
					s.When(active, s.Background(appPalette.badgeBg), s.TextColor(appPalette.badgeText)),
				).OnClick(func() {
					a.router.Push(target)
				})
			}
		})

		ui.SelectNamed(a.locale, localeOrder, func(v string) string {
			if name, ok := localeNames[v]; ok {
				return name
			}
			return v
		}).Label("Language").Style(s.MinWidth(104))
	})
}

func (a *webApp) routePage(r *ui.Route) {
	if r.Match("/") {
		r.Title(func() string { return "NotGarupa!" })
		a.homePage(r)
		return
	}
	for _, src := range webshare.Sources {
		src := src
		if src.Path != "" && r.Match(src.Path) {
			r.Title(func() string { return a.t().sources[src.Key] })
			a.sourceHomePage(src, r)
			return
		}
		for _, kind := range webshare.ItemKinds {
			kind := kind
			base := src.Path + "/" + kind
			switch {
			case r.Match(base + "/info"):
				r.Title(func() string { return a.t().sources[src.Key] + " · " + a.t().kinds[kind] })
				if kind == "levels" {
					a.levelListPage(src, r, true)
				} else {
					a.resourceListPage(src, kind, r, true)
				}
				return
			case r.Match(base + "/list"):
				r.Title(func() string { return a.t().sources[src.Key] + " · " + a.t().kinds[kind] })
				if kind == "levels" {
					a.levelListPage(src, r, false)
				} else {
					a.resourceListPage(src, kind, r, false)
				}
				return
			case r.Match(base + "/{name}"):
				name := r.Param("name")
				r.Title(func() string { return name + " · " + a.t().sources[src.Key] })
				if kind == "levels" {
					a.levelDetailPage(src, name, r)
				} else {
					a.resourceDetailPage(src, kind, name, r)
				}
				return
			}
		}
	}
	r.Title(func() string { return "404 · NotGarupa!" })
	a.notFoundPage()
}

func (a *webApp) pageContainer(fn func()) {
	ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			ui.Column().Style(
				s.Width(s.Fill),
				s.MaxWidth(1120),
				s.Dynamic(func() s.Attr {
					if a.narrow() {
						return s.Of(s.Padding(12), s.Gap(14))
					}
					return s.Of(s.Padding(24), s.Gap(20))
				}),
			).Children(fn)
		})
	})
}

func (a *webApp) card(fn func()) ui.Element {
	return ui.Column().Style(
		s.Background(appPalette.card),
		s.BorderWidth(1),
		s.BorderColor(appPalette.border),
		s.Radius(12),
		s.Padding(16),
		s.Gap(10),
	).Children(fn)
}

func (a *webApp) badge(text string) ui.Element {
	return ui.Text(text).Style(
		s.FontSize(11),
		s.FontWeight(s.Semibold),
		s.TextColor(appPalette.badgeText),
		s.Background(appPalette.badgeBg),
		s.Radius(6),
		s.PaddingX(7),
		s.PaddingY(2),
	)
}

func (a *webApp) mutedTag(text string) ui.Element {
	return ui.Text(text).Style(
		s.FontSize(11),
		s.TextColor(appPalette.muted),
		s.BorderWidth(1),
		s.BorderColor(appPalette.border),
		s.Radius(6),
		s.PaddingX(6),
		s.PaddingY(2),
	)
}

func (a *webApp) bannerBox(rawURL string, h, radius float32) {
	if rawURL == "" {
		return
	}
	netimage.Image(rawURL, netimage.Options{
		Placeholder: appPalette.border,
		Fit:         ui.Cover,
		MaxSide:     1280,
	}).Style(s.Width(s.Fill), s.Height(h), s.Radius(radius), s.NoShrink(true))
}

func (a *webApp) imageBox(rawURL string, w, h, radius float32, fit ui.Fit) {
	if rawURL == "" {
		ui.Box().Style(s.Width(w), s.Height(h), s.Radius(radius), s.Background(appPalette.border), s.NoShrink(true))
		return
	}
	netimage.Image(rawURL, netimage.Options{
		Placeholder: appPalette.border,
		Fit:         fit,
		MaxSide:     int(max(w, h) * 2),
	}).Style(s.Width(w), s.Height(h), s.Radius(radius), s.NoShrink(true))
}

func (a *webApp) notFoundPage() {
	a.pageContainer(func() {
		a.card(func() {
			ui.Text("404").Style(s.FontSize(32), s.FontWeight(s.Bold))
			ui.Text(func() string { return a.t().notFound }).Style(s.TextColor(appPalette.muted))
			ui.Row().Children(func() {
				ui.PrimaryButton(func() string { return a.t().backHome }).OnClick(func() { a.router.Push("/") })
			})
		})
	})
}

func (a *webApp) previewButton(audioURL string, alignEnd bool) {
	if audioURL == "" {
		return
	}
	align := s.Start
	if alignEnd {
		align = s.End
	}
	ui.Column().Style(s.Align(align), s.Gap(2), s.NoShrink(true)).Children(func() {
		ui.Button(func() string {
			t := a.t()
			if a.audio.playingURL.Get() == audioURL {
				if a.audio.loading.Get() {
					return t.previewLoading
				}
				return t.stopPreview
			}
			return t.preview
		}).OnClick(func() {
			a.audio.Toggle(audioURL)
		})
		ui.Show(func() bool { return a.audio.failedURL.Get() == audioURL }, func() {
			ui.Text(func() string { return a.t().previewError }).Style(s.FontSize(11), s.TextColor(appPalette.badgeText))
		})
	})
}

func (a *webApp) installBanner() {
	ui.Row().Style(s.Wrap(true), s.Align(s.Center), s.Gap(6)).Children(func() {
		ui.Text(func() string { return a.t().installHint }).Style(s.FontSize(12), s.TextColor(appPalette.muted))
		ui.Link(func() string { return a.t().installLink }, "https://sonolus.com").Style(s.FontSize(12))
	})
}

type serverCardOpts struct {
	bannerHeight float32
	titleSize    float32
	titleWeight  s.Weight
	descSize     float32
	inGrid       bool
	browseLabel  func() string
	showResLabel bool
}

func (a *webApp) serverCard(c *ui.Context, src webshare.SourceSpec, infoSig *ui.Signal[*coreserver.ServerInfo], opts serverCardOpts) {
	cardStyle := []s.Attr{
		s.Background(appPalette.card),
		s.BorderWidth(1),
		s.BorderColor(appPalette.border),
		s.Radius(12),
		s.Padding(16),
		s.Gap(10),
		s.MinWidth(0),
	}
	if opts.inGrid {
		cardStyle = append(cardStyle, s.Grow(1), s.Width(s.Percent(50)))
	} else {
		cardStyle = append(cardStyle, s.Width(s.Fill))
	}
	ui.Column().Style(cardStyle...).Children(func() {
		ui.Show(func() bool {
			info := infoSig.Get()
			return info != nil && info.Banner != nil && webshare.SrlURL(*info.Banner) != ""
		}, func() {
			banner := ui.Untrack(func() string {
				if info := infoSig.Get(); info != nil && info.Banner != nil {
					return webshare.ResolveResourceURL(src.Path, webshare.SrlURL(*info.Banner))
				}
				return ""
			})
			a.bannerBox(banner, opts.bannerHeight, 8)
		})
		ui.Text(func() string {
			if info := infoSig.Get(); info != nil && info.Title != "" {
				return string(info.Title)
			}
			return a.t().sources[src.Key]
		}).Style(s.FontSize(opts.titleSize), s.FontWeight(opts.titleWeight))
		ui.Text(func() string {
			if info := infoSig.Get(); info != nil {
				return string(info.Description)
			}
			return ""
		}).Style(s.FontSize(opts.descSize), s.TextColor(appPalette.muted))

		if opts.inGrid {
			ui.Spacer()
		}

		addrPath := src.Path
		if addrPath == "" {
			addrPath = "/"
		}
		addr := browserOrigin() + addrPath
		deep := webshare.DeepLinkURL(browserHost(), addrPath, "")
		ui.Row().Style(s.Wrap(true), s.Gap(8)).Children(func() {
			ui.PrimaryButton(func() string { return a.t().addInSonolus }).OnClick(func() {
				openDeepLink(deep)
			})
			ui.Button(func() string {
				return a.copyButtonLabel("addr:"+src.Key, a.t().copyAddress)
			}).OnClick(func() {
				a.copyText(c, "addr:"+src.Key, addr)
			})
			ui.Button(opts.browseLabel).OnClick(func() {
				a.router.Push(src.Path + "/levels/list")
			})
		})
		ui.Row().Style(s.Wrap(true), s.Gap(opts.gapForResources())).Children(func() {
			if opts.showResLabel {
				ui.Text(func() string { return a.t().resourcesTitle + ":" }).Style(s.FontSize(12), s.TextColor(appPalette.muted))
			}
			for _, kind := range webshare.ItemKinds[1:] {
				kind := kind
				ui.Link(func() string { return a.t().kinds[kind] }, "").Style(s.FontSize(12)).OnClick(func() {
					a.router.Push(src.Path + "/" + kind + "/list")
				})
			}
		})
	})
}

func (o serverCardOpts) gapForResources() float32 {
	if o.showResLabel {
		return 10
	}
	return 6
}

func (a *webApp) latestLevelsSection(src webshare.SourceSpec, latest *ui.Signal[[]resource.LevelItem], loaded *ui.Signal[bool], errSig *ui.Signal[string], retry func()) {
	ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Width(s.Fill)).Children(func() {
		ui.Text(func() string { return a.t().latestLevels }).Style(s.FontSize(18), s.FontWeight(s.Semibold))
		ui.Button(func() string { return a.t().viewAll }).OnClick(func() {
			a.router.Push(src.Path + "/levels/list")
		})
	})
	a.asyncView(loaded, nil, errSig, retry, func() {
		ui.Show(func() bool { return len(latest.Get()) == 0 }, func() {
			a.card(func() {
				ui.Text(func() string { return a.t().noLevels }).Style(s.TextColor(appPalette.muted))
			})
		}, func() {
			ui.Column().Style(s.Gap(10), s.Width(s.Fill)).Children(func() {
				ui.For(latest, func(lv resource.LevelItem) string { return lv.Name }, func(lv resource.LevelItem) {
					a.levelRowCard(src, lv)
				})
			})
		})
	})
}

func (a *webApp) homePage(r *ui.Route) {
	c := ui.Current()
	infos := make(map[string]*ui.Signal[*coreserver.ServerInfo], len(webshare.Sources))
	for _, src := range webshare.Sources {
		infos[src.Key] = ui.NewSignal[*coreserver.ServerInfo](nil)
	}
	latest := ui.NewSignalFunc[[]resource.LevelItem](nil, nil)
	latestLoaded := ui.NewSignal(false)
	latestErr := ui.NewSignal("")
	retrySig := ui.NewSignal(0)

	a.bindRouteLoad(r, 15*time.Second, func() (string, func(), func(context.Context, func(func()))) {
		locale := a.locale.Get()
		retry := retrySig.Get()
		return fmt.Sprintf("%s\x00%d", locale, retry), nil, func(ctx context.Context, apply func(func())) {
			for _, src := range webshare.Sources {
				src := src
				sig := infos[src.Key]
				go func() {
					if info, err := fetchServerInfo(ctx, src.Path, locale); err == nil {
						apply(func() { sig.Set(&info) })
					}
				}()
			}
			info, err := fetchItemInfo(ctx, "", "levels", locale)
			apply(func() {
				if err != nil {
					latestErr.Set(err.Error())
					latestLoaded.Set(true)
					return
				}
				latestErr.Set("")
				latest.Set(levelsFromSections(info.Sections))
				latestLoaded.Set(true)
			})
		}
	})

	a.pageContainer(func() {
		a.card(func() {
			ui.Text(func() string { return a.t().heroTitle }).Style(s.FontSize(24), s.FontWeight(s.Bold))
			ui.Text(func() string { return a.t().heroSubtitle }).Style(s.FontSize(14), s.TextColor(appPalette.muted))
			a.installBanner()
		})

		ui.Text(func() string { return a.t().serversTitle }).Style(s.FontSize(18), s.FontWeight(s.Semibold))
		renderCard := func(src webshare.SourceSpec, inGrid bool) {
			a.serverCard(c, src, infos[src.Key], serverCardOpts{
				bannerHeight: 120,
				titleSize:    17,
				titleWeight:  s.Semibold,
				descSize:     13,
				inGrid:       inGrid,
				browseLabel:  func() string { return a.t().browseLevels },
			})
		}
		ui.Show(a.narrow, func() {
			ui.Column().Style(s.Gap(14), s.Width(s.Fill)).Children(func() {
				for _, src := range webshare.Sources {
					renderCard(src, false)
				}
			})
		}, func() {
			ui.Column().Style(s.Gap(14), s.Width(s.Fill)).Children(func() {
				for i := 0; i < len(webshare.Sources); i += 2 {
					ui.Row().Style(s.Gap(14), s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
						renderCard(webshare.Sources[i], true)
						if i+1 < len(webshare.Sources) {
							renderCard(webshare.Sources[i+1], true)
						}
					})
				}
			})
		})

		a.statusBar()
		a.latestLevelsSection(webshare.Sources[0], latest, latestLoaded, latestErr, func() {
			retrySig.Set(retrySig.Peek() + 1)
		})
	})
}

func (a *webApp) statusBar() {
	ui.Show(func() bool { return a.status.Get() != nil }, func() {
		a.card(func() {
			ui.Row().Style(s.Wrap(true), s.Gap(12), s.Align(s.Center)).Children(func() {
				muted := s.Of(s.FontSize(12), s.TextColor(appPalette.muted))
				ui.Text(func() string {
					if st := a.status.Get(); st != nil {
						return a.t().statusServer + ": " + st.ServerVersion
					}
					return ""
				}).Style(muted)
				ui.Text(func() string {
					if st := a.status.Get(); st != nil {
						return a.t().statusSonolus + ": " + st.SonolusVersion
					}
					return ""
				}).Style(muted)
				ui.Text(func() string {
					if st := a.status.Get(); st != nil {
						return a.t().statusEngine + ": " + st.EngineVersion
					}
					return ""
				}).Style(muted)
				ui.Text(func() string {
					st := a.status.Get()
					if st == nil {
						return ""
					}
					if len(st.Packs) == 0 {
						return a.t().statusPacks + ": -"
					}
					parts := make([]string, 0, len(st.Packs))
					for _, k := range []string{"skin", "background", "effect", "particle"} {
						if v, ok := st.Packs[k]; ok {
							parts = append(parts, k+"="+v)
						}
					}
					return a.t().statusPacks + ": " + strings.Join(parts, ", ")
				}).Style(muted)
				ui.Text(func() string {
					st := a.status.Get()
					if st == nil {
						return ""
					}
					if st.UploadsEnabled {
						return a.t().statusUploads + ": " + a.t().enabled
					}
					return a.t().statusUploads + ": " + a.t().disabled
				}).Style(muted)
			})
		})
	})
}

func (a *webApp) sourceHomePage(src webshare.SourceSpec, r *ui.Route) {
	c := ui.Current()
	infoSig := ui.NewSignal[*coreserver.ServerInfo](nil)
	latest := ui.NewSignalFunc[[]resource.LevelItem](nil, nil)
	loaded := ui.NewSignal(false)
	errSig := ui.NewSignal("")
	retrySig := ui.NewSignal(0)

	a.bindRouteLoad(r, 15*time.Second, func() (string, func(), func(context.Context, func(func()))) {
		locale := a.locale.Get()
		retry := retrySig.Get()
		return fmt.Sprintf("%s\x00%d", locale, retry), func() {
				loaded.Set(false)
			}, func(ctx context.Context, apply func(func())) {
				go func() {
					if info, err := fetchServerInfo(ctx, src.Path, locale); err == nil {
						apply(func() { infoSig.Set(&info) })
					}
				}()
				itemInfo, err := fetchItemInfo(ctx, src.Path, "levels", locale)
				apply(func() {
					if err != nil {
						errSig.Set(err.Error())
						loaded.Set(true)
						return
					}
					errSig.Set("")
					latest.Set(levelsFromSections(itemInfo.Sections))
					loaded.Set(true)
				})
			}
	})

	a.pageContainer(func() {
		a.serverCard(c, src, infoSig, serverCardOpts{
			bannerHeight: 160,
			titleSize:    22,
			titleWeight:  s.Bold,
			descSize:     14,
			browseLabel:  func() string { return a.t().viewAll },
			showResLabel: true,
		})
		a.latestLevelsSection(src, latest, loaded, errSig, func() {
			retrySig.Set(retrySig.Peek() + 1)
		})
	})
}

func (a *webApp) levelRowCard(src webshare.SourceSpec, lv resource.LevelItem) {
	coverURL := webshare.ResolveResourceURL(src.Path, webshare.SrlURL(lv.Cover))
	previewURL := levelPreviewURL(src.Path, lv)
	ui.Row().Style(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Gap(12),
		s.Padding(12),
		s.Radius(10),
		s.Background(appPalette.card),
		s.BorderWidth(1),
		s.BorderColor(appPalette.border),
		s.Hover(s.Background(appPalette.cardHover)),
		s.Cursor(s.CursorPointer),
	).OnClick(func() {
		a.router.Push(src.Path + "/levels/" + lv.Name)
	}).Children(func() {
		a.imageBox(coverURL, 64, 64, 8, ui.Cover)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			ui.Row().Style(s.Wrap(true), s.Align(s.Center), s.Gap(6)).Children(func() {
				a.badge(fmt.Sprintf("Lv.%g", lv.Rating))
				ui.Text(string(lv.Title)).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.MaxLines(1))
			})
			ui.Text(string(lv.Artists)+" · "+lv.Author).Style(s.FontSize(12), s.TextColor(appPalette.muted), s.MaxLines(1))
			if len(lv.Tags) > 0 {
				ui.Row().Style(s.Wrap(true), s.Gap(4)).Children(func() {
					for _, tag := range lv.Tags {
						if tag.Title != "" {
							a.mutedTag(string(tag.Title))
						}
					}
				})
			}
		})
		a.previewButton(previewURL, true)
	})
}

func (a *webApp) resourceRowCard(src webshare.SourceSpec, kind string, it webshare.ItemSummary) {
	thumbURL := webshare.ResolveResourceURL(src.Path, webshare.SrlURL(it.Thumbnail))
	ui.Row().Style(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Gap(12),
		s.Padding(12),
		s.Radius(10),
		s.Background(appPalette.card),
		s.BorderWidth(1),
		s.BorderColor(appPalette.border),
		s.Hover(s.Background(appPalette.cardHover)),
		s.Cursor(s.CursorPointer),
	).OnClick(func() {
		a.router.Push(src.Path + "/" + kind + "/" + it.Name)
	}).Children(func() {
		a.imageBox(thumbURL, 56, 56, 8, ui.Cover)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			ui.Text(it.Title).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.MaxLines(1))
			meta := it.Subtitle
			if it.Author != "" {
				if meta != "" {
					meta += " · "
				}
				meta += it.Author
			}
			ui.Text(meta).Style(s.FontSize(12), s.TextColor(appPalette.muted), s.MaxLines(1))
			if len(it.Tags) > 0 {
				ui.Row().Style(s.Wrap(true), s.Gap(4)).Children(func() {
					for _, tag := range it.Tags {
						if tag.Title != "" {
							a.mutedTag(string(tag.Title))
						}
					}
				})
			}
		})
	})
}

type searchState struct {
	forms      *ui.Signal[[]coreserver.ServerForm]
	formType   *ui.Signal[string]
	schemaVer  *ui.Signal[int]
	textVals   map[string]*ui.Signal[string]
	selectVals map[string]*ui.Signal[string]
	sliderVals map[string]*ui.Signal[float64]
	quickText  *ui.Signal[string]
}

func newSearchState() *searchState {
	return &searchState{
		forms:      ui.NewSignalFunc[[]coreserver.ServerForm](nil, nil),
		formType:   ui.NewSignal(""),
		schemaVer:  ui.NewSignal(0),
		textVals:   map[string]*ui.Signal[string]{},
		selectVals: map[string]*ui.Signal[string]{},
		sliderVals: map[string]*ui.Signal[float64]{},
		quickText:  ui.NewSignal(""),
	}
}

func (st *searchState) textSig(key, def string) *ui.Signal[string] {
	sig, ok := st.textVals[key]
	if !ok {
		sig = ui.NewSignal(def)
		st.textVals[key] = sig
	}
	return sig
}

func (st *searchState) selectSig(key, def string) *ui.Signal[string] {
	sig, ok := st.selectVals[key]
	if !ok {
		sig = ui.NewSignal(def)
		st.selectVals[key] = sig
	}
	return sig
}

func (st *searchState) sliderSig(key string, def float64) *ui.Signal[float64] {
	sig, ok := st.sliderVals[key]
	if !ok {
		sig = ui.NewSignal(def)
		st.sliderVals[key] = sig
	}
	return sig
}

func (st *searchState) syncFrom(forms []coreserver.ServerForm, formType string, opts map[string]string) {
	st.forms.Set(forms)
	selectedType := formType
	if selectedType == "" && len(forms) > 0 {
		selectedType = forms[0].Type
	}
	st.formType.Set(selectedType)
	if kw, ok := opts["keywords"]; ok {
		st.quickText.Set(kw)
	} else {
		st.quickText.Set("")
	}
	for _, f := range forms {
		for _, o := range f.Options {
			switch opt := o.(type) {
			case coreserver.ServerTextOption:
				val := opt.Def
				if v, ok := opts[opt.Query]; ok && f.Type == selectedType {
					val = v
				}
				st.textSig(opt.Query, opt.Def).Set(val)
			case coreserver.ServerSelectOption:
				val := opt.Def
				if v, ok := opts[opt.Query]; ok && f.Type == selectedType {
					val = v
				}
				st.selectSig(opt.Query, opt.Def).Set(val)
			case coreserver.ServerSliderOption:
				val := opt.Def
				if v, ok := opts[opt.Query]; ok && f.Type == selectedType {
					if parsed, err := strconv.ParseFloat(v, 64); err == nil {
						val = parsed
					}
				}
				st.sliderSig(opt.Query, opt.Def).Set(val)
			}
		}
	}
	st.schemaVer.Set(st.schemaVer.Peek() + 1)
}

func (st *searchState) collectQuery(page int) string {
	forms := st.forms.Peek()
	ft := st.formType.Peek()
	opts := map[string]string{}
	var activeForm *coreserver.ServerForm
	for i := range forms {
		if forms[i].Type == ft {
			activeForm = &forms[i]
			break
		}
	}
	if activeForm == nil {
		if kw := strings.TrimSpace(st.quickText.Peek()); kw != "" {
			opts["keywords"] = kw
		}
		return webshare.BuildListQuery("quick", opts, page)
	}
	for _, o := range activeForm.Options {
		switch opt := o.(type) {
		case coreserver.ServerTextOption:
			if v := strings.TrimSpace(st.textSig(opt.Query, opt.Def).Peek()); v != "" {
				opts[opt.Query] = v
			}
		case coreserver.ServerSelectOption:
			if v := st.selectSig(opt.Query, opt.Def).Peek(); v != "" && v != opt.Def {
				opts[opt.Query] = v
			}
		case coreserver.ServerSliderOption:
			v := st.sliderSig(opt.Query, opt.Def).Peek()
			if v != opt.Def {
				opts[opt.Query] = webshare.FormatSliderValue(v, opt.Step)
			}
		}
	}
	return webshare.BuildListQuery(activeForm.Type, opts, page)
}

func (a *webApp) renderSearchForm(st *searchState, onSubmit func(string), onReset func()) {
	a.card(func() {
		schemaList := func() []int { return []int{st.schemaVer.Get()} }
		ui.For(schemaList, func(v int) int { return v }, func(_ int) {
			forms := st.forms.Peek()
			if len(forms) == 0 {
				ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.TextInput(st.quickText).Search().Placeholder(func() string { return a.t().quickSearch }).OnSubmit(func() {
						onSubmit(st.collectQuery(0))
					}).Style(s.Grow(1), s.MinWidth(180))
					ui.PrimaryButton(func() string { return a.t().search }).OnClick(func() {
						onSubmit(st.collectQuery(0))
					})
					ui.Button(func() string { return a.t().reset }).OnClick(onReset)
				})
				return
			}
			ft := st.formType.Peek()
			if len(forms) > 1 {
				ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
					for _, f := range forms {
						f := f
						ui.Button(string(f.Title)).Style(
							s.When(func() bool { return st.formType.Get() == f.Type }, s.Background(appPalette.badgeBg), s.TextColor(appPalette.badgeText)),
						).OnClick(func() {
							st.formType.Set(f.Type)
							st.schemaVer.Set(st.schemaVer.Peek() + 1)
						})
					}
				})
			}
			var active *coreserver.ServerForm
			for i := range forms {
				if forms[i].Type == ft {
					active = &forms[i]
					break
				}
			}
			if active == nil {
				active = &forms[0]
			}
			ui.Row().Style(s.Wrap(true), s.Gap(12), s.Align(s.End)).Children(func() {
				for _, o := range active.Options {
					switch opt := o.(type) {
					case coreserver.ServerTextOption:
						sig := st.textSig(opt.Query, opt.Def)
						ui.Column().Style(s.Gap(4), s.MinWidth(180), s.Grow(1)).Children(func() {
							ui.Text(string(opt.Name)).Style(s.FontSize(12), s.TextColor(appPalette.muted))
							ui.TextInput(sig).Search().Placeholder(string(opt.Placeholder)).OnSubmit(func() {
								onSubmit(st.collectQuery(0))
							})
						})
					case coreserver.ServerSelectOption:
						sig := st.selectSig(opt.Query, opt.Def)
						vals := make([]string, 0, len(opt.Values))
						names := make(map[string]string, len(opt.Values))
						for _, v := range opt.Values {
							vals = append(vals, v.Name)
							names[v.Name] = string(v.Title)
						}
						ui.Column().Style(s.Gap(4), s.MinWidth(140)).Children(func() {
							ui.Text(string(opt.Name)).Style(s.FontSize(12), s.TextColor(appPalette.muted))
							ui.SelectNamed(sig, vals, func(v string) string {
								if n, ok := names[v]; ok {
									return n
								}
								return v
							}).Label(string(opt.Name))
						})
					case coreserver.ServerSliderOption:
						sig := st.sliderSig(opt.Query, opt.Def)
						lo, hi, step := opt.Min, opt.Max, opt.Step
						if hi < lo {
							hi = lo
						}
						unit := string(opt.Unit)
						ui.Column().Style(s.Gap(4), s.MinWidth(180)).Children(func() {
							ui.Row().Style(s.Justify(s.SpaceBetween), s.Width(s.Fill)).Children(func() {
								ui.Text(string(opt.Name)).Style(s.FontSize(12), s.TextColor(appPalette.muted))
								ui.Text(func() string {
									return webshare.FormatSliderValue(sig.Get(), step) + unit
								}).Style(s.FontSize(12), s.FontWeight(s.Semibold))
							})
							if hi > lo {
								if step > 0 {
									ui.StepSlider(sig, lo, hi, step).Label(string(opt.Name))
								} else {
									ui.Slider(sig, lo, hi).Label(string(opt.Name))
								}
							}
						})
					}
				}
			})
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.PrimaryButton(func() string { return a.t().search }).OnClick(func() {
					onSubmit(st.collectQuery(0))
				})
				ui.Button(func() string { return a.t().reset }).OnClick(onReset)
			})
		})
	})
}

type listPageConfig[T any] struct {
	extractInfo func([]coreserver.ServerItemSection) []T
	fetchList   func(ctx context.Context, rawQ, locale string) (listResult[T], error)
	keyOf       func(T) string
	renderRow   func(T)
	emptyText   func() string
	showAddBtn  bool
}

func itemListPage[T any](a *webApp, src webshare.SourceSpec, kind string, r *ui.Route, isInfo bool, cfg listPageConfig[T]) {
	ss := newSearchState()
	itemsSig := ui.NewSignalFunc[[]T](nil, nil)
	pageCountSig := ui.NewSignal(0)
	curPageSig := ui.NewSignal(0)
	loaded := ui.NewSignal(false)
	errSig := ui.NewSignal("")
	retrySig := ui.NewSignal(0)

	baseListPath := src.Path + "/" + kind + "/list"
	pushQuery := func(q string) {
		if q == "" {
			a.router.Push(baseListPath)
		} else {
			a.router.Push(baseListPath + "?" + q)
		}
	}

	a.bindRouteLoad(r, 20*time.Second, func() (string, func(), func(context.Context, func(func()))) {
		locale := a.locale.Get()
		rawQ := webshare.RawQueryOf(r.Location())
		retry := retrySig.Get()
		formType, opts, page := webshare.ParseListQuery(rawQ)
		return fmt.Sprintf("%s\x00%s\x00%d", locale, rawQ, retry), func() {
				curPageSig.Set(page)
				loaded.Set(false)
				errSig.Set("")
			}, func(ctx context.Context, apply func(func())) {
				if isInfo && rawQ == "" {
					info, err := fetchItemInfo(ctx, src.Path, kind, locale)
					apply(func() {
						if err != nil {
							errSig.Set(err.Error())
							loaded.Set(true)
							return
						}
						itemsSig.Set(cfg.extractInfo(info.Sections))
						pageCountSig.Set(1)
						ss.syncFrom(info.Searches, formType, opts)
						loaded.Set(true)
					})
					return
				}
				res, err := cfg.fetchList(ctx, rawQ, locale)
				apply(func() {
					if err != nil {
						errSig.Set(err.Error())
						loaded.Set(true)
						return
					}
					itemsSig.Set(res.Items)
					pageCountSig.Set(res.PageCount)
					ss.syncFrom(res.Searches, formType, opts)
					loaded.Set(true)
				})
			}
	})

	a.pageContainer(func() {
		ui.Row().Style(s.Wrap(true), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			ui.Text(func() string {
				return a.t().sources[src.Key] + " · " + a.t().kinds[kind]
			}).Style(s.FontSize(22), s.FontWeight(s.Bold))
			if cfg.showAddBtn {
				ui.Button(func() string { return a.t().addInSonolus }).OnClick(func() {
					target := src.Path
					if target == "" {
						target = "/"
					}
					openDeepLink(webshare.DeepLinkURL(browserHost(), target, ""))
				})
			}
		})

		a.renderSearchForm(ss, pushQuery, func() { pushQuery("") })

		a.asyncView(loaded, nil, errSig, func() { retrySig.Set(retrySig.Peek() + 1) }, func() {
			ui.Show(func() bool { return len(itemsSig.Get()) == 0 }, func() {
				a.card(func() {
					ui.Text(cfg.emptyText).Style(s.TextColor(appPalette.muted))
				})
			}, func() {
				ui.Column().Style(s.Gap(10), s.Width(s.Fill)).Children(func() {
					ui.For(itemsSig, cfg.keyOf, cfg.renderRow)
				})
			})
		})

		a.paginationBar(curPageSig, pageCountSig, func(nextPage int) {
			ft, opts, _ := webshare.ParseListQuery(webshare.RawQueryOf(r.Location()))
			pushQuery(webshare.BuildListQuery(ft, opts, nextPage))
		})
	})
}

func (a *webApp) levelListPage(src webshare.SourceSpec, r *ui.Route, isInfo bool) {
	itemListPage(a, src, "levels", r, isInfo, listPageConfig[resource.LevelItem]{
		extractInfo: levelsFromSections,
		fetchList: func(ctx context.Context, rawQ, locale string) (listResult[resource.LevelItem], error) {
			return fetchLevelList(ctx, src.Path, rawQ, locale)
		},
		keyOf:     func(lv resource.LevelItem) string { return lv.Name },
		renderRow: func(lv resource.LevelItem) { a.levelRowCard(src, lv) },
		emptyText: func() string {
			if src.Path == "" {
				return a.t().noLevels
			}
			return a.t().noItems
		},
		showAddBtn: true,
	})
}

func (a *webApp) resourceListPage(src webshare.SourceSpec, kind string, r *ui.Route, isInfo bool) {
	itemListPage(a, src, kind, r, isInfo, listPageConfig[webshare.ItemSummary]{
		extractInfo: func(sections []coreserver.ServerItemSection) []webshare.ItemSummary {
			var items []webshare.ItemSummary
			for _, sec := range sections {
				for _, raw := range sec.Items {
					if sum, err := webshare.SummarizeItem(raw); err == nil {
						items = append(items, sum)
					}
				}
			}
			return items
		},
		fetchList: func(ctx context.Context, rawQ, locale string) (listResult[webshare.ItemSummary], error) {
			return fetchResourceList(ctx, src.Path, kind, rawQ, locale)
		},
		keyOf:     func(it webshare.ItemSummary) string { return it.Name },
		renderRow: func(it webshare.ItemSummary) { a.resourceRowCard(src, kind, it) },
		emptyText: func() string { return a.t().noItems },
	})
}

func (a *webApp) paginationBar(curPage, pageCount *ui.Signal[int], goPage func(int)) {
	ui.Show(func() bool { return pageCount.Get() > 1 }, func() {
		ui.Row().Style(s.Align(s.Center), s.Justify(s.Center), s.Gap(12), s.PaddingY(8)).Children(func() {
			ui.Button(func() string { return a.t().prev }).Disabled(func() bool {
				return curPage.Get() <= 0
			}).OnClick(func() {
				goPage(curPage.Get() - 1)
			})
			ui.Text(func() string {
				return fmt.Sprintf(a.t().pageFmt, curPage.Get()+1, pageCount.Get())
			}).Style(s.FontSize(13), s.TextColor(appPalette.muted))
			ui.Button(func() string { return a.t().next }).Disabled(func() bool {
				return curPage.Get()+1 >= pageCount.Get()
			}).OnClick(func() {
				goPage(curPage.Get() + 1)
			})
		})
	})
}

func (a *webApp) levelDetailPage(src webshare.SourceSpec, name string, r *ui.Route) {
	c := ui.Current()
	detailSig := ui.NewSignal[*coreserver.ServerItemDetails[resource.LevelItem]](nil)
	loaded := ui.NewSignal(false)
	notFound := ui.NewSignal(false)
	errSig := ui.NewSignal("")
	retrySig := ui.NewSignal(0)

	r.Title(func() string {
		if d := detailSig.Get(); d != nil && d.Item.Title != "" {
			return string(d.Item.Title) + " · " + a.t().sources[src.Key]
		}
		return name + " · " + a.t().sources[src.Key]
	})

	a.bindRouteLoad(r, 20*time.Second, func() (string, func(), func(context.Context, func(func()))) {
		locale := a.locale.Get()
		retry := retrySig.Get()
		return fmt.Sprintf("%s\x00%d", locale, retry), func() {
				loaded.Set(false)
				notFound.Set(false)
				errSig.Set("")
			}, func(ctx context.Context, apply func(func())) {
				d, err := fetchLevelDetails(ctx, src.Path, name, locale)
				apply(func() {
					if errors.Is(err, errHTTPNotFound) {
						notFound.Set(true)
						loaded.Set(true)
						return
					}
					if err != nil {
						errSig.Set(err.Error())
						loaded.Set(true)
						return
					}
					detailSig.Set(&d)
					loaded.Set(true)
				})
			}
	})

	path := src.Path + "/levels/" + name
	deep := webshare.DeepLinkURL(browserHost(), path, "")
	share := browserOrigin() + path

	a.pageContainer(func() {
		a.asyncView(loaded, notFound, errSig, func() { retrySig.Set(retrySig.Peek() + 1) }, func() {
			d := detailSig.Peek()
			if d == nil {
				return
			}
			lv := d.Item
			coverURL := webshare.ResolveResourceURL(src.Path, webshare.SrlURL(lv.Cover))
			previewURL := levelPreviewURL(src.Path, lv)

			a.card(func() {
				ui.Row().Style(s.Wrap(true), s.Gap(20), s.Align(s.Start)).Children(func() {
					a.imageBox(coverURL, 200, 200, 12, ui.Cover)
					ui.Column().Style(s.Grow(1), s.MinWidth(220), s.Gap(10)).Children(func() {
						ui.Row().Style(s.Wrap(true), s.Align(s.Center), s.Gap(8)).Children(func() {
							a.badge(fmt.Sprintf("%s %g", a.t().rating, lv.Rating))
							ui.Text(a.t().sources[src.Key]).Style(s.FontSize(12), s.TextColor(appPalette.muted))
						})
						ui.Text(string(lv.Title)).Style(s.FontSize(24), s.FontWeight(s.Bold))
						ui.Text(func() string { return a.t().artists + ": " + string(lv.Artists) }).Style(s.FontSize(14), s.TextColor(appPalette.muted))
						ui.Text(func() string { return a.t().author + ": " + lv.Author }).Style(s.FontSize(14), s.TextColor(appPalette.muted))
						if len(lv.Tags) > 0 {
							ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
								for _, tag := range lv.Tags {
									if tag.Title != "" {
										a.mutedTag(string(tag.Title))
									}
								}
							})
						}
						ui.Row().Style(s.Wrap(true), s.Gap(8), s.PaddingTop(4), s.Align(s.Start)).Children(func() {
							ui.PrimaryButton(func() string { return a.t().openInSonolus }).OnClick(func() {
								openDeepLink(deep)
							})
							a.previewButton(previewURL, false)
							ui.Button(func() string {
								return a.copyButtonLabel("share:"+path, a.t().copyLink)
							}).OnClick(func() {
								a.copyText(c, "share:"+path, share)
							})
						})
						a.installBanner()
					})
				})
				if d.Description != "" {
					ui.Divider()
					ui.Text(func() string { return a.t().description }).Style(s.FontSize(13), s.FontWeight(s.Semibold))
					ui.Text(string(d.Description)).Style(s.FontSize(14), s.TextColor(appPalette.muted))
				}
			})

			for _, sec := range d.Sections {
				if len(sec.Items) == 0 {
					continue
				}
				secTitle := string(sec.Title)
				ui.Column().Style(s.Gap(10), s.Width(s.Fill)).Children(func() {
					ui.Text(secTitle).Style(s.FontSize(18), s.FontWeight(s.Semibold))
					for _, raw := range sec.Items {
						if other, ok := raw.(resource.LevelItem); ok {
							a.levelRowCard(src, other)
						}
					}
				})
			}
		})
	})
}

func (a *webApp) resourceDetailPage(src webshare.SourceSpec, kind, name string, r *ui.Route) {
	c := ui.Current()
	detailSig := ui.NewSignal[*resourceDetailsResult](nil)
	loaded := ui.NewSignal(false)
	notFound := ui.NewSignal(false)
	errSig := ui.NewSignal("")
	retrySig := ui.NewSignal(0)

	r.Title(func() string {
		if d := detailSig.Get(); d != nil && d.Item.Title != "" {
			return d.Item.Title + " · " + a.t().sources[src.Key]
		}
		return name + " · " + a.t().sources[src.Key]
	})

	a.bindRouteLoad(r, 20*time.Second, func() (string, func(), func(context.Context, func(func()))) {
		locale := a.locale.Get()
		retry := retrySig.Get()
		return fmt.Sprintf("%s\x00%d", locale, retry), func() {
				loaded.Set(false)
				notFound.Set(false)
				errSig.Set("")
			}, func(ctx context.Context, apply func(func())) {
				d, err := fetchResourceDetails(ctx, src.Path, kind, name, locale)
				apply(func() {
					if errors.Is(err, errHTTPNotFound) {
						notFound.Set(true)
						loaded.Set(true)
						return
					}
					if err != nil {
						errSig.Set(err.Error())
						loaded.Set(true)
						return
					}
					detailSig.Set(&d)
					loaded.Set(true)
				})
			}
	})

	path := src.Path + "/" + kind + "/" + name
	deep := webshare.DeepLinkURL(browserHost(), path, "")
	share := browserOrigin() + path

	a.pageContainer(func() {
		a.asyncView(loaded, notFound, errSig, func() { retrySig.Set(retrySig.Peek() + 1) }, func() {
			d := detailSig.Peek()
			if d == nil {
				return
			}
			it := d.Item
			thumbURL := webshare.ResolveResourceURL(src.Path, webshare.SrlURL(it.Thumbnail))
			a.card(func() {
				ui.Row().Style(s.Wrap(true), s.Gap(20), s.Align(s.Start)).Children(func() {
					a.imageBox(thumbURL, 160, 160, 12, ui.Cover)
					ui.Column().Style(s.Grow(1), s.MinWidth(220), s.Gap(10)).Children(func() {
						ui.Text(func() string {
							return a.t().sources[src.Key] + " · " + a.t().kinds[kind]
						}).Style(s.FontSize(12), s.TextColor(appPalette.muted))
						ui.Text(it.Title).Style(s.FontSize(24), s.FontWeight(s.Bold))
						if it.Subtitle != "" {
							ui.Text(it.Subtitle).Style(s.FontSize(14), s.TextColor(appPalette.muted))
						}
						if it.Author != "" {
							ui.Text(func() string { return a.t().author + ": " + it.Author }).Style(s.FontSize(14), s.TextColor(appPalette.muted))
						}
						if len(it.Tags) > 0 {
							ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
								for _, tag := range it.Tags {
									if tag.Title != "" {
										a.mutedTag(string(tag.Title))
									}
								}
							})
						}
						ui.Row().Style(s.Wrap(true), s.Gap(8), s.PaddingTop(4)).Children(func() {
							ui.PrimaryButton(func() string { return a.t().openInSonolus }).OnClick(func() {
								openDeepLink(deep)
							})
							ui.Button(func() string {
								return a.copyButtonLabel("share:"+path, a.t().copyLink)
							}).OnClick(func() {
								a.copyText(c, "share:"+path, share)
							})
						})
						a.installBanner()
					})
				})
				if d.Description != "" {
					ui.Divider()
					ui.Text(func() string { return a.t().description }).Style(s.FontSize(13), s.FontWeight(s.Semibold))
					ui.Text(d.Description).Style(s.FontSize(14), s.TextColor(appPalette.muted))
				}
			})
		})
	})
}

func main() {
	app := newWebApp()
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title:   "NotGarupa!",
			Width:   1120,
			Height:  760,
			Content: ui.View(app.view),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
