package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/WindowsSov8forUs/sonolus-core-go/core"
	"github.com/WindowsSov8forUs/sonolus-core-go/database"
	sonolusserver "github.com/WindowsSov8forUs/sonolus-server-go"
)

// The content of the site that can change while it runs is the engine and
// the resource packs. A content set loads them into one Sonolus server per
// level source; the site serves the current set and replaces it atomically
// once a new one is built and checked, so requests in flight finish on the
// set they started with. The level sources (catalogs, caches and their
// timers) outlive the sets.

type contentConfig struct {
	Dist          string            // engine directory written by sonolus-go build
	Resources     string            // the engine's resources.json; "" skips the name check
	Packs         []string          // sonolus pack directories
	EngineVersion string            // active engine version tag, or "local"
	PackVersions  map[string]string // active pack version tags by kind
}

// activeContent is the active file that deploy/seed.sh writes
// (/data/active.json): the engine and pack directories, relative to the file.
// The engine directory holds the engine's resources.json.
type activeContent struct {
	Engine string   `json:"engine"`
	Packs  []string `json:"packs"`
}

// readActive reads the active file; raw is its content.
func readActive(path string) (config contentConfig, raw []byte, err error) {
	if raw, err = os.ReadFile(path); err != nil {
		return config, nil, err
	}
	var active activeContent
	if err := json.Unmarshal(raw, &active); err != nil {
		return config, raw, fmt.Errorf("%s: %w", path, err)
	}
	if active.Engine == "" || len(active.Packs) == 0 {
		return config, raw, fmt.Errorf("%s: no engine or no packs", path)
	}
	abs := func(p string) string {
		if filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(filepath.Dir(path), p)
	}
	config.Dist = abs(active.Engine)
	config.Resources = filepath.Join(config.Dist, "resources.json")
	config.EngineVersion = filepath.Base(filepath.Clean(active.Engine))
	config.PackVersions = map[string]string{}
	for _, pack := range active.Packs {
		config.Packs = append(config.Packs, abs(pack))
		clean := filepath.Clean(pack)
		kind := filepath.Base(filepath.Dir(clean))
		ver := filepath.Base(clean)
		switch kind {
		case "skin", "effect", "particle", "background":
			if ver != "" && ver != "." && ver != string(filepath.Separator) {
				config.PackVersions[kind] = ver
			}
		}
	}
	return config, raw, nil
}

type contentSet struct {
	config  contentConfig
	handler http.Handler
	// engineFiles are the EngineData files by repository hash. The next set
	// keeps serving them: a client that read the engine item before the
	// switch may still download them.
	engineFiles map[string][]byte
}

type site struct {
	names   engineNames
	sources map[string]levels // by levelSource key

	mu      sync.Mutex // one load at a time
	current atomic.Pointer[contentSet]
}

func (s *site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.current.Load().handler.ServeHTTP(w, r)
}

// load builds a content set and makes it current once it passes the checks;
// on error the current set stays.
func (s *site) load(config contentConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	start := time.Now()
	set, err := s.build(config, s.current.Load())
	if err != nil {
		return err
	}
	s.current.Store(set)
	log.Printf("content: engine %s and %d pack(s) loaded in %s", config.Dist, len(config.Packs), time.Since(start).Round(time.Millisecond))
	return nil
}

