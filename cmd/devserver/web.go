package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/WindowsSov8forUs/sonolus-core-go/core"
	"github.com/WindowsSov8forUs/sonolus-core-go/core/resource"
	coreserver "github.com/WindowsSov8forUs/sonolus-core-go/core/server"
	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/db"
)

//go:embed webdist/app.wasm.gz
var embeddedWasmGZ []byte

//go:embed webdist/wasm_exec.js
var embeddedWasmExec []byte

const shellFetchTimeout = 3 * time.Second

var itemKinds = []string{"levels", "skins", "backgrounds", "effects", "particles", "engines"}

var (
	wasmURL   = "/_web/app." + sha256Hex12(embeddedWasmGZ) + ".wasm"
	loaderURL = "/_web/wasm_exec." + sha256Hex12(embeddedWasmExec) + ".js"
)

func sha256Hex12(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:6])
}

type statusSource struct {
	Key  string `json:"key"`
	Path string `json:"path"`
}

type statusResponse struct {
	ServerVersion  string            `json:"serverVersion"`
	SonolusVersion string            `json:"sonolusVersion"`
	EngineVersion  string            `json:"engineVersion"`
	Packs          map[string]string `json:"packs"`
	UploadsEnabled bool              `json:"uploadsEnabled"`
	Sources        []statusSource    `json:"sources"`
}

type shellData struct {
	Lang        string
	Title       string
	OGTitle     string
	Description string
	OGURL       string
	OGImage     string
	NoIndex     bool
	Heading     string
	Subtitle    string
	Author      string
	ImageURL    string
	DeepLink    template.URL
	OpenLabel   string
	InstallText string
	InstallLink string
	LoadingText string
	ErrorPrefix string
	LoaderURL   string
	WasmURL     string
}

var shellTemplate = template.Must(template.New("shell").Parse(`<!doctype html>
<html lang="{{.Lang}}">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>{{.Title}}</title>
  <meta property="og:type" content="website" />
  <meta property="og:title" content="{{.OGTitle}}" />
  {{if .Description}}<meta property="og:description" content="{{.Description}}" />{{end}}
  {{if .OGURL}}<meta property="og:url" content="{{.OGURL}}" />{{end}}
  {{if .OGImage}}<meta property="og:image" content="{{.OGImage}}" />{{end}}
  {{if .NoIndex}}<meta name="robots" content="noindex" />{{end}}
  <style>
    :root { color-scheme: dark light; }
    * { box-sizing: border-box; }
    html, body { margin: 0; min-height: 100%; font-family: system-ui, -apple-system, "Segoe UI", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", "Noto Sans CJK SC", "Noto Sans CJK JP", Roboto, sans-serif; background: #0f1117; color: #f1f5f9; }
    @media (prefers-color-scheme: light) {
      html, body { background: #f8fafc; color: #0f172a; }
      #shell-card { background: #ffffff; border-color: #e2e8f0; }
      .shell-muted { color: #475569; }
    }
    #shell { min-height: 100vh; display: flex; align-items: center; justify-content: center; padding: 24px; }
    #shell-card { width: 100%; max-width: 520px; background: #181c26; border: 1px solid #262c3a; border-radius: 16px; padding: 24px; text-align: center; box-shadow: 0 12px 32px rgba(0, 0, 0, .2); }
    #shell-cover { width: 160px; height: 160px; object-fit: cover; border-radius: 12px; margin: 0 auto 16px; display: block; background: #262c3a; }
    #shell h1 { margin: 0 0 8px; font-size: 22px; line-height: 1.3; word-break: break-word; }
    .shell-muted { margin: 4px 0; font-size: 14px; color: #94a3b8; line-height: 1.5; word-break: break-word; }
    .shell-actions { margin-top: 20px; display: flex; flex-direction: column; gap: 10px; align-items: center; }
    .shell-btn { display: inline-flex; align-items: center; justify-content: center; min-height: 44px; padding: 0 22px; border-radius: 10px; background: #e11d48; color: #fff; text-decoration: none; font-weight: 600; font-size: 15px; }
    .shell-link { color: #60a5fa; text-decoration: none; font-size: 13px; }
    #shell-status { margin-top: 16px; font-size: 12px; color: #94a3b8; white-space: pre-wrap; }
  </style>
</head>
<body>
  <div id="shell">
    <main id="shell-card">
      {{if .ImageURL}}<img id="shell-cover" src="{{.ImageURL}}" alt="" />{{end}}
      <h1>{{.Heading}}</h1>
      {{if .Subtitle}}<p class="shell-muted">{{.Subtitle}}</p>{{end}}
      {{if .Author}}<p class="shell-muted">{{.Author}}</p>{{end}}
      {{if .Description}}<p class="shell-muted">{{.Description}}</p>{{end}}
      <div class="shell-actions">
        {{if .DeepLink}}<a class="shell-btn" href="{{.DeepLink}}">{{.OpenLabel}}</a>{{end}}
        <p class="shell-muted">{{.InstallText}} <a class="shell-link" href="https://sonolus.com" rel="noopener noreferrer">{{.InstallLink}}</a></p>
      </div>
      <div id="shell-status">{{.LoadingText}}</div>
    </main>
  </div>
  <script src="{{.LoaderURL}}"></script>
  <script>
    (function () {
      const go = new Go();
      const status = document.getElementById("shell-status");
      const showError = (err) => {
        if (status) status.textContent = {{.ErrorPrefix}} + err;
      };
      WebAssembly.instantiateStreaming(fetch("{{.WasmURL}}"), go.importObject)
        .then((res) => go.run(res.instance))
        .catch((err) => {
          fetch("{{.WasmURL}}")
            .then((r) => r.arrayBuffer())
            .then((buf) => WebAssembly.instantiate(buf, go.importObject))
            .then((res) => go.run(res.instance))
            .catch(() => showError(err));
        });
    })();
  </script>
</body>
</html>
`))

