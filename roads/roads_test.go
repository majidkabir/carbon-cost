package roads

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

func gz(t *testing.T, s string) []byte {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	w.Write([]byte(s))
	w.Close()
	return b.Bytes()
}

// A motorway along latitude 50.0 from lon 14.0 to 14.1, and a national
// road along latitude 50.01.
func TestClassify(t *testing.T) {
	fsys := fstest.MapFS{"data/cz.json.gz": {Data: gz(t, `{"country":"cz","mw":[[1400000,5000000,1410000,5000000]],"nat":[[1400000,5001000,1410000,5001000]]}`)}}
	ix, err := load(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if !ix.Has("CZ") || ix.Has("PL") {
		t.Fatal("Has")
	}
	pts := [][2]float64{
		{14.00, 50.0001}, {14.02, 50.0002}, {14.04, 49.9998}, // motorway, 20 m off
		{14.05, 50.0100}, {14.07, 50.0100}, // national road
		{14.08, 50.0300}, {14.09, 50.0300}, // local
	}
	k, ok := ix.Classify("CZ", pts)
	if !ok {
		t.Fatal("not classified")
	}
	// 2 motorway segments (~2.9 km), mw->nat and nat->nat national,
	// nat->local and local->local local.
	if k.Motorway < 2.8 || k.Motorway > 3.0 || k.National < 2.5 || k.National > 3.0 || k.Local < 2.0 || k.Local > 3.6 {
		t.Errorf("%+v", k)
	}
	if _, ok := ix.Classify("PL", pts); ok {
		t.Error("PL classified")
	}
}

func TestDefault(t *testing.T) {
	ix, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"CZ", "PL", "BG", "SK", "HU", "RO"} {
		if !ix.Has(c) {
			t.Errorf("no ways for %s", c)
		}
	}
}

// Km counted as local but within NearM of a tolled road are uncertain;
// the extract date is read from the file.
func TestUncertain(t *testing.T) {
	fsys := fstest.MapFS{"data/cz.json.gz": {Data: gz(t, `{"country":"cz","osm_extract":"2026-11-08","mw":[[1400000,5000000,1410000,5000000]],"nat":[]}`)}}
	ix, err := load(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if ix.Extract("CZ") != "2026-11-08" || ix.Extract("PL") != "" {
		t.Errorf("extract %q", ix.Extract("CZ"))
	}
	near, _ := ix.Classify("CZ", [][2]float64{{14.01, 50.0009}, {14.05, 50.0009}}) // 100 m off
	far, _ := ix.Classify("CZ", [][2]float64{{14.01, 50.005}, {14.05, 50.005}})    // 550 m off
	if near.Motorway != 0 || near.Uncertain < 2.8 || near.Uncertain != near.Local {
		t.Errorf("near %+v", near)
	}
	if far.Uncertain != 0 || far.Local < 2.8 {
		t.Errorf("far %+v", far)
	}
}

// Poland's concession motorways (A4 Katowice-Kraków, A2 Świecko-Konin, A1
// Rusocin-Toruń) aren't e-TOLL roads: their km aren't motorway km; the A4
// west of Katowice, the A2 east of Konin and the A1 south of Toruń are.
func TestPolandConcessionsLeftOut(t *testing.T) {
	ix, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		path [][2]float64
		mw   bool
	}{
		{"A4 Katowice-Kraków", [][2]float64{{19.48345, 50.12809}, {19.47637, 50.13268}, {19.47233, 50.13496}}, false},
		{"A2 Świecko-Konin", [][2]float64{{15.27033, 52.29541}, {15.27331, 52.29486}, {15.2763, 52.29454}}, false},
		{"A1 Rusocin-Toruń", [][2]float64{{18.62772, 53.83807}, {18.6267, 53.84388}, {18.62644, 53.84677}}, false},
		{"A4 west of Katowice", [][2]float64{{18.9038, 50.24821}, {18.89984, 50.24755}, {18.89749, 50.24734}}, true},
		{"A2 east of Konin", [][2]float64{{18.76627, 52.09968}, {18.76127, 52.10162}, {18.75713, 52.10342}}, true},
		{"A1 south of Toruń", [][2]float64{{18.75001, 52.87431}, {18.74677, 52.87717}, {18.73947, 52.88279}}, true},
	} {
		k, _ := ix.Classify("PL", c.path)
		if (k.Motorway > 0) != c.mw {
			t.Errorf("%s: %+v, want motorway km %v", c.name, k, c.mw)
		}
	}
}

