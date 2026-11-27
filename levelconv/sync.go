package levelconv

import (
	"math"
	"sort"
)

// Batch records and simultaneous ("sync") line pairing, following
// GarupaEditor's checked simulator (garupaChartConstruction batch records,
// SyncLineConnectionRules, directionalConnectionRules): every batch is
// activated in original order, its members joined front to front, a pending
// Long/Slide tail ending on the batch takes the first front, tails ending
// together are joined pairwise, and lines ending on a wide directional Slide
// tail move to the tail's member facing the other end.

// Front (fire) types of a batch record.
const (
	fireNone = iota
	fireNormal
	fireFlick
	fireDirectional // single-lane Directional
	fireMultiDir    // member of a wider Directional
	fireLong
	fireSlideA
	fireSlideB
	fireAdd // member of a wide directional Slide node (tail or gesture)
	fireCommand
)

// Game types that matter for directional grouping.
const (
	gameOther = iota
	gameDirLeft
	gameDirRight
	gameAddALeft
	gameAddARight
	gameAddBLeft
	gameAddBRight
)

// After (tail) types of a Long / Slide root.
const (
	afterNone = iota
	afterNormal
	afterFlick
	afterDirLeft // Long one-lane directional tail
	afterDirRight
	afterSlideFlick
	afterSlideDirLeft
	afterSlideDirRight
	afterSlideMultiLeft
	afterSlideMultiRight
)

// noteArrivalDefault is the arrival time at the default note speed (5.0),
// used to decide whether an SV axis changes a note's motion (projectedItem).
// GarupaEditor decides it with the session's own arrival time
// (GetNoteArrivalSeconds, 1e92f314), but the projection fixes the batch
// order, and with it the entity order and directional groups, which the
// level data carries before the player picks a speed; the default speed is
// the closest single choice. Sync lines are paired for every note speed
// (pairSyncLines).
const noteArrivalDefault = 3.5

// rec is one GarupaEditor batch record (a root, a directional member, a Slide
// Add member or a BPM command).
type rec struct {
	note       *Note   // entity drawing the record (an Add: the Slide node it belongs to)
	lane       float64 // drawing lane
	fire, game int
	after      int
	familyA    bool
	time       float64 // runtime time
	stored     float64 // authored position (beat × 48)
	source     int
	local      int
	key        float64 // IntroSort key: buttonType, or span centre when projected
	button     float64 // frontEndpointLane
	command    bool
	invisible  bool
	gesture    bool // Add member of a head / intermediate gesture node
	rootIndex  int  // directionalMemberRootIndex, −1 when absent
	offset     int  // directionalMemberOffset

	// Long / Slide roots (and Adds: tailStored/tailTime of their node)
	tail        *Note
	tailVisible bool
	tailTime    float64
	tailStored  float64 // −1 for records without a tail
	tailButton  float64 // directionalEndpointLane
	root        *rec    // Add → its Slide root
	adds        []*rec  // Slide root → its tail Adds
}

type batch struct {
	time float64
	recs []*rec
}

func (r *rec) hasTail() bool {
	return r.fire == fireLong || ((r.fire == fireSlideA || r.fire == fireSlideB) && r.tailVisible)
}

func (r *rec) isSlideRoot() bool { return r.fire == fireSlideA || r.fire == fireSlideB }

// dirEndpointLane is directionalEndpointLane: a Slide's last node, else itself.
func (r *rec) dirEndpointLane() float64 {
	if r.isSlideRoot() {
		return r.tailButton
	}
	return r.button
}

func (r *rec) multiTail() bool {
	return r.after == afterSlideMultiLeft || r.after == afterSlideMultiRight
}

