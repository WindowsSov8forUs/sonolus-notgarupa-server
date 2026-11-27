package levelconv

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

// Garupa chart JSON (the GarupaEditor format): an array of items.
//
//	{"type":"Single"|"Flick"|"Skill", beat, lane, width, timingGroup?}
//	{"type":"Directional", beat, lane, width, direction:"Left"|"Right", timingGroup?}
//	{"type":"Slide", connections:[note...], long?:true, timingGroup?}   // connections may also be "Hidden"
//	{"type":"BPM", beat, value}
//	{"type":"SV", beat, value, timingGroup?}
//	{"type":"Header", data:"#HABAHIRO"}                     // chart-wide, at most one
//	{"type":"System", beat, data:"#LANE_CHANGE"}            // HABAHIRO lane change
//
// A Directional's lane is its root, where its arrow starts; any other note's
// lane is the centre of the width lanes it covers (lanes 2–3 of a width-2
// note: 2.5).

// NoteKind is the type of a Garupa note or slide connection.
type NoteKind int

const (
	KindSingle NoteKind = iota
	KindFlick
	KindSkill
	KindHidden
	KindDirectional
)

// Direction of a directional note.
type Direction int

const (
	DirectionNone  Direction = 0
	DirectionLeft  Direction = 1
	DirectionRight Direction = 2
)

// GlobalTimingGroup is the timing group of notes and SV events without one.
const GlobalTimingGroup = "#Global"

// ChartNote is a top-level note or one slide connection. Lane is the first
// lane of a non-Directional note's span, as the original counts a wide note's
// buttons from its left (ParseGarupaJSON converts the JSON's centre); a
// Directional's lane is its root.
type ChartNote struct {
	Kind        NoteKind
	Beat        float64
	Lane        float64
	Width       int
	Direction   Direction
	TimingGroup string // "" means inherit (slide connections) or global
}

// ChartSlide is a slide with at least two connections. Long marks the
// original Long (only valid on the Long shape, see isLongSlideShape).
type ChartSlide struct {
	Connections []ChartNote
	TimingGroup string
	Long        bool
}

// ChartBPM is a tempo event.
type ChartBPM struct {
	Beat, Value float64
}

// ChartSV is a scroll-speed event of one timing group.
type ChartSV struct {
	Beat, Value float64
	TimingGroup string
}

// ChartItem is one item of the chart in authored order; exactly one field is set.
type ChartItem struct {
	Note  *ChartNote
	Slide *ChartSlide
	BPM   *ChartBPM
	SV    *ChartSV
}

// Chart is a parsed Garupa chart. Habahiro is the original #HABAHIRO header
// (wide notes); LaneChanges are the beats of its #LANE_CHANGE commands.
type Chart struct {
	Items       []ChartItem
	Habahiro    bool
	LaneChanges []float64
}

// Garupa chart header and command values.
const (
	HeaderHabahiro   = "#HABAHIRO"
	SystemLaneChange = "#LANE_CHANGE"
)

type rawItem struct {
	Type        string          `json:"type"`
	Beat        *float64        `json:"beat"`
	Lane        *float64        `json:"lane"`
	Width       *float64        `json:"width"`
	Direction   string          `json:"direction"`
	Value       *float64        `json:"value"`
	TimingGroup json.RawMessage `json:"timingGroup"`
	Connections []rawItem       `json:"connections"`
	Long        json.RawMessage `json:"long"`
	Data        string          `json:"data"`
}

