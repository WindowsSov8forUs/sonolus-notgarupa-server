package levelconv

import (
	"fmt"
	"sort"
)

// Options of the LevelData conversion.
type Options struct {
	BgmOffset float64
	// FullLength marks a full-length song: the engine halves life damage
	// (see FullLengthMusic).
	FullLength bool
	// IllustBackground marks a level with a custom background, which the
	// engine shows as the original Light mode illustration background.
	IllustBackground bool
}

// Convert builds Sonolus LevelData for the Ex-Garupa engine.
func Convert(chart *Chart, opts Options) (*LevelData, *Graph, error) {
	g, err := BuildGraph(chart)
	if err != nil {
		return nil, nil, err
	}
	ld := &LevelData{BgmOffset: opts.BgmOffset}
	add := func(e Entity) { ld.Entities = append(ld.Entities, e) }

	// Scoring units in judgement order (watch mode replays the HUD along it).
	var scored []*Note
	for _, n := range g.Notes {
		if n.Scored {
			scored = append(scored, n)
		}
	}
	// ties keep the original activation order (g.Notes is already in it)
	sort.SliceStable(scored, func(i, j int) bool { return scored[i].Time < scored[j].Time })
	scoreNext := map[*Note]*Note{}
	for i := 0; i+1 < len(scored); i++ {
		scoreNext[scored[i]] = scored[i+1]
	}

	init := []DataEntry{value("noteCount", float64(g.Scored))}
	if g.Habahiro {
		init = append(init, boolValue("habahiro", true))
	}
	if g.Habahiro {
		init = append(init, value("laneChangeBeat", g.LaneChangeBeat)) // −1: no lane change
	}
	if opts.IllustBackground {
		init = append(init, boolValue("illustBackground", true))
	}
	if opts.FullLength {
		init = append(init, boolValue("fullLength", true))
	}
	if len(scored) > 0 {
		init = append(init, ref("firstScored", scored[0].Name))
	}
	add(Entity{Archetype: "Initialization", Data: init})
	add(Entity{Archetype: "Stage", Data: []DataEntry{}})
	add(Entity{Archetype: "InputManager", Data: []DataEntry{}})
	for _, c := range g.Tempo.Changes {
		add(Entity{Archetype: "#BPM_CHANGE", Data: []DataEntry{value("#BEAT", c.Beat), value("#BPM", c.Value)}})
	}

	// Timing groups with at least one non-neutral change.
	ids := make([]string, 0, len(g.Groups))
	for id, grp := range g.Groups {
		if len(grp.Changes) > 0 {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	groupName := map[string]string{}
	for gi, id := range ids {
		grp := g.Groups[id]
		name := fmt.Sprintf("g%d", gi)
		groupName[id] = name
		add(Entity{Name: name, Archetype: "TimingGroup", Data: []DataEntry{
			ref("first", fmt.Sprintf("%s_0", name)), value("count", float64(len(grp.Changes))),
		}})
		for ci, c := range grp.Changes {
			add(Entity{Name: fmt.Sprintf("%s_%d", name, ci), Archetype: "TimingChange", Data: []DataEntry{
				value("time", c.Time), value("speed", c.Speed), value("axis", c.Axis), value("max", c.Max),
			}})
		}
	}

	refTo := func(name string, n *Note) []DataEntry {
		if n == nil {
			return nil
		}
		return []DataEntry{ref(name, n.Name)}
	}
	for _, n := range g.Notes {
		d := []DataEntry{
			value("#BEAT", n.Beat), value("lane", n.Lane), value("spriteLane", float64(n.SpriteLane)),
			value("width", float64(n.Width)), value("spanStart", n.SpanStart),
		}
		if n.Width > 1 {
			d = append(d, value("spriteStart", float64(n.SpriteStart)))
		}
		if name, ok := groupName[n.Group]; ok {
			d = append(d, ref("group", name), value("axisHit", g.Groups[n.Group].Axis(n.Time)))
		}
		if n.Skill {
			d = append(d, boolValue("skill", true))
		}
		d = append(d, refTo("scoreNext", scoreNext[n])...)
		switch n.Archetype {
		case "TapNote":
			if n.Offbeat {
				d = append(d, boolValue("offbeat", true))
			}
		case "DirectionalNote":
			d = append(d, value("direction", float64(n.Direction)), value("count", float64(n.DirCount)), boolValue("arrow", n.Arrow))
			d = append(d, refTo("leader", n.DirLeader)...)
			d = append(d, refTo("left", n.DirLeft)...)
			d = append(d, refTo("right", n.DirRight)...)
		case "LongHead":
			d = append(d, refTo("tail", n.Tail)...)
		case "LongTail":
			d = append(d, value("kind", float64(n.Kind)), value("direction", float64(n.Direction)))
			d = append(d, refTo("head", n.Head)...)
		case "SlideHead":
			d = append(d, value("kind", float64(n.Kind)), value("kindWidth", float64(n.KindW)),
				value("direction", float64(n.Direction)), value("exit", n.Exit))
			if n.Hidden {
				d = append(d, boolValue("hidden", true))
			}
			if n.Curve {
				d = append(d, boolValue("curve", true))
			}
			if n.AllHid {
				d = append(d, boolValue("allHidden", true))
			}
			d = append(d, refTo("first", n.First)...)
			d = append(d, refTo("last", n.Tail)...)
		case "SlideNode":
			d = append(d, value("index", float64(n.Index)), value("kind", float64(n.Kind)), value("kindWidth", float64(n.KindW)),
				value("direction", float64(n.Direction)), value("exit", n.Exit))
			if n.Hidden {
				d = append(d, boolValue("hidden", true))
			}
			if n.Terminal {
				d = append(d, boolValue("terminal", true))
			}
			d = append(d, refTo("head", n.Head)...)
			if n.Prev != nil && n.Prev.Archetype == "SlideNode" {
				d = append(d, refTo("prev", n.Prev)...)
			}
			d = append(d, refTo("next", n.Next)...)
		}
		add(Entity{Name: n.Name, Archetype: runtimeArchetype(n), Data: d})
	}
	for _, l := range g.Lines {
		data := []DataEntry{ref("a", l.A.Name), ref("b", l.B.Name), value("aLane", l.ALane), value("bLane", l.BLane)}
		if l.ANoMargin {
			data = append(data, boolValue("aNoMargin", true))
		}
		if l.BNoMargin {
			data = append(data, boolValue("bNoMargin", true))
		}
		if l.MinSpeed > noteSpeedMin || l.MaxSpeed < noteSpeedMax {
			// only exists at some note speeds (pending-tail expiry)
			data = append(data, value("speedMin", float64(l.MinSpeed)), value("speedMax", float64(l.MaxSpeed)))
		}
		add(Entity{Archetype: "SimLine", Data: data})
	}
	return ld, g, nil
}

// runtimeArchetype splits graph archetypes into their scored and unscored
// runtime variants: directional group members, Hidden slide heads and nodes.
func runtimeArchetype(n *Note) string {
	switch {
	case n.Archetype == "DirectionalNote" && n.DirLeader != nil && n.DirLeader != n:
		return "DirectionalMember"
	case n.Archetype == "SlideHead" && n.Hidden:
		return "SlideStart"
	case n.Archetype == "SlideNode" && n.Hidden:
		return "SlideHidden"
	}
	return n.Archetype
}

// ConvertGarupaJSON parses a Garupa chart and converts it.
func ConvertGarupaJSON(data []byte) (*LevelData, error) {
	chart, err := ParseGarupaJSON(data)
	if err != nil {
		return nil, err
	}
	ld, _, err := Convert(chart, Options{})
	return ld, err
}

// ConvertBestdoriJSON parses a Bestdori chart and converts it.
func ConvertBestdoriJSON(data []byte) (*LevelData, error) {
	chart, err := ParseBestdoriJSON(data)
	if err != nil {
		return nil, err
	}
	ld, _, err := Convert(chart, Options{})
	return ld, err
}
