package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/WindowsSov8forUs/sonolus-core-go/core"
	"github.com/WindowsSov8forUs/sonolus-core-go/core/resource"
	coreserver "github.com/WindowsSov8forUs/sonolus-core-go/core/server"
	"github.com/WindowsSov8forUs/sonolus-core-go/crypto"
	"github.com/WindowsSov8forUs/sonolus-core-go/database"
	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/bestdori"
	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/db"
	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/levelconv"
	sonolusserver "github.com/WindowsSov8forUs/sonolus-server-go"
)

// The NotGarupa! server (the root, https://host) lists the levels uploaded
// from GarupaEditor. Its own routes, outside the Sonolus endpoints, are under
// /api/levels. GarupaEditor posts a multipart form to
// POST /api/levels: the fields title, rating, artists, author,
// description, tags (a JSON array of strings), hidden ("true"), difficulty
// (easy … special) and fullLength ("true"), and the files chart (Garupa JSON,
// the only chart format accepted), bgm, cover, an optional preview and an
// optional illustBackground (the level's custom background, shown as the
// original Light mode illustration background);
// the answer is {"uid": <level name>}. The upload is signed (uploadMessage);
// a client may start one upload per -upload-interval, -upload-concurrency
// uploads run at once, and an upload may take -upload-timeout at
// -upload-bandwidth, which bounds its size. The chart is converted when it
// arrives, so an invalid chart is refused with the converter's error. Each
// level's files are in its own directory -uploads/<id>/ (chart.json, the song,
// the cover, level.json.gz), served at GET /api/levels/<id>/<file>, and the
// levels in the database; a new level is published, or waits for a review
// with -upload-moderation manual (cmd/ngadmin lists the levels and changes
// their status).

// uploadConverterVersion names the converted level data; bump it when the
// Garupa JSON conversion changes, and the stored levels are converted again.
const uploadConverterVersion = "v1"

const (
	chartFile     = "chart.json"    // the uploaded Garupa JSON
	levelDataFile = "level.json.gz" // the converted level data
	// the custom background's Sonolus background data and configuration
	illustBackgroundDataFile          = "illust-background-data.json.gz"
	illustBackgroundConfigurationFile = "illust-background-configuration.json.gz"
	uploadSignatureWindow             = 5 * time.Minute
	uploadForm                        = "filter"
	uploadPageSize                    = 20
)

type uploadConfig struct {
	dir         string
	keys        [][]byte
	bandwidth   int64 // bytes per second one upload may use
	timeout     time.Duration
	interval    time.Duration
	concurrency int
	clientIP    string // request header with the client address (behind a proxy), "" for the connection's
	moderation  string // auto or manual
}

// maxBytes is the largest request: what -upload-bandwidth carries in
// -upload-timeout.
func (c uploadConfig) maxBytes() int64 { return c.bandwidth * int64(c.timeout/time.Second) }

type uploads struct {
	engine string
	cfg    uploadConfig
	db     atomic.Pointer[db.DB]
	slots  chan struct{}

	mu      sync.Mutex
	clients map[string]time.Time // client → when its last upload started
	nonces  map[string]time.Time // nonce → when it expires
}

func newUploads(engine string, cfg uploadConfig) (*uploads, error) {
	if err := os.MkdirAll(cfg.dir, 0o755); err != nil {
		return nil, err
	}
	switch {
	case cfg.bandwidth <= 0 || cfg.timeout < time.Second:
		return nil, errors.New("-upload-bandwidth and -upload-timeout must be positive")
	case cfg.concurrency < 1:
		return nil, errors.New("-upload-concurrency must be at least 1")
	case cfg.moderation != "auto" && cfg.moderation != "manual":
		return nil, fmt.Errorf("-upload-moderation %q is not auto or manual", cfg.moderation)
	}
	// files of uploads that were interrupted; a recent one may belong to the
	// other devserver while the launcher switches versions
	entries, _ := os.ReadDir(cfg.dir)
	for _, e := range entries {
		if info, err := e.Info(); err == nil && strings.HasPrefix(e.Name(), ".tmp-") && time.Since(info.ModTime()) > time.Hour {
			os.RemoveAll(filepath.Join(cfg.dir, e.Name()))
		}
	}
	return &uploads{engine: engine, cfg: cfg, slots: make(chan struct{}, cfg.concurrency),
		clients: map[string]time.Time{}, nonces: map[string]time.Time{}}, nil
}

