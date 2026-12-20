package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/bestdori"
	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/db"
	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/internal/webshare"
	sonolusserver "github.com/WindowsSov8forUs/sonolus-server-go"
)

func loadTestSite(t *testing.T) *site {
	t.Helper()
	dir := t.TempDir()
	pack := filepath.Join(dir, "pack")
	writePack(t, pack, "A")
	dist := filepath.Join(dir, "engine")
	writeEngine(t, dist, "cfg", "A")
	s := testSite()
	if err := s.load(contentConfig{
		Dist:          dist,
		Resources:     filepath.Join(dist, "resources.json"),
		Packs:         []string{pack},
		EngineVersion: "local",
		PackVersions:  map[string]string{},
	}); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestWebRoutesAnd404s(t *testing.T) {
	s := loadTestSite(t)
	mux := newMux(s, &uploads{}, "1.1.4")

	// Home and subserver literal routes
	for _, p := range []string{"/", "/official", "/bestdori", "/test"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://example.com"+p, nil))
		if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
			t.Errorf("GET %s: %d %q", p, w.Code, w.Header().Get("Content-Type"))
		}
		if cc := w.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Errorf("GET %s: Cache-Control=%q, want no-cache", p, cc)
		}
	}

	// Trailing slash on subserver redirects 308 preserving query
	for _, p := range []string{"/official", "/bestdori", "/test"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://example.com"+p+"/?foo=bar", nil))
		if w.Code != http.StatusPermanentRedirect || w.Header().Get("Location") != p+"?foo=bar" {
			t.Errorf("GET %s/?foo=bar: %d Location=%q", p, w.Code, w.Header().Get("Location"))
		}
	}

	// All 6 item kinds across all 4 sources: info, list, and existing engine detail
	for _, src := range levelSources {
		for _, kind := range webshare.ItemKinds {
			for _, leaf := range []string{"info", "list"} {
				p := src.path + "/" + kind + "/" + leaf
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://example.com"+p, nil))
				if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
					t.Errorf("GET %s: %d %q", p, w.Code, w.Header().Get("Content-Type"))
				}
			}
		}
		// Existing engine item returns 200 HTML with og:image resolved under src.path
		p := src.path + "/engines/" + testNames.Name
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://example.com"+p, nil))
		if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
			t.Errorf("GET %s: %d %q", p, w.Code, w.Header().Get("Content-Type"))
		}
		wantImg := `property="og:image" content="http://example.com` + src.path + `/sonolus/repository/`
		if !strings.Contains(w.Body.String(), wantImg) {
			t.Errorf("GET %s: missing resolved og:image prefix %q in body", p, wantImg)
		}
		wantDeep := `href="sonolus://example.com` + p + `"`
		if !strings.Contains(w.Body.String(), wantDeep) {
			t.Errorf("GET %s: missing deep link %q", p, wantDeep)
		}
	}

	// Unregistered paths must remain 404
	for _, p := range []string{"/robots.txt", "/favicon.ico", "/typo", "/official/typo", "/bestdori/nope", "/test/unknown"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://example.com"+p, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("GET %s: %d, want 404", p, w.Code)
		}
	}
}

