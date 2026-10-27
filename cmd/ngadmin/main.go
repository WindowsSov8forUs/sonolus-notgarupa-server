// Command ngadmin manages the levels uploaded to the NotGarupa! server. It
// connects to the database of NOTGARUPA_DATABASE_URL, or of the PG*
// variables (in the container: `docker compose exec server /app/ngadmin …`).
//
//	ngadmin levels [-status s] [-n count] [keywords]   list the levels, newest first
//	ngadmin level <id>                                 one level and its status changes
//	ngadmin set <id> <status> [reason]                 change a level's status
//
// The statuses are published (listed unless hidden, and playable), pending
// (waiting for a review), rejected and removed; only published levels are
// served. A status change takes effect at once.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/db"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "ngadmin:", err)
		os.Exit(1)
	}
}

func usage() error {
	return errors.New("usage: ngadmin levels [-status s] [-n count] [keywords] | level <id> | set <id> <status> [reason]")
}

func run(args []string) error {
	if len(args) == 0 {
		return usage()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	open := func() (*db.DB, error) {
		url := os.Getenv("NOTGARUPA_DATABASE_URL")
		if url == "" && os.Getenv("PGHOST") == "" {
			return nil, errors.New("set NOTGARUPA_DATABASE_URL or the PG* variables")
		}
		return db.Open(ctx, url)
	}
	switch args[0] {
	case "levels":
		fs := flag.NewFlagSet("levels", flag.ContinueOnError)
		status := fs.String("status", "", "only levels with this status ("+strings.Join(db.Statuses, ", ")+")")
		n := fs.Int("n", 50, "at most this many levels")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		d, err := open()
		if err != nil {
			return err
		}
		defer d.Close()
		levels, total, err := d.Levels(ctx, db.LevelQuery{Status: *status, Keywords: strings.Join(fs.Args(), " "), Limit: *n})
		if err != nil {
			return err
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tSTATUS\tHIDDEN\tUPLOADED\tRATING\tTITLE\tAUTHOR")
		for _, l := range levels {
			fmt.Fprintf(w, "%s\t%s\t%v\t%s\t%d\t%s\t%s\n", l.ID, l.Status, l.Hidden, l.CreatedAt.Local().Format(time.DateTime), l.Rating, l.Title, l.Author)
		}
		w.Flush()
		fmt.Printf("%d of %d level(s)\n", len(levels), total)
		return nil
	case "level":
		if len(args) != 2 {
			return usage()
		}
		d, err := open()
		if err != nil {
			return err
		}
		defer d.Close()
		l, err := d.Level(ctx, args[1])
		if err != nil {
			return fmt.Errorf("%s: %w", args[1], err)
		}
		fmt.Printf("id          %s\nstatus      %s (hidden %v)\ntitle       %s\nartists     %s\nauthor      %s\nrating      %d\ntags        %s\n",
			l.ID, l.Status, l.Hidden, l.Title, l.Artists, l.Author, l.Rating, strings.Join(l.Tags, ", "))
		fmt.Printf("description %s\nuploaded    %s by %s\nfiles       uploads/%s/: chart.json, %s, %s, level.json.gz (converter %s, HABAHIRO %v)\n",
			l.Description, l.CreatedAt.Local().Format(time.DateTime), l.Client, l.ID, l.BGMFile, l.CoverFile, l.Converter, l.Habahiro)
		records, err := d.LevelModeration(ctx, l.ID)
		if err != nil {
			return err
		}
		fmt.Println("history")
		for _, r := range records {
			line := fmt.Sprintf("  %s  %-9s by %s", r.At.Local().Format(time.DateTime), r.Status, r.Actor)
			if r.Reason != "" {
				line += ": " + r.Reason
			}
			fmt.Println(line)
		}
		return nil
	case "set":
		if len(args) < 3 {
			return usage()
		}
		d, err := open()
		if err != nil {
			return err
		}
		defer d.Close()
		if err := d.SetLevelStatus(ctx, args[1], args[2], "ngadmin", strings.Join(args[3:], " ")); err != nil {
			return fmt.Errorf("%s: %w", args[1], err)
		}
		fmt.Printf("%s is now %s\n", args[1], args[2])
		return nil
	}
	return usage()
}
