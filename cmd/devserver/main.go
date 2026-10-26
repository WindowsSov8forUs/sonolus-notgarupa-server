// Command devserver serves the Ex-Garupa engine together with resource packs
// and levels to a Sonolus client.
//
// It loads every pack directory given with -pack (a sonolus-pack output with
// db.json and repository/) and adds the engine built by `sonolus-go build`
// from -dist. Each level source (official, bestdori, test) is its own Sonolus
// server at /<source> (sources.go); no level is stored locally: the official
// and community levels come from Bestdori (official.go, community.go), the
// test levels from the Ayachan test server (test.go). Packs with
// garupa-axes.json (skin and particle generators) get a combination search
// (search.go). Every flag can also be given as an environment variable
// (env.go); /healthz answers once the server is up.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/WindowsSov8forUs/sonolus-core-go/core"
	"github.com/WindowsSov8forUs/sonolus-core-go/database"
	sonolusserver "github.com/WindowsSov8forUs/sonolus-server-go"
	"github.com/gin-gonic/gin"
)

// buildVersion is the release tag, set at build time with
// -ldflags "-X main.buildVersion=…".
var buildVersion = "dev"

type packList []string

func (p *packList) String() string     { return strings.Join(*p, ",") }
func (p *packList) Set(v string) error { *p = append(*p, v); return nil }

func main() {
	var packs packList
	addr := flag.String("addr", ":8080", "listen address")
	dist := flag.String("dist", "../sonolus-notgarupa-engine/dist/ex-garupa", "engine directory written by sonolus-go build")
	resources := flag.String("resources", "../sonolus-notgarupa-engine/resources.json", "the engine's resource name list; loaded items are checked against it")
	name := flag.String("name", "ex-garupa", "engine item name")
	skin := flag.String("skin", "garupa-skin00-skin00-skin00", "skin item name used by the engine")
	background := flag.String("background", "garupa-skin00", "background item name used by the engine")
	effect := flag.String("effect", "garupa-skin00", "effect item name used by the engine")
	particle := flag.String("particle", "garupa-skin00-skin00", "particle item name used by the engine")
	version := flag.String("sonolus-version", "1.1.4", "Sonolus-Version header sent on /sonolus routes; empty omits it")
	officialCache := flag.String("official-cache", ".cache/official", "cache directory of the Bestdori and Ayachan downloads and converted charts (/test uses its test/ subdirectory)")
	officialTTL := flag.Duration("official-cache-ttl", 7*24*time.Hour, "remove /official and /bestdori cache files unused for this long")
	testTTL := flag.Duration("test-cache-ttl", 24*time.Hour, "remove /test cache files unused for this long")
	printVersion := flag.Bool("version", false, "print the version and exit")
	flag.Var(&packs, "pack", "sonolus pack directory to load (repeatable; "+envName("pack")+" is a comma-separated list)")
	flag.Parse()
	if *printVersion {
		fmt.Println(buildVersion)
		return
	}
	if err := applyEnv(flag.CommandLine); err != nil {
		log.Fatal(err)
	}

	gin.SetMode(gin.ReleaseMode)
	names := engineNames{Name: *name, Skin: *skin, Background: *background, Effect: *effect, Particle: *particle}
	axes, err := loadAxes(packs)
	if err != nil {
		log.Fatalf("search: %v", err)
	}
	// one Sonolus server per level source under /<source>; resource
	// URLs (/sonolus/repository/…) are relative to the server address, so
	// each server serves its own
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok\n"))
	})
	for i, source := range levelSources {
		server, engine, err := newServer(source, packs, *dist, names, axes)
		if err != nil {
			log.Fatalf("%s: %v", source.key, err)
		}
		if i == 0 {
			checkReferences(server, engine)
		}
		handler := server.Handler()
		switch source.key {
		case "official":
			// official charts come from Bestdori (official.go)
			if handler, err = setupOfficial(server, engine, *officialCache, *officialTTL); err != nil {
				log.Fatalf("official: %v", err)
			}
		case "bestdori":
			// community charts come from Bestdori (community.go)
			if handler, err = setupCommunity(server, engine, *officialCache, *officialTTL); err != nil {
				log.Fatalf("bestdori: %v", err)
			}
		case "test":
			// test charts come from the Ayachan test server (test.go)
			if handler, err = setupTest(server, engine, testCacheDir(*officialCache), *testTTL); err != nil {
				log.Fatalf("test: %v", err)
			}
		}
		prefix := "/" + source.key
		mux.Handle(prefix+"/", http.StripPrefix(prefix, handler))
		fmt.Fprintf(os.Stderr, "%s: engine %q\n", prefix, engine)
	}
	checkResources(*resources, packs, names)

	httpServer := &http.Server{Addr: *addr, Handler: withSonolusVersion(mux, *version), ReadHeaderTimeout: 30 * time.Second}
	// SIGTERM (docker stop) and SIGINT finish the requests in flight;
	// ListenAndServe returns at once, so main waits for Shutdown
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		log.Printf("shutting down")
		shutdown, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdown); err != nil {
			log.Printf("shutdown: %v", err)
		}
	}()
	fmt.Fprintf(os.Stderr, "devserver %s: %d pack(s) on %s\n", buildVersion, len(packs), *addr)
	if err := httpServer.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	<-done
}

