package bestdori

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Root is Bestdori's base URL.
const Root = "https://bestdori.com"

// ErrNotFound is a missing resource: a 404, or the HTML page Bestdori serves
// with status 200 for a missing asset.
var ErrNotFound = errors.New("not found on Bestdori")

// Client downloads from Bestdori through a disk cache: every file is
// fetched once and kept under CacheDir (concurrent requests for one file
// share the download).
type Client struct {
	HTTP     *http.Client
	CacheDir string
	Log      func(format string, args ...any)

	mu       sync.Mutex
	inflight map[string]*call
}

type call struct {
	done chan struct{}
	data []byte
	err  error
}

// NewClient returns a client caching under dir.
func NewClient(dir string) *Client {
	return &Client{HTTP: &http.Client{Timeout: 2 * time.Minute}, CacheDir: dir, inflight: map[string]*call{}}
}

func (c *Client) logf(format string, args ...any) {
	if c.Log != nil {
		c.Log(format, args...)
	}
}

// get downloads a URL, checking the status and that the Content-Type starts
// with one of want.
func (c *Client) get(ctx context.Context, rawURL string, want ...string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	return c.do(req, want...)
}

// do sends a request with the shared headers and checks the response like
// get.
func (c *Client) do(req *http.Request, want ...string) ([]byte, error) {
	rawURL := req.URL.String()
	req.Header.Set("User-Agent", "NotGarupa-Server")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%s: %w", rawURL, ErrNotFound)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", rawURL, resp.StatusCode)
	}
	typ := resp.Header.Get("Content-Type")
	ok := false
	for _, w := range want {
		ok = ok || strings.HasPrefix(typ, w)
	}
	if !ok {
		return nil, fmt.Errorf("%s: %s: %w", rawURL, typ, ErrNotFound)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	c.logf("bestdori: downloaded %s (%d bytes)", rawURL, len(data))
	return data, nil
}

// Cached returns the cache file rel, running fetch once to create it.
func (c *Client) Cached(rel string, fetch func() ([]byte, error)) ([]byte, error) {
	path := filepath.Join(c.CacheDir, filepath.FromSlash(rel))
	if data, err := os.ReadFile(path); err == nil {
		now := time.Now()
		_ = os.Chtimes(path, now, now) // last use, for expiry
		return data, nil
	}
	c.mu.Lock()
	if cl, ok := c.inflight[rel]; ok {
		c.mu.Unlock()
		<-cl.done
		return cl.data, cl.err
	}
	cl := &call{done: make(chan struct{})}
	c.inflight[rel] = cl
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.inflight, rel)
		c.mu.Unlock()
		close(cl.done)
	}()
	cl.data, cl.err = fetch()
	if cl.err == nil {
		cl.err = writeAtomic(path, cl.data)
	}
	return cl.data, cl.err
}

// IsCached reports whether the cache file rel exists.
func (c *Client) IsCached(rel string) bool {
	_, err := os.Stat(filepath.Join(c.CacheDir, filepath.FromSlash(rel)))
	return err == nil
}

func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		os.Remove(tmp.Name())
		return errors.Join(werr, cerr)
	}
	return os.Rename(tmp.Name(), path)
}

// Expire removes cache files not used for longer than age (catalog files
// excluded: they are refreshed instead).
func (c *Client) Expire(age time.Duration) {
	cut := time.Now().Add(-age)
	filepath.WalkDir(c.CacheDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(d.Name(), "catalog-") {
			return nil
		}
		if info, err := d.Info(); err == nil && info.ModTime().Before(cut) {
			os.Remove(path)
		}
		return nil
	})
}

// Catalog is the song and band lists.
type Catalog struct {
	Songs map[string]*Song
	Bands map[string]Band
}

// FetchCatalog downloads songs/all.8.json and bands/all.1.json; when
// Bestdori is unreachable the last cached copy is used.
func (c *Client) FetchCatalog(ctx context.Context) (*Catalog, error) {
	var cat Catalog
	for _, f := range []struct {
		rel, url string
		dst      any
	}{
		{"catalog-songs.json", Root + "/api/songs/all.8.json", &cat.Songs},
		{"catalog-bands.json", Root + "/api/bands/all.1.json", &cat.Bands},
	} {
		path := filepath.Join(c.CacheDir, f.rel)
		data, err := c.get(ctx, f.url, "application/json")
		if err == nil {
			err = writeAtomic(path, data)
		} else {
			c.logf("bestdori: %v; using the cached copy", err)
			var rerr error
			if data, rerr = os.ReadFile(path); rerr != nil {
				return nil, errors.Join(err, rerr)
			}
			err = nil
		}
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, f.dst); err != nil {
			return nil, fmt.Errorf("%s: %w", f.url, err)
		}
	}
	return &cat, nil
}

