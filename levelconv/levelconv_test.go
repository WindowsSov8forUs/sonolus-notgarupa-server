package levelconv

import (
	"math"
	"os"
	"testing"
)

func entityData(e Entity) (values map[string]float64, refs map[string]string) {
	values, refs = map[string]float64{}, map[string]string{}
	for _, d := range e.Data {
		if d.Ref != "" {
			refs[d.Name] = d.Ref
		} else {
			values[d.Name] = d.Value
		}
	}
	return values, refs
}

func convertFile(t *testing.T, path string) (*LevelData, *Graph) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	chart, err := ParseGarupaJSON(data)
	if err != nil {
		t.Fatal(err)
	}
	ld, g, err := Convert(chart, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return ld, g
}

func TestExtensionChart(t *testing.T) {
	ld, g := convertFile(t, "testdata/extensions.json")
	counts := map[string]int{}
	byName := map[string]Entity{}
	for _, e := range ld.Entities {
		counts[e.Archetype]++
		if e.Name != "" {
			byName[e.Name] = e
		}
	}
	want := map[string]int{
		"Initialization": 1, "Stage": 1, "InputManager": 1, "#BPM_CHANGE": 1,
		"TimingGroup": 1, "TimingChange": 2,
		"TapNote": 4, "FlickNote": 1, "DirectionalNote": 2, "DirectionalMember": 2,
		"LongHead": 1, "LongTail": 1,
		"SlideHead": 6, "SlideStart": 1, "SlideNode": 11, "SlideHidden": 2,
	}
	for arch, n := range want {
		if counts[arch] != n {
			t.Errorf("%s: got %d entities, want %d (all %v)", arch, counts[arch], n, counts)
		}
	}
	// scoring units: everything with input except hidden heads / nodes and group members
	if g.Scored != 26 {
		t.Errorf("scored units %d, want 26", g.Scored)
	}
	init, initRefs := entityData(ld.Entities[0])
	if init["noteCount"] != 26 || init["habahiro"] != 1 || initRefs["firstScored"] == "" {
		t.Errorf("initialization data %v %v", init, initRefs)
	}

	// the scoring chain visits every unit once in time order
	seen, last := 0, -1.0
	for name := initRefs["firstScored"]; name != ""; {
		e := byName[name]
		v, r := entityData(e)
		tm := g.Tempo.Time(v["#BEAT"])
		if tm < last {
			t.Errorf("scoring chain not in time order at %s", name)
		}
		last = tm
		seen++
		name = r["scoreNext"]
	}
	if seen != 26 {
		t.Errorf("scoring chain has %d units, want 26", seen)
	}

	for _, e := range ld.Entities {
		v, r := entityData(e)
		switch e.Archetype {
		case "LongTail":
			// Long flagged long, with a width-1 directional tail
			if v["kind"] != NodeDirectional || v["direction"] != -1 {
				t.Errorf("long tail kind/direction %v", v)
			}
		case "SlideStart":
			// the band texture only depends on hidden after nodes (a4b1af4)
			if v["hidden"] != 1 || v["curve"] != 0 || r["first"] == "" {
				t.Errorf("headless slide head %v %v", v, r)
			}
		case "DirectionalNote":
			if v["count"] == 3 && r["leader"] == "" {
				t.Errorf("wide directional leader without leader ref")
			}
		case "FlickNote":
			// fractional lane outside the integer grid keeps its real lane
			if math.Abs(v["lane"]-3.5) > 1e-9 {
				t.Errorf("fractional flick lane %v", v["lane"])
			}
		}
	}
	// the SV-grouped Single carries its scroll axis
	found := false
	for _, e := range ld.Entities {
		v, r := entityData(e)
		if e.Archetype == "TapNote" && r["group"] != "" {
			found = true
			if _, ok := v["axisHit"]; !ok {
				t.Errorf("grouped tap without axisHit")
			}
		}
	}
	if !found {
		t.Errorf("no tap note references the SV timing group")
	}
}