// newServer is the Sonolus server of a level source with the packs and the
// engine; the source's setup adds the levels.
func newServer(source levelSource, packs []string, dist string, names engineNames, axes map[string][]itemAxes) (*sonolusserver.Sonolus, string, error) {
	server := sonolusserver.New(sonolusserver.Options{})
	for _, pack := range packs {
		if err := server.Load(pack); err != nil {
			return nil, "", fmt.Errorf("load pack %s: %w", pack, err)
		}
	}
	server.Title = database.LocalizationText{}
	for locale, title := range source.title {
		server.Title[locale] = core.Text("NotGarupa Dev Server · " + string(title))
	}
	engine, err := addEngine(server, dist, names)
	if err != nil {
		return nil, "", fmt.Errorf("engine: %w", err)
	}
	setupHabahiro(server)
	setupSearch(server.Skin, axes["skins"])
	setupSearch(server.Particle, axes["particles"])
	return server, engine, nil
}

// checkReferences warns about engine resource names that no loaded pack provides.
func checkReferences(server *sonolusserver.Sonolus, engine string) {
	for _, item := range server.Engine.Items {
		if item.Name != engine {
			continue
		}
		has := func(names []string, want string) bool {
			for _, name := range names {
				if name == want {
					return true
				}
			}
			return false
		}
		var skins, backgrounds, effects, particles []string
		for _, s := range server.Skin.Items {
			skins = append(skins, s.Name)
		}
		for _, b := range server.Background.Items {
			backgrounds = append(backgrounds, b.Name)
		}
		for _, e := range server.Effect.Items {
			effects = append(effects, e.Name)
		}
		for _, p := range server.Particle.Items {
			particles = append(particles, p.Name)
		}
		for _, check := range []struct {
			kind, want string
			names      []string
		}{
			{"skin", item.Skin, skins},
			{"background", item.Background, backgrounds},
			{"effect", item.Effect, effects},
			{"particle", item.Particle, particles},
		} {
			if !has(check.names, check.want) {
				log.Printf("warning: engine %s %q is not provided by any loaded pack", check.kind, check.want)
			}
		}
	}
}

// withSonolusVersion replaces the Sonolus-Version header that sonolus-server-go
// hard-codes (1.1.1, which current clients reject) with the given value, or
// removes it when the value is empty.
func withSonolusVersion(next http.Handler, version string) http.Handler {
	var mu sync.Mutex
	seen := map[string]bool{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// level list queries (which search values the client sends)
		if strings.HasSuffix(r.URL.Path, "/sonolus/levels/list") {
			log.Printf("levels/list %s", r.URL.RawQuery)
		}
		// log each client localization once (which texts the client asks for)
		if l := r.URL.Query().Get("localization"); l != "" {
			mu.Lock()
			if !seen[l] {
				seen[l] = true
				log.Printf("client localization %q", l)
			}
			mu.Unlock()
		}
		next.ServeHTTP(&versionWriter{ResponseWriter: w, version: version}, r)
	})
}

type versionWriter struct {
	http.ResponseWriter
	version string
	wrote   bool
}

func (w *versionWriter) fix() {
	if w.wrote {
		return
	}
	w.wrote = true
	header := w.Header()
	if header.Get("Sonolus-Version") == "" {
		return
	}
	if w.version == "" {
		header.Del("Sonolus-Version")
	} else {
		header.Set("Sonolus-Version", w.version)
	}
}

func (w *versionWriter) WriteHeader(code int) {
	w.fix()
	w.ResponseWriter.WriteHeader(code)
}

func (w *versionWriter) Write(data []byte) (int, error) {
	w.fix()
	return w.ResponseWriter.Write(data)
}

func (w *versionWriter) Flush() {
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		w.fix()
		flusher.Flush()
	}
}