// connect opens the database in the background (retrying), then converts
// again the levels of an older converter version.
func (u *uploads) connect(ctx context.Context, url string) {
	for {
		attempt, cancel := context.WithTimeout(ctx, 30*time.Second)
		d, err := db.Open(attempt, url)
		cancel()
		if err == nil {
			u.db.Store(d)
			log.Printf("uploads: database connected")
			u.reconvert(ctx, d)
			return
		}
		log.Printf("uploads: database: %v (retrying in 30 s)", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
		}
	}
}

func (u *uploads) reconvert(ctx context.Context, d *db.DB) {
	levels, _, err := d.Levels(ctx, db.LevelQuery{})
	if err != nil {
		log.Printf("uploads: %v", err)
		return
	}
	for _, l := range levels {
		if l.Converter == uploadConverterVersion {
			continue
		}
		chart, err := os.ReadFile(filepath.Join(u.levelDir(l.ID), chartFile))
		if err == nil {
			var data []byte
			var habahiro bool
			if data, habahiro, err = convertGarupa(chart, levelOptions(l)); err == nil {
				if err = writeFile(filepath.Join(u.levelDir(l.ID), levelDataFile), data); err == nil {
					err = d.SetLevelData(ctx, l.ID, crypto.Hash(data), uploadConverterVersion, habahiro)
				}
			}
		}
		if err != nil {
			log.Printf("uploads: converting %s again: %v", l.ID, err)
		}
	}
}

// levelOptions are the conversion options of an uploaded level.
func levelOptions(l db.Level) levelconv.Options {
	return levelconv.Options{FullLength: l.FullLength, IllustBackground: l.IllustBackgroundFile != ""}
}

// convertGarupa converts a Garupa JSON chart to gzipped level data.
func convertGarupa(chart []byte, opts levelconv.Options) (data []byte, habahiro bool, err error) {
	parsed, err := levelconv.ParseGarupaJSON(chart)
	if err != nil {
		return nil, false, err
	}
	level, _, err := levelconv.Convert(parsed, opts)
	if err != nil {
		return nil, false, err
	}
	if data, err = gzipJSON(level); err != nil {
		return nil, false, err
	}
	return data, habahiroData(data), nil
}

// levelDir is the directory of a level's files.
func (u *uploads) levelDir(id string) string { return filepath.Join(u.cfg.dir, id) }

// writeFile replaces a file atomically.
func writeFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (u *uploads) routes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/levels", u.upload)
	mux.HandleFunc("GET /api/levels/{id}/{file}", u.serveFile)
}

// uploadError answers an upload with a status and a JSON message.
func uploadError(w http.ResponseWriter, status int, format string, args ...any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": fmt.Sprintf(format, args...)})
}

