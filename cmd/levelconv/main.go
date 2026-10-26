// Command levelconv converts a Garupa (GarupaEditor) or Bestdori chart JSON
// into Ex-Garupa LevelData JSON.
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/WindowsSov8forUs/sonolus-notgarupa-server/levelconv"
)

func main() {
	format := flag.String("format", "garupa", "input format: garupa or bestdori")
	out := flag.String("o", "", "output file (default stdout); .gz suffix writes gzip")
	stats := flag.Bool("stats", false, "print a summary to stderr")
	musicID := flag.Int("music-id", 0, "official musicId of the chart's song; a full-length song halves life damage")
	fullLength := flag.Bool("full-length", false, "mark the chart as a full-length song regardless of -music-id")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: levelconv [-format garupa|bestdori] [-music-id N] [-full-length] [-o out.json] chart.json")
		os.Exit(2)
	}
	data, err := os.ReadFile(flag.Arg(0))
	if err != nil {
		fail(err)
	}
	var chart *levelconv.Chart
	if *format == "bestdori" {
		chart, err = levelconv.ParseBestdoriJSON(data)
	} else {
		chart, err = levelconv.ParseGarupaJSON(data)
	}
	if err != nil {
		fail(err)
	}
	ld, g, err := levelconv.Convert(chart, levelconv.Options{
		FullLength: *fullLength || levelconv.FullLengthMusic(*musicID),
	})
	if err != nil {
		fail(err)
	}
	if *stats {
		counts := map[string]int{}
		for _, e := range ld.Entities {
			counts[e.Archetype]++
		}
		fmt.Fprintf(os.Stderr, "entities %d, scored units %d, sync lines %d, %v\n", len(ld.Entities), g.Scored, len(g.Lines), counts)
	}
	b, err := json.Marshal(ld)
	if err != nil {
		fail(err)
	}
	if *out == "" {
		os.Stdout.Write(b)
		return
	}
	if len(*out) > 3 && (*out)[len(*out)-3:] == ".gz" {
		var buf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
		zw.Write(b)
		zw.Close()
		b = buf.Bytes()
	}
	if err := os.WriteFile(*out, b, 0o644); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
