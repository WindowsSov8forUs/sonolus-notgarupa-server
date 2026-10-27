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
	"strconv"
	"strings"
	"time"

	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/db"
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
	Update   updateStatus        `json:"update"`
	Bad      map[string][]string `json:"bad,omitempty"`
	Database string              `json:"database"`
	Events   []db.UpdateEvent    `json:"events"` // the latest, newest first
}

// statusEvents is how many events `launcher status` shows.
const statusEvents = 5

// serveControl answers the launcher commands on the unix socket.
func (l *launcher) serveControl(ctx context.Context) (net.Listener, error) {
	os.Remove(l.cfg.socket)
	ln, err := net.Listen("unix", l.cfg.socket)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(l.view(r.Context()))
	})
	mux.HandleFunc("GET /history", func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.Atoi(r.URL.Query().Get("n"))
		if err != nil || n <= 0 {
			n = 20
		}
		json.NewEncoder(w).Encode(l.events.latest(r.Context(), n))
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

func (l *launcher) view(ctx context.Context) statusView {
	var v statusView
	active, _, _ := l.activeTags()
	v.Database, v.Events = l.events.state(), l.events.latest(ctx, statusEvents)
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
	path, history := "", 0
	switch {
	case args[0] == "status" && len(args) == 1:
	case args[0] == "history" && len(args) <= 2:
		history = 20
		if len(args) == 2 {
			n, err := strconv.Atoi(args[1])
			if err != nil || n <= 0 {
				fmt.Fprintln(os.Stderr, "usage: launcher history [count]")
				return 2
			}
			history = n
		}
	case args[0] == "check" && len(args) == 1:
		path = "/check"
	case args[0] == "apply" && len(args) == 2 && (args[1] == "content" || args[1] == "server"):
		path = "/apply/" + args[1]
	case args[0] == "rollback" && len(args) == 1:
		path = "/rollback"
	default:
		fmt.Fprintln(os.Stderr, "usage: launcher status | history [count] | check | apply content|server | rollback")
		return 2
	}
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", cfg.socket)
		},
	}}
	var resp *http.Response
	var err error
	switch {
	case history > 0:
		resp, err = client.Get("http://launcher/history?n=" + strconv.Itoa(history))
	case path == "":
		resp, err = client.Get("http://launcher/status")
	default:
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
	if history > 0 {
		var events []db.UpdateEvent
		if err := json.Unmarshal(body, &events); err != nil {
			fmt.Fprintln(os.Stderr, "launcher:", err)
			return 1
		}
		printEvents(os.Stdout, events)
		return 0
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
	fmt.Fprintf(w, "database   %s\n", v.Database)
	if len(v.Events) > 0 {
		fmt.Fprintf(w, "latest     (`launcher history` lists more)\n")
		printEvents(w, v.Events)
	}
}

// printEvents writes one line per event: time, component, action, versions,
// outcome.
func printEvents(w io.Writer, events []db.UpdateEvent) {
	for _, e := range events {
		versions := e.To
		if e.From != "" {
			versions = e.From + " → " + e.To
		}
		outcome := "ok"
		if !e.OK {
			outcome = "FAILED"
		}
		line := fmt.Sprintf("  %s  %-10s %-9s %s  %s", e.At.Local().Format(time.DateTime), e.Component, e.Action, strings.TrimSpace(versions), outcome)
		if e.Message != "" {
			message := e.Message
			if len(message) > 160 {
				message = message[:157] + "..."
			}
			line += ": " + message
		}
		fmt.Fprintln(w, line)
	}
}