// clientOf is the address the interval applies to.
func (u *uploads) clientOf(r *http.Request) string {
	if u.cfg.clientIP != "" {
		if v := strings.TrimSpace(strings.Split(r.Header.Get(u.cfg.clientIP), ",")[0]); v != "" {
			return v
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// admit starts an upload for a client, or returns how long it must wait.
func (u *uploads) admit(client string, now time.Time) time.Duration {
	u.mu.Lock()
	defer u.mu.Unlock()
	for c, at := range u.clients {
		if now.Sub(at) >= u.cfg.interval {
			delete(u.clients, c)
		}
	}
	if at, ok := u.clients[client]; ok {
		return u.cfg.interval - now.Sub(at)
	}
	u.clients[client] = now
	return 0
}

// useNonce accepts each nonce once while its signature can be valid.
func (u *uploads) useNonce(nonce string, now time.Time) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	for n, expires := range u.nonces {
		if now.After(expires) {
			delete(u.nonces, n)
		}
	}
	if _, used := u.nonces[nonce]; used {
		return false
	}
	u.nonces[nonce] = now.Add(2 * uploadSignatureWindow)
	return true
}

// uploadFields and uploadFiles are the signed parts, in signing order.
var (
	uploadFields = []string{"title", "rating", "artists", "author", "description", "tags", "hidden", "difficulty", "fullLength"}
	uploadFiles  = []string{"chart", "bgm", "cover", "preview", "illustBackground"}
	// requiredFiles are the files every upload has; preview is optional
	requiredFiles = []string{"chart", "bgm", "cover"}
	nonceFormat   = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)
)

// uploadMessage is what an upload's signature signs: a version line, the
// timestamp, the nonce, then the SHA-256 (hex) of each field and file in
// signing order (a missing part is empty), one per line. The signature is
// the HMAC-SHA256 (hex) of the message with an upload key.
func uploadMessage(timestamp, nonce string, fields map[string]string, files map[string][]byte) []byte {
	var b bytes.Buffer
	b.WriteString("NotGarupa-Upload-1\n" + timestamp + "\n" + nonce)
	for _, name := range uploadFields {
		sum := sha256.Sum256([]byte(fields[name]))
		b.WriteString("\n" + hex.EncodeToString(sum[:]))
	}
	for _, name := range uploadFiles {
		sum := sha256.Sum256(files[name])
		b.WriteString("\n" + hex.EncodeToString(sum[:]))
	}
	return b.Bytes()
}

// verify checks an upload's signature headers against the upload keys.
func (u *uploads) verify(r *http.Request, fields map[string]string, files map[string][]byte, now time.Time) error {
	timestamp, nonce := r.Header.Get("X-NotGarupa-Timestamp"), r.Header.Get("X-NotGarupa-Nonce")
	signature, err := hex.DecodeString(r.Header.Get("X-NotGarupa-Signature"))
	if timestamp == "" || nonce == "" || err != nil || len(signature) != sha256.Size {
		return errors.New("the upload is not signed by GarupaEditor")
	}
	seconds, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return errors.New("invalid X-NotGarupa-Timestamp")
	}
	if skew := now.Sub(time.Unix(seconds, 0)); skew > uploadSignatureWindow || skew < -uploadSignatureWindow {
		return errors.New("the upload's timestamp is more than 5 minutes off; check the clock")
	}
	if !nonceFormat.MatchString(nonce) {
		return errors.New("invalid X-NotGarupa-Nonce")
	}
	message := uploadMessage(timestamp, nonce, fields, files)
	for _, key := range u.cfg.keys {
		mac := hmac.New(sha256.New, key)
		mac.Write(message)
		if hmac.Equal(mac.Sum(nil), signature) {
			if !u.useNonce(nonce, now) {
				return errors.New("the upload was already received")
			}
			return nil
		}
	}
	return errors.New("the upload is not signed by GarupaEditor")
}

// readUpload reads the multipart form: the first value of each field and the
// first file of each file part.
func readUpload(r *http.Request) (map[string]string, map[string][]byte, error) {
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, nil, err
	}
	fields, files := map[string]string{}, map[string][]byte{}
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			return fields, files, nil
		} else if err != nil {
			return nil, nil, err
		}
		data, err := io.ReadAll(part)
		if err != nil {
			return nil, nil, err
		}
		name := part.FormName()
		if part.FileName() != "" || isUploadFile(name) {
			if _, ok := files[name]; !ok {
				files[name] = data
			}
		} else if _, ok := fields[name]; !ok {
			fields[name] = string(data)
		}
	}
}

