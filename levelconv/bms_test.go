package levelconv

import (
	"errors"
	"fmt"
	"os"
	"testing"
)

// readBMS reads an official chart of testdata/bms. The charts are not
// published with the repository, so a missing one skips the test.
func readBMS(t *testing.T, file string) []byte {
	t.Helper()
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		t.Skipf("%s: official chart not present", file)
	}
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Official BMS charts (Bestdori musicscore) through BMS → Garupa JSON →
// level data: 786 SPECIAL (HABAHIRO, Bezier curves, lane change) gives the
// original's 618 scored units (CN client result screen / note graph);
// Poppin' Shuffle SPECIAL gives Bestdori's 979 notes and 282 sync lines.
func TestBMSCharts(t *testing.T) {
	for _, c := range []struct {
		file          string
		scored, lines int
		habahiro      bool
	}{
		{"testdata/bms/786_miracle_april_habahiro_special.txt", 618, -1, true},
		{"testdata/bms/poppin_shuffle_special.txt", 979, 282, false},
	} {
		data := readBMS(t, c.file)
		chartJSON, _, err := BMSToGarupaJSON(data)
		if err != nil {
			t.Fatalf("%s: %v", c.file, err)
		}
		chart, err := ParseGarupaJSON(chartJSON)
		if err != nil {
			t.Fatalf("%s: Garupa JSON: %v", c.file, err)
		}
		_, g, err := Convert(chart, Options{})
		if err != nil {
			t.Fatalf("%s: %v", c.file, err)
		}
		if g.Scored != c.scored || (c.lines >= 0 && len(g.Lines) != c.lines) || g.Habahiro != c.habahiro {
			t.Errorf("%s: scored %d (want %d), sync lines %d (want %d), habahiro %v", c.file, g.Scored, c.scored, len(g.Lines), c.lines, g.Habahiro)
		}
	}
}

// The original Long multiple directional end (long_end_dir_flick plus
// add_long_dir_flick) stays a Long whose Directional tail spans its lanes.
func TestBMSLongMultipleDirectional(t *testing.T) {
	data := readBMS(t, "testdata/bms/782_game_changer_special.txt")
	chartJSON, warnings, err := BMSToGarupaJSON(data)
	if err != nil || len(warnings) > 0 {
		t.Fatalf("err %v, warnings %v", err, warnings)
	}
	chart, err := ParseGarupaJSON(chartJSON)
	if err != nil {
		t.Fatal(err)
	}
	_, g, err := Convert(chart, Options{})
	if err != nil {
		t.Fatal(err)
	}
	multi := 0
	for _, n := range g.Notes {
		if n.Archetype == "LongTail" && n.Kind == NodeMultiDir {
			multi++
			if n.Width < 2 || n.Lane != n.Head.Lane {
				t.Errorf("Long tail at beat %g: width %d lane %g, head lane %g", n.Beat, n.Width, n.Lane, n.Head.Lane)
			}
		}
	}
	if multi == 0 {
		t.Error("no Long with a multiple directional tail")
	}
}

func TestLongMultipleDirectionalShape(t *testing.T) {
	ok := `[{"type":"BPM","beat":0,"value":120},
		{"type":"Slide","long":true,"connections":[{"type":"Single","beat":1,"lane":3},{"type":"Directional","beat":2,"lane":3,"width":2,"direction":"Left"}]}]`
	ld, g := mustConvert(t, ok)
	if g.Scored != 2 || archetypeCounts(ld)["LongTail"] != 1 {
		t.Errorf("scored %d, %v", g.Scored, archetypeCounts(ld))
	}
	// the tail must start from the head's lane
	moved := `[{"type":"BPM","beat":0,"value":120},
		{"type":"Slide","long":true,"connections":[{"type":"Single","beat":1,"lane":3},{"type":"Directional","beat":2,"lane":4,"width":2,"direction":"Left"}]}]`
	if _, err := ParseGarupaJSON([]byte(moved)); err == nil {
		t.Error("a Directional tail off the head's lane was accepted as a Long")
	}
}

// A wide Long root keeps its Directional tail on its centre lane, the left
// middle lane of an even width (GarupaEditor garupaLongCenterLane).
func TestWideLongDirectionalShape(t *testing.T) {
	for _, c := range []struct {
		head string
		tail float64
		long bool
	}{
		{`"lane":2,"width":3`, 2, true},   // lanes 1–3: centre 2
		{`"lane":2.5,"width":2`, 2, true}, // lanes 2–3: left middle 2
		{`"lane":2.5,"width":2`, 3, false},
		{`"lane":2,"width":3`, 1, false},
	} {
		chart := fmt.Sprintf(`[{"type":"Header","data":"#HABAHIRO"},{"type":"BPM","beat":0,"value":120},
			{"type":"Slide","long":true,"connections":[{"type":"Single","beat":1,%s},{"type":"Directional","beat":2,"lane":%g,"width":2,"direction":"Right"}]}]`, c.head, c.tail)
		if !c.long {
			if _, err := ParseGarupaJSON([]byte(chart)); err == nil {
				t.Errorf("%s, tail %g: accepted off the head's centre lane", c.head, c.tail)
			}
			continue
		}
		ld, g := mustConvert(t, chart)
		if g.Scored != 2 || archetypeCounts(ld)["LongTail"] != 1 {
			t.Errorf("%s, tail %g: scored %d, %v", c.head, c.tail, g.Scored, archetypeCounts(ld))
		}
	}
}
