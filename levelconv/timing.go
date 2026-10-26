package levelconv

import (
	"fmt"
	"math"
	"sort"
)

// Tempo is the effective BPM map. Several BPM items on one beat: the one that
// comes last in the chart wins (GarupaEditor). Negative BPM (an extension) is
// allowed in the middle: time then runs backwards over that segment.
type Tempo struct {
	Changes []ChartBPM // sorted by beat, first at beat 0
	seconds []float64  // time at each change
	sources []int      // chart item index of each change
}

func buildTempo(chart *Chart) (*Tempo, error) {
	byBeat := map[float64]float64{}
	source := map[float64]int{}
	for i, it := range chart.Items {
		if it.BPM == nil {
			continue
		}
		v := float64(float32(it.BPM.Value))
		if !finite(v) || v == 0 {
			return nil, fmt.Errorf("BPM at beat %v must be finite and nonzero", it.BPM.Beat)
		}
		byBeat[it.BPM.Beat] = v
		source[it.BPM.Beat] = i
	}
	t := &Tempo{}
	for b, v := range byBeat {
		t.Changes = append(t.Changes, ChartBPM{Beat: b, Value: v})
	}
	sort.Slice(t.Changes, func(i, j int) bool { return t.Changes[i].Beat < t.Changes[j].Beat })
	for _, c := range t.Changes {
		t.sources = append(t.sources, source[c.Beat])
	}
	if len(t.Changes) == 0 || t.Changes[0].Beat != 0 {
		return nil, fmt.Errorf("the chart needs a BPM item at beat 0")
	}
	if t.Changes[0].Value <= 0 || t.Changes[len(t.Changes)-1].Value <= 0 {
		return nil, fmt.Errorf("the first and last BPM must be positive")
	}
	s := 0.0
	for i, c := range t.Changes {
		if i > 0 {
			p := t.Changes[i-1]
			s += (c.Beat - p.Beat) * 60 / p.Value
		}
		t.seconds = append(t.seconds, s)
	}
	return t, nil
}

// Time converts a beat to seconds (Sonolus' BeatToTime uses the same sum).
func (t *Tempo) Time(beat float64) float64 {
	i := sort.Search(len(t.Changes), func(i int) bool { return t.Changes[i].Beat > beat }) - 1
	i = max(i, 0)
	c := t.Changes[i]
	return t.seconds[i] + (beat-c.Beat)*60/c.Value
}

// Folded reports whether any BPM is negative.
func (t *Tempo) Folded() bool {
	for _, c := range t.Changes {
		if c.Value < 0 {
			return true
		}
	}
	return false
}

// --- timing groups (SV, an extension) ------------------------------------------

// AxisChange is one step of a timing group's scroll speed, with the scroll
// coordinate C(t) = ∫ speed dt (speed 1 before the first change).
type AxisChange struct {
	Time  float64
	Speed float64
	Axis  float64 // C(Time)
	Max   float64 // max of C over (−∞, Time]
}

type TimingGroup struct {
	ID      string
	Changes []AxisChange
}

// Axis returns C(t).
func (g *TimingGroup) Axis(t float64) float64 {
	if g == nil || len(g.Changes) == 0 || t < g.Changes[0].Time {
		if g != nil && len(g.Changes) > 0 {
			return t - g.Changes[0].Time + g.Changes[0].Axis
		}
		return t
	}
	i := sort.Search(len(g.Changes), func(i int) bool { return g.Changes[i].Time > t }) - 1
	c := g.Changes[i]
	return c.Axis + c.Speed*(t-c.Time)
}

type svEvent struct {
	time   float64
	value  float64
	owner  int // 0 = the group's own event, 1 = a #Global event
	source int
}

// buildTimingGroups merges each group's own SV events with the #Global ones
// (GarupaEditor: replacement, not multiplication; on a tie the group event
// comes first so the global one wins).
func buildTimingGroups(chart *Chart, tempo *Tempo, used map[string]bool) map[string]*TimingGroup {
	events := map[string][]svEvent{}
	for i, it := range chart.Items {
		if it.SV == nil {
			continue
		}
		g := it.SV.TimingGroup
		if g == "" {
			g = GlobalTimingGroup
		}
		v := math.Round(it.SV.Value*1e6) / 1e6
		events[g] = append(events[g], svEvent{time: tempo.Time(it.SV.Beat), value: v, source: i})
	}
	groups := map[string]*TimingGroup{}
	ids := []string{GlobalTimingGroup}
	for id := range used {
		if id != GlobalTimingGroup {
			ids = append(ids, id)
		}
	}
	for id := range events {
		if !used[id] && id != GlobalTimingGroup {
			ids = append(ids, id)
		}
	}
	for _, id := range ids {
		var merged []svEvent
		if id != GlobalTimingGroup {
			merged = append(merged, events[id]...)
		}
		for _, e := range events[GlobalTimingGroup] {
			e.owner = 1
			merged = append(merged, e)
		}
		sort.SliceStable(merged, func(i, j int) bool {
			a, b := merged[i], merged[j]
			if a.time != b.time {
				return a.time < b.time
			}
			if a.owner != b.owner {
				return a.owner < b.owner
			}
			return a.source < b.source
		})
		g := &TimingGroup{ID: id}
		speed := 1.0
		axis, maxAxis := 0.0, math.Inf(-1)
		lastT := 0.0
		for i, e := range merged {
			if i == 0 {
				axis = e.time
			} else {
				axis += speed * (e.time - lastT)
			}
			maxAxis = math.Max(maxAxis, axis)
			if i > 0 && g.Changes[len(g.Changes)-1].Time == e.time {
				// same instant: the later event replaces the earlier one
				g.Changes[len(g.Changes)-1].Speed = e.value
			} else {
				g.Changes = append(g.Changes, AxisChange{Time: e.time, Speed: e.value, Axis: axis, Max: maxAxis})
			}
			speed, lastT = e.value, e.time
		}
		// A group whose speed is always 1 behaves exactly like no group.
		neutral := true
		for _, c := range g.Changes {
			if c.Speed != 1 {
				neutral = false
			}
		}
		if neutral {
			g.Changes = nil
		}
		groups[id] = g
	}
	return groups
}
