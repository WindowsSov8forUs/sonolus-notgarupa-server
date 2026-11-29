package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/db"
)

// updateStatus is the outcome of the last check.
type updateStatus struct {
	Checked time.Time         `json:"checked"`
	Content map[string]string `json:"content,omitempty"` // component → release to install
	Server  string            `json:"server,omitempty"`  // server release to install
	Busy    string            `json:"busy,omitempty"`
	Error   string            `json:"error,omitempty"`
}

func (c config) previousActiveFile() string {
	return filepath.Join(c.stateDir(), "active.previous.json")
}

func digest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// updateLoop checks for updates a minute after the start and then every
// interval, applying what the policies allow.
func (l *launcher) updateLoop(ctx context.Context) {
	if l.cfg.interval <= 0 {
		return
	}
	wait := time.Minute
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = l.cfg.interval
		if !l.op.TryLock() {
			continue
		}
		if err := l.check(ctx, scopeAll); err != nil {
			log.Printf("update: %v", err)
		}
		l.op.Unlock()
	}
}

// scope is what a check covers.
type scope int

const (
	scopeAll     scope = iota // content and server, installed as the policies say
	scopeContent              // `launcher apply content`: install the content releases
	scopeServer               // `launcher apply server`: install the server release
)

// check looks for new releases and installs those the policies allow, or,
// for `launcher apply`, those of the applied part, including releases that
// failed before. The caller holds l.op.
func (l *launcher) check(ctx context.Context, s scope) error {
	content, server, err := l.available(ctx, s)
	l.mu.Lock()
	l.status.Checked, l.status.Error = time.Now(), ""
	if s != scopeServer {
		l.status.Content = content
	}
	if s != scopeContent {
		l.status.Server = server
	}
	if err != nil {
		l.status.Error = err.Error()
	}
	l.mu.Unlock()
	if err != nil {
		return err
	}
	var errs []error
	if len(content) > 0 {
		if l.cfg.content == policyAuto || s == scopeContent {
			if err := l.updateContent(ctx, content); errors.Is(err, errSeedBusy) {
				// not an error: retried at the next check
			} else if err != nil {
				errs = append(errs, fmt.Errorf("content: %w", err))
			} else {
				l.mu.Lock()
				l.status.Content = nil
				l.mu.Unlock()
			}
		} else {
			log.Printf("update available (content %s): %s; run `launcher apply content`", l.cfg.content, describe(content))
			for c, tag := range content {
				l.announce(c, tag)
			}
		}
	}
	if server != "" {
		if l.cfg.server == policyAuto || s == scopeServer {
			if err := l.updateServer(ctx, server); err != nil {
				errs = append(errs, fmt.Errorf("server: %w", err))
			} else {
				l.mu.Lock()
				l.status.Server = ""
				l.mu.Unlock()
			}
		} else {
			log.Printf("update available (server %s): %s; run `launcher apply server`", l.cfg.server, server)
			l.announce("server", server)
		}
	}
	err = errors.Join(errs...)
	l.mu.Lock()
	if err != nil {
		l.status.Error = err.Error()
	}
	l.mu.Unlock()
	return err
}

func describe(content map[string]string) string {
	var parts []string
	for _, c := range components {
		if tag, ok := content[c]; ok {
			parts = append(parts, c+" "+tag)
		}
	}
	return strings.Join(parts, ", ")
}

// available lists the content releases that differ from the active ones
// (the requested version, or the latest release) and a newer server release,
// as far as the scope and the policies ask. Releases that failed before are
// left out, except for the part being applied.
func (l *launcher) available(ctx context.Context, s scope) (map[string]string, string, error) {
	active, _, err := l.activeTags()
	if err != nil {
		return nil, "", err
	}
	l.mu.Lock()
	st := l.st
	running := l.current.version
	l.mu.Unlock()
	forceContent, forceServer := s == scopeContent, s == scopeServer
	content := map[string]string{}
	if (s == scopeAll && l.cfg.content != policyOff) || forceContent {
		for _, c := range components {
			tag := l.cfg.versions[c]
			if tag == "latest" {
				if tag, err = l.latestRelease(ctx, componentRepo(c)); err != nil {
					return nil, "", err
				}
			}
			if tag != active[c] && (forceContent || !st.isBad(c, tag)) {
				content[c] = tag
			}
		}
	}
	server := ""
	if ((s == scopeAll && l.cfg.server != policyOff) || forceServer) && l.cfg.token != "" {
		latest, err := l.latestRelease(ctx, serverRepo)
		if err != nil {
			return nil, "", err
		}
		if newer(latest, running) && (forceServer || !st.isBad("server", latest)) {
			server = latest
		}
	} else if forceServer {
		return nil, "", errors.New("checking the server needs NOTGARUPA_GITHUB_TOKEN")
	}
	return content, server, nil
}

