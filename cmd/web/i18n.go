//go:build js && wasm

package main

type uiStrings struct {
	home           string
	sources        map[string]string
	kinds          map[string]string
	heroTitle      string
	heroSubtitle   string
	openInSonolus  string
	addInSonolus   string
	copyLink       string
	copyAddress    string
	copied         string
	copyFailed     string
	browseLevels   string
	viewAll        string
	search         string
	reset          string
	preview        string
	stopPreview    string
	previewLoading string
	previewError   string
	prev           string
	next           string
	backHome       string
	retry          string
	loading        string
	noLevels       string
	noItems        string
	loadError      string
	notFound       string
	installHint    string
	installLink    string
	statusServer   string
	statusSonolus  string
	statusEngine   string
	statusPacks    string
	statusUploads  string
	enabled        string
	disabled       string
	rating         string
	artists        string
	author         string
	tags           string
	description    string
	latestLevels   string
	serversTitle   string
	resourcesTitle string
	pageFmt        string
	quickSearch    string
	allLabel       string
}

func stringsFor(locale string) uiStrings {
	switch locale {
	case "zhs":
		return uiStrings{
			home: "首页",
			sources: map[string]string{
				"notgarupa": "NotGarupa!",
				"official":  "官方",
				"bestdori":  "Bestdori",
				"test":      "测试服",
			},
			kinds: map[string]string{
				"levels":      "关卡",
				"skins":       "皮肤",
				"backgrounds": "背景",
				"effects":     "音效",
				"particles":   "粒子",
				"engines":     "引擎",
			},
			heroTitle:      "NotGarupa! Sonolus 服务器",
			heroSubtitle:   "浏览官方谱面、Bestdori 社区谱面、测试服上传与 GarupaEditor 谱面，一键在 Sonolus 中打开游玩。",
			openInSonolus:  "在 Sonolus 中打开",
			addInSonolus:   "在 Sonolus 中添加",
			copyLink:       "复制分享链接",
			copyAddress:    "复制地址",
			copied:         "已复制",
			copyFailed:     "复制失败",
			browseLevels:   "浏览关卡",
			viewAll:        "全部关卡",
			search:         "搜索",
			reset:          "重置",
			preview:        "试听",
			stopPreview:    "停止试听",
			previewLoading: "缓冲中…",
			previewError:   "音频试听失败",
			prev:           "上一页",
			next:           "下一页",
			backHome:       "返回首页",
			retry:          "重试",
			loading:        "加载中…",
			noLevels:       "暂时还没有上传的关卡。",
			noItems:        "没有找到匹配的条目。",
			loadError:      "加载失败：",
			notFound:       "页面不存在。",
			installHint:    "还没有安装 Sonolus？前往",
			installLink:    "sonolus.com 下载",
			statusServer:   "服务器",
			statusSonolus:  "Sonolus",
			statusEngine:   "引擎",
			statusPacks:    "资源包",
			statusUploads:  "上传",
			enabled:        "已开启",
			disabled:       "未开启",
			rating:         "等级",
			artists:        "艺术家",
			author:         "作者",
			tags:           "标签",
			description:    "简介",
			latestLevels:   "最新关卡",
			serversTitle:   "服务器列表",
			resourcesTitle: "资源浏览",
			pageFmt:        "第 %d / %d 页",
			quickSearch:    "快捷搜索",
			allLabel:       "全部",
		}
	case "zht":
		return uiStrings{
			home: "首頁",
			sources: map[string]string{
				"notgarupa": "NotGarupa!",
				"official":  "官方",
				"bestdori":  "Bestdori",
				"test":      "測試服",
			},
			kinds: map[string]string{
				"levels":      "關卡",
				"skins":       "皮膚",
				"backgrounds": "背景",
				"effects":     "音效",
				"particles":   "粒子",
				"engines":     "引擎",
			},
			heroTitle:      "NotGarupa! Sonolus 伺服器",
			heroSubtitle:   "瀏覽官方譜面、Bestdori 社群譜面、測試服上傳與 GarupaEditor 譜面，一鍵在 Sonolus 中開啟遊玩。",
			openInSonolus:  "在 Sonolus 中開啟",
			addInSonolus:   "在 Sonolus 中加入",
			copyLink:       "複製分享連結",
			copyAddress:    "複製位址",
			copied:         "已複製",
			copyFailed:     "複製失敗",
			browseLevels:   "瀏覽關卡",
			viewAll:        "全部關卡",
			search:         "搜尋",
			reset:          "重設",
			preview:        "試聽",
			stopPreview:    "停止試聽",
			previewLoading: "緩衝中…",
			previewError:   "音訊試聽失敗",
			prev:           "上一頁",
			next:           "下一頁",
			backHome:       "返回首頁",
			retry:          "重試",
			loading:        "載入中…",
			noLevels:       "暫時還沒有上傳的關卡。",
			noItems:        "沒有找到符合的項目。",
			loadError:      "載入失敗：",
			notFound:       "頁面不存在。",
			installHint:    "還沒有安裝 Sonolus？前往",
			installLink:    "sonolus.com 下載",
			statusServer:   "伺服器",
			statusSonolus:  "Sonolus",
			statusEngine:   "引擎",
			statusPacks:    "資源包",
			statusUploads:  "上傳",
			enabled:        "已開啟",
			disabled:       "未開啟",
			rating:         "等級",
			artists:        "藝術家",
			author:         "作者",
			tags:           "標籤",
			description:    "簡介",
			latestLevels:   "最新關卡",
			serversTitle:   "伺服器列表",
			resourcesTitle: "資源瀏覽",
			pageFmt:        "第 %d / %d 頁",
			quickSearch:    "快速搜尋",
			allLabel:       "全部",
		}
	case "ja":
		return uiStrings{
			home: "ホーム",
			sources: map[string]string{
				"notgarupa": "NotGarupa!",
				"official":  "公式",
				"bestdori":  "Bestdori",
				"test":      "テストサーバー",
			},
			kinds: map[string]string{
				"levels":      "譜面",
				"skins":       "スキン",
				"backgrounds": "背景",
				"effects":     "SE",
				"particles":   "パーティクル",
				"engines":     "エンジン",
			},
			heroTitle:      "NotGarupa! Sonolus サーバー",
			heroSubtitle:   "公式譜面、Bestdori コミュニティ譜面、テストサーバー、GarupaEditor アップロード譜面を閲覧し、Sonolus で直接開けます。",
			openInSonolus:  "Sonolus で開く",
			addInSonolus:   "Sonolus に追加",
			copyLink:       "リンクをコピー",
			copyAddress:    "アドレスをコピー",
			copied:         "コピーしました",
			copyFailed:     "コピー失敗",
			browseLevels:   "譜面を見る",
			viewAll:        "すべて見る",
			search:         "検索",
			reset:          "リセット",
			preview:        "試聴",
			stopPreview:    "停止",
			previewLoading: "読み込み中…",
			previewError:   "音声の再生に失敗しました",
			prev:           "前へ",
			next:           "次へ",
			backHome:       "ホームへ戻る",
			retry:          "再試行",
			loading:        "読み込み中…",
			noLevels:       "アップロードされた譜面はまだありません。",
			noItems:        "一致する項目はありません。",
			loadError:      "読み込みエラー：",
			notFound:       "ページが見つかりません。",
			installHint:    "Sonolus をまだインストールしていない場合は",
			installLink:    "sonolus.com からダウンロード",
			statusServer:   "サーバー",
			statusSonolus:  "Sonolus",
			statusEngine:   "エンジン",
			statusPacks:    "パック",
			statusUploads:  "投稿",
			enabled:        "有効",
			disabled:       "無効",
			rating:         "レベル",
			artists:        "アーティスト",
			author:         "作者",
			tags:           "タグ",
			description:    "説明",
			latestLevels:   "最新譜面",
			serversTitle:   "サーバー一覧",
			resourcesTitle: "リソース",
			pageFmt:        "%d / %d ページ",
			quickSearch:    "クイック検索",
			allLabel:       "すべて",
		}
	default:
		return uiStrings{
			home: "Home",
			sources: map[string]string{
				"notgarupa": "NotGarupa!",
				"official":  "Official",
				"bestdori":  "Bestdori",
				"test":      "Test server",
			},
			kinds: map[string]string{
				"levels":      "Levels",
				"skins":       "Skins",
				"backgrounds": "Backgrounds",
				"effects":     "Effects",
				"particles":   "Particles",
				"engines":     "Engines",
			},
			heroTitle:      "NotGarupa! Sonolus Servers",
			heroSubtitle:   "Browse official charts, Bestdori community charts, test server uploads, and GarupaEditor levels, and open them directly in Sonolus.",
			openInSonolus:  "Open in Sonolus",
			addInSonolus:   "Add in Sonolus",
			copyLink:       "Copy share link",
			copyAddress:    "Copy address",
			copied:         "Copied",
			copyFailed:     "Copy failed",
			browseLevels:   "Browse levels",
			viewAll:        "All levels",
			search:         "Search",
			reset:          "Reset",
			preview:        "Preview",
			stopPreview:    "Stop",
			previewLoading: "Loading…",
			previewError:   "Audio preview failed",
			prev:           "Prev",
			next:           "Next",
			backHome:       "Back home",
			retry:          "Retry",
			loading:        "Loading…",
			noLevels:       "No uploaded levels yet.",
			noItems:        "No matching items found.",
			loadError:      "Failed to load: ",
			notFound:       "Page not found.",
			installHint:    "Don't have Sonolus installed? Get it at",
			installLink:    "sonolus.com",
			statusServer:   "Server",
			statusSonolus:  "Sonolus",
			statusEngine:   "Engine",
			statusPacks:    "Packs",
			statusUploads:  "Uploads",
			enabled:        "Enabled",
			disabled:       "Disabled",
			rating:         "Rating",
			artists:        "Artists",
			author:         "Author",
			tags:           "Tags",
			description:    "Description",
			latestLevels:   "Latest levels",
			serversTitle:   "Servers",
			resourcesTitle: "Resources",
			pageFmt:        "Page %d / %d",
			quickSearch:    "Quick search",
			allLabel:       "All",
		}
	}
}

var localeNames = map[string]string{
	"en":  "English",
	"zhs": "简体中文",
	"zht": "繁體中文",
	"ja":  "日本語",
}

var localeOrder = []string{"zhs", "zht", "ja", "en"}
