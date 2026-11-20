package levelconv

// Official BMS charts → Garupa JSON. The original's pipeline
// (NoteBatchInformationListFactory.CreateNoteBatchInformationList): the
// MusicScoreBezierConverter expands curve control notes into Slide nodes,
// NoteDataBMSBuilder reads the score lines into note material, then Long
// pairs, Slide families, the HABAHIRO wide-note combine and the
// directional groups / Adds are set up. The result is written as Garupa
// JSON. Checked against the original CN client's note graph of 786
// HABAHIRO SPECIAL (664 roots) and against Bestdori's JSON charts. The curve arithmetic is
// float32 like the original; every product is converted explicitly so it
// cannot be fused.

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

const (
	bmsUnitsPerBar  = 192 // NoteManager.MUSIC_BAR_DIVISION_COUNT
	bmsUnitsPerBeat = 48
	bmsSamples      = 200
	bmsQuantum      = bmsUnitsPerBar >> 6 // 3
)

// ---------------------------------------------------------------- header

var bmsControlNames = []string{
	"cont_bezier_front_a", "cont_bezier_front_b", "cont_bezier_back_a", "cont_bezier_back_b",
	"cont_force_front_a", "cont_force_front_b", "cont_force_back_a", "cont_force_back_b",
}

func isControlName(n string) bool {
	for _, c := range bmsControlNames {
		if n == c {
			return true
		}
	}
	return false
}

type bmsWav struct{ key, raw string }

type bmsHeader struct {
	wav      map[string]string // key → sound value (name up to the first '.')
	wavRaw   map[string]string // key → file name
	wavOrder []bmsWav          // declaration order
	startBPM *float64
	bpmTable map[string]float64
	habahiro bool
	shift    bool
}

func bmsLines(data []byte) []string {
	text := strings.TrimPrefix(string(data), "\uFEFF")
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, "\r")
	}
	return lines
}

func parseBMSHeader(lines []string) *bmsHeader {
	h := &bmsHeader{wav: map[string]string{}, wavRaw: map[string]string{}, bpmTable: map[string]float64{}}
	for _, line := range lines {
		if strings.Contains(line, "#HABAHIRO") {
			h.habahiro = true
		}
		if strings.TrimSpace(line) == "#SHIFT" {
			h.shift = true
		}
		switch {
		case strings.HasPrefix(line, "#WAV") && len(line) >= 8:
			key, raw := line[4:6], strings.TrimSpace(line[7:])
			if _, ok := h.wavRaw[key]; !ok {
				h.wavRaw[key] = raw
				h.wavOrder = append(h.wavOrder, bmsWav{key, raw})
				h.wav[key] = strings.ReplaceAll(strings.SplitN(raw, ".", 2)[0], " ", "")
			}
		case strings.HasPrefix(line, "#BPM "):
			if v, err := strconv.ParseFloat(strings.TrimSpace(line[5:]), 64); err == nil {
				h.startBPM = &v
			}
		case strings.HasPrefix(line, "#BPM") && len(line) >= 8 && line[6] == ' ':
			if v, err := strconv.ParseFloat(strings.TrimSpace(line[7:]), 64); err == nil {
				h.bpmTable[strings.ToUpper(line[4:6])] = v
			}
		}
	}
	return h
}

