// Package ayachan reads 6QHTSK's Ayachan test server
// (github.com/6QHTSK/sonolus-test-server), where players upload a Bestdori v2
// chart and a song for a few hours of testing. The server is a Sonolus
// server; besides the Sonolus level routes it serves each upload's original
// Bestdori v2 chart at /sonolus/levels/{id}/bdv2.json.
package ayachan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Root is the public test server, as GarupaEditor uses it.
const Root = "https://sonolus.ayachan.fun/test"

// ErrNotFound is a missing or expired upload.
var ErrNotFound = errors.New("not found on the Ayachan test server")

// Srl is a resource link of the test server. Hash is the SHA-1 of the file
// (the server hashes the uploaded song and its gzipped level data; covers
// are its 40 stock thumbnails).
type Srl struct {
	Hash string `json:"hash"`
	URL  string `json:"url"`
}

// Level is an upload as a Sonolus level item. Name is the upload id; Artists
// is the server's "Expired at …" (UTC+8) line and Author says whether the
// upload is hidden from the list. The list's first page starts with a notice
// item that is not an upload (IsUpload).
type Level struct {
	Name    string `json:"name"`
	Rating  int    `json:"rating"`
	Title   string `json:"title"`
	Artists string `json:"artists"`
	Author  string `json:"author"`
	Cover   Srl    `json:"cover"`
	BGM     Srl    `json:"bgm"`
	Data    Srl    `json:"data"`
}

// ID is the upload id (0 when the item is not an upload).
func (l *Level) ID() int {
	id, err := strconv.Atoi(l.Name)
	if err != nil || id <= 0 || strconv.Itoa(id) != l.Name {
		return 0
	}
	return id
}

// IsUpload reports a playable upload (not the notice).
func (l *Level) IsUpload() bool { return l.ID() > 0 && l.BGM.URL != "" && l.Data.URL != "" }

// Page is a level list page. PageCount counts the notice's page too, so the
// last page can be empty.
type Page struct {
	PageCount int     `json:"pageCount"`
	Items     []Level `json:"items"`
}

// Details is an upload's level details.
type Details struct {
	Item        Level  `json:"item"`
	Description string `json:"description"`
}

// Client talks to a test server.
type Client struct {
	HTTP *http.Client
	Root string
	Log  func(format string, args ...any)
}

// NewClient returns a client of the public test server. Its speed varies a
// lot (a 5 MB song took 11 s once and over 2 min another time), so a
// download may take long once the server has answered.
func NewClient() *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 30 * time.Second
	return &Client{HTTP: &http.Client{Transport: transport, Timeout: 10 * time.Minute}, Root: Root}
}

func (c *Client) logf(format string, args ...any) {
	if c.Log != nil {
		c.Log(format, args...)
	}
}

func (c *Client) get(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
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
	return io.ReadAll(resp.Body)
}

func (c *Client) getJSON(ctx context.Context, rawURL string, dst any) error {
	data, err := c.get(ctx, rawURL)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("%s: %w", rawURL, err)
	}
	return nil
}

// List returns a page (from 0) of the public uploads, newest upload first.
func (c *Client) List(ctx context.Context, page int) (*Page, error) {
	var p Page
	if err := c.getJSON(ctx, fmt.Sprintf("%s/sonolus/levels/list?page=%d", c.Root, page), &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// Level returns an upload's details; hidden uploads are found too.
func (c *Client) Level(ctx context.Context, id int) (*Details, error) {
	var d Details
	if err := c.getJSON(ctx, fmt.Sprintf("%s/sonolus/levels/%d", c.Root, id), &d); err != nil {
		return nil, err
	}
	if d.Item.ID() != id {
		return nil, fmt.Errorf("level %d: %w", id, ErrNotFound)
	}
	return &d, nil
}

// Chart returns an upload's Bestdori v2 chart.
func (c *Client) Chart(ctx context.Context, id int) ([]byte, error) {
	data, err := c.get(ctx, fmt.Sprintf("%s/sonolus/levels/%d/bdv2.json", c.Root, id))
	if err != nil {
		return nil, err
	}
	c.logf("ayachan: downloaded chart %d (%d bytes)", id, len(data))
	return data, nil
}

// Fetch downloads a resource link of the server (relative links are
// relative to Root, as Sonolus resolves them).
func (c *Client) Fetch(ctx context.Context, link string) ([]byte, error) {
	u, err := c.resolve(link)
	if err != nil {
		return nil, err
	}
	data, err := c.get(ctx, u)
	if err != nil {
		return nil, err
	}
	c.logf("ayachan: downloaded %s (%d bytes)", u, len(data))
	return data, nil
}

func (c *Client) resolve(link string) (string, error) {
	if link == "" {
		return "", fmt.Errorf("empty link: %w", ErrNotFound)
	}
	root, err := url.Parse(strings.TrimSuffix(c.Root, "/") + "/")
	if err != nil {
		return "", err
	}
	ref, err := url.Parse(strings.TrimPrefix(link, "/"))
	if err != nil {
		return "", err
	}
	// the server's own routes, or https storage (its COS mode)
	u := root.ResolveReference(ref)
	if u.Host != root.Host && u.Scheme != "https" {
		return "", fmt.Errorf("link %q: not on the test server and not https", link)
	}
	return u.String(), nil
}