func TestBestdoriChart(t *testing.T) {
	data := []byte(`[
		{"type":"BPM","beat":0,"bpm":120},
		{"type":"Single","beat":1,"lane":3},
		{"type":"Single","beat":2,"lane":1,"flick":true},
		{"type":"Long","connections":[{"beat":3,"lane":2},{"beat":4,"lane":2}]},
		{"type":"Slide","connections":[{"beat":5,"lane":0},{"beat":5.5,"lane":2,"hidden":true},{"beat":6,"lane":4,"flick":true}]},
		{"type":"Directional","beat":7,"lane":5,"width":2,"direction":"Right"}
	]`)
	chart, err := ParseBestdoriJSON(data)
	if err != nil {
		t.Fatal(err)
	}
	ld, g, err := Convert(chart, Options{})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, e := range ld.Entities {
		counts[e.Archetype]++
	}
	if counts["TapNote"] != 1 || counts["FlickNote"] != 1 || counts["LongHead"] != 1 || counts["SlideHidden"] != 1 {
		t.Errorf("archetypes %v", counts)
	}
	if g.Scored != 1+1+2+2+1 {
		t.Errorf("scored units %d", g.Scored)
	}
}

func mustConvert(t *testing.T, chart string) (*LevelData, *Graph) {
	t.Helper()
	c, err := ParseGarupaJSON([]byte(chart))
	if err != nil {
		t.Fatal(err)
	}
	ld, g, err := Convert(c, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return ld, g
}

func archetypeCounts(ld *LevelData) map[string]int {
	counts := map[string]int{}
	for _, e := range ld.Entities {
		counts[e.Archetype]++
	}
	return counts
}

// Only "long": true makes an original Long; a straight two-node Slide stays a Slide (a6fabc4).
func TestLongFlag(t *testing.T) {
	ld, _ := mustConvert(t, `[{"type":"BPM","beat":0,"value":120},
		{"type":"Slide","connections":[{"type":"Single","beat":1,"lane":2,"width":1},{"type":"Single","beat":2,"lane":2,"width":1}]},
		{"type":"Slide","long":true,"connections":[{"type":"Single","beat":3,"lane":4,"width":1},{"type":"Flick","beat":4,"lane":4,"width":1}]}]`)
	counts := archetypeCounts(ld)
	if counts["SlideHead"] != 1 || counts["SlideNode"] != 1 || counts["LongHead"] != 1 || counts["LongTail"] != 1 {
		t.Errorf("archetypes %v", counts)
	}
	for _, bad := range []string{
		`[{"type":"BPM","beat":0,"value":120},{"type":"Slide","long":true,"connections":[{"type":"Single","beat":1,"lane":2,"width":1},{"type":"Single","beat":2,"lane":3,"width":1}]}]`,
		`[{"type":"BPM","beat":0,"value":120},{"type":"Slide","long":false,"connections":[{"type":"Single","beat":1,"lane":2,"width":1},{"type":"Single","beat":2,"lane":2,"width":1}]}]`,
	} {
		if _, err := ParseGarupaJSON([]byte(bad)); err == nil {
			t.Errorf("accepted invalid long flag: %s", bad)
		}
	}
}

// HABAHIRO header, lane change (latest beat wins) and the wide-note rule.
func TestHabahiro(t *testing.T) {
	ld, g := mustConvert(t, `[{"type":"Header","data":"#HABAHIRO"},{"type":"BPM","beat":0,"value":120},
		{"type":"System","beat":8,"data":"#LANE_CHANGE"},{"type":"System","beat":16,"data":"#LANE_CHANGE"},
		{"type":"Single","beat":1,"lane":2.5,"width":4}]`)
	init, _ := entityData(ld.Entities[0])
	if init["habahiro"] != 1 || init["laneChangeBeat"] != 16 || g.LaneChangeTime != 8 {
		t.Errorf("habahiro data %v, lane change time %v", init, g.LaneChangeTime)
	}
	for _, e := range ld.Entities {
		if e.Archetype == "TapNote" {
			v, _ := entityData(e)
			// a HABAHIRO wide note's JSON lane is its span centre, as it is drawn
			if v["width"] != 4 || v["spriteStart"] != 1 || v["lane"] != 2.5 {
				t.Errorf("wide tap %v", v)
			}
		}
	}
	for _, bad := range []string{
		`[{"type":"BPM","beat":0,"value":120},{"type":"Single","beat":1,"lane":1,"width":2}]`,
		`[{"type":"BPM","beat":0,"value":120},{"type":"System","beat":1,"data":"#LANE_CHANGE"}]`,
		`[{"type":"Header","data":"#HABAHIRO"},{"type":"Header","data":"#HABAHIRO"},{"type":"BPM","beat":0,"value":120}]`,
		`[{"type":"Header","beat":0,"data":"#HABAHIRO"},{"type":"BPM","beat":0,"value":120}]`,
		`[{"type":"BPM","beat":0,"value":120},{"type":"Slide","connections":[{"type":"Single","beat":1,"lane":0,"width":1},{"type":"Hidden","beat":2,"lane":1,"width":2},{"type":"Single","beat":3,"lane":0,"width":1}]}]`,
	} {
		if _, err := ParseGarupaJSON([]byte(bad)); err == nil {
			t.Errorf("accepted invalid HABAHIRO chart: %s", bad)
		}
	}
	// a wide Directional needs no header, and may exceed 7 lanes inside a Slide too
	mustConvert(t, `[{"type":"BPM","beat":0,"value":120},
		{"type":"Slide","connections":[{"type":"Single","beat":1,"lane":0,"width":1},{"type":"Directional","beat":2,"lane":0,"width":9,"direction":"Right"}]}]`)
}

// Single-lane Directionals never group; adjacent wide groups of one direction
// merge after the buttonType IntroSort (noteGraph groupMultipleDirectionalInformationList).
func TestDirectionalGrouping(t *testing.T) {
	ld, g := mustConvert(t, `[{"type":"BPM","beat":0,"value":120},
		{"type":"Directional","beat":1,"lane":3,"width":1,"direction":"Right"},
		{"type":"Directional","beat":1,"lane":4,"width":1,"direction":"Right"},
		{"type":"Directional","beat":2,"lane":5,"width":2,"direction":"Right"},
		{"type":"Directional","beat":2,"lane":1,"width":2,"direction":"Right"},
		{"type":"Directional","beat":2,"lane":3,"width":2,"direction":"Right"}]`)
	counts := archetypeCounts(ld)
	// beat 1: two separate notes; beat 2: lanes 1..6 sorted 1,2,3,4,5,6 → one group
	if counts["DirectionalNote"] != 3 || counts["DirectionalMember"] != 5 || g.Scored != 3 {
		t.Errorf("archetypes %v, scored %d", counts, g.Scored)
	}
	arrows := 0
	for _, e := range ld.Entities {
		v, _ := entityData(e)
		if (e.Archetype == "DirectionalNote" || e.Archetype == "DirectionalMember") && v["arrow"] == 1 {
			arrows++
			if v["#BEAT"] == 2 && v["lane"] != 6 {
				t.Errorf("right group arrow on lane %v", v["lane"])
			}
		}
	}
	if arrows != 3 {
		t.Errorf("%d arrows, want 3", arrows)
	}
}

// The original IntroSort is not stable: the size-3 network turns [2a,2b,1] into [1,2b,2a].
func TestOriginalIntroSort(t *testing.T) {
	type item struct {
		key  int
		name string
	}
	items := []item{{2, "a"}, {2, "b"}, {1, "c"}}
	originalIntroSort(items, 0, 2, func(x, y item) int { return x.key - y.key })
	if items[0].name != "c" || items[1].name != "b" || items[2].name != "a" {
		t.Errorf("order %v", items)
	}
}

// Sync lines: one per front pair, and a line to a wide directional Slide tail
// ends on the tail's member facing the other end.
func TestSyncLines(t *testing.T) {
	_, g := mustConvert(t, `[{"type":"BPM","beat":0,"value":120},
		{"type":"Single","beat":1,"lane":0,"width":1},{"type":"Single","beat":1,"lane":6,"width":1},
		{"type":"Slide","connections":[{"type":"Single","beat":2,"lane":5,"width":1},{"type":"Directional","beat":4,"lane":4,"width":3,"direction":"Left"}]},
		{"type":"Single","beat":4,"lane":0,"width":1}]`)
	if len(g.Lines) != 2 {
		t.Fatalf("lines %+v", g.Lines)
	}
	l := g.Lines[1]
	tailLane, otherLane := l.ALane, l.BLane
	if l.A.Archetype != "SlideNode" {
		tailLane, otherLane = l.BLane, l.ALane
	}
	if otherLane != 0 || tailLane != 2 {
		t.Errorf("tail line lanes tail %v other %v (%+v)", tailLane, otherLane, l)
	}
}

func TestSyncLineSpeedRange(t *testing.T) {
	// Four Longs end together at 10 s: one tail pair joins per activation, so
	// the second waits for the Single's batch (11 s), which activates one
	// arrival earlier. From speed 10.1 (arrival < 1 s) the tails have expired.
	_, g := mustConvert(t, `[{"type":"BPM","beat":0,"value":120},
		{"type":"Slide","long":true,"connections":[{"type":"Single","beat":2,"lane":0},{"type":"Single","beat":20,"lane":0}]},
		{"type":"Slide","long":true,"connections":[{"type":"Single","beat":2,"lane":2},{"type":"Single","beat":20,"lane":2}]},
		{"type":"Slide","long":true,"connections":[{"type":"Single","beat":2,"lane":4},{"type":"Single","beat":20,"lane":4}]},
		{"type":"Slide","long":true,"connections":[{"type":"Single","beat":2,"lane":6},{"type":"Single","beat":20,"lane":6}]},
		{"type":"Single","beat":22,"lane":3}]`)
	var limited []SyncLine
	for _, l := range g.Lines {
		if l.MinSpeed != noteSpeedMin || l.MaxSpeed != noteSpeedMax {
			limited = append(limited, l)
		}
	}
	if len(g.Lines) != 4 || len(limited) != 1 || limited[0].MinSpeed != 10 || limited[0].MaxSpeed != 100 ||
		limited[0].A.Archetype != "LongTail" || limited[0].B.Archetype != "LongTail" {
		t.Fatalf("lines %+v, speed-limited %+v", g.Lines, limited)
	}
}

// A directional note's end of a sync line keeps its full length (the note
// skin's edge margin skips GameNoteType 10–19); the Slide's after end does not.
func TestSyncLineMarginEnds(t *testing.T) {
	_, g := mustConvert(t, `[{"type":"BPM","beat":0,"value":120},
		{"type":"Single","beat":1,"lane":0,"width":1},{"type":"Directional","beat":1,"lane":5,"width":1,"direction":"Right"},
		{"type":"Slide","connections":[{"type":"Single","beat":2,"lane":5,"width":1},{"type":"Single","beat":4,"lane":4,"width":1}]},
		{"type":"Directional","beat":4,"lane":0,"width":1,"direction":"Left"}]`)
	if len(g.Lines) != 2 {
		t.Fatalf("lines %+v", g.Lines)
	}
	for _, l := range g.Lines {
		for _, end := range []struct {
			n        *Note
			noMargin bool
		}{{l.A, l.ANoMargin}, {l.B, l.BNoMargin}} {
			if want := end.n.Archetype == "DirectionalNote"; end.noMargin != want {
				t.Errorf("%s end noMargin %v, want %v", end.n.Archetype, end.noMargin, want)
			}
		}
	}
}

func TestFullLength(t *testing.T) {
	if !FullLengthMusic(243) || FullLengthMusic(1) {
		t.Fatal("full-length list: 243 [FULL] FIRE BIRD is full, 1 is not")
	}
	flag := func(ld *LevelData) (count int, set bool) {
		for _, e := range ld.Entities {
			if e.Archetype != "Initialization" {
				continue
			}
			for _, d := range e.Data {
				if d.Name == "fullLength" {
					count++
					set = d.Value == 1
				}
			}
		}
		return
	}
	chart, err := ParseBestdoriJSON([]byte(`[{"type":"BPM","beat":0,"bpm":120},{"type":"Single","beat":1,"lane":3}]`))
	if err != nil {
		t.Fatal(err)
	}
	ld, _, err := Convert(chart, Options{FullLength: true})
	if err != nil {
		t.Fatal(err)
	}
	if n, set := flag(ld); n != 1 || !set {
		t.Errorf("Convert FullLength: %d entries, set %v", n, set)
	}
	ld.SetFullLength(true)
	if n, set := flag(ld); n != 1 || !set {
		t.Errorf("SetFullLength(true) twice: %d entries, set %v", n, set)
	}
	ld.SetFullLength(false)
	if n, _ := flag(ld); n != 0 {
		t.Errorf("SetFullLength(false): %d entries left", n)
	}
}

// "#0", the number 0, "#Global" and "" name the global group; another number
// n names "#n"; a Slide connection naming the global group follows its Slide
// (GarupaEditor parseTimingGroup, f7a8003c).
func TestTimingGroupAliases(t *testing.T) {
	chart, err := ParseGarupaJSON([]byte(`[{"type":"BPM","beat":0,"value":120},
		{"type":"SV","beat":0,"value":2,"timingGroup":"#0"},
		{"type":"SV","beat":0,"value":2,"timingGroup":0},
		{"type":"SV","beat":0,"value":0.5,"timingGroup":2.4},
		{"type":"Single","beat":1,"lane":2,"width":1,"timingGroup":" #0 "},
		{"type":"Single","beat":1,"lane":3,"width":1,"timingGroup":"#2"},
		{"type":"Slide","timingGroup":"#2","connections":[{"type":"Single","beat":2,"lane":2,"width":1,"timingGroup":"#Global"},
			{"type":"Single","beat":3,"lane":2,"width":1,"timingGroup":0}]}]`))
	if err != nil {
		t.Fatal(err)
	}
	if g := chart.Items[1].SV.TimingGroup + chart.Items[2].SV.TimingGroup; g != "" {
		t.Errorf("global SV aliases read as %q", g)
	}
	if g := chart.Items[3].SV.TimingGroup; g != "#2" {
		t.Errorf("numeric group 2.4 read as %q, want #2", g)
	}
	if g := chart.Items[4].Note.TimingGroup; g != "" {
		t.Errorf(`" #0 " read as %q`, g)
	}
	_, g, err := Convert(chart, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range g.Notes {
		want := "#2"
		if n.Beat == 1 && n.Lane == 2 {
			want = GlobalTimingGroup
		}
		if n.Group != want {
			t.Errorf("%s at beat %v lane %v: group %q, want %q", n.Archetype, n.Beat, n.Lane, n.Group, want)
		}
	}
	if len(g.Groups) != 2 {
		t.Errorf("groups %v, want #Global and #2", g.Groups)
	}
	for _, bad := range []string{`true`, `[0]`, `{}`} {
		if _, err := ParseGarupaJSON([]byte(`[{"type":"BPM","beat":0,"value":120},{"type":"Single","beat":1,"lane":2,"width":1,"timingGroup":` + bad + `}]`)); err == nil {
			t.Errorf("accepted timingGroup %s", bad)
		}
	}
}

// A Slide with a Flick or Directional before its last node is an extension
// item (projected), as GarupaEditor routes gesture-node Slides (1e92f314).
func TestProjectedGestureSlide(t *testing.T) {
	chart, err := ParseGarupaJSON([]byte(`[{"type":"BPM","beat":0,"value":120},
		{"type":"Slide","connections":[{"type":"Single","beat":1,"lane":2,"width":1},{"type":"Flick","beat":2,"lane":2,"width":1}]},
		{"type":"Slide","connections":[{"type":"Flick","beat":1,"lane":2,"width":1},{"type":"Single","beat":2,"lane":2,"width":1}]},
		{"type":"Slide","connections":[{"type":"Single","beat":1,"lane":2,"width":1},{"type":"Directional","beat":2,"lane":2,"width":2,"direction":"Right"},{"type":"Single","beat":3,"lane":2,"width":1}]}]`))
	if err != nil {
		t.Fatal(err)
	}
	tempo, err := buildTempo(chart)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []bool{false, true, true} {
		if got := projectedItem(chart.Items[i+1], tempo, nil); got != want {
			t.Errorf("slide %d projected %v, want %v", i, got, want)
		}
	}
}
