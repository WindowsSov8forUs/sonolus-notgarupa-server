package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/bestdori"
	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/db"
	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/levelconv"
	sonolusserver "github.com/WindowsSov8forUs/sonolus-server-go"
)

const testUploadKey = "test-upload-key"

// The Bestdori sessions the fake account checker knows.
const (
	testSession     = "token=signed-in"
	testClient      = "GarupaEditor/0.4.0-alpha.9"
	expiredSession  = "token=expired"
	downSession     = "token=bestdori-down"
	testUsername    = "charter"
	testOtherClient = "Other/1.0.0"
)

// fakeAccounts answers like Bestdori's /api/user/me for the test sessions,
// counting the requests.
type fakeAccounts struct{ asked map[string]int }

func (f *fakeAccounts) Me(ctx context.Context, session string) (bestdori.Account, error) {
	if f.asked == nil {
		f.asked = map[string]int{}
	}
	f.asked[session]++
	switch session {
	case expiredSession:
		return bestdori.Account{}, fmt.Errorf("%w (LOGIN_REQUIRED)", bestdori.ErrLoginExpired)
	case downSession:
		return bestdori.Account{}, fmt.Errorf("%w: HTTP 502", bestdori.ErrUnavailable)
	}
	if name, ok := strings.CutPrefix(session, "token=user-"); ok {
		return bestdori.Account{Username: name}, nil
	}
	return bestdori.Account{Username: testUsername, Nickname: "Charter"}, nil
}

// uploadRequest is a GarupaEditor upload: the multipart form and, with a
// key, the signature headers (as GarupaEditor signs them).
func uploadRequest(t *testing.T, key string, fields map[string]string, files map[string][]byte, at time.Time, nonce string) *http.Request {
	return uploadRequestAs(t, key, testClient, testSession, fields, files, at, nonce)
}

// uploadRequestAs is an upload from a client ("" sends no X-NotGarupa-Client)
// with a Bestdori session ("" sends none).
func uploadRequestAs(t *testing.T, key, client, session string, fields map[string]string, files map[string][]byte, at time.Time, nonce string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for _, name := range uploadFields {
		if v, ok := fields[name]; ok {
			form.WriteField(name, v)
		}
	}
	for _, name := range uploadFiles {
		if data, ok := files[name]; ok {
			w, _ := form.CreateFormFile(name, name)
			w.Write(data)
		}
	}
	form.Close()
	r := httptest.NewRequest(http.MethodPost, "/api/levels", &body)
	r.Header.Set("Content-Type", form.FormDataContentType())
	r.Header.Set("User-Agent", "GarupaEditor/test")
	if client != "" {
		r.Header.Set("X-NotGarupa-Client", client)
	}
	if session != "" {
		r.Header.Set("X-NotGarupa-Bestdori-Session", session)
	}
	if key != "" {
		timestamp := strconv.FormatInt(at.Unix(), 10)
		mac := hmac.New(sha256.New, []byte(key))
		mac.Write(uploadMessage(timestamp, nonce, client, session, fields, files))
		r.Header.Set("X-NotGarupa-Timestamp", timestamp)
		r.Header.Set("X-NotGarupa-Nonce", nonce)
		r.Header.Set("X-NotGarupa-Signature", hex.EncodeToString(mac.Sum(nil)))
	}
	return r
}

// testChart is a minimal Garupa JSON chart.
const testChart = `[{"type":"BPM","beat":0,"value":120},{"type":"Single","beat":1,"lane":3},{"type":"Flick","beat":2,"lane":4}]`

func testUpload(t *testing.T) (map[string]string, map[string][]byte) {
	t.Helper()
	chart := []byte(testChart)
	var cover bytes.Buffer
	png.Encode(&cover, image.NewRGBA(image.Rect(0, 0, 4, 4)))
	fields := map[string]string{"title": "Test Chart", "rating": "27", "artists": "Someone", "author": "Charter",
		"description": "A test.", "tags": `["test","extension"]`, "difficulty": "EXPERT", "fullLength": "true"}
	files := map[string][]byte{"chart": chart, "bgm": append([]byte("ID3\x04\x00\x00"), make([]byte, 64)...), "cover": cover.Bytes()}
	return fields, files
}

