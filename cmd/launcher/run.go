package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/db"
)

// crashWindow is how long after an update to a new server version a crash
// rolls it back instead of restarting it.
const crashWindow = 10 * time.Minute

type launcher struct {
	cfg      config
	args     []string // devserver flags
	listener *os.File
	image    string // the image devserver's version

	op     sync.Mutex // one update or rollback at a time
	events *eventLog

	mu        sync.Mutex // guards the fields below
	st        state
	current   *child
	upgraded  time.Time // when an update last switched to a new server version
	status    updateStatus
	announced map[string]string // component → release last reported available
}

// child is a running devserver.
type child struct {
	tag      string // installed release, "" for the image's devserver
	version  string
	cmd      *exec.Cmd
	done     chan struct{} // closed when it has exited
	err      error
	stopping atomic.Bool
	crashed  bool // the crash is recorded; restarts are being retried
}

func run(cfg config, args []string) error {
	ln, err := net.Listen("tcp", cfg.addr)
	if err != nil {
		return err
	}
	file, err := ln.(*net.TCPListener).File()
	if err != nil {
		return err
	}
	ln.Close() // file holds its own descriptor of the socket
	l := &launcher{cfg: cfg, args: args, listener: file, events: newEventLog()}
	if l.st, err = loadState(cfg); err != nil {
		return fmt.Errorf("state: %w", err)
	}
	if l.image, err = binaryVersion(cfg.imageServer()); err != nil {
		return fmt.Errorf("image devserver: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if databaseConfigured(cfg.database) {
		l.events.start(ctx, cfg.database)
	}

	first, err := l.startFirst()
	if err != nil {
		return err
	}
	l.current = first
	log.Printf("serving devserver %s on %s", first.version, cfg.addr)

	go l.supervise(ctx)
	go l.updateLoop(ctx)
	control, err := l.serveControl(ctx)
	if err != nil {
		log.Printf("control socket: %v", err)
	} else {
		defer control.Close()
	}

	<-ctx.Done()
	log.Printf("stopping")
	l.mu.Lock()
	c := l.current
	l.mu.Unlock()
	c.stop()
	return nil
}

// startFirst starts the server version recorded in the state, or the image's
// devserver when it is newer (the image was updated) or the release is
// missing. A release that does not start falls back to the image. Content
// that the server refuses at startup is rolled back to the previous active
// file once.
func (l *launcher) startFirst() (*child, error) {
	tag := l.st.Server
	if tag != "" {
		if _, err := os.Stat(l.cfg.serverBinary(tag)); err != nil {
			log.Printf("server %s is not installed; using the image's devserver %s", tag, l.image)
			tag = ""
		} else if !newer(tag, l.image) {
			log.Printf("the image's devserver %s is not older than server %s; using it", l.image, tag)
			tag = ""
		}
	}
	if tag != l.st.Server {
		l.st.Previous, l.st.Server = l.st.Server, tag
		l.saveState()
	}
	c, err := l.start(tag)
	if err != nil && tag != "" {
		log.Printf("server %s: %v; using the image's devserver %s", tag, err, l.image)
		l.event("server", "rollback", tag, versionName("", l.image), err)
		l.mu.Lock()
		l.st.markBad("server", tag)
		l.st.Previous, l.st.Server = "", ""
		l.mu.Unlock()
		l.saveState()
		tag = ""
		c, err = l.start(tag)
	}
	if err != nil && l.restorePreviousContent() {
		c, err = l.start(tag)
	}
	return c, err
}

// restorePreviousContent puts back the active file saved before the last
// content update when the server refused the current one.
func (l *launcher) restorePreviousContent() bool {
	raw, err := os.ReadFile(l.cfg.activeFile())
	if err != nil {
		return false
	}
	var status struct{ Failed, Error string }
	if data, err := os.ReadFile(l.cfg.statusFile()); err != nil || json.Unmarshal(data, &status) != nil || status.Failed != digest(raw) {
		return false
	}
	prev, err := os.ReadFile(l.cfg.previousActiveFile())
	if err != nil || bytes.Equal(prev, raw) {
		return false
	}
	log.Printf("the server refused the active content (%s); restoring the previous active file", status.Error)
	l.events.add(db.UpdateEvent{Component: "content", Action: "refuse", Message: "at startup: " + status.Error})
	if err := writeAtomic(l.cfg.activeFile(), prev); err != nil {
		log.Printf("restoring the active file: %v", err)
		return false
	}
	return true
}

// start runs a devserver on the listening socket and waits until it is
// ready (it has loaded the content and serves).
func (l *launcher) start(tag string) (*child, error) {
	binary := l.cfg.serverBinary(tag)
	version := l.image
	if tag != "" {
		version = tag
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	args := append(slices.Clone(l.args), "-listen-fd=3", "-ready-fd=4", "-status-file="+l.cfg.statusFile())
	cmd := exec.Command(binary, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.ExtraFiles = []*os.File{l.listener, w}
	if err := os.MkdirAll(l.cfg.stateDir(), 0o755); err != nil {
		w.Close()
		return nil, err
	}
	err = cmd.Start()
	w.Close()
	if err != nil {
		return nil, err
	}
	c := &child{tag: tag, version: version, cmd: cmd, done: make(chan struct{})}
	go func() {
		c.err = cmd.Wait()
		close(c.done)
	}()
	ready := make(chan bool, 1)
	go func() {
		line, _ := io.ReadAll(io.LimitReader(r, 64))
		ready <- strings.TrimSpace(string(line)) == "ready"
	}()
	timeout := time.NewTimer(l.cfg.ready)
	defer timeout.Stop()
	select {
	case ok := <-ready:
		if ok {
			return c, nil
		}
		<-c.done
		return nil, fmt.Errorf("devserver %s exited before it was ready: %v", version, c.err)
	case <-timeout.C:
		c.stop()
		return nil, fmt.Errorf("devserver %s was not ready within %s", version, l.cfg.ready)
	}
}

// stop asks the child to finish its requests and waits; it is killed after
// 30 seconds.
func (c *child) stop() {
	c.stopping.Store(true)
	c.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-c.done:
	case <-time.After(30 * time.Second):
		c.cmd.Process.Kill()
		<-c.done
	}
}

// supervise restarts a crashed devserver. A version that an update switched
// to less than crashWindow ago is rolled back instead (and not installed
// again).
func (l *launcher) supervise(ctx context.Context) {
	backoff := time.Second
	for {
		l.mu.Lock()
		c := l.current
		l.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-c.done:
		}
		if c.stopping.Load() || ctx.Err() != nil {
			// replaced by a switch, or shutting down
			if ctx.Err() != nil {
				return
			}
			continue
		}
		log.Printf("devserver %s exited: %v", c.version, c.err)
		if !c.crashed {
			c.crashed = true
			l.event("server", "crash", c.version, "", c.err)
		}
		l.op.Lock()
		l.mu.Lock()
		recent := c.tag == l.st.Server && !l.upgraded.IsZero() && time.Since(l.upgraded) < crashWindow
		l.mu.Unlock()
		l.setBusy("restarting devserver " + c.version)
		if recent {
			if err := l.rollbackLocked("it crashed after the update"); err == nil {
				l.setBusy("")
				l.op.Unlock()
				backoff = time.Second
				continue
			} else {
				log.Printf("rollback: %v", err)
			}
		}
		next, err := l.start(c.tag)
		l.setBusy("")
		l.event("server", "restart", "", c.version, err)
		if err != nil {
			l.op.Unlock()
			log.Printf("restart: %v (retrying in %s)", err, backoff)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, 30*time.Second)
			// keep the crashed child as current so the next round retries
			continue
		}
		l.mu.Lock()
		l.current = next
		l.mu.Unlock()
		l.op.Unlock()
		backoff = time.Second
		log.Printf("restarted devserver %s", next.version)
	}
}

