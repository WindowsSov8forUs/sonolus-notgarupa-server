package db

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// UpdateEvent is something the launcher did to keep the server up to date
// (update_events).
type UpdateEvent struct {
	At        time.Time `json:"at"`
	Component string    `json:"component"` // server, engine, skin, effect, particle, background
	Action    string    `json:"action"`    // available, install, skip, refuse, switch, rollback, crash, restart
	From      string    `json:"from,omitempty"`
	To        string    `json:"to,omitempty"`
	OK        bool      `json:"ok"`
	Message   string    `json:"message,omitempty"`
}

func (d *DB) AddUpdateEvent(ctx context.Context, e UpdateEvent) error {
	if e.At.IsZero() {
		e.At = time.Now()
	}
	_, err := d.Pool.Exec(ctx, `INSERT INTO update_events (at, component, action, from_version, to_version, ok, message)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, e.At, e.Component, e.Action, e.From, e.To, e.OK, e.Message)
	return err
}

// UpdateEvents lists the latest events, newest first.
func (d *DB) UpdateEvents(ctx context.Context, limit int) ([]UpdateEvent, error) {
	rows, err := d.Pool.Query(ctx, `SELECT at, component, action, from_version, to_version, ok, message
		FROM update_events ORDER BY at DESC, id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (UpdateEvent, error) {
		var e UpdateEvent
		err := row.Scan(&e.At, &e.Component, &e.Action, &e.From, &e.To, &e.OK, &e.Message)
		return e, err
	})
}