func isUploadFile(name string) bool {
	for _, f := range uploadFiles {
		if f == name {
			return true
		}
	}
	return false
}

func (u *uploads) upload(w http.ResponseWriter, r *http.Request) {
	d := u.db.Load()
	if len(u.cfg.keys) == 0 || d == nil {
		uploadError(w, http.StatusServiceUnavailable, "uploads are not available")
		return
	}
	select {
	case u.slots <- struct{}{}:
		defer func() { <-u.slots }()
	default:
		w.Header().Set("Retry-After", "30")
		uploadError(w, http.StatusTooManyRequests, "another upload is in progress; try again shortly")
		return
	}
	now := time.Now()
	if wait := u.admit(u.clientOf(r), now); wait > 0 {
		seconds := int(wait.Seconds() + 0.999)
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		uploadError(w, http.StatusTooManyRequests, "one upload per %s; try again in %d s", u.cfg.interval, seconds)
		return
	}
	if r.ContentLength > u.cfg.maxBytes() {
		uploadError(w, http.StatusRequestEntityTooLarge, "the upload is %d bytes; at most %d bytes (%s at %d bytes/s)",
			r.ContentLength, u.cfg.maxBytes(), u.cfg.timeout, u.cfg.bandwidth)
		return
	}
	http.NewResponseController(w).SetReadDeadline(now.Add(u.cfg.timeout))
	r.Body = http.MaxBytesReader(w, r.Body, u.cfg.maxBytes())
	fields, files, err := readUpload(r)
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		uploadError(w, http.StatusRequestEntityTooLarge, "the upload is larger than %d bytes (%s at %d bytes/s)",
			u.cfg.maxBytes(), u.cfg.timeout, u.cfg.bandwidth)
		return
	case errors.Is(err, os.ErrDeadlineExceeded):
		uploadError(w, http.StatusRequestTimeout, "the upload took longer than %s", u.cfg.timeout)
		return
	case err != nil:
		uploadError(w, http.StatusBadRequest, "reading the upload: %v", err)
		return
	}
	if err := u.verify(r, fields, files, time.Now()); err != nil {
		uploadError(w, http.StatusUnauthorized, "%v", err)
		return
	}
	level, err := u.accept(r.Context(), d, fields, files, r.UserAgent())
	if err != nil {
		var invalid invalidUpload
		if errors.As(err, &invalid) {
			uploadError(w, http.StatusBadRequest, "%v", err)
		} else {
			log.Printf("uploads: %v", err)
			uploadError(w, http.StatusInternalServerError, "storing the upload failed")
		}
		return
	}
	log.Printf("uploads: %s %q (%s) from %s", level.ID, level.Title, level.Status, u.clientOf(r))
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"uid": level.ID, "status": level.Status})
}

// illustBackgroundTitle names a level's custom background item.
var illustBackgroundTitle = localized("Custom Background", "自定义背景", "自訂背景", "カスタム背景")

// invalidUpload is an upload refused for its content.
type invalidUpload struct{ error }

func invalid(format string, args ...any) error { return invalidUpload{fmt.Errorf(format, args...)} }

