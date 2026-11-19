package db

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Level statuses.
const (
	StatusPublished = "published" // listed (unless hidden) and playable
	StatusPending   = "pending"   // waiting for a review
	StatusRejected  = "rejected"
	StatusRemoved   = "removed"
)

// Statuses are the valid level statuses.
var Statuses = []string{StatusPublished, StatusPending, StatusRejected, StatusRemoved}

// ErrNotFound is returned for a level that does not exist.
var ErrNotFound = errors.New("not found")

// Level is an uploaded level (levels).
type Level struct {
	ID          string
	Title       string
	Artists     string
	Author      string
	Description string
	Tags        []string
	Rating      int
	Difficulty  string // easy … special, or ""
	FullLength  bool
	Hidden      bool
	Status      string
	Chart       string // SHA-1 of the uploaded Garupa JSON (chart.json)
	BGM         string
	Cover       string
	Data        string // SHA-1 of the gzipped level data (level.json.gz)
	BGMFile     string // file name of the song in the level's directory
	CoverFile   string // file name of the cover
	Preview     string // SHA-1 of the preview clip, "" without one
	PreviewFile string
	// the custom background: SHA-1 and file name of the image, SHA-1 of its
	// background data and configuration; "" without one
	IllustBackground              string
	IllustBackgroundFile          string
	IllustBackgroundData          string
	IllustBackgroundConfiguration string
	Converter                     string
	Habahiro                      bool
	Client                        string
	// Uploader is the Bestdori username of the account that uploaded the
	// level; "" for levels uploaded before accounts.
	Uploader  string
	CreatedAt time.Time
	UpdatedAt time.Time
}

const levelColumns = `id, title, artists, author, description, tags, rating, difficulty, full_length, hidden, status,
	chart, bgm, cover, data, bgm_file, cover_file, preview, preview_file,
	illust_background, illust_background_file, illust_background_data, illust_background_configuration,
	converter, habahiro, client, uploader, created_at, updated_at`

func scanLevel(row pgx.CollectableRow) (Level, error) {
	var l Level
	err := row.Scan(&l.ID, &l.Title, &l.Artists, &l.Author, &l.Description, &l.Tags, &l.Rating, &l.Difficulty, &l.FullLength, &l.Hidden, &l.Status,
		&l.Chart, &l.BGM, &l.Cover, &l.Data, &l.BGMFile, &l.CoverFile, &l.Preview, &l.PreviewFile,
		&l.IllustBackground, &l.IllustBackgroundFile, &l.IllustBackgroundData, &l.IllustBackgroundConfiguration,
		&l.Converter, &l.Habahiro, &l.Client, &l.Uploader, &l.CreatedAt, &l.UpdatedAt)
	return l, err
}

// AddLevel inserts an uploaded level with its first moderation record.
func (d *DB) AddLevel(ctx context.Context, l Level) error {
	if !slices.Contains(Statuses, l.Status) {
		return fmt.Errorf("status %q", l.Status)
	}
	if l.Tags == nil {
		l.Tags = []string{}
	}
	return pgx.BeginFunc(ctx, d.Pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO levels (id, title, artists, author, description, tags, rating, difficulty, full_length, hidden, status,
			chart, bgm, cover, data, bgm_file, cover_file, preview, preview_file,
			illust_background, illust_background_file, illust_background_data, illust_background_configuration,
			converter, habahiro, client, uploader)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26, $27)`,
			l.ID, l.Title, l.Artists, l.Author, l.Description, l.Tags, l.Rating, l.Difficulty, l.FullLength, l.Hidden, l.Status,
			l.Chart, l.BGM, l.Cover, l.Data, l.BGMFile, l.CoverFile, l.Preview, l.PreviewFile,
			l.IllustBackground, l.IllustBackgroundFile, l.IllustBackgroundData, l.IllustBackgroundConfiguration,
			l.Converter, l.Habahiro, l.Client, l.Uploader)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO level_moderation (level_id, status, actor) VALUES ($1, $2, 'upload')`, l.ID, l.Status)
		return err
	})
}