// build loads a content set: one Sonolus server per level source with the
// packs, the engine and the source's levels, under /<source key>. Resource
// URLs (/sonolus/repository/…) are relative to the server address, so each
// server serves its own.
func (s *site) build(config contentConfig, previous *contentSet) (*contentSet, error) {
	axes, err := loadAxes(config.Packs)
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	set := &contentSet{config: config}
	mux := http.NewServeMux()
	for i, source := range levelSources {
		server := sonolusserver.New(sonolusserver.Options{})
		for _, pack := range config.Packs {
			if err := server.Load(pack); err != nil {
				return nil, fmt.Errorf("load pack %s: %w", pack, err)
			}
		}
		server.Title = database.LocalizationText{}
		for locale, title := range source.title {
			server.Title[locale] = core.Text("NotGarupa Dev Server · " + string(title))
		}
		engine, files, err := addEngine(server, config.Dist, s.names)
		if err != nil {
			return nil, fmt.Errorf("engine: %w", err)
		}
		if i == 0 {
			if err := checkReferences(server, engine); err != nil {
				return nil, err
			}
			set.engineFiles = files
		}
		if previous != nil {
			for hash, data := range previous.engineFiles {
				if files[hash] == nil {
					server.AddBytes(data, hash)
				}
			}
		}
		setupHabahiro(server)
		setupSearch(server.Skin, axes["skins"])
		setupSearch(server.Particle, axes["particles"])
		levels := s.sources[source.key]
		levels.install(server)

		handler := http.NewServeMux()
		levels.routes(handler)
		handler.Handle("/", server.Handler())
		if source.path == "" {
			mux.Handle("/", handler)
		} else {
			mux.Handle(source.path+"/", http.StripPrefix(source.path, handler))
		}
	}
	if err := checkResources(config.Resources, config.Packs, s.names); err != nil {
		return nil, err
	}
	set.handler = mux
	return set, nil
}

// checkReferences reports the engine's resource items that no loaded pack
// provides.
func checkReferences(server *sonolusserver.Sonolus, engine string) error {
	var problems []string
	for _, item := range server.Engine.Items {
		if item.Name != engine {
			continue
		}
		for _, check := range []struct {
			kind, want string
			names      []string
		}{
			{"skin", item.Skin, itemNames(server.Skin.Items)},
			{"background", item.Background, itemNames(server.Background.Items)},
			{"effect", item.Effect, itemNames(server.Effect.Items)},
			{"particle", item.Particle, itemNames(server.Particle.Items)},
		} {
			if !slices.Contains(check.names, check.want) {
				problems = append(problems, fmt.Sprintf("engine %s %q is not provided by any loaded pack", check.kind, check.want))
			}
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

func itemNames[T sonolusserver.ItemModel](items []T) []string {
	names := make([]string, len(items))
	for i, item := range items {
		names[i] = item.ItemName()
	}
	return names
}

// contentStatus is the -status-file: the sha256 of the active file content
// being served and of the last one that failed to load, with its error. The
// launcher (cmd/launcher) reads it to learn whether the server took an update.
type contentStatus struct {
	Loaded string    `json:"loaded"`
	Failed string    `json:"failed,omitempty"`
	Error  string    `json:"error,omitempty"`
	Time   time.Time `json:"time"`
}

func digest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// writeStatus replaces the status file atomically; an empty path writes
// nothing.
func writeStatus(path string, status contentStatus) {
	if path == "" {
		return
	}
	status.Time = time.Now().UTC()
	data, _ := json.Marshal(status)
	tmp := path + ".tmp"
	err := os.WriteFile(tmp, data, 0o644)
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		log.Printf("status: %v", err)
	}
}

// watch reloads the content until ctx ends: on SIGHUP, and with an active
// file whenever its content differs from the content being served (seed.sh
// replaces it atomically; it is read every interval). A failed load keeps the
// current set and is not retried until the file changes again or SIGHUP.
// Each load attempt is recorded in the status file.
func (s *site) watch(ctx context.Context, config func() (contentConfig, []byte, error), loaded []byte, interval time.Duration, statusPath string) {
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	var tick <-chan time.Time
	if loaded != nil {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		tick = ticker.C
	}
	status := contentStatus{Loaded: digest(loaded)}
	last := loaded
	for {
		forced := false
		select {
		case <-ctx.Done():
			return
		case <-hup:
			forced = true
		case <-tick:
		}
		next, raw, err := config()
		if err != nil {
			if forced || !bytes.Equal(raw, last) {
				log.Printf("content: %v (keeping the current content)", err)
				status.Failed, status.Error = digest(raw), err.Error()
				writeStatus(statusPath, status)
			}
			last = raw
			continue
		}
		if !forced && (bytes.Equal(raw, last) || bytes.Equal(raw, loaded)) {
			last = raw
			continue
		}
		last = raw
		if err := s.load(next); err != nil {
			log.Printf("content: %v (keeping the current content)", err)
			status.Failed, status.Error = digest(raw), err.Error()
		} else {
			loaded = raw
			status = contentStatus{Loaded: digest(raw)}
		}
		writeStatus(statusPath, status)
	}
}