// buttonOf returns (frontEndpointLane, sort key) of a span starting at start.
func buttonOf(c ChartNote, start float64, width int, projected bool) (float64, float64) {
	if c.Kind == KindHidden && width <= 7 && finite(c.Lane) {
		base := math.Min(float64(7-width), math.Max(0, math.Floor(c.Lane)))
		b := base + math.Floor(float64(width-1)/2)
		return b, b
	}
	native := start == math.Trunc(start) && start >= 0 && start+float64(width) <= 7
	primary := start + math.Floor(float64(width-1)/2)
	centre := start + float64(width-1)/2
	switch {
	case !projected:
		return primary, primary
	case native:
		return primary, centre
	}
	return centre, centre
}

func addGame(familyA bool, dir int) int {
	switch {
	case familyA && dir < 0:
		return gameAddALeft
	case familyA:
		return gameAddARight
	case dir < 0:
		return gameAddBLeft
	}
	return gameAddBRight
}

// projectedItem reports whether GarupaEditor moves the item to its extension
// (projection) path: geometry the original buttons cannot carry, Hidden Slide
// endpoints, a Flick or Directional before a Slide's last node (gesture
// nodes, which the original has not), backwards node times, or an SV axis
// that changes its motion.
func projectedItem(it ChartItem, tempo *Tempo, groups map[string]*TimingGroup) bool {
	var nodes []ChartNote
	owner := ""
	if it.Slide != nil {
		nodes, owner = it.Slide.Connections, it.Slide.TimingGroup
		if nodes[0].Kind == KindHidden || nodes[len(nodes)-1].Kind == KindHidden {
			return true
		}
		for _, c := range nodes[:len(nodes)-1] {
			if c.Kind == KindFlick || c.Kind == KindDirectional {
				return true
			}
		}
		if tempo.Folded() {
			for i := 1; i < len(nodes); i++ {
				if tempo.Time(nodes[i].Beat) < tempo.Time(nodes[i-1].Beat) {
					return true
				}
			}
		}
	} else {
		nodes = []ChartNote{*it.Note}
	}
	for _, c := range nodes {
		if !inField(c) {
			return true
		}
	}
	for _, c := range nodes {
		group := c.TimingGroup
		if group == "" {
			group = owner
		}
		if group == "" {
			group = GlobalTimingGroup
		}
		if g := groups[group]; g != nil && axisAffectsNote(g.Changes, tempo.Time(c.Beat), noteArrivalDefault, 13.0/60) {
			return true
		}
	}
	return false
}

// axisAffectsNote is timingGroupAxisAffectsNote: whether an SV axis changes
// the motion of a note hit at t (approach from t − arrival to t + after).
func axisAffectsNote(changes []AxisChange, t, arrival, after float64) bool {
	start, end := t-arrival, t+after
	axisAt := func(x float64) float64 {
		v := x
		for _, c := range changes {
			if c.Time <= x {
				v = c.Axis + c.Speed*(x-c.Time)
			}
		}
		return v
	}
	sup := start
	if len(changes) > 0 {
		sup = math.Min(changes[0].Time, start)
	}
	for i, c := range changes {
		next := math.Inf(1)
		if i+1 < len(changes) {
			next = changes[i+1].Time
		}
		if next <= c.Time {
			continue
		}
		if c.Speed != 1 && c.Time < end && next > start {
			return true
		}
		if c.Time < start {
			until := math.Min(next, start)
			var v float64
			switch {
			case c.Speed > 0:
				v = c.Axis + c.Speed*(until-c.Time)
			default:
				v = c.Axis
			}
			sup = math.Max(sup, v)
		}
	}
	return sup > axisAt(start)+1e-9
}