type bmsScoreLine struct {
	bar, cc int
	value   string
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func bmsScoreLines(lines []string) []bmsScoreLine {
	var out []bmsScoreLine
	for _, line := range lines {
		if len(line) >= 8 && line[0] == '#' && isDigits(line[1:4]) && isDigits(line[4:6]) && line[6] == ':' {
			bar, _ := strconv.Atoi(line[1:4])
			cc, _ := strconv.Atoi(line[4:6])
			value := strings.Map(func(r rune) rune {
				if unicode.IsSpace(r) {
					return -1
				}
				return r
			}, line[7:])
			out = append(out, bmsScoreLine{bar, cc, value})
		}
	}
	return out
}

// ---------------------------------------------------------------- note material

var bmsNormalButtons = []int{1, 2, 3, 4, 5, 0, -1, 6, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
	1, 2, 3, 4, 5, 0, -1, 6, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
	1, 2, 3, 4, 5, 0, -1, 6}
var bmsShiftButtons = []int{0, 1, 2, 3, 4, 0, -1, 5, 6, -1, 8, 9, -1, -1, -1, -1, -1, -1, -1, -1,
	0, 1, 2, 3, 4, 0, -1, 5, 6, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
	0, 1, 2, 3, 4, 0, -1, 5, 6, -1, 8, 9}

func bmsButton(cc int, shift bool) int {
	table := bmsNormalButtons
	if shift {
		table = bmsShiftButtons
	}
	if i := cc - 11; i >= 0 && i < len(table) {
		return table[i]
	}
	return -1
}

// bmsFireType is NoteDataBMSBuilder.getFireNoteTypeWithSoundValue.
func bmsFireType(s string, front int) int {
	switch {
	case s == "flick" || s == "fever_note_flick":
		if front == 1 {
			return -1
		}
		return 2
	case strings.Contains(s, "directional_fl_l") || strings.Contains(s, "directional_fl_r"):
		return 5
	case strings.Contains(s, "slide_a"):
		return 3
	case strings.Contains(s, "slide_end_a") || strings.Contains(s, "slide_end_flick_a") || s == "slide_end_dir_flick_l_a" || s == "slide_end_dir_flick_r_a":
		return -1
	case strings.Contains(s, "slide_b"):
		return 4
	case strings.Contains(s, "slide_end_b") || strings.Contains(s, "slide_end_flick_b") || s == "slide_end_dir_flick_l_b" ||
		s == "slide_end_dir_flick_r_b" || s == "long_end_dir_flick_l" || s == "long_end_dir_flick_r":
		return -1
	case s == "add_long_dir_flick":
		return 7
	case s == "add_slide_dir_flick":
		return 8
	}
	return front
}

// bmsGameType is NoteDataBMSBuilder.getGameNoteTypeWithSoundValue.
func bmsGameType(s string, front int) int {
	if s == "flick" || s == "fever_note_flick" {
		if front == 1 {
			return 3
		}
		return 2
	}
	for _, nv := range []struct {
		needle string
		value  int
	}{{"slide_a", 4}, {"slide_end_a", 6}, {"slide_end_flick_a", 8}, {"slide_b", 5},
		{"slide_end_b", 7}, {"slide_end_flick_b", 9}, {"directional_fl_l", 10}, {"directional_fl_r", 11}} {
		if strings.Contains(s, nv.needle) {
			return nv.value
		}
	}
	switch s {
	case "long_end_dir_flick_l":
		return 12
	case "long_end_dir_flick_r":
		return 13
	case "slide_end_dir_flick_l_a":
		return 14
	case "slide_end_dir_flick_r_a":
		return 15
	case "slide_end_dir_flick_l_b":
		return 16
	case "slide_end_dir_flick_r_b":
		return 17
	case "add_long_dir_flick":
		return 24
	case "add_slide_dir_flick":
		return 25
	}
	switch front {
	case 1:
		return 1
	case 0:
		return 0
	}
	return -1
}

// bmsAdditionalType is NoteUtility.GetGameNoteAdditionalTypeWithSoundValue.
func bmsAdditionalType(s string) int {
	switch {
	case strings.Contains(s, "fever"):
		return 1
	case strings.Contains(s, "skill"):
		return 2
	case strings.Contains(s, "lane_change"):
		return 4
	}
	return 0
}

func bmsVirtualLane(s string, game int) (int, int) {
	if game != 4 && game != 5 {
		return 0, 0
	}
	d := 0
	switch {
	case strings.Contains(s, "LS"):
		d = 1
	case strings.Contains(s, "RS"):
		d = 2
	default:
		return 0, 0
	}
	if len(s) > 10 {
		if v, err := strconv.Atoi(s[10:]); err == nil {
			return d, v
		}
	}
	return d, 0
}

type bmsNote struct {
	pos, bar, cc, button int
	sound                string
	front, game, add     int
	invisible            bool
	vdir, vdist          int
	buttons              []int
	tail                 *bmsNote
	nodes                []*bmsNote
	role                 string // long_head, long_tail, long_unpaired, slide_head, slide_node, orphan_add
	combined             bool
	adds                 []*bmsNote
	entry                int
}

func newBMSNote(pos, bar, cc int, sound string, shift bool) *bmsNote {
	front := 0
	if cc >= 50 && cc < 62 {
		front = 1
	}
	game := bmsGameType(sound, front)
	vdir, vdist := bmsVirtualLane(sound, game)
	b := bmsButton(cc, shift)
	return &bmsNote{pos: pos, bar: bar, cc: cc, button: b, sound: sound, front: bmsFireType(sound, front), game: game,
		add: bmsAdditionalType(sound), invisible: (cc >= 31 && cc <= 36) || cc&^1 == 38, vdir: vdir, vdist: vdist, buttons: []int{b}}
}

// ---------------------------------------------------------------- Bezier expansion

var bmsLaneCC = []int{36, 31, 32, 33, 34, 35, 38}
var bmsLaneOfCC = map[int]int{11: 1, 12: 2, 13: 3, 14: 4, 15: 5, 16: 0, 18: 6, 31: 1, 32: 2, 33: 3, 34: 4, 35: 5, 36: 0, 38: 6,
	51: 1, 52: 2, 53: 3, 54: 4, 55: 5, 56: 0, 58: 6}
var bmsDecorations = []string{".wav", "fever_note_", "_fever_note", "lane_change_", "_lane_change", "_skill", "_fever", "skill_", "fever_"}

func bmsNormalize(name string) string {
	for _, d := range bmsDecorations {
		name = strings.ReplaceAll(name, d, "")
	}
	return name
}

// bmsGroup is a Slide family of a sound name: 1 A, 2 B, 0 none.
func bmsGroup(name string) int {
	switch bmsNormalize(name) {
	case "slide_a", "slide_end_a", "slide_end_dir_flick_l_a", "slide_end_dir_flick_r_a", "slide_end_flick_a":
		return 1
	case "slide_b", "slide_end_b", "slide_end_dir_flick_l_b", "slide_end_dir_flick_r_b", "slide_end_flick_b":
		return 2
	}
	return 0
}

type bezNote struct {
	key, name string // name normalized
	pos, lane int
	cc, width int
}

type bezSample struct {
	pos   int
	lane  float32
	group int
	width int
	right bool
}

func (s bezSample) rounded() int { return int(math.RoundToEven(float64(s.lane))) }
func (s bezSample) diff() int {
	return int(float32(float32(s.lane-float32(s.rounded())) * 100))
}

func qbez(a, c, b, t float32) float32 {
	p := float32(float32(t*float32(c-a)) + a)
	q := float32(float32(t*float32(b-c)) + c)
	return float32(p + float32(t*float32(q-p)))
}

func bezQuantize(position float32) int {
	whole := int(float32(position / bmsQuantum))
	base := whole * bmsQuantum
	if float32(bmsQuantum*0.5) <= float32(int(float32(position-float32(base)))) {
		base += bmsQuantum
	}
	return base
}

func base36(k string) int {
	v, _ := strconv.ParseInt(k, 36, 64)
	return int(v)
}

type bmsCell struct {
	pos   int
	sound string
}

type bmsConvLine struct {
	bar, cc int
	cells   []bmsCell
}

// bezierConvert is MusicScoreBezierConverter.Convert: nil when no control WAV
// is declared, else the score lines that replace every source line.
func bezierConvert(lines []string, h *bmsHeader) ([]bmsConvLine, error) {
	declared := false
	for _, w := range h.wavOrder {
		for _, c := range bmsControlNames {
			declared = declared || strings.Contains(w.raw, c)
		}
	}
	if !declared {
		return nil, nil
	}
	var notes []*bezNote
	for _, sl := range bmsScoreLines(lines) {
		n := len(sl.value) / 2
		for i := 0; i < n; i++ {
			key := sl.value[2*i : 2*i+2]
			if key == "00" {
				continue
			}
			lane, ok := bmsLaneOfCC[sl.cc]
			if !ok {
				lane = -1
			}
			notes = append(notes, &bezNote{key: key, name: bmsNormalize(h.wavRaw[key]), pos: bmsUnitsPerBar*i/n + bmsUnitsPerBar*sl.bar, lane: lane, cc: sl.cc, width: 1})
		}
	}
	isCtl := func(n *bezNote, fam string) bool { return isControlName(n.name) && strings.HasSuffix(n.name, "_"+fam) }
	var ga, gb []*bezNote
	if h.habahiro {
		var sa, sb, ca, cb []*bezNote
		for _, n := range notes {
			switch g := bmsGroup(n.name); {
			case g == 1:
				sa = append(sa, n)
			case isCtl(n, "a"):
				ca = append(ca, n)
			case g == 2:
				sb = append(sb, n)
			case isCtl(n, "b"):
				cb = append(cb, n)
			}
		}
		merge := func(lst []*bezNote) []*bezNote {
			s := append([]*bezNote(nil), lst...)
			sort.SliceStable(s, func(i, j int) bool {
				if s[i].pos != s[j].pos {
					return s[i].pos < s[j].pos
				}
				return s[i].lane < s[j].lane
			})
			var out []*bezNote
			for _, n := range s {
				if len(out) > 0 && out[len(out)-1].pos == n.pos && out[len(out)-1].lane+out[len(out)-1].width == n.lane {
					c := *out[len(out)-1]
					c.width++
					out[len(out)-1] = &c
					continue
				}
				out = append(out, n)
			}
			return out
		}
		ga = append(merge(sa), ca...)
		gb = append(merge(sb), cb...)
	} else {
		for _, n := range notes {
			if g := bmsGroup(n.name); g == 1 || isCtl(n, "a") {
				ga = append(ga, n)
			} else if g == 2 || isCtl(n, "b") {
				gb = append(gb, n)
			}
		}
	}
	firstKey := func(name string) int {
		for _, w := range h.wavOrder {
			if strings.Contains(w.raw, name) {
				return base36(w.key)
			}
		}
		return 0
	}
	sortGroup := func(lst []*bezNote, fam string) ([]*bezNote, error) {
		fk, bk := firstKey("cont_bezier_front_"+fam), firstKey("cont_bezier_back_"+fam)
		out := append([]*bezNote(nil), lst...)
		if len(out) > 1 {
			originalIntroSort(out, 0, len(out)-1, func(a, b *bezNote) int {
				if a.pos != b.pos {
					return a.pos - b.pos
				}
				ak, bkk := base36(a.key), base36(b.key)
				if ak == bk {
					return 1
				}
				if bkk == bk {
					return -1
				}
				if ak != fk {
					if bkk == fk {
						return 1
					}
					return 0
				}
				return -1
			})
		}
		var forces []*bezNote
		for _, n := range out {
			if strings.HasPrefix(n.name, "cont_force_") {
				forces = append(forces, n)
			}
		}
		for _, fc := range forces {
			i := -1
			for k, n := range out {
				if n == fc {
					i = k
					break
				}
			}
			t := -1
			if strings.Contains(fc.name, "front") {
				for k, n := range out {
					if n.pos < fc.pos && bmsGroup(n.name) != 0 {
						t = k
						break
					}
				}
				if t < 0 {
					return nil, fmt.Errorf("force-front control without an earlier Slide")
				}
			} else {
				for k := len(out) - 1; k >= 0; k-- {
					if out[k].pos > fc.pos && bmsGroup(out[k].name) != 0 {
						t = k
						break
					}
				}
				if t < 0 {
					return nil, fmt.Errorf("force-back control without a later Slide")
				}
			}
			out = append(out[:i], out[i+1:]...)
			if i < t {
				t--
			}
			if !strings.Contains(fc.name, "front") {
				t++
			}
			out = append(out[:t], append([]*bezNote{fc}, out[t:]...)...)
		}
		return out, nil
	}
	convert := func(lst []*bezNote, multi bool) []bezSample {
		var raw []bezSample
		for i := 0; i+2 < len(lst); i++ {
			s, c, e := lst[i], lst[i+1], lst[i+2]
			g := bmsGroup(s.name)
			if g == 0 || !isControlName(c.name) || bmsGroup(e.name) != g {
				continue
			}
			sl, cl, el := float32(s.lane), float32(c.lane), float32(e.lane)
			right := sl < cl && el < cl
			if multi && right {
				sl += float32(s.width - 1)
				el += float32(e.width - 1)
			}
			for k := 1; k < bmsSamples; k++ {
				t := float32(float64(k) / float64(bmsSamples))
				t = max(min(t, 1), 0)
				pos := bezQuantize(qbez(float32(s.pos), float32(c.pos), float32(e.pos), t))
				if pos == s.pos || pos == e.pos {
					continue
				}
				raw = append(raw, bezSample{pos, qbez(sl, cl, el, t), g, s.width, right})
			}
		}
		// collapse per (position, family), in first-appearance order
		type gk struct{ pos, group int }
		index := map[gk]int{}
		var groups [][]bezSample
		for _, smp := range raw {
			k := gk{smp.pos, smp.group}
			if i, ok := index[k]; ok {
				groups[i] = append(groups[i], smp)
			} else {
				index[k] = len(groups)
				groups = append(groups, []bezSample{smp})
			}
		}
		col := make([]bezSample, len(groups))
		for i, v := range groups {
			sum := 0.0 // Enumerable.Sum(float) accumulates in double
			for _, x := range v {
				sum += float64(x.lane)
			}
			col[i] = bezSample{v[0].pos, float32(float32(sum) / float32(len(v))), v[0].group, v[0].width, v[0].right}
		}
		drop := map[int]bool{}
		run := 0
		if len(col) >= 4 {
			for cur := 1; cur < len(col)-2; cur++ {
				p, c, f := col[cur-run-1], col[cur], col[cur+1]
				red := p.diff() == c.diff() && c.diff() == f.diff()
				if !red {
					// positions are subtracted as uint32 before the float conversion
					a1 := float32(math.Atan2(float64(float32(uint32(c.pos-p.pos))), float64(float32(c.diff()-p.diff()))))
					a2 := float32(math.Atan2(float64(float32(uint32(f.pos-c.pos))), float64(float32(f.diff()-c.diff()))))
					d := float32(float32(a2*float32(57.296)) - float32(a1*float32(57.296)))
					red = float32(math.Abs(float64(d))) < 2
				}
				if red {
					drop[cur] = true
					run++
				} else {
					run = 0
				}
			}
		}
		var kept []bezSample
		for i, s := range col {
			if !drop[i] {
				kept = append(kept, s)
			}
		}
		sort.SliceStable(kept, func(i, j int) bool { return kept[i].diff() < kept[j].diff() })
		if !multi {
			return kept
		}
		type sk struct{ cc, pos int }
		seen := map[sk]bool{}
		var out []bezSample
		for _, s := range kept {
			cands := []bezSample{s}
			for w := 2; w <= s.width; w++ {
				off := float32(w - 1)
				if s.right {
					off = -off
				}
				cands = append(cands, bezSample{s.pos, float32(s.lane + off), s.group, s.width, s.right})
			}
			for _, c := range cands {
				r := c.rounded()
				if r < 0 || r > 6 {
					out = append(out, c) // reported by generate
					continue
				}
				k := sk{bmsLaneCC[r], c.pos}
				if seen[k] {
					continue
				}
				seen[k] = true
				out = append(out, c)
			}
		}
		return out
	}
	type lineKey struct{ bar, cc int }
	serialize := func(source []*bezNote, generated []bmsCell, ccs []int) []bmsConvLine {
		index := map[lineKey]int{}
		var out []bmsConvLine
		add := func(pos, cc int, sound string) {
			k := lineKey{pos / bmsUnitsPerBar, cc}
			i, ok := index[k]
			if !ok {
				i = len(out)
				index[k] = i
				out = append(out, bmsConvLine{bar: k.bar, cc: cc})
			}
			for _, c := range out[i].cells {
				if c.pos == pos {
					return // the first cell of a position stays
				}
			}
			out[i].cells = append(out[i].cells, bmsCell{pos, sound})
		}
		for _, n := range source {
			add(n.pos, n.cc, h.wav[n.key])
		}
		for i, g := range generated {
			add(g.pos, ccs[i], g.sound)
		}
		for i := range out {
			sort.SliceStable(out[i].cells, func(a, b int) bool { return out[i].cells[a].pos < out[i].cells[b].pos })
		}
		return out
	}
	var rawA, rawB, def []*bezNote
	for _, n := range notes {
		g := bmsGroup(n.name)
		switch {
		case g == 1 || isCtl(n, "a"):
			rawA = append(rawA, n)
		case g == 2 || isCtl(n, "b"):
			rawB = append(rawB, n)
		}
		if g == 0 && !isControlName(n.name) {
			def = append(def, n)
		}
	}
	generate := func(lst, rawList []*bezNote, fam string) ([]bmsConvLine, error) {
		src, err := sortGroup(lst, fam)
		if err != nil {
			return nil, err
		}
		var cells []bmsCell
		var ccs []int
		for _, smp := range convert(src, h.habahiro) {
			r := smp.rounded()
			if r < 0 || r > 6 {
				return nil, fmt.Errorf("Bezier lane %g outside 0..6", smp.lane)
			}
			name := "slide_a"
			if smp.group == 2 {
				name = "slide_b"
			}
			if d := smp.diff(); d != 0 {
				dir := "RS"
				if d < 0 {
					dir, d = "LS", -d
				}
				name = fmt.Sprintf("%s_%s%02d", name, dir, d)
			}
			cells = append(cells, bmsCell{smp.pos, name})
			ccs = append(ccs, bmsLaneCC[r])
		}
		sorted, err := sortGroup(rawList, fam)
		if err != nil {
			return nil, err
		}
		var ser []*bezNote
		for _, n := range sorted {
			if !isControlName(n.name) {
				ser = append(ser, n)
			}
		}
		return serialize(ser, cells, ccs), nil
	}
	la, err := generate(ga, rawA, "a")
	if err != nil {
		return nil, err
	}
	lb, err := generate(gb, rawB, "b")
	if err != nil {
		return nil, err
	}
	out := serialize(def, nil, nil)
	out = append(out, la...)
	return append(out, lb...), nil
}

// ---------------------------------------------------------------- material set

type bmsParsed struct {
	header *bmsHeader
	notes  []*bmsNote
	bpm    []bmsBPM
}

type bmsBPM struct {
	pos   int
	value float64
}

func gcd(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

func parseBMS(data []byte) (*bmsParsed, error) {
	lines := bmsLines(data)
	h := parseBMSHeader(lines)
	type tk struct{ button, pos int }
	table := map[tk]*bmsNote{}
	var noteOrder []*bmsNote
	bpmCmds := map[int]float64{}
	type ek struct{ bar, button int }
	entries := map[ek]int{}
	perBar := map[int]int{}
	entry := func(bar, button int) int {
		k := ek{bar, button}
		if v, ok := entries[k]; ok {
			return v
		}
		entries[k] = perBar[bar]
		perBar[bar]++
		return entries[k]
	}
	scores := bmsScoreLines(lines)
	for _, sl := range scores {
		if sl.cc != 3 && sl.cc != 8 {
			continue
		}
		n := len(sl.value) / 2
		for i := 0; i < n; i++ {
			key := sl.value[2*i : 2*i+2]
			if key == "00" {
				continue
			}
			pos := bmsUnitsPerBar*i/n + bmsUnitsPerBar*sl.bar
			var v float64
			if sl.cc == 3 {
				x, err := strconv.ParseInt(key, 16, 64)
				if err != nil {
					continue
				}
				v = float64(x)
			} else if t, ok := h.bpmTable[strings.ToUpper(key)]; ok {
				v = t
			} else {
				continue
			}
			if _, ok := bpmCmds[pos]; !ok {
				bpmCmds[pos] = v
			}
		}
	}
	cells, err := bezierConvert(lines, h)
	if err != nil {
		return nil, err
	}
	if cells == nil {
		for _, sl := range scores {
			n := len(sl.value) / 2
			line := bmsConvLine{bar: sl.bar, cc: sl.cc}
			for i := 0; i < n; i++ {
				if key := sl.value[2*i : 2*i+2]; key != "00" {
					line.cells = append(line.cells, bmsCell{bmsUnitsPerBar*i/n + bmsUnitsPerBar*sl.bar, h.wav[key]})
				}
			}
			cells = append(cells, line)
		}
	}
	for _, line := range cells {
		if line.cc >= 1 && line.cc <= 9 {
			continue
		}
		b := bmsButton(line.cc, h.shift)
		if b < 0 {
			continue
		}
		e := entry(line.bar, b) // createBarData creates the (bar, button) entry per line
		for _, c := range line.cells {
			note := newBMSNote(c.pos, line.bar, line.cc, c.sound, h.shift)
			note.entry = e
			k := tk{note.button, note.pos}
			if _, ok := table[k]; !ok { // first one of a button and position wins
				table[k] = note
				noteOrder = append(noteOrder, note)
			}
		}
	}
	notes := noteOrder
	sort.SliceStable(notes, func(i, j int) bool {
		a, b := notes[i], notes[j]
		if a.pos != b.pos {
			return a.pos < b.pos
		}
		if a.button != b.button {
			return a.button < b.button
		}
		return a.cc < b.cc
	})
	var bpm []bmsBPM
	for pos, v := range bpmCmds {
		bpm = append(bpm, bmsBPM{pos, v})
	}
	sort.Slice(bpm, func(i, j int) bool { return bpm[i].pos < bpm[j].pos })
	return &bmsParsed{h, notes, bpm}, nil
}

// ---------------------------------------------------------------- structure

type bmsDirGroup struct {
	pos, game int
	members   []*bmsNote
}

func inSet(v int, set ...int) bool {
	for _, s := range set {
		if v == s {
			return true
		}
	}
	return false
}

var bmsSlideEnds = []int{6, 7, 8, 9, 14, 15, 16, 17}

func buildBMS(p *bmsParsed) []bmsDirGroup {
	notes := p.notes
	// Long pairs per button, chronological
	perButton := map[int][]*bmsNote{}
	var buttons []int
	for _, n := range notes {
		if inSet(n.game, 1, 3, 12, 13) {
			if _, ok := perButton[n.button]; !ok {
				buttons = append(buttons, n.button)
			}
			perButton[n.button] = append(perButton[n.button], n)
		}
	}
	for _, b := range buttons {
		lst := perButton[b]
		for i := 0; i+1 < len(lst); i += 2 {
			lst[i].role, lst[i+1].role, lst[i].tail = "long_head", "long_tail", lst[i+1]
		}
		if len(lst)%2 == 1 {
			lst[len(lst)-1].role = "long_unpaired"
		}
	}
	// Slide families: position order, ties in reverse (bar, button) entry order
	for _, fam := range [][]int{{4, 6, 8, 14, 15}, {5, 7, 9, 16, 17}} {
		var fl []*bmsNote
		for _, n := range notes {
			if inSet(n.game, fam...) {
				fl = append(fl, n)
			}
		}
		sort.SliceStable(fl, func(i, j int) bool {
			if fl[i].pos != fl[j].pos {
				return fl[i].pos < fl[j].pos
			}
			return fl[i].entry > fl[j].entry
		})
		var head *bmsNote
		for i, n := range fl {
			switch {
			case head == nil:
				head, n.role = n, "slide_head"
			case p.header.habahiro && n.pos == head.pos:
				head.buttons = append(head.buttons, n.button)
				n.combined = true
			default:
				var same *bmsNote
				if p.header.habahiro {
					for _, x := range head.nodes {
						if x.pos == n.pos {
							same = x
							break
						}
					}
				}
				if same != nil {
					same.buttons = append(same.buttons, n.button)
					n.combined = true
				} else {
					n.role = "slide_node"
					head.nodes = append(head.nodes, n)
				}
			}
			if inSet(n.game, bmsSlideEnds...) && !(i+1 < len(fl) && fl[i+1].game == n.game) {
				head = nil
			}
		}
	}
	// batches per position
	batchIndex := map[int]int{}
	var batches [][]*bmsNote
	var batchPos []int
	for _, n := range notes {
		i, ok := batchIndex[n.pos]
		if !ok {
			i = len(batches)
			batchIndex[n.pos] = i
			batches = append(batches, nil)
			batchPos = append(batchPos, n.pos)
		}
		batches[i] = append(batches[i], n)
	}
	// HABAHIRO wide-note combine
	if p.header.habahiro {
		for _, lst := range batches {
			sort.SliceStable(lst, func(i, j int) bool { return lst[i].button < lst[j].button })
			var run []*bmsNote
			closeRun := func() {
				if len(run) == 0 {
					return
				}
				centre := (run[0].button + run[len(run)-1].button) / 2
				var rep *bmsNote
				for _, x := range lst {
					if x.button == centre {
						rep = x
						break
					}
				}
				if rep == nil {
					return
				}
				for _, x := range run {
					if x != rep {
						rep.buttons = append(rep.buttons, x.button)
						if x.vdir != 0 {
							rep.vdir = x.vdir
						}
						if x.vdist != 0 {
							rep.vdist = x.vdist
						}
						if x.tail != nil && rep.tail != nil {
							rep.tail.buttons = append(rep.tail.buttons, x.tail.button)
						}
						if x.add == 2 && rep.add != 2 {
							rep.add = 2
						}
					}
					x.combined = true
				}
				rep.combined = false
			}
			for _, x := range lst {
				if (x.game >= 4 && x.game < 26) || x.combined {
					closeRun()
					run = nil
					continue
				}
				if x.role == "long_tail" {
					continue
				}
				if len(run) > 0 && x.game == run[len(run)-1].game && x.button == run[len(run)-1].button+1 {
					run = append(run, x)
				} else {
					closeRun()
					run = []*bmsNote{x}
				}
			}
			closeRun()
		}
	}
	// directional groups and Adds, in position order
	order := make([]int, len(batches))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return batchPos[order[a]] < batchPos[order[b]] })
	var dirs []bmsDirGroup
	for _, bi := range order {
		pos, lst := batchPos[bi], batches[bi]
		var ds []*bmsNote
		for _, n := range lst {
			if (n.game == 10 || n.game == 11) && !n.combined {
				ds = append(ds, n)
			}
		}
		sort.SliceStable(ds, func(i, j int) bool { return ds[i].button < ds[j].button })
		for _, n := range ds {
			if l := len(dirs); l > 0 && dirs[l-1].pos == pos && dirs[l-1].game == n.game &&
				dirs[l-1].members[len(dirs[l-1].members)-1].button+1 == n.button {
				dirs[l-1].members = append(dirs[l-1].members, n)
			} else {
				dirs = append(dirs, bmsDirGroup{pos, n.game, []*bmsNote{n}})
			}
		}
		for _, ae := range []struct {
			add  int
			ends []int
		}{{25, []int{14, 15, 16, 17}}, {24, []int{12, 13}}} {
			var adds, ends []*bmsNote
			for _, n := range lst {
				if n.game == ae.add {
					adds = append(adds, n)
				} else if inSet(n.game, ae.ends...) {
					ends = append(ends, n)
				}
			}
			for _, e := range ends {
				step := 1
				if inSet(e.game, 12, 14, 16) {
					step = -1
				}
				for b := e.button + step; ; b += step {
					found := -1
					for k, a := range adds {
						if a.button == b {
							found = k
							break
						}
					}
					if found < 0 {
						break
					}
					e.adds = append(e.adds, adds[found])
					adds = append(adds[:found], adds[found+1:]...)
				}
			}
			for _, a := range adds {
				a.role = "orphan_add"
			}
		}
	}
	return dirs
}

