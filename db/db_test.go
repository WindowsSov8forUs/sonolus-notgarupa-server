package db

import (
	"context"
	"os"
	"slices"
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

func TestLevels(t *testing.T) {
	url := testDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	add := func(id, title string, hidden bool, status string, tags ...string) {
		t.Helper()
		err := d.AddLevel(ctx, Level{ID: id, Title: title, Artists: "Poppin'Party", Author: "someone", Tags: tags, Rating: 25,
			Hidden: hidden, Status: status, Chart: "c", BGM: "b", Cover: "v", Data: "d", Converter: "v1", Client: "GarupaEditor/0.1.0"})
		if err != nil {
			t.Fatal(err)
		}
	}
	add("a", "Yes! BanG_Dream!", false, StatusPublished, "ORIGINAL")
	add("b", "Hidden one", true, StatusPublished)
	add("c", "Waiting", false, StatusPending)
	add("d", "100% Sweet", false, StatusPublished, "cover")

	ids := func(levels []Level) (out []string) {
		for _, l := range levels {
			out = append(out, l.ID)
		}
		return out
	}
	listed, total, err := d.Levels(ctx, LevelQuery{Listed: true})
	if err != nil || total != 2 || !slices.Equal(ids(listed), []string{"d", "a"}) {
		t.Errorf("listed %v (%d), %v", ids(listed), total, err)
	}
	for keywords, want := range map[string][]string{
		"bang_dream": {"a"}, "original": {"a"}, "100%": {"d"}, "_": {"a"}, "party sweet": {"d"}, "nothing": nil,
	} {
		got, _, err := d.Levels(ctx, LevelQuery{Listed: true, Keywords: keywords})
		if err != nil || !slices.Equal(ids(got), want) {
			t.Errorf("keywords %q: %v, %v", keywords, ids(got), err)
		}
	}
	page, total, err := d.Levels(ctx, LevelQuery{Offset: 1, Limit: 2})
	if err != nil || total != 4 || !slices.Equal(ids(page), []string{"c", "b"}) {
		t.Errorf("page %v (%d), %v", ids(page), total, err)
	}

	if err := d.SetLevelStatus(ctx, "a", StatusRemoved, "admin", "test"); err != nil {
		t.Fatal(err)
	}
	if err := d.SetLevelStatus(ctx, "missing", StatusRemoved, "admin", ""); err != ErrNotFound {
		t.Errorf("missing level: %v", err)
	}
	if err := d.SetLevelStatus(ctx, "a", "deleted", "admin", ""); err == nil {
		t.Error("an unknown status must fail")
	}
	a, err := d.Level(ctx, "a")
	if err != nil || a.Status != StatusRemoved || !slices.Equal(a.Tags, []string{"ORIGINAL"}) {
		t.Errorf("level a: %+v, %v", a, err)
	}
	records, err := d.LevelModeration(ctx, "a")
	if err != nil || len(records) != 2 || records[0].Status != StatusRemoved || records[0].Reason != "test" || records[1].Actor != "upload" {
		t.Errorf("moderation %+v, %v", records, err)
	}
	if err := d.SetLevelData(ctx, "d", "d2", "v2", true); err != nil {
		t.Fatal(err)
	}
	if l, err := d.Level(ctx, "d"); err != nil || l.Data != "d2" || l.Converter != "v2" || !l.Habahiro {
		t.Errorf("level d: %+v, %v", l, err)
	}
	if _, err := d.Level(ctx, "missing"); err != ErrNotFound {
		t.Errorf("missing level: %v", err)
	}
	// d (published) has data d2; a (removed) and c (pending) also have b
	for hash, want := range map[string]bool{"d2": true, "b": true, "d": true, "x": false} {
		if ok, err := d.PublishedFile(ctx, hash); err != nil || ok != want {
			t.Errorf("published file %q: %v, %v", hash, ok, err)
		}
	}
	if err := d.SetLevelStatus(ctx, "d", StatusRemoved, "admin", ""); err != nil {
		t.Fatal(err)
	}
	if ok, err := d.PublishedFile(ctx, "d2"); err != nil || ok {
		t.Errorf("file of a removed level: %v, %v", ok, err)
	}
}