// accept checks, converts and stores an upload.
func (u *uploads) accept(ctx context.Context, d *db.DB, fields map[string]string, files map[string][]byte, client string) (db.Level, error) {
	l := db.Level{
		Title: strings.TrimSpace(fields["title"]), Artists: strings.TrimSpace(fields["artists"]),
		Author: strings.TrimSpace(fields["author"]), Description: strings.TrimSpace(fields["description"]),
		Hidden: fields["hidden"] == "true", FullLength: fields["fullLength"] == "true",
		Converter: uploadConverterVersion, Client: client,
		Status: db.StatusPublished, Tags: []string{},
	}
	if u.cfg.moderation == "manual" {
		l.Status = db.StatusPending
	}
	if l.Title == "" {
		return l, invalid("title is required")
	}
	rating, err := strconv.Atoi(strings.TrimSpace(fields["rating"]))
	if err != nil {
		return l, invalid("rating %q is not an integer", fields["rating"])
	}
	l.Rating = rating
	if tags := strings.TrimSpace(fields["tags"]); tags != "" {
		if err := json.Unmarshal([]byte(tags), &l.Tags); err != nil {
			return l, invalid("tags must be a JSON array of strings")
		}
	}
	if d := strings.ToLower(strings.TrimSpace(fields["difficulty"])); d != "" {
		if !slices.Contains(bestdori.DifficultyNames, d) {
			return l, invalid("difficulty %q is not one of %s", fields["difficulty"], strings.Join(bestdori.DifficultyNames, ", "))
		}
		l.Difficulty = d
	}
	for _, name := range requiredFiles {
		if len(files[name]) == 0 {
			return l, invalid("the %s file is required", name)
		}
	}
	// the custom background, before the conversion, which marks it
	var illustFiles map[string][]byte
	if img := files["illustBackground"]; len(img) > 0 {
		config, format, err := image.DecodeConfig(bytes.NewReader(img))
		switch {
		case err != nil:
			return l, invalid("illustBackground is not a PNG or JPEG image")
		case format == "jpeg":
			format = "jpg"
		case format != "png":
			return l, invalid("illustBackground is %s; PNG or JPEG is required", format)
		}
		bgData, err := gzipJSON(resource.BackgroundData{AspectRatio: float64(config.Width) / float64(config.Height), Fit: "cover", Color: "#000000"})
		if err != nil {
			return l, err
		}
		bgConfiguration, err := gzipJSON(resource.BackgroundConfiguration{Scope: "notgarupa", Mask: "#00000000"})
		if err != nil {
			return l, err
		}
		l.IllustBackgroundFile = "illust-background." + format
		l.IllustBackground, l.IllustBackgroundData, l.IllustBackgroundConfiguration = crypto.Hash(img), crypto.Hash(bgData), crypto.Hash(bgConfiguration)
		illustFiles = map[string][]byte{l.IllustBackgroundFile: img, illustBackgroundDataFile: bgData, illustBackgroundConfigurationFile: bgConfiguration}
	}
	data, habahiro, err := convertGarupa(files["chart"], levelOptions(l))
	if err != nil {
		return l, invalid("chart (Garupa JSON): %v", err)
	}
	l.Habahiro = habahiro
	bgmExt := audioExtension(files["bgm"])
	if bgmExt == "" {
		return l, invalid("bgm is not an audio file (%s)", http.DetectContentType(files["bgm"]))
	}
	_, format, err := image.DecodeConfig(bytes.NewReader(files["cover"]))
	switch {
	case err != nil:
		return l, invalid("cover is not a PNG or JPEG image")
	case format == "jpeg":
		format = "jpg"
	case format != "png":
		return l, invalid("cover is %s; PNG or JPEG is required", format)
	}
	l.BGMFile, l.CoverFile = "bgm."+bgmExt, "cover."+format
	levelFiles := map[string][]byte{chartFile: files["chart"], l.BGMFile: files["bgm"], l.CoverFile: files["cover"], levelDataFile: data}
	if preview := files["preview"]; len(preview) > 0 {
		ext := audioExtension(preview)
		if ext == "" {
			return l, invalid("preview is not an audio file (%s)", http.DetectContentType(preview))
		}
		l.PreviewFile, l.Preview = "preview."+ext, crypto.Hash(preview)
		levelFiles[l.PreviewFile] = preview
	}
	for name, content := range illustFiles {
		levelFiles[name] = content
	}
	l.Chart, l.BGM, l.Cover, l.Data = crypto.Hash(files["chart"]), crypto.Hash(files["bgm"]), crypto.Hash(files["cover"]), crypto.Hash(data)

	// the files go to a new directory, which becomes the level's once the
	// level has an id that is free in the database and on disk
	tmp, err := os.MkdirTemp(u.cfg.dir, ".tmp-*")
	if err != nil {
		return l, err
	}
	defer os.RemoveAll(tmp)
	for name, content := range levelFiles {
		if err := writeFile(filepath.Join(tmp, name), content); err != nil {
			return l, err
		}
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return l, err
	}
	for range 5 {
		l.ID = newLevelID()
		dir := u.levelDir(l.ID)
		if _, err := os.Stat(dir); err == nil {
			continue
		}
		if err = os.Rename(tmp, dir); err != nil {
			return l, err
		}
		if err = d.AddLevel(ctx, l); err == nil {
			return l, nil
		}
		// keep the files for the next id, or drop them
		if rerr := os.Rename(dir, tmp); rerr != nil || !strings.Contains(err.Error(), "levels_pkey") {
			os.RemoveAll(dir)
			return l, err
		}
	}
	return l, errors.New("no free level id")
}