// activeTags reads the release tag of each component from the active file.
func (l *launcher) activeTags() (map[string]string, []byte, error) {
	tags := map[string]string{}
	raw, err := os.ReadFile(l.cfg.activeFile())
	if errors.Is(err, os.ErrNotExist) {
		return tags, nil, nil
	} else if err != nil {
		return nil, nil, err
	}
	var active struct {
		Engine string   `json:"engine"`
		Packs  []string `json:"packs"`
	}
	if err := json.Unmarshal(raw, &active); err != nil {
		return nil, nil, fmt.Errorf("active file: %w", err)
	}
	for _, dir := range append([]string{active.Engine}, active.Packs...) {
		parts := strings.Split(filepath.ToSlash(dir), "/")
		switch {
		case len(parts) == 2 && parts[0] == "engine":
			tags["engine"] = parts[1]
		case len(parts) == 3 && parts[0] == "packs":
			tags[parts[1]] = parts[2]
		}
	}
	return tags, raw, nil
}

// seedBusyExit is seed.sh's exit status when another seed holds its lock (EX_TEMPFAIL).
const seedBusyExit = 75

// errSeedBusy: updateContent installed nothing because another seed was running.
var errSeedBusy = errors.New("another seed is running")

// updateContent installs the given component releases with seed.sh (the
// other components stay at their active release) and waits until the server
// has loaded them. Content the server refuses is rolled back and its releases
// are marked bad.
func (l *launcher) updateContent(ctx context.Context, content map[string]string) error {
	l.setBusy("content update: " + describe(content))
	defer l.setBusy("")
	active, prev, err := l.activeTags()
	if err != nil {
		return err
	}
	if prev != nil {
		if err := writeAtomic(l.cfg.previousActiveFile(), prev); err != nil {
			return err
		}
	}
	env := os.Environ()
	for _, c := range components {
		tag := content[c]
		if tag == "" {
			tag = active[c]
		}
		if tag == "" {
			tag = l.cfg.versions[c]
		}
		env = append(env, componentEnv(c)+"="+tag)
	}
	log.Printf("installing %s", describe(content))
	record := func(action string, err error) {
		for _, c := range components {
			if tag, ok := content[c]; ok {
				l.event(c, action, active[c], tag, err)
			}
		}
	}
	cmd := exec.CommandContext(ctx, "sh", l.cfg.seedScript())
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		// Another seed (one run by hand) holds the lock: nothing was installed or failed; the next check
		// sees what it installed.
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == seedBusyExit {
			log.Printf("another seed is running; %s is left to the next check", describe(content))
			for _, c := range components {
				if tag, ok := content[c]; ok {
					l.events.add(db.UpdateEvent{Component: c, Action: "skip", From: active[c], To: tag, OK: true,
						Message: "another seed is running"})
				}
			}
			return errSeedBusy
		}
		err = fmt.Errorf("seed: %w", err)
		record("install", err)
		return err
	}
	raw, err := os.ReadFile(l.cfg.activeFile())
	if err != nil {
		return err
	}
	if bytes.Equal(raw, prev) {
		return nil
	}
	loadErr := l.waitLoaded(ctx, digest(raw))
	if loadErr == nil {
		l.mu.Lock()
		for c, tag := range content {
			l.st.Bad[c] = slices.DeleteFunc(l.st.Bad[c], func(t string) bool { return t == tag })
		}
		l.mu.Unlock()
		l.saveState()
		log.Printf("the server serves %s", describe(content))
		record("install", nil)
		return nil
	}
	record("refuse", loadErr)
	l.mu.Lock()
	for c, tag := range content {
		l.st.markBad(c, tag)
	}
	l.mu.Unlock()
	l.saveState()
	if prev != nil {
		if err := writeAtomic(l.cfg.activeFile(), prev); err != nil {
			return fmt.Errorf("%v; restoring the active file: %w", loadErr, err)
		}
	}
	return fmt.Errorf("the server refused %s, restored the previous content: %w", describe(content), loadErr)
}

