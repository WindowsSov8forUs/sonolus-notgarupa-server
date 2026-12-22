package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/bestdori"
)

func TestMediaRangeAndMime(t *testing.T) {
	bareMP3 := append([]byte{0xFF, 0xFB, 0x90, 0x00}, make([]byte, 256)...)

	assertRange := func(name string, h http.HandlerFunc, target string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("Range", "bytes=0-3")
		w := httptest.NewRecorder()
		h(w, req)
		if w.Code != http.StatusPartialContent {
			t.Errorf("%s: code %d, want 206 (body: %q)", name, w.Code, w.Body.String())
		}
		if ct := w.Header().Get("Content-Type"); ct != "audio/mpeg" {
			t.Errorf("%s: Content-Type=%q, want audio/mpeg", name, ct)
		}
		if ar := w.Header().Get("Accept-Ranges"); ar != "bytes" {
			t.Errorf("%s: Accept-Ranges=%q, want bytes", name, ar)
		}
		if !bytes.Equal(w.Body.Bytes(), bareMP3[:4]) {
			t.Errorf("%s: range body=%x, want %x", name, w.Body.Bytes(), bareMP3[:4])
		}
	}

	cacheDir := t.TempDir()

	// official
	o := &official{bd: bestdori.NewClient(cacheDir), byName: map[string]*officialLevel{}}
	lvl := &officialLevel{id: 835, name: "835-easy"}
	o.byName[lvl.name] = lvl
	if _, err := o.bd.Cached(o.cacheFile(lvl, "bgm"), func() ([]byte, error) { return bareMP3, nil }); err != nil {
		t.Fatal(err)
	}
	assertRange("official", o.serveResource, "http://example.com/garupa/835/bgm")

	// bestdori (community)
	c := &community{bd: bestdori.NewClient(cacheDir), posts: map[int]communityPost{}, data: map[int]string{}}
	post := &bestdori.Post{ID: 123, CategoryName: "SELF_POST", CategoryID: "chart", Song: &bestdori.PostSong{Type: "bandori", ID: 835}}
	c.posts[123] = communityPost{at: time.Now(), post: post, full: true}
	assertRange("bestdori", c.serveResource, "http://example.com/community/123/audio")

	// test (ayachan)
	ts := &testServer{cache: bestdori.NewClient(cacheDir)}
	testKey := strings.Repeat("a", 40)
	if _, err := ts.cache.Cached(testCacheFile("audio", testKey), func() ([]byte, error) { return bareMP3, nil }); err != nil {
		t.Fatal(err)
	}
	assertRange("test", ts.serveResource, "http://example.com/ayachan/1/audio/"+testKey)
}