// Detail returns a song's songs/{id}.json (cached).
func (c *Client) Detail(ctx context.Context, id int) (*Detail, error) {
	data, err := c.Cached(fmt.Sprintf("details/%d.json", id), func() ([]byte, error) {
		return c.get(ctx, fmt.Sprintf("%s/api/songs/%d.json", Root, id), "application/json")
	})
	if err != nil {
		return nil, err
	}
	var d Detail
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// bucket is the asset folder number of a song: ceil(id/10)*10.
func bucket(id int) int { return (id + 9) / 10 * 10 }

// assetServers are the servers to try for a song's assets: the primary
// server first, then the others that released it.
func assetServers(s *Song) []int {
	var out []int
	if p := s.Primary(); p >= 0 {
		out = append(out, p)
	}
	for i := range Servers {
		if s.PublishedAt[i] != nil && (len(out) == 0 || out[0] != i) {
			out = append(out, i)
		}
	}
	return out
}

// fromServers fetches the first URL that a server has.
func (c *Client) fromServers(ctx context.Context, s *Song, urlOf func(server string) string, want ...string) ([]byte, error) {
	var errs []error
	for _, i := range assetServers(s) {
		data, err := c.get(ctx, urlOf(Servers[i]), want...)
		if err == nil {
			return data, nil
		}
		errs = append(errs, err)
	}
	if len(errs) == 0 {
		return nil, ErrNotFound
	}
	return nil, errors.Join(errs...)
}

// Jacket returns a song's 400×400 jacket PNG (cached).
func (c *Client) Jacket(ctx context.Context, id int, s *Song) ([]byte, error) {
	return c.Cached(fmt.Sprintf("jackets/%d.png", id), func() ([]byte, error) {
		if len(s.JacketImage) == 0 {
			return nil, ErrNotFound
		}
		name := url.PathEscape(strings.ToLower(s.JacketImage[0]))
		folder := bucket(id)
		if id == 13 || id == 40 {
			folder = 30 // the two exceptions of the bucket rule
		}
		return c.fromServers(ctx, s, func(server string) string {
			return fmt.Sprintf("%s/assets/%s/musicjacket/musicjacket%d_rip/assets-star-forassetbundle-startapp-musicjacket-musicjacket%d-%s-jacket.png",
				Root, server, folder, folder, name)
		}, "image/")
	})
}

func bgmID(id int) string { return fmt.Sprintf("bgm%03d", id) }

// BGM returns a song's full audio (cached).
func (c *Client) BGM(ctx context.Context, id int, s *Song) ([]byte, error) {
	return c.Cached(fmt.Sprintf("bgm/%d.mp3", id), func() ([]byte, error) {
		return c.fromServers(ctx, s, func(server string) string {
			return fmt.Sprintf("%s/assets/%s/sound/%s_rip/%s.mp3", Root, server, bgmID(id), bgmID(id))
		}, "audio/")
	})
}

// Preview returns a song's preview clip, the game's chorus clip (cached).
func (c *Client) Preview(ctx context.Context, id int, s *Song) ([]byte, error) {
	return c.Cached(fmt.Sprintf("preview/%d.mp3", id), func() ([]byte, error) {
		return c.fromServers(ctx, s, func(server string) string {
			return fmt.Sprintf("%s/assets/%s/musicscore/musicscore%d_rip/%s_chorus.mp3", Root, server, bucket(id), bgmID(id))
		}, "audio/")
	})
}

// BMS returns the official BMS chart of a difficulty ("easy".."special";
// cached).
func (c *Client) BMS(ctx context.Context, id int, s *Song, difficulty string) ([]byte, error) {
	return c.Cached(fmt.Sprintf("bms/%d-%s.txt", id, difficulty), func() ([]byte, error) {
		d, err := c.Detail(ctx, id)
		if err != nil {
			return nil, err
		}
		if d.BgmFile == "" {
			return nil, fmt.Errorf("song %d has no bgmFile", id)
		}
		return c.fromServers(ctx, s, func(server string) string {
			return fmt.Sprintf("%s/assets/%s/musicscore/musicscore%d_rip/%s_%s.txt", Root, server, bucket(id), url.PathEscape(d.BgmFile), difficulty)
		}, "text/plain")
	})
}
