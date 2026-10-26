package levelconv

import (
	"encoding/json"
	"fmt"
	"math"
)

// ParseBestdoriJSON parses a Bestdori (v2) chart and converts it to the Garupa
// chart model the same way GarupaEditor's importer does: Long becomes a Slide
// flagged long (it must have the Long shape), flick/skill/hidden flags become
// connection types, and the chart is shifted so that its earliest BPM change
// sits on beat 0.
func ParseBestdoriJSON(data []byte) (*Chart, error) {
	var raw []struct {
		Type        string   `json:"type"`
		Beat        *float64 `json:"beat"`
		Lane        *float64 `json:"lane"`
		BPM         *float64 `json:"bpm"`
		Width       *float64 `json:"width"`
		Direction   string   `json:"direction"`
		Flick       bool     `json:"flick"`
		Skill       bool     `json:"skill"`
		Connections []struct {
			Beat   *float64 `json:"beat"`
			Lane   *float64 `json:"lane"`
			Hidden bool     `json:"hidden"`
			Flick  bool     `json:"flick"`
			Skill  bool     `json:"skill"`
		} `json:"connections"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("bestdori chart: %w", err)
	}
	chart := &Chart{}
	kindOf := func(hidden, skill, flick bool) NoteKind {
		switch {
		case hidden:
			return KindHidden
		case skill:
			return KindSkill
		case flick:
			return KindFlick
		}
		return KindSingle
	}
	need := func(p *float64, label string) (float64, error) {
		if p == nil || !finite(*p) {
			return 0, fmt.Errorf("%s must be a finite number", label)
		}
		return *p, nil
	}
	for i, item := range raw {
		label := fmt.Sprintf("chart[%d]", i)
		switch item.Type {
		case "System":
		case "BPM":
			beat, err := need(item.Beat, label+".beat")
			if err != nil {
				return nil, err
			}
			bpm, err := need(item.BPM, label+".bpm")
			if err != nil {
				return nil, err
			}
			chart.Items = append(chart.Items, ChartItem{BPM: &ChartBPM{Beat: beat, Value: bpm}})
		case "Single":
			beat, err := need(item.Beat, label+".beat")
			if err != nil {
				return nil, err
			}
			lane, err := need(item.Lane, label+".lane")
			if err != nil {
				return nil, err
			}
			chart.Items = append(chart.Items, ChartItem{Note: &ChartNote{Kind: kindOf(false, item.Skill, item.Flick), Beat: beat, Lane: lane, Width: 1}})
		case "Directional":
			beat, err := need(item.Beat, label+".beat")
			if err != nil {
				return nil, err
			}
			lane, err := need(item.Lane, label+".lane")
			if err != nil {
				return nil, err
			}
			width, err := need(item.Width, label+".width")
			if err != nil {
				return nil, err
			}
			if width != math.Trunc(width) || width < 1 {
				return nil, fmt.Errorf("%s.width must be an integer >= 1", label)
			}
			var dir Direction
			switch item.Direction {
			case "Left":
				dir = DirectionLeft
			case "Right":
				dir = DirectionRight
			default:
				return nil, fmt.Errorf("%s.direction must be Left or Right", label)
			}
			chart.Items = append(chart.Items, ChartItem{Note: &ChartNote{Kind: KindDirectional, Beat: beat, Lane: lane, Width: int(width), Direction: dir}})
		case "Slide", "Long":
			var conns []ChartNote
			for j, c := range item.Connections {
				cl := fmt.Sprintf("%s.connections[%d]", label, j)
				beat, err := need(c.Beat, cl+".beat")
				if err != nil {
					return nil, err
				}
				lane, err := need(c.Lane, cl+".lane")
				if err != nil {
					return nil, err
				}
				conns = append(conns, ChartNote{Kind: kindOf(c.Hidden, c.Skill, c.Flick), Beat: beat, Lane: lane, Width: 1})
			}
			switch {
			case len(conns) == 0:
				return nil, fmt.Errorf("%s: empty connections", label)
			case item.Type == "Long":
				if !isLongSlideShape(conns) {
					return nil, fmt.Errorf("%s: Long requires two visible nodes on one lane with the tail after the head", label)
				}
				chart.Items = append(chart.Items, ChartItem{Slide: &ChartSlide{Connections: conns, Long: true}})
			case len(conns) == 1:
				if conns[0].Kind != KindHidden {
					n := conns[0]
					chart.Items = append(chart.Items, ChartItem{Note: &n})
				}
			default:
				chart.Items = append(chart.Items, ChartItem{Slide: &ChartSlide{Connections: conns}})
			}
		default:
			return nil, fmt.Errorf("%s: unsupported type %q", label, item.Type)
		}
	}
	shiftToFirstBPM(chart)
	return chart, nil
}

// shiftToFirstBPM moves the chart so that its earliest BPM change is beat 0.
func shiftToFirstBPM(chart *Chart) {
	first, found := 0.0, false
	for _, it := range chart.Items {
		if it.BPM != nil && (!found || it.BPM.Beat < first) {
			first, found = it.BPM.Beat, true
		}
	}
	if !found || math.Abs(first) <= 1e-9 {
		return
	}
	shift := func(b float64) float64 {
		if b-first <= 1e-9 {
			return 0
		}
		return b - first
	}
	for _, it := range chart.Items {
		switch {
		case it.BPM != nil:
			it.BPM.Beat = shift(it.BPM.Beat)
		case it.SV != nil:
			it.SV.Beat = shift(it.SV.Beat)
		case it.Note != nil:
			it.Note.Beat = shift(it.Note.Beat)
		case it.Slide != nil:
			for i := range it.Slide.Connections {
				it.Slide.Connections[i].Beat = shift(it.Slide.Connections[i].Beat)
			}
			// clamping both nodes to beat zero leaves no Long shape to flag
			it.Slide.Long = it.Slide.Long && isLongSlideShape(it.Slide.Connections)
		}
	}
}