// ParseGarupaJSON parses and validates a Garupa chart.
func ParseGarupaJSON(data []byte) (*Chart, error) {
	var raw []rawItem
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("garupa chart: %w", err)
	}
	chart := &Chart{}
	headers := 0
	for i, item := range raw {
		label := fmt.Sprintf("chart[%d]", i)
		group, err := timingGroup(item.TimingGroup, label)
		if err != nil {
			return nil, err
		}
		switch item.Type {
		case "BPM":
			if item.Beat == nil || item.Value == nil || !finite(*item.Beat) || *item.Beat < 0 || !finite(*item.Value) {
				return nil, fmt.Errorf("%s: BPM requires finite nonnegative beat and finite value", label)
			}
			chart.Items = append(chart.Items, ChartItem{BPM: &ChartBPM{Beat: *item.Beat, Value: *item.Value}})
		case "SV":
			if item.Beat == nil || item.Value == nil || !finite(*item.Beat) || *item.Beat < 0 || !finite(*item.Value) {
				return nil, fmt.Errorf("%s: SV requires finite nonnegative beat and finite value", label)
			}
			chart.Items = append(chart.Items, ChartItem{SV: &ChartSV{Beat: *item.Beat, Value: *item.Value, TimingGroup: group}})
		case "Header":
			if item.Beat != nil || item.Data != HeaderHabahiro {
				return nil, fmt.Errorf("%s: Header requires data %s and no beat", label, HeaderHabahiro)
			}
			headers++
		case "System":
			if item.Beat == nil || !finite(*item.Beat) || *item.Beat < 0 || item.Data != SystemLaneChange {
				return nil, fmt.Errorf("%s: System requires a finite nonnegative beat and data %s", label, SystemLaneChange)
			}
			chart.LaneChanges = append(chart.LaneChanges, *item.Beat)
		case "Slide":
			if len(item.Connections) < 2 {
				return nil, fmt.Errorf("%s: Slide requires at least two connections", label)
			}
			slide := &ChartSlide{TimingGroup: group}
			for j, connection := range item.Connections {
				note, err := parseNote(connection, fmt.Sprintf("%s.connections[%d]", label, j))
				if err != nil {
					return nil, err
				}
				slide.Connections = append(slide.Connections, note)
			}
			if len(item.Long) > 0 {
				if string(item.Long) != "true" || !isLongSlideShape(slide.Connections) {
					return nil, fmt.Errorf("%s: Slide long is only true on two nodes of one lane span with a Single/Skill head and a later Single/Skill/Flick tail, or a Directional tail starting on the head's centre lane", label)
				}
				slide.Long = true
			}
			chart.Items = append(chart.Items, ChartItem{Slide: slide})
		default:
			note, err := parseNote(item, label)
			if err != nil {
				return nil, err
			}
			if note.Kind == KindHidden {
				return nil, fmt.Errorf("%s: Hidden is allowed only inside Slide connections", label)
			}
			chart.Items = append(chart.Items, ChartItem{Note: &note})
		}
	}
	if err := validateHabahiro(chart, headers); err != nil {
		return nil, err
	}
	return chart, nil
}

// isLongSlideShape is the original Long shape: a Single/Skill head and a
// later Single/Skill/Flick tail on its lane span, or a later Directional tail
// whose root is the head's centre lane: the root the original keeps when it
// merges a wide Long, ⌊(first + last) / 2⌋ (GarupaEditor
// garupaLongCenterLane). The Directional tail may span several lanes from
// there toward its direction: the original Long multiple directional end
// (long_end_dir_flick plus add_long_dir_flick).
func isLongSlideShape(conns []ChartNote) bool {
	if len(conns) != 2 {
		return false
	}
	h, t := conns[0], conns[1]
	if (h.Kind != KindSingle && h.Kind != KindSkill) || t.Beat <= h.Beat {
		return false
	}
	if t.Kind == KindDirectional {
		return t.Lane == h.Lane+math.Floor(float64(h.Width-1)/2)
	}
	return h.Lane == t.Lane && (t.Kind == KindSingle || t.Kind == KindSkill || t.Kind == KindFlick) && h.Width == t.Width
}

