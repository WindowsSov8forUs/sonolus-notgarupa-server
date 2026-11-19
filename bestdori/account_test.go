package bestdori

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseMe(t *testing.T) {
	for _, c := range []struct {
		body string
		want Account
		err  error
	}{
		{`{"result":true,"username":"someone","nickname":"Some One","titles":[],"email":null,"messageCount":0}`, Account{"someone", "Some One"}, nil},
		{`{"result":true,"username":"someone","nickname":null}`, Account{Username: "someone"}, nil},
		{`{"result":false,"code":"LOGIN_REQUIRED"}`, Account{}, ErrLoginExpired},
		{`{"result":true}`, Account{}, ErrUnavailable},
		{`<html>maintenance</html>`, Account{}, ErrUnavailable},
		{`{"username":"someone"}`, Account{}, ErrUnavailable},
	} {
		got, err := parseMe([]byte(c.body))
		if got != c.want || !errors.Is(err, c.err) || (c.err == nil) != (err == nil) {
			t.Errorf("%s: %+v, %v", c.body, got, err)
		}
	}
}

func TestMeSendsTheSession(t *testing.T) {
	var cookie string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie = r.Header.Get("Cookie")
		if r.URL.Path == "/down" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Write([]byte(`{"result":true,"username":"someone","nickname":"N"}`))
	}))
	defer server.Close()
	c := NewClient(t.TempDir())
	c.HTTP = server.Client()
	c.HTTP.Transport = rewrite{server.URL, c.HTTP.Transport}
	if a, err := c.Me(context.Background(), "token=abc"); err != nil || a.Username != "someone" || cookie != "token=abc" {
		t.Errorf("me: %+v, %v, cookie %q", a, err, cookie)
	}
}

// rewrite sends every request to a test server.
type rewrite struct {
	to   string
	next http.RoundTripper
}

func (r rewrite) RoundTrip(req *http.Request) (*http.Response, error) {
	u := *req.URL
	target, _ := http.NewRequest(req.Method, r.to+u.Path, req.Body)
	target.Header = req.Header
	return r.next.RoundTrip(target.WithContext(req.Context()))
}
