package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/WindowsSov8forUs/sonolus-core-go/core"
	"github.com/WindowsSov8forUs/sonolus-core-go/crypto"
	"github.com/WindowsSov8forUs/sonolus-core-go/database"
	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/levelconv"
	sonolusserver "github.com/WindowsSov8forUs/sonolus-server-go"
	"github.com/gin-gonic/gin"
)

func init() { gin.SetMode(gin.ReleaseMode) }

// stubLevels is a level source without levels.
type stubLevels struct{}

func (stubLevels) install(*sonolusserver.Sonolus) {}
func (stubLevels) routes(*http.ServeMux)          {}

var testNames = engineNames{Name: "ex-garupa", Skin: "s", Background: "b", Effect: "e", Particle: "p"}

func gz(t *testing.T, v any) []byte {
	t.Helper()
	data, err := levelconv.GzipJSON(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// writePack writes a pack with one skin, effect, particle and background
// item named as testNames; the skin has the given sprites.
func writePack(t *testing.T, dir string, sprites ...string) {
	t.Helper()
	repo := filepath.Join(dir, "repository")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	add := func(data []byte) core.Srl {
		hash := crypto.Hash(data)
		if err := os.WriteFile(filepath.Join(repo, hash), data, 0o644); err != nil {
			t.Fatal(err)
		}
		return srl("/sonolus/repository/"+hash, hash)
	}
	named := func(names ...string) []map[string]string {
		out := []map[string]string{}
		for _, n := range names {
			out = append(out, map[string]string{"name": n})
		}
		return out
	}
	png := add([]byte("png"))
	db := database.Database{
		Skins: []database.DatabaseSkinItem{{Name: testNames.Skin, Title: text("s"), Tags: []database.DatabaseTag{},
			Thumbnail: png, Data: add(gz(t, map[string]any{"sprites": named(sprites...)})), Texture: png}},
		Effects: []database.DatabaseEffectItem{{Name: testNames.Effect, Title: text("e"), Tags: []database.DatabaseTag{},
			Thumbnail: png, Data: add(gz(t, map[string]any{"clips": named()})), Audio: png}},
		Particles: []database.DatabaseParticleItem{{Name: testNames.Particle, Title: text("p"), Tags: []database.DatabaseTag{},
			Thumbnail: png, Data: add(gz(t, map[string]any{"effects": named()})), Texture: png}},
		Backgrounds: []database.DatabaseBackgroundItem{{Name: testNames.Background, Title: text("b"), Tags: []database.DatabaseTag{},
			Thumbnail: png, Data: png, Image: png, Configuration: png}},
	}
	raw, err := json.Marshal(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "db.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeEngine writes an engine dist whose resources.json requires the given
// skin sprites; configuration tells the builds apart.
func writeEngine(t *testing.T, dir, configuration string, sprites ...string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"EngineConfiguration": configuration, "EnginePlayData": "play", "EngineWatchData": "watch",
		"EnginePreviewData": "preview", "EngineTutorialData": "tutorial",
	}
	list, _ := json.Marshal(map[string]any{"skin": map[string]any{"ordinary": sprites}})
	files["resources.json"] = string(list)
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func testSite() *site {
	return &site{names: testNames, sources: map[string]levels{
		"official": stubLevels{}, "bestdori": stubLevels{}, "test": stubLevels{}, "notgarupa": stubLevels{},
	}}
}

func get(s *site, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

// engineConfigurationHash is the configuration hash of the engine item that
// /official serves.
func engineConfigurationHash(t *testing.T, s *site) string {
	t.Helper()
	w := get(s, "/official/sonolus/engines/"+testNames.Name)
	if w.Code != http.StatusOK {
		t.Fatalf("engine details: %d %s", w.Code, w.Body)
	}
	var details struct {
		Item struct {
			Configuration struct{ Hash string } `json:"configuration"`
		} `json:"item"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &details); err != nil {
		t.Fatal(err)
	}
	return details.Item.Configuration.Hash
}

func TestSiteReload(t *testing.T) {
	dir := t.TempDir()
	pack := filepath.Join(dir, "pack")
	writePack(t, pack, "A")
	writeEngine(t, filepath.Join(dir, "v1"), "one", "A")
	writeEngine(t, filepath.Join(dir, "v2"), "two", "A")
	writeEngine(t, filepath.Join(dir, "v3"), "three", "A", "B")
	config := func(engine string) contentConfig {
		dist := filepath.Join(dir, engine)
		return contentConfig{Dist: dist, Resources: filepath.Join(dist, "resources.json"), Packs: []string{pack}}
	}

	s := testSite()
	if err := s.load(config("v1")); err != nil {
		t.Fatal(err)
	}
	one := engineConfigurationHash(t, s)
	if one != crypto.Hash([]byte("one")) {
		t.Fatalf("configuration hash %s", one)
	}

	if err := s.load(config("v2")); err != nil {
		t.Fatal(err)
	}
	two := engineConfigurationHash(t, s)
	if two != crypto.Hash([]byte("two")) {
		t.Fatalf("after reload: configuration hash %s", two)
	}
	for _, source := range levelSources {
		for hash, want := range map[string]string{one: "one", two: "two"} {
			w := get(s, source.path+"/sonolus/repository/"+hash)
			if w.Code != http.StatusOK || w.Body.String() != want {
				t.Errorf("%s repository %s: %d %q, want %q", source.key, hash, w.Code, w.Body, want)
			}
		}
	}

	// v3 declares a sprite the pack lacks: the check fails and v2 stays
	err := s.load(config("v3"))
	if err == nil || !strings.Contains(err.Error(), `skin "s" lacks 1 of the 2 names`) {
		t.Fatalf("load v3: %v", err)
	}
	if got := engineConfigurationHash(t, s); got != two {
		t.Errorf("after the failed load: configuration hash %s, want v2's %s", got, two)
	}

	// an engine item name no pack provides fails too
	s.names.Skin = "missing"
	if err := s.load(config("v2")); err == nil || !strings.Contains(err.Error(), `engine skin "missing"`) {
		t.Errorf("load with a missing skin: %v", err)
	}
}

func TestReadActive(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "active.json")
	raw := []byte(`{"engine": "engine/v0.1.0", "packs": ["packs/skin/v0.1.0", "/abs/pack"]}`)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	config, got, err := readActive(path)
	if err != nil {
		t.Fatal(err)
	}
	want := contentConfig{
		Dist:          filepath.Join(dir, "engine/v0.1.0"),
		Resources:     filepath.Join(dir, "engine/v0.1.0/resources.json"),
		Packs:         []string{filepath.Join(dir, "packs/skin/v0.1.0"), "/abs/pack"},
		EngineVersion: "v0.1.0",
		PackVersions:  map[string]string{"skin": "v0.1.0"},
	}
	if !reflect.DeepEqual(config, want) || !bytes.Equal(got, raw) {
		t.Errorf("readActive = %+v, %q", config, got)
	}

	if err := os.WriteFile(path, []byte(`{"engine": "engine/v0.1.0", "packs": []}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readActive(path); err == nil {
		t.Error("an active file without packs must fail")
	}
}

func TestInternalStatus(t *testing.T) {
	dir := t.TempDir()
	pack1 := filepath.Join(dir, "packs/skin/v0.1.0")
	pack2 := filepath.Join(dir, "packs/skin/v0.2.0")
	writePack(t, pack1, "A")
	writePack(t, pack2, "A")
	eng1 := filepath.Join(dir, "engine/v0.1.0")
	eng2 := filepath.Join(dir, "engine/v0.2.0")
	engBad := filepath.Join(dir, "engine/v0.3.0")
	writeEngine(t, eng1, "one", "A")
	writeEngine(t, eng2, "two", "A")
	writeEngine(t, engBad, "three", "A", "B")

	s := testSite()
	if err := s.load(contentConfig{Dist: eng1, Resources: filepath.Join(eng1, "resources.json"), Packs: []string{pack1}, EngineVersion: "local", PackVersions: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	mux := newMux(s, "1.1.4")

	readStatus := func() map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://example.com/internal/status", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("/internal/status: %d %s", w.Code, w.Body.String())
		}
		var m map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}

	got := readStatus()
	if got["serverVersion"] != buildVersion || got["sonolusVersion"] != "1.1.4" || got["engineVersion"] != "local" {
		t.Errorf("local status = %#v", got)
	}
	if packs, ok := got["packs"].(map[string]any); !ok || len(packs) != 0 {
		t.Errorf("local packs = %#v, want empty object", got["packs"])
	}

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

	// Rejected v0.3.0 must NOT be reported; v0.2.0 remains active.
	if err := s.load(writeActive(`{"engine":"engine/v0.3.0","packs":["packs/skin/v0.2.0"]}`)); err == nil {
		t.Fatal("expected v0.3.0 load failure")
	}
	afterFail := readStatus()
	if afterFail["engineVersion"] != "v0.2.0" || !reflect.DeepEqual(afterFail["packs"], map[string]any{"skin": "v0.2.0"}) {
		t.Errorf("after failed load status = %#v, want v0.2.0", afterFail)
	}
}