// buildRecords creates GarupaEditor's batch records for every chart item.
func buildRecords(chart *Chart, tempo *Tempo, groups map[string]*TimingGroup, itemNotes map[int][]*Note) []*rec {
	var recs []*rec
	slideOrdinal, rootID := 0, 0
	for source, it := range chart.Items {
		switch {
		case it.BPM != nil, it.SV != nil:
			continue
		}
		projected := projectedItem(it, tempo, groups)
		ns := itemNotes[source]
		if it.Note != nil {
			c := *it.Note
			if c.Kind == KindDirectional {
				rootIndex := -1
				if c.Width > 7 {
					rootID++
					rootIndex = rootID
				}
				game := gameDirRight
				if c.Direction == DirectionLeft {
					game = gameDirLeft
				}
				fire := fireDirectional
				if c.Width > 1 {
					fire = fireMultiDir
				}
				for k, n := range ns {
					b, key := buttonOf(c, n.Lane, 1, projected)
					recs = append(recs, &rec{note: n, lane: n.Lane, fire: fire, game: game, time: n.Time, stored: c.Beat * 48,
						source: source, local: k, key: key, button: b, rootIndex: rootIndex, offset: k, tailStored: -1})
				}
				continue
			}
			n := ns[0]
			fire := fireNormal
			if c.Kind == KindFlick {
				fire = fireFlick
			}
			b, key := buttonOf(c, c.Lane, c.Width, projected)
			recs = append(recs, &rec{note: n, lane: n.Lane, fire: fire, time: n.Time, stored: c.Beat * 48,
				source: source, key: key, button: b, rootIndex: -1, tailStored: -1})
			continue
		}
		s := it.Slide
		head := ns[0]
		h, t := s.Connections[0], s.Connections[len(s.Connections)-1]
		hb, hkey := buttonOf(h, spanStartOf(h), h.Width, projected)
		if h.Kind == KindDirectional {
			hb, hkey = buttonOf(h, h.Lane, 1, projected)
		}
		r := &rec{note: head, lane: head.Lane, time: head.Time, stored: h.Beat * 48, source: source,
			key: hkey, button: hb, rootIndex: -1, tail: head.Tail, tailTime: head.Tail.Time, tailStored: t.Beat * 48}
		if head.Archetype == "LongHead" {
			r.fire = fireLong
			switch {
			case t.Kind == KindFlick:
				r.after = afterFlick
			case t.Kind == KindDirectional && t.Direction == DirectionLeft:
				r.after = afterDirLeft
			case t.Kind == KindDirectional:
				r.after = afterDirRight
			default:
				r.after = afterNormal
			}
			r.tailVisible, r.tailButton = true, hb
			recs = append(recs, r)
			continue
		}
		r.familyA = slideOrdinal%2 == 0
		slideOrdinal++
		r.fire = fireSlideB
		if r.familyA {
			r.fire = fireSlideA
		}
		r.invisible = h.Kind == KindHidden
		r.tailVisible = t.Kind != KindHidden
		r.tailButton, _ = buttonOf(t, spanStartOf(t), t.Width, projected)
		if t.Kind == KindDirectional {
			r.tailButton, _ = buttonOf(t, t.Lane, 1, projected)
		}
		switch {
		case t.Kind == KindFlick:
			r.after = afterSlideFlick
		case t.Kind == KindDirectional && t.Width > 1 && t.Direction == DirectionLeft:
			r.after = afterSlideMultiLeft
		case t.Kind == KindDirectional && t.Width > 1:
			r.after = afterSlideMultiRight
		case t.Kind == KindDirectional && t.Direction == DirectionLeft:
			r.after = afterSlideDirLeft
		case t.Kind == KindDirectional:
			r.after = afterSlideDirRight
		}
		recs = append(recs, r)
		local := 1
		addMembers := func(c ChartNote, node *Note, gesture bool, rootIndex int) {
			start := spanStartOf(c)
			anchor := 0
			if c.Direction == DirectionLeft {
				anchor = c.Width - 1
			}
			for offset := 0; offset < c.Width; offset++ {
				if offset == anchor {
					continue
				}
				lane := start + float64(offset)
				b, key := buttonOf(c, lane, 1, projected)
				a := &rec{note: node, lane: lane, fire: fireAdd, game: addGame(r.familyA, dirSign(c.Direction)),
					familyA: r.familyA, time: node.Time, stored: c.Beat * 48, source: source, local: local,
					key: key, button: b, gesture: gesture, rootIndex: rootIndex, offset: offset,
					tailTime: node.Time, tailStored: c.Beat * 48, root: r}
				local++
				recs = append(recs, a)
				if !gesture {
					r.adds = append(r.adds, a)
				}
			}
		}
		if t.Kind == KindDirectional && t.Width > 1 {
			rootIndex := -1
			if t.Width > 3 {
				rootID++
				rootIndex = rootID
				r.rootIndex = rootIndex
				if t.Direction == DirectionLeft {
					r.offset = t.Width - 1
				}
			}
			addMembers(t, head.Tail, false, rootIndex)
		}
		node := head
		for i, c := range s.Connections[:len(s.Connections)-1] {
			if i > 0 {
				node = ns[i]
			}
			if c.Kind == KindDirectional && c.Width > 1 {
				addMembers(c, node, true, -1)
			}
		}
	}
	// BPM changes after the first are command records (key −1, last in a batch).
	for i, c := range tempo.Changes {
		if i == 0 {
			continue
		}
		recs = append(recs, &rec{fire: fireCommand, command: true, time: tempo.Time(c.Beat), stored: c.Beat * 48,
			source: tempo.sources[i], local: math.MaxInt32, key: -1, button: -1, rootIndex: -1, tailStored: -1})
	}
	return recs
}

