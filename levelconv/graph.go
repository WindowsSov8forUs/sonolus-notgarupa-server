package levelconv

import (
	"fmt"
	"math"
	"sort"
)

// Node kinds of a gesture / terminal node.
const (
	NodePlain       = 0 // tap-like (Long/Slide head, plain end, among node)
	NodeFlick       = 1
	NodeDirectional = 2 // width 1
	NodeMultiDir    = 3 // width > 1
)

// Note is one runtime entity of the converted chart.
type Note struct {
	Name      string
	Archetype string

	Beat float64
	Time float64

	Lane        float64 // anchor lane (drawing x), real, 3 = centre
	SpriteLane  int     // pre-skewed sprite variant 0..6
	SpriteStart int     // HABAHIRO wide sprite: first lane of the clamped span
	Width       int
	SpanStart   float64 // leftmost lane centre of the hit span
	Skill       bool
	Offbeat     bool // not on the eighth-note grid (note_normal_16)
	Group       string
	Direction   int // −1 left, +1 right

	// directional members
	DirLeader *Note
	DirLeft   *Note
	DirRight  *Note
	DirCount  int
	Arrow     bool

	// long / slide
	Head     *Note // LongTail / SlideNode → head
	Tail     *Note // LongHead → tail; SlideHead → last node
	First    *Note // SlideHead → first SlideNode
	Prev     *Note
	Next     *Note
	Index    int
	Hidden   bool
	Terminal bool
	Kind     int // NodePlain / NodeFlick / NodeDirectional / NodeMultiDir
	KindW    int // width of a multi-directional gesture / end
	Exit     float64
	Curve    bool // an after node is hidden (longNoteLine2)
	AllHid   bool
	Scored   bool

	conn  ChartNote // authored connection / note
	order int       // original activation order (batch records)
	local int
}

// Graph is the converted chart.
type Graph struct {
	Tempo    *Tempo
	Groups   map[string]*TimingGroup
	Notes    []*Note // entity order (by time, then activation order)
	Lines    []SyncLine
	Scored   int
	Habahiro bool
	// LaneChangeBeat/Time: the HABAHIRO lane change (the latest #LANE_CHANGE), −1 if none.
	LaneChangeBeat float64
	LaneChangeTime float64
}

func spanStartOf(c ChartNote) float64 {
	if c.Kind == KindDirectional && c.Direction == DirectionLeft {
		return c.Lane - float64(c.Width) + 1
	}
	return c.Lane
}

// inField is GarupaEditor's canUseFixedLaneGeometry: the note fits the
// original seven buttons (a Hidden node always does, through a virtual lane).
func inField(c ChartNote) bool {
	if c.Kind == KindHidden && c.Width <= 7 && finite(c.Lane) {
		return true
	}
	s := spanStartOf(c)
	return c.Lane == math.Trunc(c.Lane) && c.Width <= 7 && s >= 0 && s+float64(c.Width) <= 7
}

// geometry fills lane / sprite lane / span of a note from its authoring.
// member < 0 for non-directional notes; firstConnection marks a slide head.
func geometry(n *Note, c ChartNote, member float64, firstConnection bool) {
	n.conn = c
	n.Width = c.Width
	n.SpanStart = spanStartOf(c)
	half := float64(c.Width-1) / 2
	switch {
	case c.Kind == KindDirectional && member >= 0:
		n.Lane = member
		n.Width, n.SpanStart = 1, member
	case c.Kind == KindDirectional:
		n.Lane = c.Lane // slide node: origin lane
	case c.Kind == KindHidden && firstConnection:
		n.Lane = c.Lane + half // a Hidden head has no source: exact centre
	case c.Kind == KindHidden:
		n.Lane = c.Lane + math.Floor(half)
	case inField(c):
		n.Lane = c.Lane + math.Floor(half)
	default:
		n.Lane = c.Lane + half
	}
	// sprite variant (GarupaEditor resourceGeometry)
	var v int
	start := int(math.Floor(spanStartOf(c)))
	start = min(max(start, 0), max(7-c.Width, 0))
	n.SpriteStart = start
	if c.Kind == KindDirectional && c.Width > 7 {
		v = int(math.Floor(n.Lane))
	} else if c.Kind == KindDirectional {
		ref := c.Lane
		if member >= 0 {
			ref = member
		}
		v = start + int(math.Round(ref-spanStartOf(c)))
	} else {
		v = start + int(math.Floor(half))
	}
	n.SpriteLane = min(max(v, 0), 6)
}