// ---------------------------------------------------------------- Garupa emission

func bmsBeat(pos int) float64 { return float64(pos) / bmsUnitsPerBeat }

func bmsLaneSpan(n *bmsNote) (int, int, error) {
	bs := append([]int(nil), n.buttons...)
	sort.Ints(bs)
	var u []int
	for _, b := range bs {
		if len(u) == 0 || u[len(u)-1] != b {
			u = append(u, b)
		}
	}
	for i := range u {
		if u[i] != u[0]+i {
			return 0, 0, fmt.Errorf("non-contiguous buttons %v at %d", u, n.pos)
		}
	}
	return u[0], len(u), nil
}

type garupaItem = map[string]any

// bmsCentre is a non-Directional note's Garupa JSON lane: the centre of the
// width lanes from first.
func bmsCentre(first float64, width int) float64 { return first + float64(width-1)/2 }

func bmsSimple(kind string, n *bmsNote) (garupaItem, error) {
	l, w, err := bmsLaneSpan(n)
	if err != nil {
		return nil, err
	}
	return garupaItem{"type": kind, "beat": bmsBeat(n.pos), "lane": bmsCentre(float64(l), w), "width": w}, nil
}

// bmsNodeJSON is one Slide / Long connection: only after-nodes take the
// invisibility and the virtual lane (NoteSlideAfter); a head is a visible
// front, a visible node sits on its button. A directional end spans its Add
// lanes (Slide and Long multiple directional ends alike).
func bmsNodeJSON(n *bmsNote, head bool) (garupaItem, error) {
	l, w, err := bmsLaneSpan(n)
	if err != nil {
		return nil, err
	}
	g := n.game
	switch {
	case g >= 12 && g <= 17:
		dir := "Right"
		if inSet(g, 12, 14, 16) {
			dir = "Left"
		}
		return garupaItem{"type": "Directional", "beat": bmsBeat(n.pos), "lane": l, "width": 1 + len(n.adds), "direction": dir}, nil
	case inSet(g, 3, 8, 9):
		return garupaItem{"type": "Flick", "beat": bmsBeat(n.pos), "lane": bmsCentre(float64(l), w), "width": w}, nil
	case n.invisible && !head:
		sign := 0
		switch n.vdir {
		case 1:
			sign = -1
		case 2:
			sign = 1
		}
		return garupaItem{"type": "Hidden", "beat": bmsBeat(n.pos), "lane": bmsCentre(float64(100*l+sign*n.vdist)/100, w), "width": w}, nil
	}
	kind := "Single"
	if n.add == 2 {
		kind = "Skill"
	}
	return garupaItem{"type": kind, "beat": bmsBeat(n.pos), "lane": bmsCentre(float64(l), w), "width": w}, nil
}

