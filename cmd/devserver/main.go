// Command devserver serves the Ex-Garupa engine together with resource packs
// and levels to a Sonolus client.
//
// It loads every pack directory given with -pack (a sonolus-pack output with
// db.json and repository/) and adds the engine built by `sonolus-go build`
// from -dist, or the engine and packs that the -active file names (written by
// deploy/seed.sh). Each level source (official, bestdori, test) is its own
// Sonolus server at /<source> (sources.go); no level is stored locally: the
// official and community levels come from Bestdori (official.go,
// community.go), the test levels from the Ayachan test server (test.go).
// Packs with garupa-axes.json (skin and particle generators) get a
// combination search (search.go). The engine and the packs are reloaded
// without a restart on SIGHUP and when the active file changes (content.go).
// Every flag can also be given as an environment variable (env.go); /healthz
// answers once the server is up.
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
	resources := flag.String("resources", "../sonolus-notgarupa-engine/resources.json", "the engine's resource name list; loaded items are checked against it (empty skips the check)")
	active := flag.String("active", "", "active file written by deploy/seed.sh (engine and pack directories); replaces -dist, -resources and -pack and is reloaded when it changes")
	activeInterval := flag.Duration("active-interval", 5*time.Second, "how often the -active file is read")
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
	official, err := newOfficial(names.Name, *officialCache, *officialTTL)
	if err != nil {
		log.Fatalf("official: %v", err)
	}
	s := &site{names: names, sources: map[string]levels{
		"official": official,                                                    // official charts from Bestdori (official.go)
		"bestdori": newCommunity(names.Name, *officialCache, *officialTTL),      // community charts from Bestdori (community.go)
		"test":     newTest(names.Name, testCacheDir(*officialCache), *testTTL), // the Ayachan test server (test.go)
	}}
	config := func() (contentConfig, []byte, error) {
		if *active != "" {
			return readActive(*active)
		}
		return contentConfig{Dist: *dist, Resources: *resources, Packs: packs}, nil, nil
	}
	initial, loaded, err := config()
	if err == nil {
		err = s.load(initial)
	}
	if err != nil {
		log.Fatalf("content: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok\n"))
	})
	mux.Handle("/", s)

	httpServer := &http.Server{Addr: *addr, Handler: withSonolusVersion(mux, *version), ReadHeaderTimeout: 30 * time.Second}
	// SIGTERM (docker stop) and SIGINT finish the requests in flight;
	// ListenAndServe returns at once, so main waits for Shutdown
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go s.watch(ctx, config, loaded, *activeInterval)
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
	fmt.Fprintf(os.Stderr, "devserver %s on %s\n", buildVersion, *addr)
	if err := httpServer.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	<-done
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