// batchRecords sorts records into original batches: by runtime time and
// authored position, then each batch by buttonType with the original IntroSort.
func batchRecords(recs []*rec) []*batch {
	sort.SliceStable(recs, func(i, j int) bool {
		a, b := recs[i], recs[j]
		switch {
		case a.time != b.time:
			return a.time < b.time
		case a.stored != b.stored:
			return a.stored < b.stored
		case a.source != b.source:
			return a.source < b.source
		}
		return a.local < b.local
	})
	var batches []*batch
	for start := 0; start < len(recs); {
		end := start + 1
		for end < len(recs) && recs[end].time == recs[start].time && recs[end].stored == recs[start].stored {
			end++
		}
		originalIntroSort(recs, start, end-1, func(a, b *rec) int {
			switch {
			case a.key < b.key:
				return -1
			case a.key > b.key:
				return 1
			}
			return 0
		})
		batches = append(batches, &batch{time: recs[start].time, recs: recs[start:end]})
		start = end
	}
	return batches
}

// originalIntroSort is the .NET ArraySortHelper IntroSort as shipped (not
// stable): size 2/3 swap networks, insertion sort up to 16, median-of-three
// partitions, heapsort once 2·FloorLog2PlusOne(length) is spent.
func originalIntroSort[T any](items []T, lo, hi int, compare func(a, b T) int) {
	swap := func(a, b int) { items[a], items[b] = items[b], items[a] }
	swapIfGreater := func(a, b int) {
		if a != b && compare(items[a], items[b]) > 0 {
			swap(a, b)
		}
	}
	insertionSort := func(from, to int) {
		for i := from; i < to; i++ {
			j := i
			v := items[i+1]
			for j >= from && compare(v, items[j]) < 0 {
				items[j+1] = items[j]
				j--
			}
			items[j+1] = v
		}
	}
	downHeap := func(i, n, from int) {
		v := items[from+i-1]
		for i <= n>>1 {
			child := 2 * i
			if child < n && compare(items[from+child-1], items[from+child]) < 0 {
				child++
			}
			if !(compare(v, items[from+child-1]) < 0) {
				break
			}
			items[from+i-1] = items[from+child-1]
			i = child
		}
		items[from+i-1] = v
	}
	heapsort := func(from, to int) {
		n := to - from + 1
		for i := n >> 1; i >= 1; i-- {
			downHeap(i, n, from)
		}
		for i := n; i > 1; i-- {
			swap(from, from+i-1)
			downHeap(1, i-1, from)
		}
	}
	partition := func(from, to int) int {
		middle := from + (to-from)>>1
		swapIfGreater(from, middle)
		swapIfGreater(from, to)
		swapIfGreater(middle, to)
		pivot := items[middle]
		swap(middle, to-1)
		left, right := from, to-1
		for left < right {
			for left++; compare(items[left], pivot) < 0; left++ {
			}
			for right--; compare(pivot, items[right]) < 0; right-- {
			}
			if left >= right {
				break
			}
			swap(left, right)
		}
		swap(left, to-1)
		return left
	}
	var sortRange func(from, to, depth int)
	sortRange = func(from, to, depth int) {
		for to > from {
			size := to - from + 1
			if size <= 16 {
				switch size {
				case 2:
					swapIfGreater(from, to)
				case 3:
					swapIfGreater(from, to-1)
					swapIfGreater(from, to)
					swapIfGreater(to-1, to)
				default:
					insertionSort(from, to)
				}
				return
			}
			if depth == 0 {
				heapsort(from, to)
				return
			}
			depth--
			pivot := partition(from, to)
			sortRange(pivot+1, to, depth)
			to = pivot - 1
		}
	}
	length := hi - lo + 1
	if length < 2 {
		return
	}
	floorLog2PlusOne := 0
	for n := length; n >= 1; n /= 2 {
		floorLog2PlusOne++
	}
	sortRange(lo, hi, 2*floorLog2PlusOne)
}