// Level returns a level by id.
func (d *DB) Level(ctx context.Context, id string) (Level, error) {
	rows, err := d.Pool.Query(ctx, "SELECT "+levelColumns+" FROM levels WHERE id = $1", id)
	if err != nil {
		return Level{}, err
	}
	l, err := pgx.CollectExactlyOneRow(rows, scanLevel)
	if errors.Is(err, pgx.ErrNoRows) {
		return Level{}, ErrNotFound
	}
	return l, err
}

// LevelQuery selects levels; the zero query is every level, newest first.
type LevelQuery struct {
	// Listed keeps the published levels that are not hidden.
	Listed bool
	// Status keeps the levels with this status ("" for any).
	Status string
	// Uploader keeps the levels this Bestdori account uploaded ("" for any).
	Uploader string
	// Keywords keeps the levels whose title, artists, author or a tag
	// contain every word (case-insensitive).
	Keywords string
	Offset   int
	Limit    int // 0 for no limit
}

// Levels lists the levels a query selects, newest first, and how many match
// in all.
func (d *DB) Levels(ctx context.Context, q LevelQuery) ([]Level, int, error) {
	var where []string
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if q.Listed {
		where = append(where, "status = "+arg(StatusPublished)+" AND NOT hidden")
	}
	if q.Status != "" {
		where = append(where, "status = "+arg(q.Status))
	}
	if q.Uploader != "" {
		where = append(where, "uploader = "+arg(q.Uploader))
	}
	for _, word := range strings.Fields(q.Keywords) {
		pattern := arg("%" + escapeLike(strings.ToLower(word)) + "%")
		where = append(where, fmt.Sprintf(`(lower(title) LIKE %[1]s OR lower(artists) LIKE %[1]s OR lower(author) LIKE %[1]s
			OR EXISTS (SELECT 1 FROM unnest(tags) tag WHERE lower(tag) LIKE %[1]s))`, pattern))
	}
	filter := ""
	if len(where) > 0 {
		filter = " WHERE " + strings.Join(where, " AND ")
	}
	var total int
	if err := d.Pool.QueryRow(ctx, "SELECT count(*) FROM levels"+filter, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	page := " ORDER BY created_at DESC, id OFFSET " + arg(q.Offset)
	if q.Limit > 0 {
		page += " LIMIT " + arg(q.Limit)
	}
	rows, err := d.Pool.Query(ctx, "SELECT "+levelColumns+" FROM levels"+filter+page, args...)
	if err != nil {
		return nil, 0, err
	}
	levels, err := pgx.CollectRows(rows, scanLevel)
	return levels, total, err
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// SetLevelStatus changes a level's status and records who changed it and
// why.
func (d *DB) SetLevelStatus(ctx context.Context, id, status, actor, reason string) error {
	if !slices.Contains(Statuses, status) {
		return fmt.Errorf("status %q is not one of %s", status, strings.Join(Statuses, ", "))
	}
	return pgx.BeginFunc(ctx, d.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE levels SET status = $2, updated_at = now() WHERE id = $1", id, status)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		_, err = tx.Exec(ctx, `INSERT INTO level_moderation (level_id, status, actor, reason) VALUES ($1, $2, $3, $4)`,
			id, status, actor, reason)
		return err
	})
}

// SetLevelData records level data converted again by another converter
// version.
func (d *DB) SetLevelData(ctx context.Context, id, data, converter string, habahiro bool) error {
	_, err := d.Pool.Exec(ctx, "UPDATE levels SET data = $2, converter = $3, habahiro = $4, updated_at = now() WHERE id = $1",
		id, data, converter, habahiro)
	return err
}

// ModerationRecord is a status change of a level (level_moderation).
type ModerationRecord struct {
	At     time.Time
	Status string
	Actor  string
	Reason string
}

// LevelModeration lists a level's status changes, newest first.
func (d *DB) LevelModeration(ctx context.Context, id string) ([]ModerationRecord, error) {
	rows, err := d.Pool.Query(ctx, "SELECT at, status, actor, reason FROM level_moderation WHERE level_id = $1 ORDER BY at DESC, id DESC", id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ModerationRecord, error) {
		var r ModerationRecord
		err := row.Scan(&r.At, &r.Status, &r.Actor, &r.Reason)
		return r, err
	})
}
