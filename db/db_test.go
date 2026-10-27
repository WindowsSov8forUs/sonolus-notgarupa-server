package db

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"
)

func TestMigrations(t *testing.T) {
	list, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) == 0 || list[0].version != 1 || list[0].name != "update_events" {
		t.Fatalf("migrations: %+v", list)
	}
	for i, m := range list {
		if m.version != i+1 {
			t.Errorf("migration %d has version %d; versions must count up from 1", i, m.version)
		}
	}
}

// testDB opens the database of NOTGARUPA_TEST_DATABASE_URL (CI runs a
// PostgreSQL service) after dropping everything in it.
func testDB(t *testing.T) string {
	url := os.Getenv("NOTGARUPA_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("NOTGARUPA_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Pool.Exec(ctx, "DROP SCHEMA public CASCADE; CREATE SCHEMA public"); err != nil {
		t.Fatal(err)
	}
	d.Close()
	return url
}

func TestOpenMigratesOnce(t *testing.T) {
	url := testDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// processes starting together: the advisory lock lets one migrate
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, err := Open(ctx, url)
			if err == nil {
				d.Close()
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	d, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	list, _ := migrations()
	if v, err := d.SchemaVersion(ctx); err != nil || v != list[len(list)-1].version {
		t.Errorf("schema version %d, %v", v, err)
	}
	var applied int
	if err := d.Pool.QueryRow(ctx, "SELECT count(*) FROM schema_migrations").Scan(&applied); err != nil || applied != len(list) {
		t.Errorf("%d migration rows, %v", applied, err)
	}
}

func TestUpdateEvents(t *testing.T) {
	url := testDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	base := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	for i, e := range []UpdateEvent{
		{Component: "engine", Action: "install", From: "v0.1.0", To: "v0.1.1", OK: true},
		{Component: "engine", Action: "refuse", From: "v0.1.1", To: "v0.1.2", Message: "lacks NoSuchSprite"},
		{Component: "server", Action: "switch", From: "v0.1.0", To: "v0.2.0", OK: true},
	} {
		e.At = base.Add(time.Duration(i) * time.Minute)
		if err := d.AddUpdateEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	events, err := d.UpdateEvents(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].Action != "switch" || events[1].Action != "refuse" ||
		events[1].Message != "lacks NoSuchSprite" || events[1].OK || !events[0].At.Equal(base.Add(2*time.Minute)) {
		t.Errorf("events: %+v", events)
	}
}