// The data names the stretches it leaves out, for the road-class note.
func TestPolandLeftOutNamed(t *testing.T) {
	ix, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(ix.LeftOut("PL"), "; ")
	for _, want := range []string{"A1 Rusocin-Toruń", "A2 Świecko-Konin", "A4 Katowice-Kraków"} {
		if !strings.Contains(got, want) {
			t.Errorf("PL left out %q, want %s", got, want)
		}
	}
	if l := ix.LeftOut("CZ"); len(l) != 0 {
		t.Errorf("CZ left out %v", l)
	}
}

// Budapest's main roads aren't in annex 1 of 25/2013 NFM: Kerepesi út
// (road 3) from Baross tér to Örs vezér tere is local, untolled road.
func TestBudapestNotTolled(t *testing.T) {
	ix, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	var pts [][2]float64
	for i := 0; i <= 44; i++ {
		f := float64(i) / 44
		pts = append(pts, [2]float64{19.07916 + f*(19.14071-19.07916), 47.49948 + f*(47.50366-47.49948)})
	}
	k, _ := ix.Classify("HU", pts)
	if k.Motorway+k.National > 0.1 {
		t.Errorf("Kerepesi út: %+v", k)
	}
}

// Road 21 Hatvan–Salgótarján, 2x2, where OSM's toll-section relations
// lack 21u7k310m–21u11k1015m (7+310–14+263) and annex 1 runs on between
// 21u6k640m and 21u14k263m: tolled main road, not local.
func TestHungaryDualCarriagewayGap(t *testing.T) {
	ix, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	k, _ := ix.Classify("HU", [][2]float64{{19.66316, 47.73772}, {19.66294, 47.74044}, {19.66304, 47.74258}, {19.66424, 47.75065}, {19.66544, 47.75871}})
	if k.National < 2 || k.Local > 0.2 {
		t.Errorf("road 21 at 47.74-47.76 N: %+v", k)
	}
}

// Czechia tolls the class I roads of annex 2 of vyhláška č. 470/2012 Sb.,
// where the toll operator's map draws them: I/3 Mirošovice–Mezno is
// tolled; I/2 and I/9, which the annex doesn't list, aren't; the old I/55
// Přerov–Hulín, class II road 655 in OpenStreetMap, the map still tolls
// as a class I road.
func TestCzechTolledClassI(t *testing.T) {
	ix, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		path   [][2]float64
		tolled bool
	}{
		{"I/3 Mirošovice-Mezno", [][2]float64{{14.66406, 49.74099}, {14.66273, 49.73988}, {14.66214, 49.73892}, {14.66185, 49.73801}}, true},
		{"II/655 Přerov-Hulín", [][2]float64{{17.45113, 49.33785}, {17.4487, 49.34039}, {17.44785, 49.34162}, {17.44703, 49.34382}, {17.44633, 49.3469}}, true},
		{"I/2 Kostelec", [][2]float64{{14.83848, 49.98847}, {14.83999, 49.98737}, {14.84194, 49.98636}, {14.84406, 49.98562}}, false},
		{"I/9 Mělník", [][2]float64{{14.48426, 50.19186}, {14.48473, 50.19292}, {14.48539, 50.19394}, {14.4865, 50.19512}}, false},
	} {
		k, _ := ix.Classify("CZ", c.path)
		if (k.National > 0 && k.Motorway == 0 && k.Local < 0.05) != c.tolled || (!c.tolled && k.Local < k.Total()-0.01) {
			t.Errorf("%s: %+v, want tolled class I %v", c.name, k, c.tolled)
		}
	}
}

// Bulgaria tolls its class I and II roads where the toll segments of the
// list run: I-1 through Kresna, between two segments, isn't tolled;
// II-99 Atia–Burgas, one of the listed class II roads, is.
func TestBulgariaTollSegments(t *testing.T) {
	ix, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	kresna, _ := ix.Classify("BG", [][2]float64{{23.15085, 41.72757}, {23.15061, 41.72648}, {23.15152, 41.72529}, {23.15291, 41.72392}})
	if kresna.Motorway+kresna.National > 0.05 {
		t.Errorf("I-1 in Kresna: %+v, want local", kresna)
	}
	road99, _ := ix.Classify("BG", [][2]float64{{27.56068, 42.43549}, {27.56245, 42.4377}, {27.56439, 42.44142}, {27.56578, 42.44275}, {27.56688, 42.44338}})
	if road99.National < 0.8 || road99.Local > 0.05 {
		t.Errorf("II-99 Atia-Burgas: %+v, want class I and II", road99)
	}
}

