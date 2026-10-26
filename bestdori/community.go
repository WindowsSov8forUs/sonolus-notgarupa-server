package bestdori

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// Community charts: Bestdori's post API (the same requests as its
// front end and GarupaEditor; no account needed). A chart post is a
// SELF_POST of category "chart".

// PostQuery is a post/list request. Limit must be within Bestdori's accepted
// range (10–50); Order is TIME_DESC or TIME_ASC.
type PostQuery struct {
	Search   string    `json:"search,omitempty"`
	Username string    `json:"username,omitempty"`
	Tags     []PostTag `json:"tags"`
	Order    string    `json:"order"`
	Limit    int       `json:"limit"`
	Offset   int       `json:"offset"`
}

// PostTag is a post tag; the chart tags shown on Bestdori have type "text".
type PostTag struct {
	Type string `json:"type"`
	Data string `json:"data"`
}

// PostAuthor is a post's author.
type PostAuthor struct {
	Username string `json:"username"`
	Nickname string `json:"nickname"`
}

// PostSong is the song of a chart post: an uploaded custom song (audio and
// cover URLs), an official song ("bandori", id) or an LLSIF song ("llsif").
type PostSong struct {
	Type  string `json:"type"`
	ID    int    `json:"id"`
	Audio string `json:"audio"`
	Cover string `json:"cover"`
}

// Post is a chart post; Chart (the Bestdori v2 chart) is only in the
// post/details response.
type Post struct {
	ID           int               `json:"id"`
	CategoryName string            `json:"categoryName"`
	CategoryID   string            `json:"categoryId"`
	Title        string            `json:"title"`
	Song         *PostSong         `json:"song"`
	Artists      string            `json:"artists"`
	Diff         int               `json:"diff"`
	Level        int               `json:"level"`
	Chart        json.RawMessage   `json:"chart"`
	Content      []json.RawMessage `json:"content"`
	Time         int64             `json:"time"`
	Author       PostAuthor        `json:"author"`
	Likes        int               `json:"likes"`
	Tags         []PostTag         `json:"tags"`
}

// IsChart reports a community chart post.
func (p *Post) IsChart() bool {
	return p.CategoryName == "SELF_POST" && p.CategoryID == "chart"
}

// Text is the plain text of the post content (text segments, line breaks).
func (p *Post) Text() string {
	var b strings.Builder
	for _, raw := range p.Content {
		var seg struct {
			Type string `json:"type"`
			Data string `json:"data"`
		}
		if json.Unmarshal(raw, &seg) != nil {
			continue
		}
		switch seg.Type {
		case "text":
			b.WriteString(seg.Data)
		case "br":
			b.WriteByte('\n')
		}
	}
	return strings.TrimSpace(b.String())
}

// PostPage is a post/list response.
type PostPage struct {
	Count int     `json:"count"`
	Posts []*Post `json:"posts"`
}

type apiResult struct {
	Result bool   `json:"result"`
	Code   string `json:"code"`
}

// Posts lists chart posts (post/list).
func (c *Client) Posts(ctx context.Context, q PostQuery) (*PostPage, error) {
	if q.Tags == nil {
		q.Tags = []PostTag{}
	}
	body, err := json.Marshal(struct {
		CategoryName string `json:"categoryName"`
		CategoryID   string `json:"categoryId"`
		PostQuery
	}{"SELF_POST", "chart", q})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, Root+"/api/post/list", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	data, err := c.do(req, "application/json")
	if err != nil {
		return nil, err
	}
	var page struct {
		apiResult
		PostPage
	}
	if err := json.Unmarshal(data, &page); err != nil {
		return nil, fmt.Errorf("post/list: %w", err)
	}
	if !page.Result {
		return nil, fmt.Errorf("post/list: %s", page.Code)
	}
	return &page.PostPage, nil
}

// PostDetails returns a post with its chart (post/details); ErrNotFound when
// Bestdori has no such post.
func (c *Client) PostDetails(ctx context.Context, id int) (*Post, error) {
	data, err := c.get(ctx, fmt.Sprintf("%s/api/post/details?id=%d", Root, id), "application/json")
	if err != nil {
		return nil, err
	}
	var resp struct {
		apiResult
		Post *Post `json:"post"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("post/details %d: %w", id, err)
	}
	if !resp.Result || resp.Post == nil {
		return nil, fmt.Errorf("post %d: %s: %w", id, resp.Code, ErrNotFound)
	}
	resp.Post.ID = id
	return resp.Post, nil
}

// Fetch downloads any URL (an uploaded custom song's audio or cover is
// served as application/octet-stream), with the shared headers.
func (c *Client) Fetch(ctx context.Context, rawURL string) ([]byte, error) {
	return c.get(ctx, rawURL, "")
}

// LLSIFSong is an entry of misc/llsif.10.json.
type LLSIFSong struct {
	LiveIcon string `json:"live_icon_asset"`
	Sound    string `json:"sound_asset"`
}

// LLSIFAssetRoot hosts the LLSIF assets Bestdori links to.
const LLSIFAssetRoot = "https://card.niconi.co.ni/asset/"

// LLSIF returns misc/llsif.10.json (cached).
func (c *Client) LLSIF(ctx context.Context) (map[string]LLSIFSong, error) {
	data, err := c.Cached("community/llsif.10.json", func() ([]byte, error) {
		return c.get(ctx, Root+"/api/misc/llsif.10.json", "application/json")
	})
	if err != nil {
		return nil, err
	}
	var out map[string]LLSIFSong
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("misc/llsif: %w", err)
	}
	return out, nil
}