// audioExtension is the file extension of an audio file, from what the
// content sniffer finds (MPEG audio frames without an ID3 header are mp3), or
// "" for a file that is not audio.
func audioExtension(data []byte) string {
	switch http.DetectContentType(data) {
	case "audio/mpeg":
		return "mp3"
	case "application/ogg":
		return "ogg"
	case "audio/wave":
		return "wav"
	case "audio/aiff":
		return "aiff"
	case "audio/basic":
		return "au"
	}
	if len(data) >= 2 && data[0] == 0xFF && data[1]&0xE0 == 0xE0 {
		return "mp3"
	}
	return ""
}

var levelIDEncoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// newLevelID is a random level id (8 characters, 40 bits): hidden levels are
// found by their id, so ids are not guessable.
func newLevelID() string {
	b := make([]byte, 5)
	rand.Read(b)
	return levelIDEncoding.EncodeToString(b)
}

// published returns a level that may be shown.
func (u *uploads) published(ctx context.Context, id string) (db.Level, bool) {
	d := u.db.Load()
	if d == nil {
		return db.Level{}, false
	}
	l, err := d.Level(ctx, id)
	if err != nil {
		if !errors.Is(err, db.ErrNotFound) {
			log.Printf("uploads: %s: %v", id, err)
		}
		return db.Level{}, false
	}
	return l, l.Status == db.StatusPublished
}

