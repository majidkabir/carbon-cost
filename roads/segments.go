package roads

import (
	"fmt"
	"math"
	"strings"
)

// Denmark's vejafgift charges the listed length of each road segment of
// the law's annex 1 a truck enters (Lov om vejafgift § 4 stk. 2): not
// one it only crosses (stk. 4), and one entered again with no other
// entered in between counts once (stk. 5). The data has each segment's
// lines (tools/roads/dkseg.py).

// SegMatchM is how close a route point must be to a segment's line to
// count as on it (OpenStreetMap's ways and Sootcase's route; the lines
// are simplified to 5 m).
const SegMatchM = 25

// stepM is how finely a route is walked along its lines.
const stepM = 10

// enterM is how far a route must run along a segment to have entered it
// (half the segment where it is shorter): less is crossing it or
// turning at its end.
const enterM = 30

// parallel is the least |cos| of the angle between the route and a
// segment's line for the route to run along it, not across.
const parallel = 0.8

// SegKm is what a route enters of a country's toll segments.
type SegKm struct {
	// Tolled is the listed km of the segments entered, each entry once;
	// Zone the part of it in environmental zones.
	Tolled, Zone float64
	// Entered is the number of entries; Driven the route km along them;
	// Route all the stretches' km.
	Entered       int
	Driven, Route float64
	// Segs are the segments entered, each once, in the order first
	// entered.
	Segs []TollSeg
}

// TollSeg is a toll segment a route entered: its ID in the law (where the
// data has them), its listed km, whether the law puts it in an
// environmental zone, how many times it counted and its lines, each
// [lon, lat] points.
type TollSeg struct {
	ID    string         `json:"id,omitempty"`
	Km    float64        `json:"km"`
	Zone  bool           `json:"zone,omitempty"`
	Count int            `json:"count"`
	Lines [][][2]float64 `json:"lines"`
}

type segPiece struct {
	a, b pt
	id   int32
	// dir: the segment counts only driven from a to b (one of two listed
	// between the same ends, one per direction).
	dir bool
}

type segGrid struct {
	cells map[[2]int32][]segPiece
	m     []float64
	zone  []bool
	ids   []string
	// lines are the lines, lineOf each segment's.
	lines  [][]int32
	lineOf [][]int
}

func newSegGrid(lines [][]int32, of, dir []int, m []float64, zone []int, ids []string) (*segGrid, error) {
	if len(lines) != len(of) || len(zone) != len(m) || (dir != nil && len(dir) != len(lines)) || (ids != nil && len(ids) != len(m)) {
		return nil, fmt.Errorf("toll segments: %d lines, %d seg_of, %d seg_dir, %d seg_m, %d seg_zone, %d seg_id", len(lines), len(of), len(dir), len(m), len(zone), len(ids))
	}
	g := &segGrid{cells: map[[2]int32][]segPiece{}, m: m, zone: make([]bool, len(m)), ids: ids, lines: lines, lineOf: make([][]int, len(m))}
	for i, z := range zone {
		g.zone[i] = z == 1
	}
	for j, l := range lines {
		if of[j] < 0 || of[j] >= len(m) {
			return nil, fmt.Errorf("toll segments: line %d of segment %d", j, of[j])
		}
		g.lineOf[of[j]] = append(g.lineOf[of[j]], j)
		for i := 0; i+3 < len(l); i += 2 {
			s := segPiece{a: pt{l[i], l[i+1]}, b: pt{l[i+2], l[i+3]}, id: int32(of[j]), dir: dir != nil && dir[j] == 1}
			a, b := s.a.deg(), s.b.deg()
			k1, k2 := key(math.Min(a[0], b[0]), math.Min(a[1], b[1])), key(math.Max(a[0], b[0]), math.Max(a[1], b[1]))
			for x := k1[0]; x <= k2[0]; x++ {
				for y := k1[1]; y <= k2[1]; y++ {
					g.cells[[2]int32{x, y}] = append(g.cells[[2]int32{x, y}], s)
				}
			}
		}
	}
	return g, nil
}

// Segmented is whether the country's toll charges its law's segments
// (Segments) rather than km by road class (Classify).
func (ix *Index) Segmented(country string) bool {
	return ix != nil && ix.segs[strings.ToUpper(country)] != nil
}