// switchTo starts the given server version and stops the current one once
// the new one is ready. The caller holds l.op.
func (l *launcher) switchTo(tag string) error {
	next, err := l.start(tag)
	if err != nil {
		return err
	}
	l.mu.Lock()
	old := l.current
	l.current = next
	if tag != l.st.Server {
		l.st.Previous, l.st.Server = l.st.Server, tag
	}
	l.upgraded = time.Time{}
	l.mu.Unlock()
	l.saveState()
	old.stop()
	log.Printf("switched devserver %s → %s", old.version, next.version)
	return nil
}

// rollbackLocked switches back to the previous server version and marks the
// current one bad. The version rolled back from does not become the previous
// one: a further rollback goes to the image's devserver. The caller holds l.op.
func (l *launcher) rollbackLocked(reason string) error {
	l.mu.Lock()
	from, to := l.st.Server, l.st.Previous
	bad := l.st.isBad("server", to)
	l.mu.Unlock()
	if from == to {
		return errors.New("there is no previous server version")
	}
	if to != "" && bad {
		return fmt.Errorf("the previous server %s failed before; `launcher apply` installs a version explicitly", to)
	}
	if to != "" {
		if _, err := os.Stat(l.cfg.serverBinary(to)); err != nil {
			return fmt.Errorf("previous server %s is not installed", to)
		}
	}
	log.Printf("rolling back the server from %s to %s: %s", versionName(from, l.image), versionName(to, l.image), reason)
	err := l.switchTo(to)
	l.events.add(db.UpdateEvent{Component: "server", Action: "rollback", From: versionName(from, l.image), To: versionName(to, l.image),
		OK: err == nil, Message: joinMessage(reason, err)})
	if err != nil {
		return err
	}
	l.mu.Lock()
	if from != "" {
		l.st.markBad("server", from)
	}
	l.st.Previous = ""
	l.mu.Unlock()
	l.saveState()
	return nil
}

// event records an action on component; err marks it failed.
func (l *launcher) event(component, action, from, to string, err error) {
	l.events.add(db.UpdateEvent{Component: component, Action: action, From: from, To: to, OK: err == nil, Message: joinMessage("", err)})
}

func joinMessage(text string, err error) string {
	switch {
	case err == nil:
		return text
	case text == "":
		return err.Error()
	default:
		return text + ": " + err.Error()
	}
}

func versionName(tag, image string) string {
	if tag == "" {
		return image + " (image)"
	}
	return tag
}

func (l *launcher) saveState() {
	l.mu.Lock()
	st := l.st
	l.mu.Unlock()
	if err := st.save(l.cfg); err != nil {
		log.Printf("state: %v", err)
	}
}

// binaryVersion runs `<devserver> -version`.
func binaryVersion(binary string) (string, error) {
	out, err := exec.Command(binary, "-version").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}