func offbeat(beat float64) bool { return beat*2 != math.Trunc(beat*2) }

// BuildGraph converts a parsed chart into runtime notes.
func BuildGraph(chart *Chart) (*Graph, error) {
	tempo, err := buildTempo(chart)
	if err != nil {
		return nil, err
	}
	g := &Graph{Tempo: tempo, Habahiro: chart.Habahiro, LaneChangeBeat: -1, LaneChangeTime: -1}
	used := map[string]bool{}
	var notes []*Note
	itemNotes := map[int][]*Note{}
	newNote := func(arch string, c ChartNote, group string, source, local int) *Note {
		if c.TimingGroup != "" {
			group = c.TimingGroup
		}
		if group == "" {
			group = GlobalTimingGroup
		}
		used[group] = true
		n := &Note{Archetype: arch, Beat: c.Beat, Time: tempo.Time(c.Beat), Skill: c.Kind == KindSkill,
			Group: group, local: local}
		notes = append(notes, n)
		itemNotes[source] = append(itemNotes[source], n)
		return n
	}
	for source, it := range chart.Items {
		switch {
		case it.Note != nil:
			c := *it.Note
			switch c.Kind {
			case KindSingle, KindSkill:
				n := newNote("TapNote", c, "", source, 0)
				geometry(n, c, -1, false)
				n.Offbeat = c.Kind == KindSingle && offbeat(c.Beat)
				n.Scored = true
			case KindFlick:
				n := newNote("FlickNote", c, "", source, 0)
				geometry(n, c, -1, false)
				n.Scored = true
			case KindDirectional:
				start := spanStartOf(c)
				for k := 0; k < c.Width; k++ {
					n := newNote("DirectionalNote", c, "", source, k)
					geometry(n, c, start+float64(k), false)
					n.Direction = dirSign(c.Direction)
				}
			}
		case it.Slide != nil:
			buildSlide(it.Slide, source, newNote, tempo)
		}
	}
	g.Groups = buildTimingGroups(chart, tempo, used)
	for _, n := range notes {
		if n.Beat < 0 || !finite(n.Beat) {
			return nil, fmt.Errorf("invalid beat %v", n.Beat)
		}
	}

	recs := buildRecords(chart, tempo, g.Groups, itemNotes)
	batches := batchRecords(recs)
	for i, r := range recs {
		if r.note != nil && r.fire != fireAdd && r.note.order == 0 {
			r.note.order = i + 1
		}
	}
	for _, b := range batches {
		groupDirectionals(b.recs)
	}
	g.Lines = pairSyncLines(batches, tempo)

	if len(chart.LaneChanges) > 0 {
		beat := chart.LaneChanges[0]
		for _, b := range chart.LaneChanges[1:] {
			beat = math.Max(beat, b)
		}
		g.LaneChangeBeat, g.LaneChangeTime = beat, tempo.Time(beat)
	}

	if chart.Habahiro {
		// HABAHIRO wide notes are drawn on their span centre (between two
		// lanes for even widths), like the original screens
		for _, n := range notes {
			if n.conn.Kind != KindDirectional && n.conn.Kind != KindHidden && n.Width > 1 {
				n.Lane = n.SpanStart + float64(n.Width-1)/2
			}
		}
	}

	// entity order: by time, then original activation order of the root
	rootOrder := func(n *Note) int {
		if n.Head != nil {
			return n.Head.order
		}
		return n.order
	}
	sort.SliceStable(notes, func(i, j int) bool {
		a, b := notes[i], notes[j]
		if a.Time != b.Time {
			return a.Time < b.Time
		}
		if rootOrder(a) != rootOrder(b) {
			return rootOrder(a) < rootOrder(b)
		}
		return a.local < b.local
	})
	for i, n := range notes {
		n.Name = fmt.Sprintf("n%d", i)
		if n.Scored {
			g.Scored++
		}
	}
	g.Notes = notes
	return g, nil
}

func dirSign(d Direction) int {
	if d == DirectionLeft {
		return -1
	}
	return 1
}

type noteFactory func(arch string, c ChartNote, group string, source, local int) *Note