func registerWebRoutes(mux *http.ServeMux, s *site, u *uploads, sonolusVersion string) {
	mux.HandleFunc("GET "+wasmURL, serveWasm)
	mux.HandleFunc("GET "+loaderURL, serveWasmLoader)
	mux.HandleFunc("GET /_web/", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, r *http.Request) {
		serveStatus(w, s, u, sonolusVersion)
	})

	rootSource := findSource("notgarupa")
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		serveShell(w, r, s, u, rootSource, "", "")
	})
	for _, src := range levelSources {
		src := src
		if src.path != "" {
			mux.HandleFunc("GET "+src.path, func(w http.ResponseWriter, r *http.Request) {
				serveShell(w, r, s, u, src, "", "")
			})
			mux.HandleFunc("GET "+src.path+"/{$}", func(w http.ResponseWriter, r *http.Request) {
				target := src.path
				if r.URL.RawQuery != "" {
					target += "?" + r.URL.RawQuery
				}
				http.Redirect(w, r, target, http.StatusPermanentRedirect)
			})
		}
		for _, kind := range itemKinds {
			kind := kind
			mux.HandleFunc("GET "+src.path+"/"+kind+"/info", func(w http.ResponseWriter, r *http.Request) {
				serveShell(w, r, s, u, src, kind, "")
			})
			mux.HandleFunc("GET "+src.path+"/"+kind+"/list", func(w http.ResponseWriter, r *http.Request) {
				serveShell(w, r, s, u, src, kind, "")
			})
			mux.HandleFunc("GET "+src.path+"/"+kind+"/{name}", func(w http.ResponseWriter, r *http.Request) {
				serveShell(w, r, s, u, src, kind, r.PathValue("name"))
			})
		}
	}
}

func findSource(key string) levelSource {
	for _, src := range levelSources {
		if src.key == key {
			return src
		}
	}
	return levelSource{key: key, title: localized("NotGarupa!", "NotGarupa!", "NotGarupa!", "NotGarupa!")}
}

func serveWasm(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/wasm")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("Vary", "Accept-Encoding")
	if acceptsGzip(r.Header.Get("Accept-Encoding")) {
		w.Header().Set("Content-Encoding", "gzip")
		w.Write(embeddedWasmGZ)
		return
	}
	zr, err := gzip.NewReader(bytes.NewReader(embeddedWasmGZ))
	if err != nil {
		http.Error(w, "invalid embedded wasm", http.StatusInternalServerError)
		return
	}
	defer zr.Close()
	if _, err := io.Copy(w, zr); err != nil {
		log.Printf("web: gunzip wasm: %v", err)
	}
}