// Denmark's toll segments along latitude 55.7: A from lon 12.00 to 12.01
// (listed 630 m), B from 12.01 to 12.02 (listed 640 m, in an
// environmental zone), C north-south across A at 12.005 (listed 500 m),
// D a short one of 40 m north of B's end.
func TestSegments(t *testing.T) {
	fsys := fstest.MapFS{"data/dk.json.gz": {Data: gz(t, `{"country":"DK","mw":[],"nat":[],
		"segs":[[1200000,5570000,1201000,5570000],[1201000,5570000,1202000,5570000],[1200500,5569800,1200500,5570200],[1202000,5570000,1202000,5570036]],
		"seg_of":[0,1,2,3],"seg_m":[630,640,500,40],"seg_zone":[0,1,0,0]}`)}}
	ix, err := load(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if !ix.Segmented("dk") || ix.Segmented("DE") {
		t.Fatal("Segmented")
	}
	for _, c := range []struct {
		name         string
		parts        [][][2]float64
		tolled, zone float64
		entered      int
	}{
		// Along A and B, 10 m off their line: both, each by its listed length.
		{"along", [][][2]float64{{{11.999, 55.70009}, {12.02, 55.70009}}}, 1.27, 0.64, 2},
		// Across A (along C): only C.
		{"across", [][][2]float64{{{12.005, 55.6995}, {12.005, 55.7005}}}, 0.5, 0, 1},
		// 20 m of A from its end, then off it: not entered.
		{"short", [][][2]float64{{{12.0097, 55.7}, {12.01, 55.7}, {12.01, 55.69}}}, 0, 0, 0},
		// Out along A and back with no other in between, over two legs: once.
		{"back", [][][2]float64{{{12.001, 55.7}, {12.008, 55.7}}, {{12.008, 55.7}, {12.001, 55.7}}}, 0.63, 0, 1},
		// A, then B, then A again: A twice.
		{"again", [][][2]float64{{{12.002, 55.7}, {12.015, 55.7}, {12.002, 55.7}}}, 1.9, 0.64, 3},
		// The 40 m segment D driven whole (half of it is enough).
		{"tiny", [][][2]float64{{{12.02, 55.7}, {12.02, 55.70036}}}, 0.04, 0, 1},
		// Up to A's start along the street before it (lon 11.998-12.0),
		// turning there and back, twice: never on A (§ 4 stk. 4).
		{"approach", [][][2]float64{{{11.998, 55.7}, {11.99995, 55.7}, {11.99995, 55.699}}, {{11.99995, 55.699}, {11.99995, 55.7}, {11.998, 55.7}}}, 0, 0, 0},
		// Up to D's start from the south (along lat 55.6995-55.7 at lon
		// 12.02), turning east there: not on D, 40 m ahead.
		{"short ahead", [][][2]float64{{{12.02, 55.6995}, {12.02, 55.69999}, {12.021, 55.69999}}}, 0, 0, 0},
	} {
		k, ok := ix.Segments("DK", c.parts)
		if !ok || math.Abs(k.Tolled-c.tolled) > 1e-9 || math.Abs(k.Zone-c.zone) > 1e-9 || k.Entered != c.entered {
			t.Errorf("%s: %+v, want tolled %v zone %v entered %d", c.name, k, c.tolled, c.zone, c.entered)
		}
	}
	if _, ok := ix.Segments("CZ", nil); ok {
		t.Error("CZ has no segments")
	}
}

// The segments entered are listed once each, in the order first entered,
// with their law IDs, listed km, zone, times counted and lines.
func TestSegmentsListed(t *testing.T) {
	fsys := fstest.MapFS{"data/dk.json.gz": {Data: gz(t, `{"country":"DK","mw":[],"nat":[],
		"segs":[[1200000,5570000,1201000,5570000],[1201000,5570000,1202000,5570000],[1201000,5570010,1202000,5570010]],
		"seg_of":[0,1,1],"seg_m":[630,640],"seg_zone":[0,1],"seg_id":["101_1","101_2"]}`)}}
	ix, err := load(fsys)
	if err != nil {
		t.Fatal(err)
	}
	// A, then B, then A again: A counted twice, B once.
	k, _ := ix.Segments("DK", [][][2]float64{{{12.002, 55.7}, {12.015, 55.7}, {12.002, 55.7}}})
	want := []TollSeg{
		{ID: "101_1", Km: 0.63, Count: 2, Lines: [][][2]float64{{{12, 55.7}, {12.01, 55.7}}}},
		{ID: "101_2", Km: 0.64, Zone: true, Count: 1, Lines: [][][2]float64{{{12.01, 55.7}, {12.02, 55.7}}, {{12.01, 55.7001}, {12.02, 55.7001}}}},
	}
	if !reflect.DeepEqual(k.Segs, want) {
		t.Errorf("segments entered: %+v, want %+v", k.Segs, want)
	}
	// Data without IDs: none given; IDs not one per segment: refused.
	fsys["data/dk.json.gz"] = &fstest.MapFile{Data: gz(t, `{"country":"DK","mw":[],"nat":[],"segs":[[1200000,5570000,1201000,5570000]],"seg_of":[0],"seg_m":[630],"seg_zone":[0]}`)}
	if ix, err = load(fsys); err != nil {
		t.Fatal(err)
	}
	if k, _ := ix.Segments("DK", [][][2]float64{{{12.002, 55.7}, {12.009, 55.7}}}); len(k.Segs) != 1 || k.Segs[0].ID != "" {
		t.Errorf("no IDs: %+v", k.Segs)
	}
	fsys["data/dk.json.gz"] = &fstest.MapFile{Data: gz(t, `{"country":"DK","mw":[],"nat":[],"segs":[[1200000,5570000,1201000,5570000]],"seg_of":[0],"seg_m":[630],"seg_zone":[0],"seg_id":["a","b"]}`)}
	if _, err := load(fsys); err == nil {
		t.Error("two IDs for one segment: loaded")
	}
}

// The embedded Danish data: a route along a segment's own line enters
// it, for a sample of the annex's segments (every 97th line), and is
// charged its listed length.
func TestDenmarkData(t *testing.T) {
	ix, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	g := ix.segs["DK"]
	if g == nil || len(g.m) < 20000 {
		t.Fatal("no Danish segments")
	}
	r, err := data.Open("data/dk.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	zr, _ := gzip.NewReader(r)
	var d struct {
		Segs  [][]int32 `json:"segs"`
		SegOf []int     `json:"seg_of"`
	}
	if err := json.NewDecoder(zr).Decode(&d); err != nil {
		t.Fatal(err)
	}
	n, miss := 0, 0
	for j := 0; j < len(d.Segs); j += 97 {
		l, id := d.Segs[j], d.SegOf[j]
		var pts [][2]float64
		for i := 0; i+1 < len(l); i += 2 {
			pts = append(pts, [2]float64{float64(l[i]) / 1e5, float64(l[i+1]) / 1e5})
		}
		k, _ := ix.Segments("DK", [][][2]float64{pts})
		n++
		found := false
		// Its listed length is among what it is charged (a twin listed with
		// the same ends may be charged instead).
		if k.Entered >= 1 && k.Tolled >= g.m[id]/1000*0.5 {
			found = true
		}
		if !found {
			miss++
		}
	}
	if miss > n/50 {
		t.Errorf("%d of %d segments not entered along their own line", miss, n)
	}
}

// § 4 stk. 5 counts a segment entered again once only within 24 hours:
// along A, off it (no other segment), and along A again 23 hours after
// is one entry; 25 hours after, two.
func TestSegmentsWithin24Hours(t *testing.T) {
	fsys := fstest.MapFS{"data/dk.json.gz": {Data: gz(t, `{"country":"DK","mw":[],"nat":[],
		"segs":[[1200000,5570000,1201000,5570000]],"seg_of":[0],"seg_m":[630],"seg_zone":[0]}`)}}
	ix, err := load(fsys)
	if err != nil {
		t.Fatal(err)
	}
	parts := [][][2]float64{{{12.001, 55.7}, {12.008, 55.7}, {12.008, 55.69}}, {{12.008, 55.69}, {12.008, 55.7}, {12.001, 55.7}}}
	for _, c := range []struct {
		gap     float64
		entered int
	}{{23, 1}, {25, 2}} {
		// The first stretch at hour 0, the second gap hours later.
		k, _ := ix.SegmentsTimed("DK", parts, func(part int, f float64) float64 { return float64(part) * c.gap })
		if k.Entered != c.entered || math.Abs(k.Tolled-0.63*float64(c.entered)) > 1e-9 {
			t.Errorf("again after %v h: %+v, want %d entries", c.gap, k, c.entered)
		}
	}
}

// Two segments listed between the same ends, one per direction: a route
// eastbound is charged the eastbound one's length, westbound the other's.
func TestSegmentsByDirection(t *testing.T) {
	fsys := fstest.MapFS{"data/dk.json.gz": {Data: gz(t, `{"country":"DK","mw":[],"nat":[],
		"segs":[[1200000,5570000,1201000,5570000],[1201000,5570000,1200000,5570000]],"seg_of":[0,1],"seg_dir":[1,1],"seg_m":[630,640],"seg_zone":[0,1]}`)}}
	ix, err := load(fsys)
	if err != nil {
		t.Fatal(err)
	}
	east, _ := ix.Segments("DK", [][][2]float64{{{12.001, 55.7}, {12.009, 55.7}}})
	west, _ := ix.Segments("DK", [][][2]float64{{{12.009, 55.7}, {12.001, 55.7}}})
	if east.Tolled != 0.63 || east.Zone != 0 || west.Tolled != 0.64 || west.Zone != 0.64 || east.Entered != 1 || west.Entered != 1 {
		t.Errorf("east %+v, west %+v", east, west)
	}
}
