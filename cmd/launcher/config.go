package main

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// policy says what the updater does with a new release.
type policy string

const (
	policyAuto   policy = "auto"   // install it
	policyNotify policy = "notify" // report it (status, log); `launcher apply` installs it
	policyOff    policy = "off"    // do not check
)

type config struct {
	addr     string // listen address
	data     string // state directory (NOTGARUPA_DATA)
	app      string // the image's programs: devserver, seed.sh
	socket   string // control socket
	interval time.Duration
	content  policy
	server   policy
	token    string // GitHub token for the private server repository
	database string // PostgreSQL connection string; "" uses the PG* variables if PGHOST is set
	owner    string
	api      string
	ready    time.Duration     // how long a new devserver may take to become ready
	loadWait time.Duration     // how long the server may take to load updated content
	versions map[string]string // requested version of each component: a tag or "latest"
}

// components are the content components in active file order: the engine
// and the generators of the four pack types.
var components = []string{"engine", "skin", "effect", "particle", "background"}

func componentRepo(c string) string {
	if c == "engine" {
		return "sonolus-notgarupa-engine"
	}
	return "sonolus-notgarupa-" + c + "-generator"
}

// componentEnv is the seed.sh variable that pins a component's version.
func componentEnv(c string) string {
	if c == "engine" {
		return "NOTGARUPA_ENGINE_VERSION"
	}
	return "NOTGARUPA_" + strings.ToUpper(c) + "_GENERATOR_VERSION"
}

const serverRepo = "sonolus-notgarupa-server"

func env(name, fallback string) string {
	if v, ok := os.LookupEnv(name); ok && v != "" {
		return v
	}
	return fallback
}

func envDuration(name string, fallback time.Duration) time.Duration {
	v := env(name, "")
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		log.Fatalf("launcher: %s: %v", name, err)
	}
	return d
}

func envPolicy(name string, fallback policy) policy {
	switch p := policy(env(name, string(fallback))); p {
	case policyAuto, policyNotify, policyOff:
		return p
	default:
		log.Fatalf("launcher: %s: %q is not auto, notify or off", name, p)
		return ""
	}
}

func loadConfig() config {
	log.SetFlags(log.LstdFlags)
	log.SetPrefix("launcher: ")
	cfg := config{
		addr:     env("NOTGARUPA_ADDR", ":8080"),
		data:     env("NOTGARUPA_DATA", "/data"),
		app:      env("NOTGARUPA_APP", "/app"),
		socket:   env("NOTGARUPA_LAUNCHER_SOCKET", "/tmp/notgarupa-launcher.sock"),
		interval: envDuration("NOTGARUPA_UPDATE_INTERVAL", 6*time.Hour),
		content:  envPolicy("NOTGARUPA_UPDATE_CONTENT", policyAuto),
		server:   envPolicy("NOTGARUPA_UPDATE_SERVER", policyNotify),
		token:    env("NOTGARUPA_GITHUB_TOKEN", ""),
		database: env("NOTGARUPA_DATABASE_URL", ""),
		owner:    env("NOTGARUPA_GITHUB_OWNER", "WindowsSov8forUs"),
		api:      strings.TrimSuffix(env("NOTGARUPA_GITHUB_API", "https://api.github.com"), "/"),
		ready:    envDuration("NOTGARUPA_SERVER_READY_TIMEOUT", 3*time.Minute),
		loadWait: envDuration("NOTGARUPA_CONTENT_LOAD_TIMEOUT", 5*time.Minute),
		versions: map[string]string{},
	}
	for _, c := range components {
		cfg.versions[c] = env(componentEnv(c), "latest")
	}
	return cfg
}

func (c config) stateDir() string    { return filepath.Join(c.data, "state") }
func (c config) statusFile() string  { return filepath.Join(c.stateDir(), "content.json") }
func (c config) activeFile() string  { return filepath.Join(c.data, "active.json") }
func (c config) imageServer() string { return filepath.Join(c.app, "devserver") }
func (c config) releaseDir() string  { return filepath.Join(c.data, "releases", "server") }
func (c config) seedScript() string  { return filepath.Join(c.app, "seed.sh") }
func (c config) serverBinary(tag string) string {
	if tag == "" {
		return c.imageServer()
	}
	return filepath.Join(c.releaseDir(), tag, "devserver")
}