// validateHabahiro: the original merges wide notes only under #HABAHIRO, and
// a lane change requires it too.
func validateHabahiro(chart *Chart, headers int) error {
	switch {
	case headers > 1:
		return fmt.Errorf("at most one %s Header is allowed", HeaderHabahiro)
	case headers == 1:
		chart.Habahiro = true
		return nil
	case len(chart.LaneChanges) > 0:
		return fmt.Errorf("%s requires the %s Header", SystemLaneChange, HeaderHabahiro)
	}
	for _, it := range chart.Items {
		var nodes []ChartNote
		switch {
		case it.Note != nil:
			nodes = []ChartNote{*it.Note}
		case it.Slide != nil:
			nodes = it.Slide.Connections
		}
		for _, n := range nodes {
			if n.Kind != KindDirectional && n.Width > 1 {
				return fmt.Errorf("beat %v: notes wider than one lane, except Directional, require the %s Header", n.Beat, HeaderHabahiro)
			}
		}
	}
	return nil
}

func parseNote(item rawItem, label string) (ChartNote, error) {
	group, err := timingGroup(item.TimingGroup, label)
	if err != nil {
		return ChartNote{}, err
	}
	note := ChartNote{TimingGroup: group}
	switch item.Type {
	case "Single":
		note.Kind = KindSingle
	case "Flick":
		note.Kind = KindFlick
	case "Skill":
		note.Kind = KindSkill
	case "Hidden":
		note.Kind = KindHidden
	case "Directional":
		note.Kind = KindDirectional
		switch item.Direction {
		case "Left":
			note.Direction = DirectionLeft
		case "Right":
			note.Direction = DirectionRight
		default:
			return note, fmt.Errorf("%s: Directional requires direction Left or Right", label)
		}
	default:
		return note, fmt.Errorf("%s: unsupported note type %q", label, item.Type)
	}
	if item.Beat == nil || !finite(*item.Beat) || *item.Beat < 0 {
		return note, fmt.Errorf("%s: beat must be finite and nonnegative", label)
	}
	if item.Lane == nil || !finite(*item.Lane) {
		return note, fmt.Errorf("%s: lane must be finite", label)
	}
	width := 1.0 // the editor import defaults simple notes to one lane
	if item.Width != nil {
		width = *item.Width
	} else if note.Kind == KindDirectional {
		return note, fmt.Errorf("%s: Directional requires width", label)
	}
	if width != math.Trunc(width) || width < 1 {
		return note, fmt.Errorf("%s: width must be a positive integer", label)
	}
	if note.Kind != KindDirectional && width > 7 {
		return note, fmt.Errorf("%s: only Directional may be wider than 7 lanes", label)
	}
	note.Beat, note.Lane, note.Width = *item.Beat, *item.Lane, int(width)
	if note.Kind != KindDirectional {
		note.Lane = spanStart(note.Lane, note.Width)
	}
	return note, nil
}

// spanStart is the first lane of a span width lanes wide centred on centre.
// A start that is an exact decimal (to 1e-6) is kept exact, so an original
// virtual lane stays one.
func spanStart(centre float64, width int) float64 {
	start := centre - float64(width-1)/2
	if decimal := math.Round(start*1e6) / 1e6; math.Abs(decimal-start) < 1e-9 {
		return decimal
	}
	return start
}

// timingGroup reads a timingGroup field (GarupaEditor parseTimingGroup):
// missing, null, empty, "#Global" and "#0" name the global group, as the
// number 0 does; any other number n names "#n" (rounded, negatives to 0).
// The global group is returned as "" (inherit), so a Slide connection naming
// it follows its Slide's group, as in GarupaEditor.
func timingGroup(value json.RawMessage, label string) (string, error) {
	if len(value) == 0 || string(value) == "null" {
		return "", nil
	}
	var name string
	if err := json.Unmarshal(value, &name); err == nil {
		name = strings.TrimSpace(name)
		if name == "" || name == GlobalTimingGroup || name == "#0" {
			return "", nil
		}
		return name, nil
	}
	var number float64
	if err := json.Unmarshal(value, &number); err != nil || !finite(number) {
		return "", fmt.Errorf("%s: timingGroup must be a string or a finite number", label)
	}
	if n := math.Max(0, math.Floor(number+0.5)); n > 0 {
		return fmt.Sprintf("#%.0f", n), nil
	}
	return "", nil
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
