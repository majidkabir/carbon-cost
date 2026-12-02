package cost

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/majidkabir/carbon-cost/ferries"
	"github.com/majidkabir/carbon-cost/rates"
	"github.com/majidkabir/carbon-cost/sootcase"
	"github.com/majidkabir/carbon-cost/tariffs"
)

// TestFerryCorpus prices every ferry the tool knows, as Sootcase gives a
// leg (road, a ferry section, road; the ferry its only part), and holds
// each result to the fixed rules (2 December 2026: rules over all the
// data, not one example a review found):
//   - the ferry has a fare line or a fare missing (never neither);
//   - never a fare line and the crossing missing too ("no_table" or
//     "unpriced");
//   - one missing entry for the crossing at most.
//
// The ferries: each pair of ports a fare table prices (its first rows of
// each charge), on a day it is in force, and each crossing of ferries/data;
// with ferries/data and without, for a 40 t truck and a van.
func TestFerryCorpus(t *testing.T) {
	set := all(t)
	fd, err := ferries.Load()
	if err != nil {
		t.Fatal(err)
	}
	van := rates.Truck{MaxMassKg: 3500, Axles: 2, Euro: 6, CO2Class: 1}
	type piece struct {
		name string
		a, b rates.Place
		day  time.Time
	}
	var pieces []piece
	for _, ds := range set.All {
		if ferry := false; ds.Kind != tariffs.Crossings || !ds.Ext("ferry", &ferry) || !ferry {
			continue
		}
		day, _ := time.Parse(time.DateOnly, ds.ValidFrom)
		day = day.Add(12 * time.Hour)
		for i := range ds.Doc.Charges {
			ch := &ds.Doc.Charges[i]
			e, x := slices.Index(ch.Columns, "entry"), slices.Index(ch.Columns, "exit")
			if e < 0 || x < 0 {
				continue
			}
			seen := map[string]bool{}
			for _, r := range ch.Rows {
				en, _ := r[e].(string)
				ex, _ := r[x].(string)
				if en == "" || ex == "" || en == ex || seen[en+"|"+ex] || len(seen) >= 12 {
					continue
				}
				seen[en+"|"+ex] = true
				// (a crossing whose rows are all 0, free: no line, nothing
				// missing; Norway's free ferries)
				free := true
				for _, q := range ch.Rows {
					if a, _ := q[slices.Index(ch.Columns, "amount")].(string); q[e] == en && q[x] == ex && a != "0" {
						free = false
					}
				}
				oa, ob := ds.Object(en), ds.Object(ex)
				if free {
					continue
				}
				if oa == nil || ob == nil || len(pointsOf(oa)) == 0 || len(pointsOf(ob)) == 0 {
					continue
				}
				pieces = append(pieces, piece{fmt.Sprintf("%s %s-%s", ds.Name, oa.Name, ob.Name), pointsOf(oa)[0], pointsOf(ob)[0], day})
			}
		}
	}
	for _, c := range fd.Crossings {
		pieces = append(pieces, piece{"ferries/data " + c.Name, rates.Place{Lat: c.Terminals[0].Lat, Lon: c.Terminals[0].Lon}, rates.Place{Lat: c.Terminals[1].Lat, Lon: c.Terminals[1].Lon}, time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)})
	}
	if len(pieces) < 300 {
		t.Fatalf("only %d ferries", len(pieces))
	}
	// Exchange rates of the tables' currencies (any: the rules don't look at amounts).
	fx := map[string]float64{"GBP": 0.85, "NOK": 11.7, "SEK": 11.2, "DKK": 7.46, "PLN": 4.25, "ISK": 150, "CHF": 0.94, "HRK": 7.5, "TRY": 40, "ALL": 100, "RSD": 117, "BAM": 1.96, "MKD": 61.5, "HUF": 400, "CZK": 25, "RON": 5, "BGN": 1.96}
	failed := 0
	for _, p := range pieces {
		dLat, dLon := p.b.Lat-p.a.Lat, p.b.Lon-p.a.Lon
		in := [2]float64{p.a.Lon - 0.1*dLon, p.a.Lat - 0.1*dLat}
		out := [2]float64{p.b.Lon + 0.1*dLon, p.b.Lat + 0.1*dLat}
		path := [][2]float64{in, {p.a.Lon, p.a.Lat}, {p.b.Lon, p.b.Lat}, out}
		r1 := haversine(in[1], in[0], p.a.Lat, p.a.Lon)
		fk := haversine(p.a.Lat, p.a.Lon, p.b.Lat, p.b.Lon)
		r2 := haversine(p.b.Lat, p.b.Lon, out[1], out[0])
		if fk < 0.2 {
			continue
		}
		total := r1 + fk + r2
		leg := sootcase.LegResult{DistanceKm: total, CountryKm: map[string]float64{"DK": total}, Path: path, RouteParts: map[string]float64{"ferry": fk},
			Parts:           []sootcase.Part{{Kind: "ferry", DistanceKm: fk, TTWKg: fk}},
			CountrySections: []sootcase.CountrySection{{Country: "DK", FromKm: 0, ToKm: r1}, {FromKm: r1, ToKm: r1 + fk, Ferry: true}, {Country: "DK", FromKm: r1 + fk, ToKm: total}},
			Summary:         &sootcase.RouteSummary{Ferries: []sootcase.FerryUse{{Name: p.name}}}}
		for _, data := range []*ferries.Data{nil, &fd} {
			for _, tr := range []rates.Truck{truck40, van} {
				r, err := PriceWith(sootcase.Result{Legs: []sootcase.LegResult{leg}}, set, data, Request{CargoKg: 1000, Truck: tr, FX: fx}, p.day)
				if err != nil {
					t.Fatalf("%s: %v", p.name, err)
				}
				lines, unknown, other := 0, 0, 0
				for _, l := range r.Lines {
					if l.Charge == FerryFare {
						lines++
					}
				}
				for _, m := range r.Missing {
					switch {
					case m.Charge == FerryFare && (m.Reason == "no_table" || m.Reason == "unpriced"):
						unknown++
					case m.Charge == FerryFare:
						other++
					}
				}
				if lines+unknown+other == 0 || lines > 0 && unknown > 0 || unknown > 1 {
					if failed++; failed <= 20 {
						t.Errorf("%s (data %v, %d kg, %s): %d fare lines, %d unknown, %d other missing: %+v", p.name, data != nil, tr.MaxMassKg, p.day.Format(time.DateOnly), lines, unknown, other, r.Missing)
					}
				}
			}
		}
	}
	t.Logf("%d ferries, %d failed", len(pieces), failed)
}