func TestExistingRoutesUnchanged(t *testing.T) {
	s := loadTestSite(t)
	u := testUploads(t, uploadConfig{dir: t.TempDir(), keys: [][]byte{[]byte(testUploadKey)}, bandwidth: 1 << 20, timeout: time.Minute})
	s.sources["notgarupa"] = u
	// Rebuild so root mounts u.routes() including POST /api/levels
	dir := t.TempDir()
	pack := filepath.Join(dir, "pack")
	writePack(t, pack, "A")
	dist := filepath.Join(dir, "engine")
	writeEngine(t, dist, "cfg", "A")
	if err := s.load(contentConfig{Dist: dist, Resources: filepath.Join(dist, "resources.json"), Packs: []string{pack}, EngineVersion: "local", PackVersions: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	handler := withSonolusVersion(newMux(s, u, "1.1.4"), "1.1.4")

	cases := []struct {
		method         string
		path           string
		wantCode       int
		wantTypePrefix string
		wantVersion    string
	}{
		{http.MethodGet, "/healthz", http.StatusOK, "text/plain", ""},
		{http.MethodGet, "/sonolus/info", http.StatusOK, "application/json", "1.1.4"},
		{http.MethodGet, "/official/sonolus/levels/list", http.StatusOK, "application/json", "1.1.4"},
		{http.MethodPost, "/api/levels", http.StatusServiceUnavailable, "application/json", ""},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(tc.method, "http://example.com"+tc.path, nil))
		if w.Code != tc.wantCode {
			t.Errorf("%s %s: code %d, want %d (body: %s)", tc.method, tc.path, w.Code, tc.wantCode, w.Body.String())
		}
		if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, tc.wantTypePrefix) {
			t.Errorf("%s %s: Content-Type=%q, want prefix %q", tc.method, tc.path, ct, tc.wantTypePrefix)
		}
		if got := w.Header().Get("Sonolus-Version"); got != tc.wantVersion {
			t.Errorf("%s %s: Sonolus-Version=%q, want %q", tc.method, tc.path, got, tc.wantVersion)
		}
	}
}

type slowLevels struct {
	delay time.Duration
}

func (l slowLevels) install(server *sonolusserver.Sonolus) {
	server.Level.DetailsHandler = func(ctx sonolusserver.Context, name string) (sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel], *sonolusserver.ServerError) {
		if name == "slow" {
			time.Sleep(l.delay)
		}
		return sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel]{}, sonolusserver.StatusError(404)
	}
}
func (slowLevels) routes(*http.ServeMux) {}

