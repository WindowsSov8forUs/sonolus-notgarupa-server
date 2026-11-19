package db

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// BannedUploader is a Bestdori account that may not upload
// (banned_uploaders).
type BannedUploader struct {
	Username string
	Reason   string
	BannedAt time.Time
}

// Ban bars a Bestdori account from uploading, or changes the reason of a
// ban.
func (d *DB) Ban(ctx context.Context, username, reason string) error {
	_, err := d.Pool.Exec(ctx, `INSERT INTO banned_uploaders (username, reason) VALUES ($1, $2)
		ON CONFLICT (username) DO UPDATE SET reason = EXCLUDED.reason`, username, reason)
	return err
}

// Unban lifts a ban; ErrNotFound when the account is not banned.
func (d *DB) Unban(ctx context.Context, username string) error {
	tag, err := d.Pool.Exec(ctx, "DELETE FROM banned_uploaders WHERE username = $1", username)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// Banned returns the ban of a Bestdori account, or ErrNotFound.
func (d *DB) Banned(ctx context.Context, username string) (BannedUploader, error) {
	var b BannedUploader
	err := d.Pool.QueryRow(ctx, "SELECT username, reason, banned_at FROM banned_uploaders WHERE username = $1", username).
		Scan(&b.Username, &b.Reason, &b.BannedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return b, ErrNotFound
	}
	return b, err
}

// BannedUploaders lists the banned accounts, newest first.
func (d *DB) BannedUploaders(ctx context.Context) ([]BannedUploader, error) {
	rows, err := d.Pool.Query(ctx, "SELECT username, reason, banned_at FROM banned_uploaders ORDER BY banned_at DESC, username")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (BannedUploader, error) {
		var b BannedUploader
		err := row.Scan(&b.Username, &b.Reason, &b.BannedAt)
		return b, err
	})
}
