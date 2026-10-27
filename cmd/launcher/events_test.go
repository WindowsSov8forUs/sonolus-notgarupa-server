package main

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/db"
)

func TestEventLogMemory(t *testing.T) {
	e := newEventLog()
	for i := range keptEvents + 5 {
		e.add(db.UpdateEvent{Component: "server", Action: "restart", To: strconv.Itoa(i), OK: true})
	}
	latest := e.latest(context.Background(), keptEvents+5)
	if len(latest) != keptEvents || latest[0].To != strconv.Itoa(keptEvents+4) || latest[keptEvents-1].To != "5" {
		t.Errorf("%d events, newest %q, oldest %q", len(latest), latest[0].To, latest[len(latest)-1].To)
	}
	if e.state() != "off" {
		t.Errorf("state %q without a database", e.state())
	}
}

// TestEventLogDatabase writes events recorded before and after the
// connection (NOTGARUPA_TEST_DATABASE_URL; CI runs a PostgreSQL service).
func TestEventLogDatabase(t *testing.T) {
	url := os.Getenv("NOTGARUPA_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("NOTGARUPA_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	d, err := db.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Pool.Exec(ctx, "TRUNCATE update_events"); err != nil {
		t.Fatal(err)
	}
	d.Close()

	e := newEventLog()
	run, stop := context.WithCancel(ctx)
	defer stop()
	e.start(run, url)
	e.add(db.UpdateEvent{Component: "engine", Action: "install", From: "v0.1.0", To: "v0.1.1", OK: true})
	for e.state() != "connected" {
		if ctx.Err() != nil {
			t.Fatalf("state %q", e.state())
		}
		time.Sleep(50 * time.Millisecond)
	}
	e.add(db.UpdateEvent{Component: "server", Action: "switch", From: "v0.1.0", To: "v0.2.0", OK: true})
	// read the database itself: latest falls back to memory
	d, err = db.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for {
		events, err := d.UpdateEvents(ctx, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(events) == 2 {
			if events[0].Action != "switch" || events[1].Action != "install" {
				t.Errorf("events %+v", events)
			}
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("events %+v", events)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