// membersAdjacent is directionalMembersAdjacent.
func membersAdjacent(a, b *rec) bool {
	if a.rootIndex >= 0 || b.rootIndex >= 0 {
		return a.rootIndex == b.rootIndex && abs(a.offset-b.offset) == 1
	}
	return math.Abs(a.button-b.button) == 1
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// --- directional group identity (noteGraph.ts) ------------------------------

type dirKind struct {
	left   bool
	family int // fireLong / fireSlideA / fireSlideB
}

func directionalGroupKind(r *rec) *dirKind {
	switch {
	case r.after == afterDirLeft:
		return &dirKind{true, fireLong}
	case r.after == afterDirRight:
		return &dirKind{false, fireLong}
	case r.game == gameAddALeft || ((r.after == afterSlideDirLeft || r.after == afterSlideMultiLeft) && r.fire == fireSlideA):
		return &dirKind{true, fireSlideA}
	case r.game == gameAddARight || ((r.after == afterSlideDirRight || r.after == afterSlideMultiRight) && r.fire == fireSlideA):
		return &dirKind{false, fireSlideA}
	case r.game == gameAddBLeft || ((r.after == afterSlideDirLeft || r.after == afterSlideMultiLeft) && r.fire == fireSlideB):
		return &dirKind{true, fireSlideB}
	case r.game == gameAddBRight || ((r.after == afterSlideDirRight || r.after == afterSlideMultiRight) && r.fire == fireSlideB):
		return &dirKind{false, fireSlideB}
	}
	return nil
}

func matchesDirectionalKind(r *rec, k *dirKind) bool {
	if k.family == fireLong {
		if k.left {
			return r.after == afterDirLeft
		}
		return r.after == afterDirRight
	}
	expected := addGame(k.family == fireSlideA, map[bool]int{true: -1, false: 1}[k.left])
	afterMatches := r.after == afterSlideDirRight || r.after == afterSlideMultiRight
	if k.left {
		afterMatches = r.after == afterSlideDirLeft || r.after == afterSlideMultiLeft
	}
	return r.game == expected || (afterMatches && r.fire == k.family)
}

func isSameDirectionalGroup(src, tgt *rec, folded bool) bool {
	if src.gesture || tgt.gesture {
		return false
	}
	if folded && src.tailStored != tgt.tailStored {
		return false
	}
	k := directionalGroupKind(src)
	if k == nil || !matchesDirectionalKind(tgt, k) {
		return false
	}
	d := src.dirEndpointLane() - tgt.dirEndpointLane()
	if src.rootIndex >= 0 || tgt.rootIndex >= 0 {
		if src.rootIndex != tgt.rootIndex {
			return false
		}
		if src.fire == k.family || tgt.fire == k.family {
			return src != tgt
		}
		return abs(src.offset-tgt.offset) == 1
	}
	if src.fire == k.family {
		if k.left {
			return d >= 1 && d <= 2
		}
		return d >= -2 && d <= -1
	}
	if tgt.fire == k.family {
		if k.left {
			return d >= -2 && d <= -1
		}
		return d >= 1 && d <= 2
	}
	return math.Abs(d) == 1
}

// --- sync lines (SyncLineConnectionRules) -----------------------------------

type endpoint struct {
	r     *rec
	after bool
}

type syncLine struct {
	a, b endpoint
	seq  int
}

// SyncLine is one emitted sync line: two entities and the lanes it joins,
// valid for note speeds MinSpeed..MaxSpeed (option tenths).
type SyncLine struct {
	A, B               *Note
	ALane, BLane       float64
	MinSpeed, MaxSpeed int
	// ANoMargin / BNoMargin: the end is a directional note, which the note
	// skin's sync edge margin does not pull in (NoteSyncLine).
	ANoMargin, BNoMargin bool
}

// The note-speed option (1.0–12.0, step 0.1) in tenths.
const noteSpeedMin, noteSpeedMax = 10, 120

// arrivalSeconds is the engine's approach time for a note speed.
func arrivalSeconds(speed float64) float64 {
	if speed <= 11.01 {
		return (speed-1)*-0.5 + 5.5
	}
	return (speed-11)/-10 + 0.5
}

type syncState struct {
	lines   []*syncLine
	pending []*rec
	seq     int
	folded  bool
}

func authoredPos(e endpoint) float64 {
	if e.after {
		return e.r.tailStored
	}
	return e.r.stored
}

// lineFor is syncLineForEndpoint: the newest line owned by (A) the
// endpoint, else the newest one it receives (B).
func (s *syncState) lineFor(e endpoint) *syncLine {
	var owned, incoming *syncLine
	for _, l := range s.lines {
		if l.a == e && (owned == nil || l.seq > owned.seq) {
			owned = l
		}
		if l.b == e && (incoming == nil || l.seq > incoming.seq) {
			incoming = l
		}
	}
	if owned != nil {
		return owned
	}
	return incoming
}

func (s *syncState) connect(a, b endpoint, existing *syncLine) {
	if authoredPos(a) != authoredPos(b) {
		return
	}
	s.seq++
	if existing != nil {
		existing.a, existing.b, existing.seq = a, b, s.seq
		return
	}
	s.lines = append(s.lines, &syncLine{a, b, s.seq})
}

func (s *syncState) sameFrontTail(tail, front *rec, maxRange int) bool {
	src, tgt := tail, front
	matches := false
	if src.isSlideRoot() {
		matches = (src.after == afterSlideMultiLeft && tgt.game == addGame(src.familyA, -1)) ||
			(src.after == afterSlideMultiRight && tgt.game == addGame(src.familyA, 1))
	}
	if src.rootIndex >= 0 || tgt.rootIndex >= 0 {
		if src.rootIndex != tgt.rootIndex {
			return false
		}
		if maxRange == 2 {
			return matches
		}
	}
	var d float64
	if src.rootIndex < 0 {
		d = src.dirEndpointLane() - tgt.button
	} else {
		d = float64(src.offset - tgt.offset)
	}
	if src.after == afterSlideMultiLeft {
		return matches && d > 0 && d <= float64(maxRange)
	}
	return matches && d < 0 && d >= -float64(maxRange)
}

func (s *syncState) reconnectTail(tail, front *rec) {
	te := endpoint{tail, true}
	line := s.lineFor(te)
	if line == nil {
		return
	}
	other := line.b
	if line.b == te {
		other = line.a
	}
	old := other.r.button
	if other.after {
		old = other.r.dirEndpointLane()
	}
	tailButton, newButton := tail.dirEndpointLane(), front.button
	if (tailButton < old && newButton < old) || (tailButton >= old && newButton > old) {
		s.connect(te, endpoint{front, false}, line)
	}
}

func (s *syncState) setupTailForFront(front *rec) *rec {
	var candidate *rec
	for i, t := range s.pending {
		if t.tailStored == front.stored && !s.sameFrontTail(t, front, 2) {
			candidate = t
			existing := s.lineFor(endpoint{t, true})
			if existing == nil {
				existing = s.lineFor(endpoint{front, false})
			}
			s.connect(endpoint{t, true}, endpoint{front, false}, existing)
			s.pending = append(s.pending[:i:i], s.pending[i+1:]...)
			break
		}
	}
	if front.hasTail() {
		found := false
		for _, t := range s.pending {
			found = found || t == front
		}
		if !found {
			s.pending = append(s.pending, front)
		}
	}
	return candidate
}

// connectPendingTails drops tails the judge-line clock has passed, then joins
// the first pair of tails ending together (one pair per batch activation).
func (s *syncState) connectPendingTails(clock float64) {
	for i := len(s.pending) - 1; i >= 0; i-- {
		if clock > s.pending[i].tailTime {
			s.pending = append(s.pending[:i:i], s.pending[i+1:]...)
		}
	}
	for i := 0; i < len(s.pending)-1; i++ {
		first := s.pending[i]
		for j := 1; j < len(s.pending); j++ {
			second := s.pending[j]
			if first == second || first.tailStored != second.tailStored {
				continue
			}
			s.connect(endpoint{second, true}, endpoint{first, true}, nil)
			if !first.multiTail() && !second.multiTail() {
				s.pending = removeRec(removeRec(s.pending, first), second)
			}
			return
		}
	}
}

func removeRec(list []*rec, r *rec) []*rec {
	for i, x := range list {
		if x == r {
			return append(list[:i:i], list[i+1:]...)
		}
	}
	return list
}

func (s *syncState) connectBatch(activated []*rec, clock float64) {
	var previous, matched *rec
	for _, cur := range activated {
		if cur.invisible {
			continue
		}
		if previous != nil {
			sameMultiple := cur.fire == fireMultiDir && previous.fire == fireMultiDir &&
				cur.game == previous.game && membersAdjacent(cur, previous)
			if !sameMultiple && !isSameDirectionalGroup(previous, cur, s.folded) {
				line := s.lineFor(endpoint{previous, false})
				if line == nil {
					s.connect(endpoint{cur, false}, endpoint{previous, false}, nil)
				} else {
					other := line.b
					if line.b == (endpoint{previous, false}) {
						other = line.a
					}
					if other.after && !isSameDirectionalGroup(other.r, cur, s.folded) {
						s.reconnectTail(other.r, cur)
					}
				}
			}
		}
		previous = cur
		if matched != nil && s.lineFor(endpoint{matched, true}) != nil {
			if !s.sameFrontTail(matched, cur, 2) {
				s.reconnectTail(matched, cur)
			}
		} else {
			matched = s.setupTailForFront(cur)
		}
	}
	s.connectPendingTails(clock)
}

func connectionLane(e endpoint) float64 {
	if e.after {
		return e.r.dirEndpointLane()
	}
	return e.r.button
}

// extremes walks a tail or Add endpoint through its directional group (the
// wide Slide tail and its Add members); a front endpoint stays itself.
func extremes(e endpoint) (left, right endpoint) {
	left, right = e, e
	var group []endpoint
	switch {
	case e.after && e.r.multiTail():
		group = append(group, e)
		for _, a := range e.r.adds {
			group = append(group, endpoint{a, false})
		}
	case !e.after && e.r.fire == fireAdd && !e.r.gesture:
		group = append(group, e, endpoint{e.r.root, true})
		for _, a := range e.r.root.adds {
			if a != e.r {
				group = append(group, endpoint{a, false})
			}
		}
	}
	for _, x := range group {
		if connectionLane(x) < connectionLane(left) {
			left = x
		}
		if connectionLane(x) > connectionLane(right) {
			right = x
		}
	}
	return left, right
}

// relocateDirectional is reconnectDirectionalSyncConnections for lines whose
// A endpoint lies on the batch.
func (s *syncState) relocateDirectional(t float64) {
	for _, l := range s.lines {
		at := l.a.r.time
		if l.a.after {
			at = l.a.r.tailTime
		}
		if at != t {
			continue
		}
		al, ar := extremes(l.a)
		bl, br := extremes(l.b)
		la, lb := connectionLane(l.a), connectionLane(l.b)
		selA, selB := ar, bl
		if la > lb {
			selA, selB = al, br
		}
		if br.after {
			selA, selB = selB, selA
		}
		s.connect(selA, selB, l)
	}
}

// drawn maps an endpoint to the entity and lane the line is drawn at.
// noMargin reports an end that keeps its full length. NoteSyncLine skips the
// edge margin for GameNoteType 10–19; of the records that become sync
// endpoints only the directional notes (DirectionalFlickLeft/Right, single or
// multi-lane) have such a type: Long and Slide roots are Long / SlideA / SlideB
// whatever their end, Slide multi-directional Adds are 20–23, and after ends
// count as None.
func noMargin(e endpoint) bool {
	return !e.after && (e.r.fire == fireDirectional || e.r.fire == fireMultiDir)
}

func drawn(e endpoint) (*Note, float64) {
	if e.after {
		if e.r.tail == nil {
			return nil, 0
		}
		return e.r.tail, e.r.tail.Lane
	}
	return e.r.note, e.r.lane
}

// pairSyncLines pairs the sync lines for every note speed. Pending tails
// expire on the judge-line clock at activation, one arrival before each batch
// (SyncLineRules + NoteManager activation), and the arrival follows the note
// speed, so the line set can differ by speed: a line is emitted once per
// contiguous speed range it exists in.
func pairSyncLines(batches []*batch, tempo *Tempo) []SyncLine {
	type key struct {
		a, b   *Note
		la, lb float64
	}
	var out []SyncLine
	latest := map[key]int{}
	for speed := noteSpeedMin; speed <= noteSpeedMax; speed++ {
		for _, l := range pairSyncLinesAt(batches, tempo, arrivalSeconds(float64(speed)/10)) {
			k := key{l.A, l.B, l.ALane, l.BLane}
			if i, ok := latest[k]; ok && out[i].MaxSpeed == speed-1 {
				out[i].MaxSpeed = speed
				continue
			}
			l.MinSpeed, l.MaxSpeed = speed, speed
			latest[k] = len(out)
			out = append(out, l)
		}
	}
	return out
}

// pairSyncLinesAt pairs the sync lines for one approach time.
func pairSyncLinesAt(batches []*batch, tempo *Tempo, arrival float64) []SyncLine {
	s := &syncState{folded: tempo.Folded()}
	for _, b := range batches {
		var activated []*rec
		for _, r := range b.recs {
			if !r.command && !r.gesture {
				activated = append(activated, r)
			}
		}
		s.connectBatch(activated, b.time-arrival)
		s.relocateDirectional(b.time)
	}
	type key struct {
		a, b   *Note
		la, lb float64
	}
	seen := map[key]bool{}
	var out []SyncLine
	for _, l := range s.lines {
		a, la := drawn(l.a)
		b, lb := drawn(l.b)
		if a == nil || b == nil || (a == b && la == lb) || seen[key{a, b, la, lb}] || seen[key{b, a, lb, la}] {
			continue
		}
		seen[key{a, b, la, lb}] = true
		out = append(out, SyncLine{A: a, B: b, ALane: la, BLane: lb, ANoMargin: noMargin(l.a), BNoMargin: noMargin(l.b)})
	}
	return out
}
