package main

import (
	"context"
	"log"
	"os"
	"sync"
	"time"

	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/db"
)

// keptEvents is how many events the launcher keeps in memory.
const keptEvents = 50

// eventLog records what the launcher does (db.UpdateEvent): the latest in
// memory, and all of them in the database when there is one
// (NOTGARUPA_DATABASE_URL, or the libpq PG* variables). Events wait in memory
// while the database is unreachable.
type eventLog struct {
	mu       sync.Mutex
	recent   []db.UpdateEvent // oldest first
	database *db.DB
	dbState  string // "off", "connecting", "connected", or the last error
	queue    chan db.UpdateEvent
}

func newEventLog() *eventLog {
	return &eventLog{dbState: "off", queue: make(chan db.UpdateEvent, 256)}
}

func (e *eventLog) add(ev db.UpdateEvent) {
	ev.At = time.Now()
	e.mu.Lock()
	e.recent = append(e.recent, ev)
	if len(e.recent) > keptEvents {
		e.recent = e.recent[len(e.recent)-keptEvents:]
	}
	connected := e.dbState != "off"
	e.mu.Unlock()
	if connected {
		select {
		case e.queue <- ev:
		default:
			log.Printf("events: the database queue is full; dropping %s %s", ev.Component, ev.Action)
		}
	}
}

// latest lists up to n events, newest first: from the database when it is
// connected, else from memory.
func (e *eventLog) latest(ctx context.Context, n int) []db.UpdateEvent {
	e.mu.Lock()
	database := e.database
	var out []db.UpdateEvent
	for i := len(e.recent) - 1; i >= 0 && len(out) < n; i-- {
		out = append(out, e.recent[i])
	}
	e.mu.Unlock()
	if database != nil {
		if events, err := database.UpdateEvents(ctx, n); err == nil {
			return events
		}
	}
	return out
}

func (e *eventLog) state() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.dbState
}

// databaseConfigured reports whether a database is set: a connection string
// or the libpq environment.
func databaseConfigured(url string) bool {
	return url != "" || os.Getenv("PGHOST") != ""
}

// start begins writing the events to the database; events added from now on
// are queued for it.
func (e *eventLog) start(ctx context.Context, url string) {
	e.mu.Lock()
	e.dbState = "connecting"
	e.mu.Unlock()
	go e.run(ctx, url)
}

// run connects to the database (retrying every minute) and writes the
// events to it in order.
func (e *eventLog) run(ctx context.Context, url string) {
	var pending []db.UpdateEvent
	retry := time.NewTimer(0)
	defer retry.Stop()
	var database *db.DB
	defer func() {
		if database != nil {
			database.Close()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-e.queue:
			pending = append(pending, ev)
		case <-retry.C:
			if database == nil {
				connect, cancel := context.WithTimeout(ctx, time.Minute)
				d, err := db.Open(connect, url)
				cancel()
				if err != nil {
					log.Printf("database: %v (retrying in a minute)", err)
					e.mu.Lock()
					e.dbState = err.Error()
					e.mu.Unlock()
					retry.Reset(time.Minute)
					continue
				}
				database = d
				version, _ := d.SchemaVersion(ctx)
				log.Printf("database: connected, schema version %d", version)
				e.mu.Lock()
				e.database, e.dbState = d, "connected"
				e.mu.Unlock()
			}
		}
		if database == nil {
			continue
		}
		for len(pending) > 0 {
			write, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := database.AddUpdateEvent(write, pending[0])
			cancel()
			if err != nil {
				log.Printf("database: %v (retrying in a minute)", err)
				retry.Reset(time.Minute)
				break
			}
			pending = pending[1:]
		}
	}
}