// along is the segment the step p->q runs along: the nearest whose line
// is within SegMatchM of both ends, parallel to the step (the same way
// for a line that counts one way only) and beside its middle (not beyond
// the line's ends); -1 none.
func (g *segGrid) along(p, q [2]float64) int32 {
	mid := [2]float64{(p[0] + q[0]) / 2, (p[1] + q[1]) / 2}
	k := key(mid[0], mid[1])
	cos := math.Cos(mid[1] * math.Pi / 180)
	sx, sy := (q[0]-p[0])*cos, q[1]-p[1]
	sl := math.Hypot(sx, sy)
	best, bestD := int32(-1), math.Inf(1)
	for dx := int32(-1); dx <= 1; dx++ {
		for dy := int32(-1); dy <= 1; dy++ {
			for _, s := range g.cells[[2]int32{k[0] + dx, k[1] + dy}] {
				a, b := s.a.deg(), s.b.deg()
				dp, dq := distM(p, a, b), distM(q, a, b)
				if dp > SegMatchM || dq > SegMatchM {
					continue
				}
				lx, ly := (b[0]-a[0])*cos, b[1]-a[1]
				ll := math.Hypot(lx, ly)
				if sl > 0 && ll > 0 {
					c := (sx*lx + sy*ly) / (sl * ll)
					// Across it, or against a line that counts one way only.
					if math.Abs(c) < parallel || (s.dir && c < 0) {
						continue
					}
				}
				// Beyond the line's ends: up to the segment or past it,
				// not on it.
				if ll > 0 {
					if t := ((mid[0]-a[0])*cos*lx + (mid[1]-a[1])*ly) / (ll * ll); t < 0 || t > 1 {
						continue
					}
				}
				if d := dp + dq; d < bestD {
					best, bestD = s.id, d
				}
			}
		}
	}
	return best
}

// Segments gives the toll segments a country's stretches of route enter
// (each stretch consecutive [lon, lat] points, in the order driven). A
// segment is entered where the route runs along it without a break for
// enterM (half of it if shorter); entered again with no other segment
// entered in between, it counts once (§ 4 stk. 5), across stretches too.
func (ix *Index) Segments(country string, parts [][][2]float64) (SegKm, bool) {
	return ix.SegmentsTimed(country, parts, nil)
}

// SegmentsTimed is Segments with the hours elapsed at each point
// (hours(part, f): f the share of the stretch's km driven), so that a
// segment entered again 24 hours or more after it last counted counts
// again (§ 4 stk. 5: once only "inden for 24 timer"). hours nil: never.
func (ix *Index) SegmentsTimed(country string, parts [][][2]float64, hours func(part int, f float64) float64) (SegKm, bool) {
	var k SegKm
	if !ix.Segmented(country) {
		return k, false
	}
	g := ix.segs[strings.ToUpper(country)]
	last, lastH := int32(-1), 0.0 // the segment last entered, and when it counted
	run, runM := int32(-1), 0.0
	at := map[int32]int{} // each segment entered: its place in k.Segs
	enter := func(id int32, h float64) {
		if id == last && (hours == nil || h-lastH < 24) {
			return
		}
		last, lastH = id, h
		if i, ok := at[id]; ok {
			k.Segs[i].Count++
		} else {
			at[id] = len(k.Segs)
			k.Segs = append(k.Segs, g.seg(id))
		}
		k.Entered++
		k.Tolled += g.m[id] / 1000
		if g.zone[id] {
			k.Zone += g.m[id] / 1000
		}
	}
	for pi, pts := range parts {
		// The km along the stretch at each point, for the hours.
		cum := make([]float64, len(pts))
		for i := 1; i < len(pts); i++ {
			cum[i] = cum[i-1] + haversine(pts[i-1], pts[i])
		}
		hAt := func(km float64) float64 {
			if hours == nil {
				return 0
			}
			if total := cum[len(cum)-1]; total > 0 {
				return hours(pi, km/total)
			}
			return hours(pi, 0)
		}
		for i := 1; i < len(pts); i++ {
			a, b := pts[i-1], pts[i]
			d := haversine(a, b) * 1000
			k.Route += d / 1000
			n := int(math.Ceil(d / stepM))
			for j := 0; j < n; j++ {
				t0, t1 := float64(j)/float64(n), float64(j+1)/float64(n)
				p := [2]float64{a[0] + t0*(b[0]-a[0]), a[1] + t0*(b[1]-a[1])}
				q := [2]float64{a[0] + t1*(b[0]-a[0]), a[1] + t1*(b[1]-a[1])}
				step := d / float64(n)
				id := g.along(p, q)
				if id < 0 {
					// Off the segments: a run along one starts again.
					run = -1
					continue
				}
				k.Driven += step / 1000
				if id != run {
					run, runM = id, 0
				}
				runM += step
				if runM >= math.Min(enterM, g.m[id]/2) {
					enter(id, hAt(cum[i-1]+t1*(cum[i]-cum[i-1])))
				}
			}
		}
	}
	return k, true
}

// seg is segment id as entered once.
func (g *segGrid) seg(id int32) TollSeg {
	t := TollSeg{Km: g.m[id] / 1000, Zone: g.zone[id], Count: 1}
	if g.ids != nil {
		t.ID = g.ids[id]
	}
	for _, j := range g.lineOf[id] {
		l := g.lines[j]
		pts := make([][2]float64, 0, len(l)/2)
		for i := 0; i+1 < len(l); i += 2 {
			pts = append(pts, pt{l[i], l[i+1]}.deg())
		}
		t.Lines = append(t.Lines, pts)
	}
	return t
}