// buildSlide builds a Long (only a Slide flagged long, whose tail comes after
// its head in time) or a Slide.
func buildSlide(s *ChartSlide, source int, newNote noteFactory, tempo *Tempo) {
	conns := s.Connections
	if s.Long && (!tempo.Folded() || tempo.Time(conns[1].Beat) > tempo.Time(conns[0].Beat)) {
		h, t := conns[0], conns[1]
		head := newNote("LongHead", h, s.TimingGroup, source, 0)
		geometry(head, h, -1, true)
		tail := newNote("LongTail", t, s.TimingGroup, source, 1)
		geometry(tail, t, -1, false)
		tail.Kind = nodeKind(t)
		tail.Direction = dirSign(t.Direction)
		tail.Terminal = true
		head.Tail, tail.Head = tail, head
		head.Scored, tail.Scored = true, true
		return
	}
	head := newNote("SlideHead", conns[0], s.TimingGroup, source, 0)
	geometry(head, conns[0], -1, true)
	head.Hidden = conns[0].Kind == KindHidden
	head.Scored = !head.Hidden
	if !head.Hidden {
		head.Kind = nodeKind(conns[0])
		head.KindW = conns[0].Width
		head.Direction = dirSign(conns[0].Direction)
		if conns[0].Kind == KindDirectional {
			head.Exit = float64(head.Direction) * float64(conns[0].Width-1)
		}
	}
	allHidden := head.Hidden
	curve := false // the band texture depends only on hidden after nodes
	prev := head
	for i := 1; i < len(conns); i++ {
		c := conns[i]
		n := newNote("SlideNode", c, s.TimingGroup, source, i)
		geometry(n, c, -1, false)
		n.Head = head
		n.Index = i
		n.Hidden = c.Kind == KindHidden
		n.Terminal = i == len(conns)-1
		n.Scored = !n.Hidden
		n.Kind = nodeKind(c)
		n.KindW = c.Width
		n.Direction = dirSign(c.Direction)
		if c.Kind == KindDirectional && !n.Terminal {
			n.Exit = float64(n.Direction) * float64(c.Width-1)
		}
		if !n.Hidden {
			allHidden = false
		} else {
			curve = true
		}
		n.Prev = prev
		if prev == head {
			head.First = n
		} else {
			prev.Next = n
		}
		prev = n
	}
	head.Tail = prev
	head.Curve, head.AllHid = curve, allHidden
}

func nodeKind(c ChartNote) int {
	switch c.Kind {
	case KindFlick:
		return NodeFlick
	case KindDirectional:
		if c.Width > 1 {
			return NodeMultiDir
		}
		return NodeDirectional
	}
	return NodePlain
}

// groupDirectionals is GarupaEditor's groupMultipleDirectionalInformationList
// on one IntroSorted batch: consecutive multiple-directional members of the
// same direction on adjacent lanes form one group (one judgement, scored by
// its first member). Single-lane Directionals are never grouped.
func groupDirectionals(batch []*rec) {
	var cur []*rec
	flush := func() {
		if len(cur) > 0 {
			applyDirectionalGroup(cur)
		}
		cur = nil
	}
	for _, r := range batch {
		switch {
		case r.command:
			continue
		case r.fire == fireDirectional:
			flush()
			applyDirectionalGroup([]*rec{r})
		case r.fire != fireMultiDir:
			flush()
		default:
			if len(cur) > 0 {
				p := cur[len(cur)-1]
				if p.game == r.game && membersAdjacent(p, r) {
					cur = append(cur, r)
					continue
				}
			}
			flush()
			cur = []*rec{r}
		}
	}
	flush()
}

func applyDirectionalGroup(members []*rec) {
	leader := members[0].note
	arrow := members[0].note
	for i, m := range members {
		n := m.note
		n.DirLeader, n.DirCount, n.Scored = leader, len(members), n == leader
		n.DirLeft, n.DirRight, n.Arrow = nil, nil, false
		if (n.Direction < 0 && n.Lane < arrow.Lane) || (n.Direction > 0 && n.Lane > arrow.Lane) {
			arrow = n
		}
		if i > 0 {
			p := members[i-1].note
			if n.Lane > p.Lane {
				p.DirRight, n.DirLeft = n, p
			} else {
				p.DirLeft, n.DirRight = n, p
			}
		}
	}
	arrow.Arrow = true
}