func serveWasmLoader(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Write(embeddedWasmExec)
}

func acceptsGzip(header string) bool {
	for part := range strings.SplitSeq(header, ",") {
		part = strings.TrimSpace(part)
		name, params, hasParams := strings.Cut(part, ";")
		if strings.TrimSpace(strings.ToLower(name)) != "gzip" {
			continue
		}
		if !hasParams {
			return true
		}
		q := 1.0
		for p := range strings.SplitSeq(params, ";") {
			k, v, ok := strings.Cut(strings.TrimSpace(p), "=")
			if ok && strings.EqualFold(strings.TrimSpace(k), "q") {
				if parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
					q = parsed
				}
			}
		}
		if q > 0 {
			return true
		}
	}
	return false
}

func serveStatus(w http.ResponseWriter, s *site, u *uploads, sonolusVersion string) {
	engineVersion := ""
	packs := map[string]string{}
	if cs := s.current.Load(); cs != nil {
		engineVersion = cs.config.EngineVersion
		for k, v := range cs.config.PackVersions {
			packs[k] = v
		}
	}
	sources := make([]statusSource, len(levelSources))
	for i, src := range levelSources {
		sources[i] = statusSource{Key: src.key, Path: src.path}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	json.NewEncoder(w).Encode(statusResponse{
		ServerVersion:  buildVersion,
		SonolusVersion: sonolusVersion,
		EngineVersion:  engineVersion,
		Packs:          packs,
		UploadsEnabled: u.enabled(),
		Sources:        sources,
	})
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

func resolveResourceURL(sourcePath, rawURL string) string {
	if rawURL == "" {
		return ""
	}
	if strings.HasPrefix(rawURL, "http://") || strings.HasPrefix(rawURL, "https://") {
		return rawURL
	}
	if strings.HasPrefix(rawURL, "/") && sourcePath != "" {
		return sourcePath + rawURL
	}
	return rawURL
}

func shellScheme(r *http.Request) string {
	if proto := r.Header.Get("X-Forwarded-Proto"); proto != "" {
		first, _, _ := strings.Cut(proto, ",")
		first = strings.ToLower(strings.TrimSpace(first))
		if first == "http" || first == "https" {
			return first
		}
	}
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

func deepLinkURL(host, path, rawQuery string) template.URL {
	if host == "" || strings.ContainsAny(host, "\"'<>\\ \t\r\n") {
		return ""
	}
	u := url.URL{Scheme: "sonolus", Host: host, Path: path, RawQuery: rawQuery}
	return template.URL(u.String())
}

func shellLocale(acceptLang string) string {
	bestLocale := "en"
	bestQ := -1.0
	for part := range strings.SplitSeq(acceptLang, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		tag, params, hasParams := strings.Cut(part, ";")
		tag = strings.ToLower(strings.TrimSpace(tag))
		q := 1.0
		if hasParams {
			for p := range strings.SplitSeq(params, ";") {
				k, v, ok := strings.Cut(strings.TrimSpace(p), "=")
				if ok && strings.EqualFold(strings.TrimSpace(k), "q") {
					if parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
						q = parsed
					}
				}
			}
		}
		if q <= 0 || q <= bestQ {
			continue
		}
		var mapped string
		switch {
		case strings.HasPrefix(tag, "zh-hant"), strings.HasPrefix(tag, "zh-tw"), strings.HasPrefix(tag, "zh-hk"), strings.HasPrefix(tag, "zh-mo"):
			mapped = "zht"
		case strings.HasPrefix(tag, "zh"):
			mapped = "zhs"
		case strings.HasPrefix(tag, "ja"):
			mapped = "ja"
		case strings.HasPrefix(tag, "en"):
			mapped = "en"
		default:
			continue
		}
		bestLocale = mapped
		bestQ = q
	}
	return bestLocale
}

func htmlLang(locale string) string {
	switch locale {
	case "zhs":
		return "zh-Hans"
	case "zht":
		return "zh-Hant"
	case "ja":
		return "ja"
	default:
		return "en"
	}
}

type shellText struct {
	open, install, installLink, loading, errPrefix string
}

func shellCopy(locale string) shellText {
	switch locale {
	case "zhs":
		return shellText{
			open:        "在 Sonolus 中打开",
			install:     "还没有安装 Sonolus？前往",
			installLink: "sonolus.com 下载",
			loading:     "正在加载页面…",
			errPrefix:   "页面脚本加载失败，仍可直接点击上方按钮在 Sonolus 中打开：",
		}
	case "zht":
		return shellText{
			open:        "在 Sonolus 中開啟",
			install:     "還沒有安裝 Sonolus？前往",
			installLink: "sonolus.com 下載",
			loading:     "正在載入頁面…",
			errPrefix:   "頁面腳本載入失敗，仍可直接點擊上方按鈕在 Sonolus 中開啟：",
		}
	case "ja":
		return shellText{
			open:        "Sonolus で開く",
			install:     "Sonolus をまだインストールしていない場合は",
			installLink: "sonolus.com からダウンロード",
			loading:     "ページを読み込んでいます…",
			errPrefix:   "スクリプトの読み込みに失敗しました。上のボタンから Sonolus で開けます：",
		}
	default:
		return shellText{
			open:        "Open in Sonolus",
			install:     "Don't have Sonolus installed? Get it at",
			installLink: "sonolus.com",
			loading:     "Loading page…",
			errPrefix:   "Failed to load the web app. You can still use the button above to open in Sonolus: ",
		}
	}
}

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

func sourceDisplayTitle(src levelSource, locale string) string {
	if t := src.title[locale]; t != "" {
		return string(t)
	}
	if t := src.title["en"]; t != "" {
		return string(t)
	}
	return "NotGarupa!"
}

func serveShell(w http.ResponseWriter, r *http.Request, s *site, u *uploads, src levelSource, kind, name string) {
	locale := shellLocale(r.Header.Get("Accept-Language"))
	copyText := shellCopy(locale)
	srcTitle := sourceDisplayTitle(src, locale)
	scheme := shellScheme(r)
	absURL := ""
	if r.Host != "" {
		absURL = (&url.URL{Scheme: scheme, Host: r.Host, Path: r.URL.Path, RawQuery: r.URL.RawQuery}).String()
	}

	data := shellData{
		Lang:        htmlLang(locale),
		Title:       srcTitle,
		OGTitle:     srcTitle,
		OGURL:       absURL,
		Heading:     srcTitle,
		DeepLink:    deepLinkURL(r.Host, r.URL.Path, r.URL.RawQuery),
		OpenLabel:   copyText.open,
		InstallText: copyText.install,
		InstallLink: copyText.installLink,
		LoadingText: copyText.loading,
		ErrorPrefix: copyText.errPrefix,
		LoaderURL:   loaderURL,
		WasmURL:     wasmURL,
	}

	if kind != "" && name != "" {
		if src.key == "notgarupa" && kind == "levels" {
			ctx, cancel := context.WithTimeout(r.Context(), shellFetchTimeout)
			defer cancel()
			l, err := u.lookupLevel(ctx, name)
			if errors.Is(err, db.ErrNotFound) {
				http.NotFound(w, r)
				return
			}
			if err != nil {
				log.Printf("web: lookup level %s: %v", name, err)
			} else {
				data.Title = l.Title + " · " + srcTitle
				data.OGTitle = l.Title
				data.Heading = l.Title
				data.Subtitle = l.Artists
				data.Author = l.Author
				data.Description = l.Description
				if data.Description == "" {
					data.Description = l.Artists
					if l.Author != "" {
						data.Description += " / " + l.Author
					}
				}
				if l.CoverFile != "" {
					data.ImageURL = resolveResourceURL(src.path, "/api/levels/"+l.ID+"/"+l.CoverFile)
				}
				data.NoIndex = l.Hidden
			}
		} else {
			meta, status := fetchItemMeta(r, s, src, kind, name, locale)
			if status == http.StatusNotFound {
				http.NotFound(w, r)
				return
			}
			if status == http.StatusOK {
				data.Title = meta.title + " · " + srcTitle
				data.OGTitle = meta.title
				data.Heading = meta.title
				data.Subtitle = meta.subtitle
				data.Author = meta.author
				data.Description = meta.description
				data.ImageURL = meta.imageURL
			}
		}
	}

	if data.ImageURL != "" {
		if strings.HasPrefix(data.ImageURL, "http://") || strings.HasPrefix(data.ImageURL, "https://") {
			data.OGImage = data.ImageURL
		} else if r.Host != "" && strings.HasPrefix(data.ImageURL, "/") {
			data.OGImage = scheme + "://" + r.Host + data.ImageURL
		}
	}

	var buf bytes.Buffer
	if err := shellTemplate.Execute(&buf, data); err != nil {
		log.Printf("web: render shell: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(buf.Bytes())
}

type itemMeta struct {
	title, subtitle, author, description, imageURL string
}

func fetchItemMeta(r *http.Request, s *site, src levelSource, kind, name, locale string) (itemMeta, int) {
	itemType := itemTypeForKind(kind)
	if itemType == "" {
		return itemMeta{}, http.StatusBadGateway
	}
	ctx, cancel := context.WithTimeout(r.Context(), shellFetchTimeout)
	defer cancel()

	target := src.path + "/sonolus/" + kind + "/" + url.PathEscape(name)
	if locale != "" {
		target += "?localization=" + url.QueryEscape(locale)
	}
	req := httptest.NewRequest(http.MethodGet, target, nil).WithContext(ctx)
	req.Host = r.Host

	type result struct {
		code int
		body []byte
	}
	ch := make(chan result, 1)
	go func() {
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		ch <- result{code: rec.Code, body: rec.Body.Bytes()}
	}()

	var res result
	select {
	case res = <-ch:
	case <-ctx.Done():
		return itemMeta{}, http.StatusGatewayTimeout
	}
	if res.code != http.StatusOK {
		return itemMeta{}, res.code
	}
	var details coreserver.ServerItemDetails[json.RawMessage]
	if err := json.Unmarshal(res.body, &details); err != nil {
		return itemMeta{}, http.StatusBadGateway
	}
	decoded, err := resource.DecodeItem(itemType, details.Item)
	if err != nil {
		return itemMeta{}, http.StatusBadGateway
	}
	meta := itemMeta{description: string(details.Description)}
	switch it := decoded.(type) {
	case resource.LevelItem:
		meta.title = string(it.Title)
		meta.subtitle = string(it.Artists)
		meta.author = it.Author
		meta.imageURL = resolveResourceURL(src.path, srlURL(it.Cover))
	case resource.SkinItem:
		meta.title = string(it.Title)
		meta.subtitle = string(it.Subtitle)
		meta.author = it.Author
		meta.imageURL = resolveResourceURL(src.path, srlURL(it.Thumbnail))
	case resource.BackgroundItem:
		meta.title = string(it.Title)
		meta.subtitle = string(it.Subtitle)
		meta.author = it.Author
		meta.imageURL = resolveResourceURL(src.path, srlURL(it.Thumbnail))
	case resource.EffectItem:
		meta.title = string(it.Title)
		meta.subtitle = string(it.Subtitle)
		meta.author = it.Author
		meta.imageURL = resolveResourceURL(src.path, srlURL(it.Thumbnail))
	case resource.ParticleItem:
		meta.title = string(it.Title)
		meta.subtitle = string(it.Subtitle)
		meta.author = it.Author
		meta.imageURL = resolveResourceURL(src.path, srlURL(it.Thumbnail))
	case resource.EngineItem:
		meta.title = string(it.Title)
		meta.subtitle = string(it.Subtitle)
		meta.author = it.Author
		meta.imageURL = resolveResourceURL(src.path, srlURL(it.Thumbnail))
	default:
		return itemMeta{}, http.StatusBadGateway
	}
	if meta.description == "" {
		meta.description = meta.subtitle
		if meta.author != "" {
			if meta.description != "" {
				meta.description += " / "
			}
			meta.description += meta.author
		}
	}
	return meta, http.StatusOK
}
