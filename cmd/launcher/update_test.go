package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A seed run by hand holds seed.sh's lock: the launcher's install is skipped, not failed.
func TestUpdateContentSeedBusy(t *testing.T) {
	app, data := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(app, "seed.sh"), []byte("exit 75\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	active := `{"engine":"engine/v0.2.0","packs":["packs/skin/v0.2.0","packs/effect/v0.2.0","packs/particle/v0.2.0","packs/background/v0.2.0"]}`
	if err := os.WriteFile(filepath.Join(data, "active.json"), []byte(active), 0o644); err != nil {
		t.Fatal(err)
	}
	l := &launcher{cfg: config{app: app, data: data}, events: newEventLog()}
	err := l.updateContent(context.Background(), map[string]string{"skin": "v0.3.0"})
	if !errors.Is(err, errSeedBusy) {
		t.Fatalf("updateContent = %v, want errSeedBusy", err)
	}
	events := l.events.latest(context.Background(), 10)
	if len(events) != 1 || events[0].Component != "skin" || events[0].Action != "skip" || !events[0].OK ||
		events[0].From != "v0.2.0" || events[0].To != "v0.3.0" {
		t.Fatalf("events = %+v, want one ok skip of skin v0.2.0 → v0.3.0", events)
	}
}