func TestShellMetaAndHiddenNoIndex(t *testing.T) {
	// Subserver 404 and timeout fallback
	dir := t.TempDir()
	pack := filepath.Join(dir, "pack")
	writePack(t, pack, "A")
	dist := filepath.Join(dir, "engine")
	writeEngine(t, dist, "cfg", "A")
	slowSite := &site{names: testNames, sources: map[string]levels{
		"official": slowLevels{delay: shellFetchTimeout + 200*time.Millisecond}, "bestdori": stubLevels{}, "test": stubLevels{}, "notgarupa": stubLevels{},
	}}
	if err := slowSite.load(contentConfig{Dist: dist, Resources: filepath.Join(dist, "resources.json"), Packs: []string{pack}, EngineVersion: "local", PackVersions: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	slowMux := newMux(slowSite, &uploads{}, "1.1.4")

	w404 := httptest.NewRecorder()
	slowMux.ServeHTTP(w404, httptest.NewRequest(http.MethodGet, "http://example.com/official/levels/missing", nil))
	if w404.Code != http.StatusNotFound {
		t.Errorf("subserver missing level: %d, want 404", w404.Code)
	}

	wSlow := httptest.NewRecorder()
	start := time.Now()
	slowMux.ServeHTTP(wSlow, httptest.NewRequest(http.MethodGet, "http://example.com/official/levels/slow", nil))
	if wSlow.Code != http.StatusOK || !strings.Contains(wSlow.Body.String(), `href="sonolus://example.com/official/levels/slow"`) {
		t.Errorf("subserver timeout shell: %d %.300s", wSlow.Code, wSlow.Body.String())
	}
	if time.Since(start) > shellFetchTimeout+time.Second {
		t.Errorf("timeout shell took too long: %s", time.Since(start))
	}

	// Unconfigured database (with or without upload keys) -> 404; configured but DB not connected -> 200 generic shell
	unconfiguredMux := newMux(loadTestSite(t), &uploads{}, "1.1.4")
	wUnconf := httptest.NewRecorder()
	unconfiguredMux.ServeHTTP(wUnconf, httptest.NewRequest(http.MethodGet, "http://example.com/levels/missing0", nil))
	if wUnconf.Code != http.StatusNotFound {
		t.Errorf("unconfigured uploads GET /levels/missing0: %d, want 404", wUnconf.Code)
	}
	keysOnlyMux := newMux(loadTestSite(t), &uploads{cfg: uploadConfig{keys: [][]byte{[]byte(testUploadKey)}}}, "1.1.4")
	wKeysOnly := httptest.NewRecorder()
	keysOnlyMux.ServeHTTP(wKeysOnly, httptest.NewRequest(http.MethodGet, "http://example.com/levels/missing0", nil))
	if wKeysOnly.Code != http.StatusNotFound {
		t.Errorf("keys-only uploads GET /levels/missing0: %d, want 404", wKeysOnly.Code)
	}
	connectingUploads := &uploads{}
	connectingUploads.dbConfigured.Store(true)
	connectingMux := newMux(loadTestSite(t), connectingUploads, "1.1.4")
	wConn := httptest.NewRecorder()
	connectingMux.ServeHTTP(wConn, httptest.NewRequest(http.MethodGet, "http://example.com/levels/abc12345", nil))
	if wConn.Code != http.StatusOK || !strings.Contains(wConn.Body.String(), `href="sonolus://example.com/levels/abc12345"`) {
		t.Errorf("configured-but-unconnected GET /levels/abc12345: %d %.300s", wConn.Code, wConn.Body.String())
	}

	// Root uploaded levels (requires NOTGARUPA_TEST_DATABASE_URL)
	databaseURL := os.Getenv("NOTGARUPA_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("NOTGARUPA_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	d, err := db.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Pool.Exec(ctx, "TRUNCATE levels, level_moderation, banned_uploaders"); err != nil {
		t.Fatal(err)
	}
	u := testUploads(t, uploadConfig{dir: t.TempDir(), keys: [][]byte{[]byte(testUploadKey)}, bandwidth: 1 << 20, timeout: time.Minute, accounts: &fakeAccounts{}})
	u.engine = testNames.Name
	u.db.Store(d)

	now := time.Now()
	fields, files := testUpload(t)
	post := func(f map[string]string, nonce string) string {
		t.Helper()
		w := httptest.NewRecorder()
		u.upload(w, uploadRequest(t, testUploadKey, f, files, now, nonce))
		if w.Code != http.StatusOK {
			t.Fatalf("upload %s: %d %s", nonce, w.Code, w.Body.String())
		}
		var resp struct {
			UID string `json:"uid"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		return resp.UID
	}

	pubID := post(fields, "web-test-nonce-100001")
	hiddenFields := map[string]string{}
	for k, v := range fields {
		hiddenFields[k] = v
	}
	hiddenFields["title"] = "Secret Chart"
	hiddenFields["hidden"] = "true"
	hiddenID := post(hiddenFields, "web-test-nonce-100002")

	pendingFields := map[string]string{}
	for k, v := range fields {
		pendingFields[k] = v
	}
	pendingFields["title"] = "Pending Chart"
	u.cfg.moderation = "manual"
	pendingID := post(pendingFields, "web-test-nonce-100003")

	s := loadTestSite(t)
	mux := newMux(s, u, "1.1.4")

	// Public level
	req := httptest.NewRequest(http.MethodGet, "http://notgarupa.sov8.cn/levels/"+pubID, nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	body := w.Body.String()
	if w.Code != http.StatusOK {
		t.Fatalf("public level shell: %d", w.Code)
	}
	for _, want := range []string{
		"<title>Test Chart · NotGarupa!</title>",
		`<meta property="og:title" content="Test Chart" />`,
		`<meta property="og:description" content="A test." />`,
		`<meta property="og:image" content="https://notgarupa.sov8.cn/api/levels/` + pubID + `/cover.png" />`,
		`<a class="shell-btn" href="sonolus://notgarupa.sov8.cn/levels/` + pubID + `">`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("public level missing %q", want)
		}
	}
	if strings.Contains(body, `name="robots" content="noindex"`) {
		t.Errorf("public level should not have noindex")
	}

	// Hidden level
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://notgarupa.sov8.cn/levels/"+hiddenID, nil))
	body = w.Body.String()
	if w.Code != http.StatusOK {
		t.Fatalf("hidden level shell: %d", w.Code)
	}
	if !strings.Contains(body, `<meta name="robots" content="noindex" />`) {
		t.Errorf("hidden level missing noindex meta tag")
	}
	if !strings.Contains(body, `<meta property="og:title" content="Secret Chart" />`) {
		t.Errorf("hidden level missing og:title")
	}
	if !strings.Contains(body, `href="sonolus://notgarupa.sov8.cn/levels/`+hiddenID+`"`) {
		t.Errorf("hidden level missing deep link")
	}

	// Missing and pending levels must return 404
	for _, id := range []string{"missing0", pendingID} {
		w = httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://notgarupa.sov8.cn/levels/"+id, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("GET /levels/%s: %d, want 404", id, w.Code)
		}
	}
}

func TestStatusEndpoint(t *testing.T) {
	dir := t.TempDir()
	pack1 := filepath.Join(dir, "packs/skin/v0.1.0")
	pack2 := filepath.Join(dir, "packs/skin/v0.2.0")
	writePack(t, pack1, "A")
	writePack(t, pack2, "A")
	eng1 := filepath.Join(dir, "engine/v0.1.0")
	eng2 := filepath.Join(dir, "engine/v0.2.0")
	writeEngine(t, eng1, "one", "A")
	writeEngine(t, eng2, "two", "A")

	s := testSite()
	// Local mode first
	if err := s.load(contentConfig{Dist: eng1, Resources: filepath.Join(eng1, "resources.json"), Packs: []string{pack1}, EngineVersion: "local", PackVersions: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	mux := newMux(s, &uploads{}, "1.1.4")

	readStatus := func() map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://example.com/api/status", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("/api/status: %d %s", w.Code, w.Body.String())
		}
		var m map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}

	got := readStatus()
	if got["serverVersion"] != buildVersion || got["sonolusVersion"] != "1.1.4" || got["engineVersion"] != "local" || got["uploadsEnabled"] != false {
		t.Errorf("local status = %#v", got)
	}
	if packs, ok := got["packs"].(map[string]any); !ok || len(packs) != 0 {
		t.Errorf("local packs = %#v, want empty object", got["packs"])
	}
	if sources, ok := got["sources"].([]any); !ok || len(sources) != len(levelSources) {
		t.Errorf("sources = %#v, want %d entries", got["sources"], len(levelSources))
	}

	// Active reload v1 -> v2
	activePath := filepath.Join(dir, "active.json")
	writeActive := func(raw string) contentConfig {
		t.Helper()
		if err := os.WriteFile(activePath, []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, _, err := readActive(activePath)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}

	if err := s.load(writeActive(`{"engine":"engine/v0.1.0","packs":["packs/skin/v0.1.0"]}`)); err != nil {
		t.Fatal(err)
	}
	v1 := readStatus()
	if v1["engineVersion"] != "v0.1.0" || !reflect.DeepEqual(v1["packs"], map[string]any{"skin": "v0.1.0"}) {
		t.Errorf("active v1 status = %#v", v1)
	}

	if err := s.load(writeActive(`{"engine":"engine/v0.2.0","packs":["packs/skin/v0.2.0"]}`)); err != nil {
		t.Fatal(err)
	}
	v2 := readStatus()
	if v2["engineVersion"] != "v0.2.0" || !reflect.DeepEqual(v2["packs"], map[string]any{"skin": "v0.2.0"}) {
		t.Errorf("active v2 status = %#v", v2)
	}
}

func TestMediaRangeAndMime(t *testing.T) {
	bareMP3 := append([]byte{0xFF, 0xFB, 0x90, 0x00}, make([]byte, 256)...)
	if got := mediaContentType(bareMP3); got != "audio/mpeg" {
		t.Fatalf("mediaContentType(bareMP3) = %q, want audio/mpeg", got)
	}
	if got := mediaContentType([]byte("OggS\x00\x02")); got != "audio/ogg" {
		t.Errorf("mediaContentType(ogg) = %q, want audio/ogg", got)
	}

	assertRange := func(name string, h http.HandlerFunc, target string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("Range", "bytes=0-3")
		w := httptest.NewRecorder()
		h(w, req)
		if w.Code != http.StatusPartialContent {
			t.Errorf("%s: code %d, want 206 (body: %q)", name, w.Code, w.Body.String())
		}
		if ct := w.Header().Get("Content-Type"); ct != "audio/mpeg" {
			t.Errorf("%s: Content-Type=%q, want audio/mpeg", name, ct)
		}
		if ar := w.Header().Get("Accept-Ranges"); ar != "bytes" {
			t.Errorf("%s: Accept-Ranges=%q, want bytes", name, ar)
		}
		if !bytes.Equal(w.Body.Bytes(), bareMP3[:4]) {
			t.Errorf("%s: range body=%x, want %x", name, w.Body.Bytes(), bareMP3[:4])
		}
	}

	cacheDir := t.TempDir()

	// official
	o := &official{bd: bestdori.NewClient(cacheDir), byName: map[string]*officialLevel{}}
	lvl := &officialLevel{id: 835, name: "835-easy"}
	o.byName[lvl.name] = lvl
	if _, err := o.bd.Cached(o.cacheFile(lvl, "bgm"), func() ([]byte, error) { return bareMP3, nil }); err != nil {
		t.Fatal(err)
	}
	assertRange("official", o.serveResource, "http://example.com/garupa/835/bgm")

	// bestdori (community)
	c := &community{bd: bestdori.NewClient(cacheDir), posts: map[int]communityPost{}, data: map[int]string{}}
	post := &bestdori.Post{ID: 123, CategoryName: "SELF_POST", CategoryID: "chart", Song: &bestdori.PostSong{Type: "bandori", ID: 835}}
	c.posts[123] = communityPost{at: time.Now(), post: post, full: true}
	assertRange("bestdori", c.serveResource, "http://example.com/community/123/audio")

	// test (ayachan)
	ts := &testServer{cache: bestdori.NewClient(cacheDir)}
	testKey := strings.Repeat("a", 40)
	if _, err := ts.cache.Cached(testCacheFile("audio", testKey), func() ([]byte, error) { return bareMP3, nil }); err != nil {
		t.Fatal(err)
	}
	assertRange("test", ts.serveResource, "http://example.com/ayachan/1/audio/"+testKey)

	// notgarupa (uploads)
	databaseURL := os.Getenv("NOTGARUPA_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("NOTGARUPA_TEST_DATABASE_URL is not set for notgarupa uploads range check")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d, err := db.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Pool.Exec(ctx, "TRUNCATE levels, level_moderation, banned_uploaders"); err != nil {
		t.Fatal(err)
	}
	u := testUploads(t, uploadConfig{dir: t.TempDir(), keys: [][]byte{[]byte(testUploadKey)}, bandwidth: 1 << 20, timeout: time.Minute, accounts: &fakeAccounts{}})
	u.engine = testNames.Name
	u.db.Store(d)
	fields, files := testUpload(t)
	files["bgm"] = bareMP3
	wu := httptest.NewRecorder()
	u.upload(wu, uploadRequest(t, testUploadKey, fields, files, time.Now(), "web-test-nonce-mp3-001"))
	if wu.Code != http.StatusOK {
		t.Fatalf("upload bare mp3: %d %s", wu.Code, wu.Body.String())
	}
	var resp struct {
		UID string `json:"uid"`
	}
	if err := json.Unmarshal(wu.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	umux := http.NewServeMux()
	u.routes(umux)
	assertRange("notgarupa", umux.ServeHTTP, "http://example.com/api/levels/"+resp.UID+"/bgm.mp3")
}

func TestWebAssetsEncoding(t *testing.T) {
	s := loadTestSite(t)
	mux := newMux(s, &uploads{}, "1.1.4")

	// With gzip
	reqGZ := httptest.NewRequest(http.MethodGet, "http://example.com"+wasmURL, nil)
	reqGZ.Header.Set("Accept-Encoding", "gzip, deflate")
	wGZ := httptest.NewRecorder()
	mux.ServeHTTP(wGZ, reqGZ)
	if wGZ.Code != http.StatusOK {
		t.Fatalf("wasm gz: %d", wGZ.Code)
	}
	if wGZ.Header().Get("Content-Encoding") != "gzip" {
		t.Errorf("wasm gz: Content-Encoding=%q, want gzip", wGZ.Header().Get("Content-Encoding"))
	}
	if !strings.Contains(wGZ.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("wasm gz: Cache-Control=%q, want immutable", wGZ.Header().Get("Cache-Control"))
	}
	if !strings.Contains(wGZ.Header().Get("Vary"), "Accept-Encoding") {
		t.Errorf("wasm gz: Vary=%q, want Accept-Encoding", wGZ.Header().Get("Vary"))
	}
	if !bytes.Equal(wGZ.Body.Bytes(), embeddedWasmGZ) {
		t.Errorf("wasm gz body mismatch")
	}

	// Without gzip (and gzip;q=0)
	for _, ae := range []string{"", "gzip;q=0, identity"} {
		reqRaw := httptest.NewRequest(http.MethodGet, "http://example.com"+wasmURL, nil)
		if ae != "" {
			reqRaw.Header.Set("Accept-Encoding", ae)
		}
		wRaw := httptest.NewRecorder()
		mux.ServeHTTP(wRaw, reqRaw)
		if wRaw.Code != http.StatusOK {
			t.Fatalf("wasm raw (%q): %d", ae, wRaw.Code)
		}
		if ce := wRaw.Header().Get("Content-Encoding"); ce != "" {
			t.Errorf("wasm raw (%q): Content-Encoding=%q, want empty", ae, ce)
		}
		if !bytes.HasPrefix(wRaw.Body.Bytes(), []byte{0x00, 'a', 's', 'm'}) {
			t.Errorf("wasm raw (%q): missing wasm magic header", ae)
		}
		zr, err := gzip.NewReader(bytes.NewReader(embeddedWasmGZ))
		if err != nil {
			t.Fatal(err)
		}
		wantRaw, err := io.ReadAll(zr)
		zr.Close()
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(wRaw.Body.Bytes(), wantRaw) {
			t.Errorf("wasm raw (%q): body mismatch", ae)
		}
	}

	// wasm_exec.js
	wJS := httptest.NewRecorder()
	mux.ServeHTTP(wJS, httptest.NewRequest(http.MethodGet, "http://example.com"+loaderURL, nil))
	if wJS.Code != http.StatusOK || !strings.Contains(wJS.Header().Get("Cache-Control"), "immutable") || !strings.Contains(wJS.Header().Get("Content-Type"), "javascript") {
		t.Errorf("loader: %d %q %q", wJS.Code, wJS.Header().Get("Content-Type"), wJS.Header().Get("Cache-Control"))
	}

	// Unknown asset under /_web/
	w404 := httptest.NewRecorder()
	mux.ServeHTTP(w404, httptest.NewRequest(http.MethodGet, "http://example.com/_web/nope.wasm", nil))
	if w404.Code != http.StatusNotFound {
		t.Errorf("/_web/nope.wasm: %d, want 404", w404.Code)
	}
}