func testUploads(t *testing.T, cfg uploadConfig) *uploads {
	t.Helper()
	cfg.dir = t.TempDir()
	if cfg.keys == nil {
		cfg.keys = [][]byte{[]byte("old-key"), []byte(testUploadKey)}
	}
	if cfg.bandwidth == 0 {
		cfg.bandwidth = 1 << 20
	}
	if cfg.timeout == 0 {
		cfg.timeout = time.Minute
	}
	cfg.concurrency = max(cfg.concurrency, 1)
	if cfg.moderation == "" {
		cfg.moderation = "auto"
	}
	if cfg.accounts == nil {
		cfg.accounts = &fakeAccounts{}
	}
	u, err := newUploads("ex-garupa", cfg)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestUploadSignature(t *testing.T) {
	u := testUploads(t, uploadConfig{})
	fields, files := testUpload(t)
	now := time.Now()
	read := func(r *http.Request) (map[string]string, map[string][]byte) {
		f, fl, err := readUpload(r)
		if err != nil {
			t.Fatal(err)
		}
		return f, fl
	}
	check := func(name string, r *http.Request, wantOK bool) {
		t.Helper()
		f, fl := read(r)
		if err := u.verify(r, f, fl, now); (err == nil) != wantOK {
			t.Errorf("%s: %v", name, err)
		}
	}
	check("signed", uploadRequest(t, testUploadKey, fields, files, now, "nonce-0000000000001"), true)
	check("replayed", uploadRequest(t, testUploadKey, fields, files, now, "nonce-0000000000001"), false)
	check("unsigned", uploadRequest(t, "", fields, files, now, ""), false)
	check("other key", uploadRequest(t, "wrong", fields, files, now, "nonce-0000000000002"), false)
	check("old", uploadRequest(t, testUploadKey, fields, files, now.Add(-6*time.Minute), "nonce-0000000000003"), false)
	check("short nonce", uploadRequest(t, testUploadKey, fields, files, now, "abc"), false)

	// a part changed after signing
	r := uploadRequest(t, testUploadKey, fields, files, now, "nonce-0000000000004")
	f, fl := read(r)
	fl["chart"] = append(fl["chart"], ' ')
	if err := u.verify(r, f, fl, now); err == nil {
		t.Error("a changed chart must fail")
	}
	// the client and the session are signed too
	r = uploadRequest(t, testUploadKey, fields, files, now, "nonce-0000000000005")
	r.Header.Set("X-NotGarupa-Client", "GarupaEditor/9.9.9")
	if f, fl := read(r); u.verify(r, f, fl, now) == nil {
		t.Error("a changed client must fail")
	}
	r = uploadRequest(t, testUploadKey, fields, files, now, "nonce-0000000000006")
	r.Header.Set("X-NotGarupa-Bestdori-Session", "token=user-someone-else")
	if f, fl := read(r); u.verify(r, f, fl, now) == nil {
		t.Error("a changed session must fail")
	}
}

func TestClientVersion(t *testing.T) {
	order := []string{"0.3.2", "0.4.0-alpha", "0.4.0-alpha.1", "0.4.0-alpha.2", "0.4.0-alpha.10", "0.4.0-alpha.beta",
		"0.4.0-beta.1", "0.4.0-rc.1", "0.4.0", "0.4.1", "0.10.0", "1.0.0"}
	for i, a := range order {
		va, ok := parseClientVersion(a)
		if !ok {
			t.Fatalf("%s does not parse", a)
		}
		for j, b := range order {
			vb, _ := parseClientVersion(b)
			if got, want := va.compare(vb), sign(i-j); got != want {
				t.Errorf("%s vs %s: %d, want %d", a, b, got, want)
			}
		}
	}
	if v, _ := parseClientVersion("0.4.0+build.5"); v.compare(clientVersion{core: [3]int{0, 4, 0}}) != 0 {
		t.Error("build metadata must not order")
	}
	for _, bad := range []string{"", "0.4", "v0.4.0", "0.4.0-", "0.4.0-a..b", "01.4.0", "0.4.x"} {
		if _, ok := parseClientVersion(bad); ok {
			t.Errorf("%q parses", bad)
		}
	}
}

// TestUploadChecksBeforeTheBody checks what the headers decide, before the
// body is read (no database is needed: the account check comes first).
func TestUploadChecksBeforeTheBody(t *testing.T) {
	u := testUploads(t, uploadConfig{minClient: "0.4.0-alpha.9", interval: time.Minute})
	fields, files := testUpload(t)
	accounts := u.cfg.accounts.(*fakeAccounts)
	do := func(client, session string) (int, string, string) {
		w := httptest.NewRecorder()
		r := uploadRequestAs(t, testUploadKey, client, session, fields, files, time.Now(), "nonce-check-0000001")
		u.clientVersionAndAccount(w, r)
		var answer struct{ Error, Code string }
		json.Unmarshal(w.Body.Bytes(), &answer)
		return w.Code, answer.Code, answer.Error
	}
	for _, c := range []struct {
		client, session string
		status          int
		code, text      string
	}{
		{"", testSession, http.StatusUpgradeRequired, codeClientOutdated, "0.4.0-alpha.9"},
		{"GarupaEditor/0.4.0-alpha.8", testSession, http.StatusUpgradeRequired, codeClientOutdated, "请更新到 0.4.0-alpha.9 或更高版本"},
		{testOtherClient, testSession, http.StatusUpgradeRequired, codeClientOutdated, ""},
		{testClient, "", http.StatusUnauthorized, codeLoginRequired, "Bestdori"},
		{testClient, expiredSession, http.StatusUnauthorized, codeLoginExpired, "重新登录"},
		{testClient, downSession, http.StatusServiceUnavailable, codeBestdoriUnavailable, "Bestdori"},
		{"GarupaEditor/0.4.0", testSession, http.StatusOK, "", ""},
	} {
		status, code, text := do(c.client, c.session)
		if status != c.status || code != c.code || !strings.Contains(text, c.text) {
			t.Errorf("%q %q: %d %s %q", c.client, c.session, status, code, text)
		}
	}
	// a checked session is not asked again for a while
	do(testClient, testSession)
	if n := accounts.asked[testSession]; n != 1 {
		t.Errorf("Bestdori asked %d times for one session", n)
	}
	// failed logins from one client: blocked after uploadLoginFailures
	for range uploadLoginFailures {
		do(testClient, expiredSession)
	}
	if status, code, _ := do(testClient, testSession); status != http.StatusTooManyRequests || code != codeRateLimited {
		t.Errorf("after failed logins: %d %s", status, code)
	}
}

func TestConvertGarupa(t *testing.T) {
	for file, want := range map[string]bool{"": false, "../../levelconv/testdata/extensions.json": true} {
		chart := []byte(testChart)
		if file != "" {
			var err error
			if chart, err = os.ReadFile(file); err != nil {
				t.Fatal(err)
			}
		}
		data, habahiro, err := convertGarupa(chart, levelconv.Options{})
		if err != nil || len(data) == 0 || habahiro != want {
			t.Errorf("%q: %d bytes, HABAHIRO %v, %v", file, len(data), habahiro, err)
		}
	}
	// a full-length song's level data marks it for the engine
	for _, full := range []bool{false, true} {
		data, _, err := convertGarupa([]byte(testChart), levelconv.Options{FullLength: full})
		if err != nil {
			t.Fatal(err)
		}
		zr, _ := gzip.NewReader(bytes.NewReader(data))
		plain, _ := io.ReadAll(zr)
		var level struct {
			Entities []struct {
				Archetype string
				Data      []struct {
					Name  string
					Value float64
				}
			}
		}
		json.Unmarshal(plain, &level)
		got := false
		for _, e := range level.Entities {
			for _, v := range e.Data {
				if e.Archetype == "Initialization" && v.Name == "fullLength" && v.Value == 1 {
					got = true
				}
			}
		}
		if got != full {
			t.Errorf("full length %v: Initialization fullLength %v", full, got)
		}
	}
	if _, _, err := convertGarupa([]byte(`{"notes": []}`), levelconv.Options{}); err == nil {
		t.Error("a Bestdori-style object must fail")
	}
}

func TestAudioExtension(t *testing.T) {
	for _, c := range []struct {
		data []byte
		want string
	}{
		{[]byte("ID3\x04\x00\x00\x00\x00\x00\x00"), "mp3"},
		{[]byte{0xFF, 0xFB, 0x90, 0x64, 0, 0, 0, 0}, "mp3"},
		{[]byte("OggS\x00\x02\x00\x00\x00\x00\x00\x00"), "ogg"},
		{[]byte("RIFF\x24\x00\x00\x00WAVEfmt "), "wav"},
		{[]byte("\x89PNG\r\n\x1a\n"), ""},
		{[]byte("<html>"), ""},
	} {
		if got := audioExtension(c.data); got != c.want {
			t.Errorf("%q: %q, want %q", c.data, got, c.want)
		}
	}
}

// TestIllustBackgroundItem renders an uploaded level with a custom background
// through a Sonolus server: the level carries its own background item, which
// a #HABAHIRO chart keeps.
func TestIllustBackgroundItem(t *testing.T) {
	dir := t.TempDir()
	server := sonolusserver.New(sonolusserver.Options{})
	writePack(t, filepath.Join(dir, "pack"), "A")
	if err := server.Load(filepath.Join(dir, "pack")); err != nil {
		t.Fatal(err)
	}
	writeEngine(t, filepath.Join(dir, "engine"), "one", "A")
	if _, _, err := addEngine(server, filepath.Join(dir, "engine"), testNames); err != nil {
		t.Fatal(err)
	}
	u := testUploads(t, uploadConfig{})
	u.engine = testNames.Name
	level := db.Level{ID: "illustbg1", Title: "T", Author: "A", Rating: 1, Status: db.StatusPublished,
		Chart: "c", BGM: "b", Cover: "v", Data: "d", BGMFile: "bgm.mp3", CoverFile: "cover.png",
		IllustBackground: "i", IllustBackgroundFile: "illust-background.png", IllustBackgroundData: "id", IllustBackgroundConfiguration: "ic"}
	server.Level.Items = append(server.Level.Items, u.levelItem(sonolusserver.Context{}, level))
	w := httptest.NewRecorder()
	server.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/sonolus/levels/list", nil))
	var list struct {
		Items []struct {
			UseBackground struct {
				UseDefault bool
				Item       struct {
					Name                       string
					Image, Data, Configuration struct{ Hash, URL string }
				}
			}
		}
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list.Items) != 1 {
		t.Fatalf("list: %d %.300s", w.Code, w.Body)
	}
	bg := list.Items[0].UseBackground
	if bg.UseDefault || bg.Item.Name != "illustbg1-illust-background" ||
		bg.Item.Image.URL != "/api/levels/illustbg1/illust-background.png" || bg.Item.Image.Hash != "i" ||
		bg.Item.Data.URL != "/api/levels/illustbg1/"+illustBackgroundDataFile || bg.Item.Configuration.Hash != "ic" {
		t.Errorf("background %+v", bg)
	}

	// #HABAHIRO: the HABAHIRO skin and particle, the level's own background
	level.ID, level.Habahiro = "illustbg2", true
	item := u.levelItem(sonolusserver.Context{Options: map[string]any{optHabahiroDirectional: "skin01"}}, level)
	if item.UseSkin.Item != habahiroPrefix+"skin01" || item.UseBackground.Item != "illustbg2-illust-background" || item.UseBackgroundItem == nil {
		t.Errorf("#HABAHIRO level: skin %q, background %q", item.UseSkin.Item, item.UseBackground.Item)
	}
}

func TestUploadInterval(t *testing.T) {
	u := testUploads(t, uploadConfig{interval: time.Minute})
	now := time.Now()
	if wait := u.admit("someone", now); wait != 0 {
		t.Fatalf("first upload waits %s", wait)
	}
	if wait := u.admit("someone", now.Add(20*time.Second)); wait != 40*time.Second {
		t.Errorf("second upload waits %s, want 40s", wait)
	}
	if wait := u.admit("another", now.Add(20*time.Second)); wait != 0 {
		t.Errorf("another account waits %s", wait)
	}
	if wait := u.admit("someone", now.Add(time.Minute)); wait != 0 {
		t.Errorf("after the interval: waits %s", wait)
	}
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	r.RemoteAddr = "10.0.0.1:5000"
	r.Header.Set("CF-Connecting-IP", "203.0.113.9")
	if got := u.clientOf(r); got != "10.0.0.1" {
		t.Errorf("client without a header setting: %s", got)
	}
	u.cfg.clientIP = "CF-Connecting-IP"
	if got := u.clientOf(r); got != "203.0.113.9" {
		t.Errorf("client from the header: %s", got)
	}
}

// TestUploadFlow uploads through the HTTP routes and reads the levels back
// through the Sonolus server (NOTGARUPA_TEST_DATABASE_URL).
func TestUploadFlow(t *testing.T) {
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
	u := testUploads(t, uploadConfig{})
	u.engine = testNames.Name
	u.db.Store(d)
	// the levels' engine, with the items it uses
	dir := t.TempDir()
	server := sonolusserver.New(sonolusserver.Options{})
	writePack(t, filepath.Join(dir, "pack"), "A")
	if err := server.Load(filepath.Join(dir, "pack")); err != nil {
		t.Fatal(err)
	}
	writeEngine(t, filepath.Join(dir, "engine"), "configuration", "A")
	if _, _, err := addEngine(server, filepath.Join(dir, "engine"), testNames); err != nil {
		t.Fatal(err)
	}
	u.install(server)
	mux := http.NewServeMux()
	u.routes(mux)
	mux.Handle("/", server.Handler())
	do := func(r *http.Request) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	nonce := 0
	post := func(key string, fields map[string]string, files map[string][]byte) *httptest.ResponseRecorder {
		nonce++
		return do(uploadRequest(t, key, fields, files, time.Now(), "flow-nonce-"+strconv.Itoa(1000000+nonce)))
	}
	get := func(path string) *httptest.ResponseRecorder {
		return do(httptest.NewRequest(http.MethodGet, path, nil))
	}
	fields, files := testUpload(t)

	if w := post("", fields, files); w.Code != http.StatusUnauthorized {
		t.Errorf("unsigned: %d %s", w.Code, w.Body)
	}
	bad := map[string][]byte{"chart": []byte(`[{"type":"Single","beat":0,"lane":9}]`), "bgm": files["bgm"], "cover": files["cover"]}
	if w := post(testUploadKey, fields, bad); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Garupa JSON") {
		t.Errorf("invalid chart: %d %s", w.Code, w.Body)
	}
	badDifficulty := map[string]string{"title": "x", "rating": "1", "difficulty": "lunatic"}
	if w := post(testUploadKey, badDifficulty, files); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "difficulty") {
		t.Errorf("invalid difficulty: %d %s", w.Code, w.Body)
	}
	notImage := map[string][]byte{"chart": files["chart"], "bgm": files["bgm"], "cover": []byte("not an image")}
	if w := post(testUploadKey, fields, notImage); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "cover") {
		t.Errorf("invalid cover: %d %s", w.Code, w.Body)
	}

	w := post(testUploadKey, fields, files)
	var answer struct{ UID, Status string }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &answer) != nil || len(answer.UID) != 8 || answer.Status != db.StatusPublished {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	hiddenFields := map[string]string{}
	for k, v := range fields {
		hiddenFields[k] = v
	}
	hiddenFields["hidden"], hiddenFields["title"] = "true", "Hidden Chart"
	var illust bytes.Buffer
	png.Encode(&illust, image.NewRGBA(image.Rect(0, 0, 8, 6)))
	withPreview := map[string][]byte{"preview": append([]byte("OggS\x00\x02"), make([]byte, 32)...), "illustBackground": illust.Bytes()}
	for k, v := range files {
		withPreview[k] = v
	}
	w = post(testUploadKey, hiddenFields, withPreview)
	var hidden struct{ UID string }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &hidden) != nil {
		t.Fatalf("hidden upload: %d %s", w.Code, w.Body)
	}

	type list struct {
		PageCount int
		Items     []struct {
			Name string
			Data struct{ Hash, URL string }
			Tags []struct{ Title string }
		}
	}
	listOf := func(query string) list {
		t.Helper()
		w := get("/sonolus/levels/list?" + query)
		var l list
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &l) != nil {
			t.Fatalf("list %s: %d %s", query, w.Code, w.Body)
		}
		return l
	}
	all := listOf("")
	if len(all.Items) != 1 || all.Items[0].Name != answer.UID || len(all.Items[0].Tags) != 4 ||
		all.Items[0].Tags[0].Title != "EXPERT" || all.Items[0].Tags[1].Title != "FULL" || all.Items[0].Tags[2].Title != "test" {
		t.Errorf("listed: %+v", all)
	}
	if found := listOf("type=" + uploadForm + "&id=" + strings.ToUpper(hidden.UID)); len(found.Items) != 1 || found.Items[0].Name != hidden.UID {
		t.Errorf("hidden by id: %+v", found)
	}
	// the uploaded preview clip is the level's preview
	if w := get("/sonolus/levels/" + hidden.UID); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "/api/levels/"+hidden.UID+"/preview.ogg") {
		t.Errorf("preview of the hidden level: %d %.300s", w.Code, w.Body)
	}
	if w := get("/api/levels/" + hidden.UID + "/preview.ogg"); w.Code != http.StatusOK {
		t.Errorf("preview.ogg: %d", w.Code)
	}
	// the custom background: its files, and the mark in the level data
	for _, file := range []string{"illust-background.png", illustBackgroundDataFile, illustBackgroundConfigurationFile} {
		if w := get("/api/levels/" + hidden.UID + "/" + file); w.Code != http.StatusOK {
			t.Errorf("%s: %d", file, w.Code)
		}
	}
	if w := get("/sonolus/levels/" + hidden.UID); !strings.Contains(w.Body.String(), hidden.UID+"-illust-background") {
		t.Errorf("the hidden level has no custom background item: %.300s", w.Body)
	}
	zr, _ := gzip.NewReader(bytes.NewReader(get("/api/levels/" + hidden.UID + "/level.json.gz").Body.Bytes()))
	if plain, _ := io.ReadAll(zr); !bytes.Contains(plain, []byte(`"illustBackground"`)) {
		t.Errorf("the level data does not mark the custom background")
	}
	if found := listOf("type=" + uploadForm + "&keywords=" + url.QueryEscape("test chart")); len(found.Items) != 1 {
		t.Errorf("keywords: %+v", found)
	}
	if w := get("/sonolus/levels/" + answer.UID); w.Code != http.StatusOK {
		t.Errorf("details: %d", w.Code)
	}
	data := get(all.Items[0].Data.URL)
	if data.Code != http.StatusOK || data.Body.Len() == 0 || all.Items[0].Data.URL != "/api/levels/"+answer.UID+"/level.json.gz" {
		t.Errorf("level data %s: %d", all.Items[0].Data.URL, data.Code)
	}
	if chart := get("/api/levels/" + answer.UID + "/chart.json"); chart.Code != http.StatusOK || !bytes.Equal(chart.Body.Bytes(), files["chart"]) {
		t.Errorf("chart.json: %d", chart.Code)
	}
	for _, file := range []string{"bgm.mp3", "cover.png"} {
		if w := get("/api/levels/" + answer.UID + "/" + file); w.Code != http.StatusOK {
			t.Errorf("%s: %d", file, w.Code)
		}
	}
	if w := get("/api/levels/" + answer.UID + "/other.txt"); w.Code != http.StatusNotFound {
		t.Errorf("a file the level does not have: %d", w.Code)
	}
	// the level's own directory holds its four files
	entries, err := os.ReadDir(filepath.Join(u.cfg.dir, answer.UID))
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if err != nil || strings.Join(names, " ") != "bgm.mp3 chart.json cover.png level.json.gz" {
		t.Errorf("level directory: %v, %v", names, err)
	}
	if l, err := d.Level(ctx, answer.UID); err != nil || l.Habahiro || l.Rating != 27 || l.Client != testClient || l.Uploader != testUsername ||
		l.Difficulty != "expert" || !l.FullLength || l.PreviewFile != "" {
		t.Errorf("stored level %+v, %v", l, err)
	}

	// a banned account cannot upload; unbanned, it can again
	if err := d.Ban(ctx, testUsername, "测试"); err != nil {
		t.Fatal(err)
	}
	if w := post(testUploadKey, fields, files); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), codeAccountBanned) {
		t.Errorf("banned: %d %s", w.Code, w.Body)
	}
	if err := d.Unban(ctx, testUsername); err != nil {
		t.Fatal(err)
	}
	if levels, _, err := d.Levels(ctx, db.LevelQuery{Uploader: testUsername}); err != nil || len(levels) != 2 {
		t.Errorf("levels of %s: %d, %v", testUsername, len(levels), err)
	}

	// removed: neither listed nor served
	if err := d.SetLevelStatus(ctx, answer.UID, db.StatusRemoved, "test", ""); err != nil {
		t.Fatal(err)
	}
	if w := get("/sonolus/levels/" + answer.UID); w.Code != http.StatusNotFound {
		t.Errorf("details of a removed level: %d", w.Code)
	}
	if listOf("").Items != nil && len(listOf("").Items) != 0 {
		t.Errorf("a removed level is listed")
	}
	for _, file := range []string{"chart.json", "level.json.gz", "bgm.mp3"} {
		if w := get("/api/levels/" + answer.UID + "/" + file); w.Code != http.StatusNotFound {
			t.Errorf("%s of a removed level: %d", file, w.Code)
		}
	}

	// the size bound: 1 KiB/s for 1 s
	u.cfg.bandwidth, u.cfg.timeout = 1024, time.Second
	if w := post(testUploadKey, fields, files); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("too large: %d %s", w.Code, w.Body)
	}
	// manual moderation: pending, not listed
	u.cfg.bandwidth, u.cfg.timeout, u.cfg.moderation = 1<<20, time.Minute, "manual"
	w = post(testUploadKey, fields, files)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), db.StatusPending) {
		t.Errorf("manual moderation: %d %s", w.Code, w.Body)
	}
	if n := len(listOf("").Items); n != 0 {
		t.Errorf("%d pending level(s) listed", n)
	}
}