// waitLoaded waits until the server's status file reports the active file
// with the given digest as loaded or failed.
func (l *launcher) waitLoaded(ctx context.Context, want string) error {
	deadline := time.Now().Add(l.cfg.loadWait)
	for time.Now().Before(deadline) {
		var status struct{ Loaded, Failed, Error string }
		if data, err := os.ReadFile(l.cfg.statusFile()); err == nil && json.Unmarshal(data, &status) == nil {
			switch want {
			case status.Loaded:
				return nil
			case status.Failed:
				return errors.New(status.Error)
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return fmt.Errorf("the server did not load it within %s", l.cfg.loadWait)
}

// updateServer downloads a server release, checks it against the release's
// checksums and switches to it; a release that does not become ready is
// marked bad.
func (l *launcher) updateServer(ctx context.Context, tag string) error {
	l.setBusy("server update: " + tag)
	defer l.setBusy("")
	l.mu.Lock()
	running := l.current.version
	l.mu.Unlock()
	if err := l.installServer(ctx, tag); err != nil {
		l.event("server", "install", running, tag, err)
		return err
	}
	err := l.switchTo(tag)
	l.event("server", "switch", running, tag, err)
	l.mu.Lock()
	if err != nil {
		l.st.markBad("server", tag)
	} else {
		l.upgraded = time.Now()
		l.st.Bad["server"] = slices.DeleteFunc(l.st.Bad["server"], func(t string) bool { return t == tag })
	}
	l.mu.Unlock()
	l.saveState()
	l.pruneServers()
	return err
}

func serverArchive(tag string) string {
	arch := runtime.GOARCH
	if arch == "amd64" {
		arch = "x86_64"
	}
	return fmt.Sprintf("%s_%s_linux_%s.tar.gz", serverRepo, strings.TrimPrefix(tag, "v"), arch)
}

// installServer puts the release's devserver at releases/server/<tag>/.
func (l *launcher) installServer(ctx context.Context, tag string) error {
	dir := filepath.Join(l.cfg.releaseDir(), tag)
	if version, err := binaryVersion(filepath.Join(dir, "devserver")); err == nil && version == tag {
		return nil
	}
	log.Printf("downloading server %s", tag)
	var release struct {
		Assets []struct {
			Name string `json:"name"`
			URL  string `json:"url"`
		} `json:"assets"`
	}
	if err := l.githubJSON(ctx, fmt.Sprintf("/repos/%s/%s/releases/tags/%s", l.cfg.owner, serverRepo, tag), &release); err != nil {
		return err
	}
	assets := map[string]string{}
	for _, a := range release.Assets {
		assets[a.Name] = a.URL
	}
	name := serverArchive(tag)
	if assets[name] == "" || assets["checksums.txt"] == "" {
		return fmt.Errorf("release %s has no %s or checksums.txt", tag, name)
	}
	sums, err := l.githubAsset(ctx, assets["checksums.txt"])
	if err != nil {
		return err
	}
	archive, err := l.githubAsset(ctx, assets[name])
	if err != nil {
		return err
	}
	if want := checksum(sums, name); want == "" || want != digest(archive) {
		return fmt.Errorf("%s does not match checksums.txt", name)
	}
	binary, err := extractFile(archive, "devserver")
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	tmp := dir + ".tmp"
	os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(tmp, "devserver"), binary, 0o755); err != nil {
		return err
	}
	if version, err := binaryVersion(filepath.Join(tmp, "devserver")); err != nil || version != tag {
		os.RemoveAll(tmp)
		return fmt.Errorf("the devserver of %s reports version %q (%v)", tag, version, err)
	}
	os.RemoveAll(dir)
	return os.Rename(tmp, dir)
}

// pruneServers removes the installed server releases other than the current
// and the previous one.
func (l *launcher) pruneServers() {
	l.mu.Lock()
	keep := []string{l.st.Server, l.st.Previous}
	l.mu.Unlock()
	entries, _ := os.ReadDir(l.cfg.releaseDir())
	for _, e := range entries {
		if !slices.Contains(keep, e.Name()) {
			os.RemoveAll(filepath.Join(l.cfg.releaseDir(), e.Name()))
		}
	}
}

func checksum(sums []byte, name string) string {
	scanner := bufio.NewScanner(bytes.NewReader(sums))
	for scanner.Scan() {
		if fields := strings.Fields(scanner.Text()); len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == name {
			return fields[0]
		}
	}
	return ""
}

// extractFile reads one file of a .tar.gz archive.
func extractFile(archive []byte, name string) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil, fmt.Errorf("no %s", name)
		} else if err != nil {
			return nil, err
		}
		if path.Clean(strings.TrimPrefix(h.Name, "./")) == name && h.Typeflag == tar.TypeReg {
			return io.ReadAll(tr)
		}
	}
}

// announce records an available release the first time it is seen.
func (l *launcher) announce(component, tag string) {
	l.mu.Lock()
	if l.announced == nil {
		l.announced = map[string]string{}
	}
	seen := l.announced[component] == tag
	l.announced[component] = tag
	l.mu.Unlock()
	if !seen {
		l.event(component, "available", "", tag, nil)
	}
}

func (l *launcher) setBusy(what string) {
	l.mu.Lock()
	l.status.Busy = what
	l.mu.Unlock()
}

var httpClient = &http.Client{Timeout: 10 * time.Minute}

func (l *launcher) githubRequest(ctx context.Context, url, accept string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if l.cfg.token != "" {
		req.Header.Set("Authorization", "Bearer "+l.cfg.token)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return body, nil
}

func (l *launcher) githubJSON(ctx context.Context, path string, v any) error {
	body, err := l.githubRequest(ctx, l.cfg.api+path, "application/vnd.github+json")
	if err != nil {
		return err
	}
	return json.Unmarshal(body, v)
}

// githubAsset downloads a release asset through its API URL (a private
// repository's assets need the token; the redirect to the storage drops it).
func (l *launcher) githubAsset(ctx context.Context, url string) ([]byte, error) {
	return l.githubRequest(ctx, url, "application/octet-stream")
}

func (l *launcher) latestRelease(ctx context.Context, repo string) (string, error) {
	var release struct {
		TagName string `json:"tag_name"`
	}
	if err := l.githubJSON(ctx, fmt.Sprintf("/repos/%s/%s/releases/latest", l.cfg.owner, repo), &release); err != nil {
		return "", err
	}
	if release.TagName == "" {
		return "", fmt.Errorf("%s: the latest release has no tag", repo)
	}
	return release.TagName, nil
}