type bmsKeyed struct {
	pos, button, cc int
	fam             string // "A" / "B" for non-long Slides
	item            garupaItem
}

// BMSToGarupaJSON converts an official BMS chart into a Garupa JSON chart;
// warnings name notes the conversion leaves out (unpaired Long notes,
// single-node or unterminated Slides, unhandled sound values).
func BMSToGarupaJSON(data []byte) ([]byte, []string, error) {
	p, err := parseBMS(data)
	if err != nil {
		return nil, nil, err
	}
	dirs := buildBMS(p)
	var items []bmsKeyed
	var warnings []string
	if p.header.habahiro {
		items = append(items, bmsKeyed{pos: -2, item: garupaItem{"type": "Header", "data": "#HABAHIRO"}})
	}
	if p.header.startBPM == nil {
		return nil, nil, fmt.Errorf("no #BPM header")
	}
	items = append(items, bmsKeyed{pos: -1, item: garupaItem{"type": "BPM", "beat": 0.0, "value": *p.header.startBPM}})
	for _, b := range p.bpm {
		items = append(items, bmsKeyed{pos: b.pos, button: -1, item: garupaItem{"type": "BPM", "beat": bmsBeat(b.pos), "value": b.value}})
	}
	laneChange := -1
	for _, n := range p.notes {
		if n.combined {
			continue
		}
		minB := n.buttons[0]
		for _, b := range n.buttons {
			minB = min(minB, b)
		}
		key := bmsKeyed{pos: n.pos, button: minB, cc: n.cc}
		if p.header.habahiro && n.add == 4 {
			laneChange = n.pos
		}
		switch {
		case n.role == "long_head":
			kind := "Single"
			if n.add == 2 {
				kind = "Skill"
			}
			head, err := bmsSimple(kind, n)
			if err != nil {
				return nil, nil, err
			}
			tail, err := bmsNodeJSON(n.tail, false)
			if err != nil {
				return nil, nil, err
			}
			if tail["type"] != "Directional" {
				tail["lane"], tail["width"] = head["lane"], head["width"]
			}
			if tail["type"] == "Directional" && head["width"].(int) > 1 {
				// a wide Long with a directional end: Garupa's Long needs a
				// one-lane Directional tail, so it becomes a plain Slide
				w := head["width"].(int)
				first := head["lane"].(float64) - float64(w-1)/2
				tail["width"] = w
				if tail["direction"] == "Left" {
					tail["lane"] = first + float64(w-1)
				} else {
					tail["lane"] = first
				}
				warnings = append(warnings, fmt.Sprintf("wide Long with a directional tail at beat %g emitted as a Slide", bmsBeat(n.tail.pos)))
				key.fam = "A"
				key.item = garupaItem{"type": "Slide", "connections": []garupaItem{head, tail}}
				items = append(items, key)
				continue
			}
			key.item = garupaItem{"type": "Slide", "long": true, "connections": []garupaItem{head, tail}}
			items = append(items, key)
		case n.role == "slide_head":
			first, err := bmsNodeJSON(n, true)
			if err != nil {
				return nil, nil, err
			}
			conns := []garupaItem{first}
			for _, x := range n.nodes {
				c, err := bmsNodeJSON(x, false)
				if err != nil {
					return nil, nil, err
				}
				conns = append(conns, c)
			}
			if len(conns) < 2 {
				warnings = append(warnings, fmt.Sprintf("single-node Slide at beat %g dropped", bmsBeat(n.pos)))
				continue
			}
			if !inSet(n.nodes[len(n.nodes)-1].game, bmsSlideEnds...) {
				warnings = append(warnings, fmt.Sprintf("unterminated Slide at beat %g", bmsBeat(n.pos)))
			}
			key.fam = "B"
			if inSet(n.game, 4, 6, 8, 14, 15) {
				key.fam = "A"
			}
			key.item = garupaItem{"type": "Slide", "connections": conns}
			items = append(items, key)
		case n.role == "long_tail" || n.role == "slide_node" || n.role == "orphan_add":
		case n.role == "long_unpaired":
			warnings = append(warnings, fmt.Sprintf("unpaired Long note at beat %g dropped", bmsBeat(n.pos)))
		case (n.game == 0 || n.game == 2) && (n.front == 0 || n.front == 2):
			kind := "Single"
			switch {
			case n.game == 2:
				kind = "Flick"
			case n.add == 2:
				kind = "Skill"
			}
			it, err := bmsSimple(kind, n)
			if err != nil {
				return nil, nil, err
			}
			key.item = it
			items = append(items, key)
		case inSet(n.game, 10, 11, 24, 25, 4, 5) || inSet(n.game, bmsSlideEnds...):
		default:
			warnings = append(warnings, fmt.Sprintf("unhandled note %q (type %d) at beat %g", n.sound, n.game, bmsBeat(n.pos)))
		}
	}
	for _, d := range dirs {
		minB, maxB := d.members[0].button, d.members[0].button
		for _, m := range d.members {
			minB, maxB = min(minB, m.button), max(maxB, m.button)
		}
		dir, lane := "Right", minB
		if d.game == 10 {
			dir, lane = "Left", maxB
		}
		items = append(items, bmsKeyed{pos: d.pos, button: minB, cc: d.members[0].cc,
			item: garupaItem{"type": "Directional", "beat": bmsBeat(d.pos), "lane": lane, "width": len(d.members), "direction": dir}})
	}
	if laneChange >= 0 {
		items = append(items, bmsKeyed{pos: laneChange, button: 99, item: garupaItem{"type": "System", "beat": bmsBeat(laneChange), "data": "#LANE_CHANGE"}})
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.pos != b.pos {
			return a.pos < b.pos
		}
		if a.button != b.button {
			return a.button < b.button
		}
		return a.cc < b.cc
	})
	// Slide-family parity: Garupa assigns A/B by the ordinal of the non-long
	// Slides (even = A); refill their slots alternately from the A and B
	// queues, chronological inside each
	var slots []int
	var qa, qb []bmsKeyed
	for i, it := range items {
		if it.item["type"] == "Slide" && it.item["long"] == nil {
			slots = append(slots, i)
			if it.fam == "A" {
				qa = append(qa, it)
			} else {
				qb = append(qb, it)
			}
		}
	}
	for k, i := range slots {
		wantA := k%2 == 0
		if (wantA && len(qa) > 0) || len(qb) == 0 {
			items[i], qa = qa[0], qa[1:]
		} else {
			items[i], qb = qb[0], qb[1:]
		}
	}
	out := make([]garupaItem, len(items))
	for i, it := range items {
		out[i] = it.item
	}
	data, err = json.Marshal(out)
	return data, warnings, err
}
