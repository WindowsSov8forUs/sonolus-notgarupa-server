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
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/bestdori"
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
	statusFile := flag.String("status-file", "", "file recording each content load (the sha256 of the active file served, the last failure)")
	listenFD := flag.Int("listen-fd", 0, "serve on this inherited listening socket instead of -addr (cmd/launcher)")
	readyFD := flag.Int("ready-fd", 0, "write \"ready\" to this inherited file once serving (cmd/launcher)")
	name := flag.String("name", "ex-garupa", "engine item name")
	skin := flag.String("skin", "garupa-skin00-skin00-skin00", "skin item name used by the engine")
	background := flag.String("background", "garupa-skin00", "background item name used by the engine")
	effect := flag.String("effect", "garupa-skin00", "effect item name used by the engine")
	particle := flag.String("particle", "garupa-skin00-skin00", "particle item name used by the engine")
	version := flag.String("sonolus-version", "1.1.4", "Sonolus-Version header sent on /sonolus routes; empty omits it")
	officialCache := flag.String("official-cache", ".cache/official", "cache directory of the Bestdori and Ayachan downloads and converted charts (/test uses its test/ subdirectory)")
	officialTTL := flag.Duration("official-cache-ttl", 7*24*time.Hour, "remove /official and /bestdori cache files unused for this long")
	testTTL := flag.Duration("test-cache-ttl", 24*time.Hour, "remove /test cache files unused for this long")
	databaseURL := flag.String("database-url", "", "PostgreSQL connection string of the uploaded levels; empty uses the PG* variables when PGHOST is set")
	uploadDir := flag.String("uploads", ".cache/uploads", "directory of the uploaded levels' files (by SHA-1)")
	uploadKeys := flag.String("upload-keys", "", "comma-separated keys that GarupaEditor signs uploads with; empty disables uploads")
	uploadBandwidth := flag.Int64("upload-bandwidth", 1<<20, "bytes per second one upload may use; with -upload-timeout it bounds the upload size")
	uploadTimeout := flag.Duration("upload-timeout", time.Minute, "how long one upload may take")
	uploadInterval := flag.Duration("upload-interval", time.Minute, "a Bestdori account may start one upload per interval")
	uploadConcurrency := flag.Int("upload-concurrency", 1, "uploads received at once")
	uploadClientIP := flag.String("upload-client-ip", "", "request header with the client address behind a proxy (e.g. CF-Connecting-IP); empty uses the connection's")
	uploadModeration := flag.String("upload-moderation", "auto", "auto publishes uploads; manual keeps them pending until reviewed (cmd/ngadmin)")
	uploadMinClient := flag.String("upload-min-client-version", "", "the oldest GarupaEditor version that may upload (e.g. 0.4.0-alpha.9); empty accepts any version that signs uploads")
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
	var keys [][]byte
	for _, key := range strings.Split(*uploadKeys, ",") {
		if key = strings.TrimSpace(key); key != "" {
			keys = append(keys, []byte(key))
		}
	}
	uploaded, err := newUploads(names.Name, uploadConfig{dir: *uploadDir, keys: keys, bandwidth: *uploadBandwidth,
		timeout: *uploadTimeout, interval: *uploadInterval, concurrency: *uploadConcurrency,
		clientIP: *uploadClientIP, moderation: *uploadModeration,
		minClient: *uploadMinClient, accounts: bestdori.NewClient(*officialCache)})
	if err != nil {
		log.Fatalf("uploads: %v", err)
	}
	if *databaseURL != "" || os.Getenv("PGHOST") != "" {
		uploaded.dbConfigured.Store(true)
		go uploaded.connect(context.Background(), *databaseURL)
	} else {
		log.Printf("uploads: no database; the NotGarupa! server lists no levels")
	}
	s := &site{names: names, sources: map[string]levels{
		"official":  official,                                                    // official charts from Bestdori (official.go)
		"bestdori":  newCommunity(names.Name, *officialCache, *officialTTL),      // community charts from Bestdori (community.go)
		"test":      newTest(names.Name, testCacheDir(*officialCache), *testTTL), // the Ayachan test server (test.go)
		"notgarupa": uploaded,                                                    // levels uploaded from GarupaEditor (uploads.go)
	}}
	config := func() (contentConfig, []byte, error) {
		if *active != "" {
			return readActive(*active)
		}
		return contentConfig{
			Dist:          *dist,
			Resources:     *resources,
			Packs:         packs,
			EngineVersion: "local",
			PackVersions:  map[string]string{},
		}, nil, nil
	}
	initial, loaded, err := config()
	if err == nil {
		err = s.load(initial)
	}
	if err != nil {
		writeStatus(*statusFile, contentStatus{Failed: digest(loaded), Error: err.Error()})
		log.Fatalf("content: %v", err)
	}
	writeStatus(*statusFile, contentStatus{Loaded: digest(loaded)})

	mux := newMux(s, uploaded, *version)

	var listener net.Listener
	if *listenFD > 0 {
		listener, err = net.FileListener(os.NewFile(uintptr(*listenFD), "listener"))
	} else {
		listener, err = net.Listen("tcp", *addr)
	}
	if err != nil {
		log.Fatal(err)
	}
	conns := &connTracker{busy: map[net.Conn]bool{}}
	httpServer := &http.Server{Handler: withSonolusVersion(mux, *version), ReadHeaderTimeout: 30 * time.Second, ConnState: conns.track}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go s.watch(ctx, config, loaded, *activeInterval, *statusFile)
	done := make(chan struct{})
	served := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		log.Printf("shutting down")
		shutdown, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		// SIGTERM (docker stop, or the launcher once the next devserver
		// serves) stops accepting first and answers the connections already
		// accepted: Shutdown would close a connection whose request it reads
		// only after it began, unanswered. The launcher's socket stays open
		// for the next devserver.
		listener.Close()
		<-served
		conns.wait(shutdown)
		if err := httpServer.Shutdown(shutdown); err != nil {
			log.Printf("shutdown: %v", err)
		}
	}()
	fmt.Fprintf(os.Stderr, "devserver %s on %s\n", buildVersion, listener.Addr())
	if *readyFD > 0 {
		ready := os.NewFile(uintptr(*readyFD), "ready")
		ready.WriteString("ready\n")
		ready.Close()
	}
	err = httpServer.Serve(listener)
	close(served)
	if ctx.Err() == nil {
		log.Fatal(err)
	}
	<-done
}

func newMux(s *site, u *uploads, sonolusVersion string) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok\n"))
	})
	registerWebRoutes(mux, s, u, sonolusVersion)
	mux.Handle("/", s)
	return mux
}

// connTracker follows the connections that have a request to read or answer
// (new or active), so a shutdown can wait for them.
type connTracker struct {
	mu   sync.Mutex
	busy map[net.Conn]bool
}

func (t *connTracker) track(c net.Conn, state http.ConnState) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if state == http.StateNew || state == http.StateActive {
		t.busy[c] = true
	} else {
		delete(t.busy, c)
	}
}

// wait returns once no connection is new or active, or when ctx ends.
func (t *connTracker) wait(ctx context.Context) {
	for {
		t.mu.Lock()
		n := len(t.busy)
		t.mu.Unlock()
		if n == 0 {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Millisecond):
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
