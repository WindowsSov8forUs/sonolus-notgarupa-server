package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

// statusView is what `launcher status` shows.
type statusView struct {
	Server struct {
		Running  string `json:"running"`
		Image    string `json:"image"`
		Previous string `json:"previous"`
		Policy   policy `json:"policy"`
		Token    bool   `json:"token"`
	} `json:"server"`
	Content struct {
		Active map[string]string `json:"active"`
		Policy policy            `json:"policy"`
	} `json:"content"`
	Update updateStatus        `json:"update"`
	Bad    map[string][]string `json:"bad,omitempty"`
}

// serveControl answers the launcher commands on the unix socket.
func (l *launcher) serveControl(ctx context.Context) (net.Listener, error) {
	os.Remove(l.cfg.socket)
	ln, err := net.Listen("unix", l.cfg.socket)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(l.view())
	})
	// the operations run on the launcher's context, so they finish even if
	// the command is interrupted
	operation := func(name string, do func() error) {
		mux.HandleFunc("POST "+name, func(w http.ResponseWriter, r *http.Request) {
			if !l.op.TryLock() {
				l.mu.Lock()
				busy := l.status.Busy
				l.mu.Unlock()
				http.Error(w, "another update is running: "+busy, http.StatusConflict)
				return
			}
			done := make(chan error, 1)
			go func() {
				defer l.op.Unlock()
				done <- do()
			}()
			if err := <-done; err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.Write([]byte("ok\n"))
		})
	}
	operation("/check", func() error { return l.check(ctx, scopeAll) })
	operation("/apply/content", func() error { return l.check(ctx, scopeContent) })
	operation("/apply/server", func() error { return l.check(ctx, scopeServer) })
	operation("/rollback", func() error { return l.rollbackLocked("requested") })
	go http.Serve(ln, mux)
	return ln, nil
}

func (l *launcher) view() statusView {
	var v statusView
	active, _, _ := l.activeTags()
	l.mu.Lock()
	defer l.mu.Unlock()
	v.Server.Running = l.current.version
	v.Server.Image = l.image
	v.Server.Previous = l.st.Previous
	if l.st.Previous == "" && l.st.Server != "" {
		v.Server.Previous = l.image + " (image)"
	}
	v.Server.Policy, v.Server.Token = l.cfg.server, l.cfg.token != ""
	v.Content.Active, v.Content.Policy = active, l.cfg.content
	v.Update = l.status
	v.Bad = l.st.Bad
	return v
}

// command runs a launcher command against the running launcher.
func command(cfg config, args []string) int {
	path := ""
	switch {
	case args[0] == "status" && len(args) == 1:
	case args[0] == "check" && len(args) == 1:
		path = "/check"
	case args[0] == "apply" && len(args) == 2 && (args[1] == "content" || args[1] == "server"):
		path = "/apply/" + args[1]
	case args[0] == "rollback" && len(args) == 1:
		path = "/rollback"
	default:
		fmt.Fprintln(os.Stderr, "usage: launcher status | check | apply content|server | rollback")
		return 2
	}
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", cfg.socket)
		},
	}}
	var resp *http.Response
	var err error
	if path == "" {
		resp, err = client.Get("http://launcher/status")
	} else {
		resp, err = client.Post("http://launcher"+path, "text/plain", nil)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "launcher:", err)
		return 1
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		fmt.Fprint(os.Stderr, "launcher: ", string(body))
		return 1
	}
	if path != "" {
		fmt.Print(string(body))
		return 0
	}
	var v statusView
	if err := json.Unmarshal(body, &v); err != nil {
		fmt.Fprintln(os.Stderr, "launcher:", err)
		return 1
	}
	printStatus(os.Stdout, v)
	return 0
}

func printStatus(w io.Writer, v statusView) {
	none := func(s string) string {
		if s == "" {
			return "-"
		}
		return s
	}
	token := "no token: the server is not checked"
	if v.Server.Token {
		token = "token set"
	}
	fmt.Fprintf(w, "server     %s (image %s), previous %s; policy %s, %s\n", v.Server.Running, v.Server.Image, none(v.Server.Previous), v.Server.Policy, token)
	var active []string
	for _, c := range components {
		active = append(active, c+" "+none(v.Content.Active[c]))
	}
	fmt.Fprintf(w, "content    %s; policy %s\n", strings.Join(active, ", "), v.Content.Policy)
	checked := "never"
	if !v.Update.Checked.IsZero() {
		checked = v.Update.Checked.Local().Format(time.DateTime)
	}
	available := describe(v.Update.Content)
	if v.Update.Server != "" {
		available = strings.TrimPrefix(available+", server "+v.Update.Server, ", ")
	}
	fmt.Fprintf(w, "checked    %s; available %s\n", checked, none(available))
	if v.Update.Busy != "" {
		fmt.Fprintf(w, "running    %s\n", v.Update.Busy)
	}
	if v.Update.Error != "" {
		fmt.Fprintf(w, "error      %s\n", v.Update.Error)
	}
	var bad []string
	for c, tags := range v.Bad {
		if len(tags) > 0 {
			bad = append(bad, c+" "+strings.Join(tags, " "))
		}
	}
	sort.Strings(bad)
	if len(bad) > 0 {
		fmt.Fprintf(w, "failed     %s (not installed automatically; `launcher apply` forces)\n", strings.Join(bad, "; "))
	}
}