// serveFile returns a file of a published level: chart.json, the song, the
// cover, the preview clip, level.json.gz or the custom background's files.
func (u *uploads) serveFile(w http.ResponseWriter, r *http.Request) {
	l, ok := u.published(r.Context(), r.PathValue("id"))
	file := r.PathValue("file")
	known := file == chartFile || file == levelDataFile || file == l.BGMFile || file == l.CoverFile ||
		(l.PreviewFile != "" && file == l.PreviewFile) ||
		(l.IllustBackgroundFile != "" && (file == l.IllustBackgroundFile || file == illustBackgroundDataFile || file == illustBackgroundConfigurationFile))
	if !ok || !known {
		http.NotFound(w, r)
		return
	}
	switch file {
	case chartFile:
		w.Header().Set("Content-Type", "application/json")
	case levelDataFile:
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	http.ServeFile(w, r, filepath.Join(u.levelDir(l.ID), file))
}

func (u *uploads) levelItem(ctx sonolusserver.Context, l db.Level) sonolusserver.LevelItemModel {
	same := func(s string) database.LocalizationText { return localized(s, s, s, s) }
	link := func(file, hash string) core.Srl { return srl("/api/levels/"+l.ID+"/"+file, hash) }
	// the difficulty and FULL first, as the official levels have them
	tags := make([]database.DatabaseTag, 0, len(l.Tags)+2)
	if i := slices.Index(bestdori.DifficultyNames, l.Difficulty); i >= 0 {
		tags = append(tags, database.DatabaseTag{Title: same(difficultyTitles[i])})
	}
	if l.FullLength {
		tags = append(tags, database.DatabaseTag{Title: same("FULL")})
	}
	for _, tag := range l.Tags {
		tags = append(tags, database.DatabaseTag{Title: same(tag)})
	}
	bgm := link(l.BGMFile, l.BGM)
	preview := bgm // without a preview clip the song is the preview
	if l.PreviewFile != "" {
		preview = link(l.PreviewFile, l.Preview)
	}
	item := database.DatabaseLevelItem{
		Name: l.ID, Version: 1, Rating: float64(l.Rating),
		Title: same(l.Title), Artists: same(l.Artists), Author: same(l.Author),
		Tags: tags, Engine: u.engine,
		UseSkin: database.DatabaseUseItem{UseDefault: true}, UseBackground: database.DatabaseUseItem{UseDefault: true},
		UseEffect: database.DatabaseUseItem{UseDefault: true}, UseParticle: database.DatabaseUseItem{UseDefault: true},
		Cover: link(l.CoverFile, l.Cover), BGM: bgm, Data: link(levelDataFile, l.Data),
		Preview: ptr(preview),
	}
	if l.Description != "" {
		item.Description = same(l.Description)
	}
	model := sonolusserver.LevelItemModel{DatabaseLevelItem: item}
	if l.IllustBackgroundFile != "" {
		// the level's own background item, given inline (it is in no list)
		image := link(l.IllustBackgroundFile, l.IllustBackground)
		background := database.DatabaseBackgroundItem{
			Name: l.ID + "-illust-background", Version: 2,
			Title: illustBackgroundTitle, Subtitle: same(l.Title), Author: same(l.Author), Tags: []database.DatabaseTag{},
			Thumbnail: image, Image: image,
			Data:          link(illustBackgroundDataFile, l.IllustBackgroundData),
			Configuration: link(illustBackgroundConfigurationFile, l.IllustBackgroundConfiguration),
		}
		model.UseBackground = database.DatabaseUseItem{Item: background.Name}
		model.UseBackgroundItem = &sonolusserver.BackgroundItemModel{DatabaseBackgroundItem: background}
	}
	if l.Habahiro {
		habahiroLevels.Store(l.ID, true)
	}
	return forRequest(ctx, model)
}

func (u *uploads) items(ctx sonolusserver.Context, levels []db.Level) []sonolusserver.LevelItemModel {
	out := make([]sonolusserver.LevelItemModel, len(levels))
	for i, l := range levels {
		out[i] = u.levelItem(ctx, l)
	}
	return out
}

func (u *uploads) install(server *sonolusserver.Sonolus) {
	server.Title = localized("NotGarupa!", "NotGarupa!", "NotGarupa!", "NotGarupa!")
	server.Description = localized("Levels uploaded from GarupaEditor, played with the Ex-Garupa engine",
		"由 GarupaEditor 上传的谱面，使用 Ex-Garupa 引擎游玩",
		"由 GarupaEditor 上傳的譜面，使用 Ex-Garupa 引擎遊玩",
		"GarupaEditor からアップロードされた譜面（Ex-Garupa エンジン）")
	server.Banner = nil
	group := server.Level
	keywords := localized("Keywords", "关键词", "關鍵字", "キーワード")
	group.Searches[uploadForm] = sonolusserver.FormModel{
		Title: localized("Search", "搜索", "搜尋", "検索"),
		Icon:  core.IconSearch,
		Options: sonolusserver.OptionsModel{
			"keywords": sonolusserver.TextOption{OptionBase: sonolusserver.OptionBase{Name: keywords,
				Description: localized("Title, artists, author or tag.", "标题、艺术家、作者或标签。", "標題、藝術家、作者或標籤。", "タイトル、アーティスト、作者、タグ。")},
				Placeholder: keywords},
			"id": sonolusserver.TextOption{OptionBase: sonolusserver.OptionBase{Name: localized("Level ID", "谱面 ID", "譜面 ID", "譜面 ID"),
				Description: localized("Finds exactly this upload, hidden uploads included.", "精准查找该谱面，隐藏谱面也可找到。", "精準查找該譜面，隱藏譜面也可找到。", "この譜面だけを探します。非公開の譜面も見つかります。")},
				Placeholder: localized("the ID GarupaEditor shows", "GarupaEditor 显示的 ID", "GarupaEditor 顯示的 ID", "GarupaEditor に表示された ID")},
		},
		Order: []string{"keywords", "id"},
	}
	info := server.ServerInfoHandler
	server.ServerInfoHandler = func(ctx sonolusserver.Context) (sonolusserver.ServerInfoModel, *sonolusserver.ServerError) {
		model, err := info(ctx)
		if err != nil {
			return model, err
		}
		model.Buttons = append([]coreserver.ServerInfoButton{coreserver.ServerInfoItemButton{Type: core.ItemTypeLevel}}, model.Buttons...)
		return model, nil
	}
	group.InfoHandler = func(ctx sonolusserver.Context, typ string) (sonolusserver.ItemInfoModel[sonolusserver.LevelItemModel], *sonolusserver.ServerError) {
		items := []sonolusserver.LevelItemModel{}
		if d := u.db.Load(); d != nil {
			levels, _, err := d.Levels(context.Background(), db.LevelQuery{Listed: true, Limit: 10})
			if err != nil {
				log.Printf("uploads: newest: %v", err)
			}
			items = u.items(ctx, levels)
		}
		return sonolusserver.ItemInfoModel[sonolusserver.LevelItemModel]{
			Searches: pickAll(group.Searches),
			Sections: []sonolusserver.ItemSectionModel{{
				Title: database.LocalizationText{"en": core.TextNewest}, ItemType: group.Type, Items: items,
				Search: &sonolusserver.ItemSectionSearch{Value: sonolusserver.FormValue{Type: uploadForm, RawOptions: map[string]any{}}, Form: true},
			}},
		}, nil
	}
	group.ListHandler = func(ctx sonolusserver.Context, search sonolusserver.FormValue, page int, cursor string) (sonolusserver.ItemListModel[sonolusserver.LevelItemModel], *sonolusserver.ServerError) {
		out := sonolusserver.ItemListModel[sonolusserver.LevelItemModel]{Searches: pickAll(group.Searches), Items: []sonolusserver.LevelItemModel{}}
		d := u.db.Load()
		if d == nil {
			return out, nil
		}
		opt := func(key string) string { v, _ := search.Options[key].(string); return strings.TrimSpace(v) }
		if id := opt("id"); id != "" {
			if l, ok := u.published(context.Background(), strings.ToLower(id)); ok && page == 0 {
				out.PageCount, out.Items = 1, u.items(ctx, []db.Level{l})
			}
			return out, nil
		}
		levels, total, err := d.Levels(context.Background(), db.LevelQuery{Listed: true, Keywords: opt("keywords"),
			Offset: page * uploadPageSize, Limit: uploadPageSize})
		if err != nil {
			log.Printf("uploads: list: %v", err)
			return out, sonolusserver.StatusError(502)
		}
		out.PageCount = (total + uploadPageSize - 1) / uploadPageSize
		out.Items = u.items(ctx, levels)
		return out, nil
	}
	group.DetailsHandler = func(ctx sonolusserver.Context, name string) (sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel], *sonolusserver.ServerError) {
		l, ok := u.published(context.Background(), name)
		if !ok {
			return sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel]{}, sonolusserver.StatusError(404)
		}
		item := u.levelItem(ctx, l)
		return sonolusserver.ItemDetailsModel[sonolusserver.LevelItemModel]{
			Item: item, Description: item.ItemDescription(), Actions: pickAll(group.Actions),
			Leaderboards: []coreserver.ServerItemLeaderboard{}, Sections: []sonolusserver.ItemSectionModel{},
		}, nil
	}
}
