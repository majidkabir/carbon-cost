package cost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/majidkabir/carbon-cost/fx"
	"github.com/majidkabir/carbon-cost/orct"
	"github.com/majidkabir/carbon-cost/sootcase"
	"github.com/majidkabir/carbon-cost/tariffs"
)

// usageTrip is a trip for the usage tests: Sootcase's answer for it.
type usageTrip struct {
	name string
	res  sootcase.Result
	time string
}

// laterRates stands for the ECB's history: a day's rates after this
// release's own (fixed, for tests).
func laterRates(_ context.Context, day time.Time) (fx.Rates, error) {
	return fx.Rates{Date: day.Format(time.DateOnly), PerEUR: map[string]float64{"DKK": 7.4604, "CHF": 0.93, "CZK": 24.5, "PLN": 4.2, "HUF": 390, "ALL": 98, "RSD": 117, "BAM": 1.95583, "MKD": 61.5, "TRY": 40, "NOK": 11.5, "SEK": 11.2, "GBP": 0.85, "RON": 5.0, "BGN": 1.95583, "ISK": 145}}, nil
}

// usageCalc is a Calculator whose Sootcase answers res, whatever is asked.
func usageCalc(t *testing.T, res *sootcase.Result) Calculator {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(*res)
	}))
	t.Cleanup(srv.Close)
	return Calculator{Sootcase: sootcase.Client{BaseURL: srv.URL}, Tariffs: all(t), FXOn: fx.OnDate, FXHistory: laterRates, Version: "test"}
}

// usageTrips are trips across every country with tolls in force on day
// (by its km, and its regions where they toll), and through a station
// of every crossings table in force then (there and back).
func usageTrips(t *testing.T, day time.Time) []usageTrip {
	t.Helper()
	var out []usageTrip
	seen := map[string]bool{}
	for _, d := range all(t).All {
		if !d.Covers(day) {
			continue
		}
		switch d.Kind {
		case tariffs.Toll:
			if seen[d.Area()] {
				continue
			}
			seen[d.Area()] = true
			leg := sootcase.LegResult{DistanceKm: 120, TTWKg: 90, WTWKg: 110, CountryKm: map[string]float64{d.Country: 120}}
			if d.Region != "" {
				leg.RegionKm = map[string]float64{d.Region: 120}
			}
			out = append(out, usageTrip{name: "km " + d.Area(), res: sootcase.Result{TTWKg: 90, WTWKg: 110, Legs: []sootcase.LegResult{leg}}})
		case tariffs.Crossings:
			for _, o := range d.Objects() {
				pts := pointsOf(o)
				if len(pts) == 0 {
					continue
				}
				p := pts[0]
				h := 90.0
				if p.Heading != nil {
					h = *p.Heading
				}
				dx, dy := 0.01*math.Sin(h*math.Pi/180), 0.01*math.Cos(h*math.Pi/180)
				a, b := [2]float64{p.Lon - dx, p.Lat - dy}, [2]float64{p.Lon + dx, p.Lat + dy}
				path := [][2]float64{a, {p.Lon, p.Lat}, b, {p.Lon, p.Lat}, a}
				leg := sootcase.LegResult{DistanceKm: 9, TTWKg: 7, WTWKg: 8, CountryKm: map[string]float64{d.Country: 9}, Path: path}
				out = append(out, usageTrip{name: "station " + d.File + " " + o.ID, res: sootcase.Result{TTWKg: 7, WTWKg: 8, Legs: []sootcase.LegResult{leg}}, time: "08:00"})
				break
			}
		}
	}
	// Km as real routes give them (16-17 digits), not round ones.
	out = append(out, usageTrip{name: "km DE odd", res: sootcase.Result{TTWKg: 90, WTWKg: 110, Legs: []sootcase.LegResult{{DistanceKm: 58.571000000000005, TTWKg: 90, WTWKg: 110,
		CountryKm: map[string]float64{"DE": 58.571000000000005, "AT": 1.0 / 3}}}}})
	// Timed too: a day's hours.
	for i := range out {
		if i%3 == 1 && out[i].time == "" {
			out[i].time = "07:30"
		}
	}
	return out
}

// usageRequest is the request of a usage test trip on day.
func usageRequest(tr usageTrip, day time.Time) Request {
	return Request{From: sootcase.Location{Lat: 55, Lon: 10}, To: sootcase.Location{Lat: 54, Lon: 10}, Date: day.Format(time.DateOnly), Time: tr.time,
		CargoKg: 20000, Truck: truck40}
}

// sums adds amounts by (kind, country, region, currency), to the cent.
func sums(add func(func(k string, v float64))) map[string]float64 {
	out := map[string]float64{}
	add(func(k string, v float64) { out[k] += v })
	for k, v := range out {
		out[k] = math.Round(v*100) / 100
	}
	return out
}

// R3.1: a trip's usage priced on its own date gives the statement's
// totals, and /v1/carbon-cost's road toll, ferry fare and area charge
// amounts; the lines' kinds, countries and regions from the datasets are
// those the export gives.
func TestUsageIdentity(t *testing.T) {
	day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	trips := usageTrips(t, day)
	if len(trips) < 40 {
		t.Fatalf("%d trips", len(trips))
	}
	var res sootcase.Result
	c := usageCalc(t, &res)
	priced := 0
	refDir := os.Getenv("USAGE_REF_DIR")
	for _, tr := range trips {
		res = tr.res
		req := usageRequest(tr, day)
		ex, err := c.Usage(context.Background(), req)
		if err != nil {
			t.Errorf("%s: %v", tr.name, err)
			continue
		}
		out, err := c.Calculate(context.Background(), req)
		if err != nil {
			t.Fatalf("%s: %v", tr.name, err)
		}
		if len(ex.Usage.Events) == 0 {
			continue
		}
		priced++
		if len(ex.EventsMeta) != len(ex.Usage.Events) || len(ex.QuantitiesMeta) != len(ex.Usage.Quantities) {
			t.Errorf("%s: metas %d/%d for %d/%d uses", tr.name, len(ex.EventsMeta), len(ex.QuantitiesMeta), len(ex.Usage.Events), len(ex.Usage.Quantities))
			continue
		}
		// The export as JSON, as the toll index stores it, read back.
		b, err := json.Marshal(ex)
		if err != nil {
			t.Fatal(err)
		}
		var stored UsageExport
		if err := json.Unmarshal(b, &stored); err != nil {
			t.Fatalf("%s: %v", tr.name, err)
		}
		pr, err := c.PriceUsage(context.Background(), UsagePriceRequest{Usage: *stored.Usage, Date: day.Format(time.DateOnly), IncludeQuantities: true})
		if err != nil {
			t.Errorf("%s: %v", tr.name, err)
			continue
		}
		if fmt.Sprint(pr.Totals) != fmt.Sprint(ex.Statement.Totals) {
			t.Errorf("%s: totals %v, the export's statement %v", tr.name, pr.Totals, ex.Statement.Totals)
		}
		if pr.Complete != ex.Statement.Complete {
			t.Errorf("%s: complete %v, the statement's %v: %v", tr.name, pr.Complete, ex.Statement.Complete, pr.Issues)
		}
		for i, e := range stored.Usage.Events {
			if m := derivedMeta(c.dataset(e.Dataset)); m != ex.EventsMeta[i] {
				t.Errorf("%s: event %d: derived %+v, export %+v", tr.name, i, m, ex.EventsMeta[i])
				break
			}
		}
		key := func(kind, cc, region, cur string) string { return kind + "|" + cc + "|" + region + "|" + cur }
		got := sums(func(add func(string, float64)) {
			for _, l := range pr.Lines {
				if l.Kind != FuelCO2 {
					add(key(l.Kind, l.Country, l.Region, l.Currency), l.Amount.Float())
				}
			}
		})
		n := map[string]int{}
		want := sums(func(add func(string, float64)) {
			for _, l := range out.Lines {
				if l.Charge == RoadToll || l.Charge == FerryFare || l.Charge == AreaCharge {
					add(key(l.Charge, l.Country, l.Region, l.Currency), l.Amount)
					n[key(l.Charge, l.Country, l.Region, l.Currency)]++
				}
			}
		})
		for k := range mergeKeys(got, want) {
			// /v1/carbon-cost rounds each of its lines to the cent and
			// leaves out those under half a cent.
			if math.Abs(got[k]-want[k]) > 0.005*float64(n[k])+0.011 {
				t.Errorf("%s: %s: usage %.2f, /v1/carbon-cost %.2f", tr.name, k, got[k], want[k])
			}
		}
		if refDir != "" {
			writeRefCase(t, refDir, fmt.Sprintf("%03d", priced), c, pr)
		}
	}
	if priced < 30 {
		t.Errorf("only %d trips priced", priced)
	}
}

func mergeKeys(a, b map[string]float64) map[string]bool {
	out := map[string]bool{}
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}

// writeRefCase writes a priced usage, the dataset files it names and
// carbon-cost's statement, for ORCT's reference calculator (R3.3,
// tools/usage_ref.py in CI).
func writeRefCase(t *testing.T, dir, name string, c Calculator, pr UsagePrice) {
	t.Helper()
	var files []string
	for _, d := range pr.Datasets {
		files = append(files, d.File)
	}
	b, err := json.MarshalIndent(map[string]any{"usage": pr.Usage, "files": files, "statement": pr.Statement}, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// R3.2: a usage exported on 2026-12-01 priced on a day another table of
// its scheme is in force equals /v1/carbon-cost then, with the same km.
func TestUsageVersions(t *testing.T) {
	export := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var res sootcase.Result
	c := usageCalc(t, &res)
	for _, tc := range []struct {
		cc    string
		days  []string
		truck func(*Request)
	}{
		{"DK", []string{"2025-06-03", "2027-01-05"}, nil},
		{"DE", []string{"2024-06-04"}, nil},
		{"NL", []string{"2026-08-04"}, nil},
	} {
		res = sootcase.Result{TTWKg: 90, WTWKg: 110, Legs: []sootcase.LegResult{{DistanceKm: 120, TTWKg: 90, WTWKg: 110, CountryKm: map[string]float64{tc.cc: 120}}}}
		req := Request{From: sootcase.Location{Lat: 55, Lon: 10}, To: sootcase.Location{Lat: 54, Lon: 10}, Date: export.Format(time.DateOnly),
			CargoKg: 20000, Truck: truck40}
		ex, err := c.Usage(context.Background(), req)
		if err != nil || len(ex.Usage.Events) == 0 {
			t.Fatalf("%s: %v, %d events", tc.cc, err, len(ex.Usage.Events))
		}
		for _, d := range tc.days {
			pr, err := c.PriceUsage(context.Background(), UsagePriceRequest{Usage: *ex.Usage, EventsMeta: ex.EventsMeta, Date: d})
			if err != nil {
				t.Fatalf("%s %s: %v", tc.cc, d, err)
			}
			if !pr.Complete {
				t.Errorf("%s %s: incomplete: %v", tc.cc, d, pr.Issues)
			}
			if dir := os.Getenv("USAGE_REF_DIR"); dir != "" {
				writeRefCase(t, dir, "v-"+tc.cc+"-"+d, c, pr)
			}
			if pr.Usage.Events[0].Dataset == ex.Usage.Events[0].Dataset {
				t.Errorf("%s %s: still %s", tc.cc, d, pr.Usage.Events[0].Dataset)
			}
			r := req
			r.Date = d
			out, err := c.Calculate(context.Background(), r)
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]float64{}
			for _, l := range out.Lines {
				if l.Charge == RoadToll {
					want[l.Currency] += l.Amount
				}
			}
			for _, tot := range pr.Totals {
				if got := tot.Amount; math.Abs(mustF(got)-want[tot.Currency]) > 0.02 {
					t.Errorf("%s %s: %s %s, /v1/carbon-cost %.2f", tc.cc, d, tot.Currency, got, want[tot.Currency])
				}
			}
			if len(pr.Totals) == 0 && len(want) > 0 {
				t.Errorf("%s %s: no totals, /v1/carbon-cost %v", tc.cc, d, want)
			}
		}
	}
}

func mustF(s string) float64 {
	d, err := orct.ParseDec(s)
	if err != nil {
		panic(err)
	}
	return d.Float()
}

// R3.4: an object a later version doesn't have, and a day with no table
// of the scheme: each an issue, the usage incomplete; nothing dropped
// silently.
func TestUsageGoneAndNoTable(t *testing.T) {
	c := Calculator{Tariffs: all(t), FXOn: fx.OnDate, FXHistory: laterRates, Version: "test"}
	var dk *tariffs.Dataset
	for _, d := range c.Tariffs.All {
		if d.ID == "carbon-cost/dk/2026-01-01" || d.File == "dk/dk-2026-01-01.orct.json" {
			dk = d
		}
	}
	if dk == nil {
		t.Fatal("no DK 2026 table")
	}
	var obj string
	for _, o := range dk.Objects() {
		obj = o.ID
		break
	}
	km := orct.MustDec("50")
	u := orct.Usage{ORCTUsage: "0.3", Vehicle: vehicleOf(truck40), Events: []orct.Event{
		{Dataset: dk.ID, Object: obj, Time: "2026-12-01T12:00:00+01:00", Km: &km},
		{Dataset: dk.ID, Object: "no-such-object", Time: "2026-12-01T13:00:00+01:00", Km: &km},
	}}
	pr, err := c.PriceUsage(context.Background(), UsagePriceRequest{Usage: u, Date: "2027-02-02"})
	if err != nil {
		t.Fatal(err)
	}
	if pr.Complete || !slices.ContainsFunc(pr.Issues, func(i orct.Issue) bool { return i.Code == "unknown_object" }) {
		t.Errorf("gone object: complete %v, issues %v", pr.Complete, pr.Issues)
	}
	// Before DK's first table (2020): no table that day.
	pr, err = c.PriceUsage(context.Background(), UsagePriceRequest{Usage: u, Date: "2010-06-01"})
	if err != nil {
		t.Fatal(err)
	}
	if pr.Complete || !slices.ContainsFunc(pr.Issues, func(i orct.Issue) bool { return i.Code == "no_dataset" }) || len(pr.Usage.Events) != 0 {
		t.Errorf("no table: complete %v, issues %v, %d events", pr.Complete, pr.Issues, len(pr.Usage.Events))
	}
	// The issue names the scheme's first table's day, not the exported one's.
	first := dk.ValidFrom
	for _, d := range c.Tariffs.All {
		if d.Scheme == dk.Scheme && d.Kind == dk.Kind && d.Area() == dk.Area() && d.ValidFrom < first {
			first = d.ValidFrom
		}
	}
	if first == dk.ValidFrom {
		t.Fatal("no DK table before 2026")
	}
	if !slices.ContainsFunc(pr.Issues, func(i orct.Issue) bool { return strings.HasSuffix(i.Message, "before its first table, from "+first) }) {
		t.Errorf("before the first table: want from %s, issues %v", first, pr.Issues)
	}
}

// R3.5: a usage exported in winter priced on a summer day keeps every
// event's local time (the offset changes, the clock doesn't).
func TestUsageDST(t *testing.T) {
	c := Calculator{Tariffs: all(t), FXOn: fx.OnDate, FXHistory: laterRates, Version: "test"}
	var de *tariffs.Dataset
	for _, d := range c.Tariffs.All {
		if d.File == "de/de-2024-07-01.orct.json" {
			de = d
		}
	}
	if de == nil {
		t.Fatal("no DE table")
	}
	var obj string
	for _, o := range de.Objects() {
		obj = o.ID
		break
	}
	km := orct.MustDec("10")
	u := orct.Usage{ORCTUsage: "0.3", Vehicle: vehicleOf(truck40), Events: []orct.Event{
		{Dataset: de.ID, Object: obj, Time: "2026-12-01T23:30:00+01:00", Km: &km},
		{Dataset: de.ID, Object: obj, Time: "2026-12-02T06:15:00+01:00", Km: &km},
	}}
	pr, err := c.PriceUsage(context.Background(), UsagePriceRequest{Usage: u, Date: "2027-07-06"})
	if err != nil {
		t.Fatal(err)
	}
	if got := []string{pr.Usage.Events[0].Time, pr.Usage.Events[1].Time}; got[0] != "2027-07-06T23:30:00+02:00" || got[1] != "2027-07-07T06:15:00+02:00" {
		t.Errorf("re-dated %v", got)
	}
	if pr.Date != "2027-07-06" {
		t.Errorf("date %s", pr.Date)
	}
}

// The lines' components are the six parts by the ORCT component, never
// a label of carbon-cost's (BE's km_charge).
func TestUsageParts(t *testing.T) {
	day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var res sootcase.Result
	c := usageCalc(t, &res)
	parts := []string{"infrastructure", "air", "noise", "air_noise", "co2", "toll"}
	for _, cc := range []string{"BE", "CH", "DK", "AT", "DE"} {
		res = sootcase.Result{TTWKg: 90, WTWKg: 110, Legs: []sootcase.LegResult{{DistanceKm: 120, TTWKg: 90, WTWKg: 110, CountryKm: map[string]float64{cc: 120}}}}
		if cc == "BE" {
			res.Legs[0].RegionKm = map[string]float64{"BE-VLG": 120}
		}
		ex, err := c.Usage(context.Background(), Request{From: sootcase.Location{Lat: 55, Lon: 10}, To: sootcase.Location{Lat: 54, Lon: 10},
			Date: day.Format(time.DateOnly), CargoKg: 20000, Truck: truck40})
		if err != nil {
			t.Fatalf("%s: %v", cc, err)
		}
		pr, err := c.PriceUsage(context.Background(), UsagePriceRequest{Usage: *ex.Usage, Date: day.Format(time.DateOnly)})
		if err != nil {
			t.Fatalf("%s: %v", cc, err)
		}
		if len(pr.Lines) == 0 {
			t.Errorf("%s: no lines", cc)
		}
		for _, l := range pr.Lines {
			if !slices.Contains(parts, l.Component) {
				t.Errorf("%s: component %q", cc, l.Component)
			}
		}
		// Rates for every currency of the totals but the euro.
		for _, tot := range pr.Totals {
			if tot.Currency != "EUR" && !slices.ContainsFunc(pr.Rates, func(r UsageRate) bool {
				return r.Currency == tot.Currency && r.PerEUR != "" && r.RateDate <= "2026-12-01"
			}) {
				t.Errorf("%s: no rate for %s: %v", cc, tot.Currency, pr.Rates)
			}
		}
	}
}

// A truck replaces the usage's vehicle but keeps its load; a date after
// this release's rates and with no history is an error, never a guess;
// the same input gives the same bytes.
func TestUsageTruckRatesDeterministic(t *testing.T) {
	day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	res := sootcase.Result{TTWKg: 90, WTWKg: 110, Legs: []sootcase.LegResult{{DistanceKm: 120, TTWKg: 90, WTWKg: 110, CountryKm: map[string]float64{"DK": 120}}}}
	c := usageCalc(t, &res)
	ex, err := c.Usage(context.Background(), Request{From: sootcase.Location{Lat: 55, Lon: 10}, To: sootcase.Location{Lat: 54, Lon: 10},
		Date: day.Format(time.DateOnly), CargoKg: 20000, Truck: truck40})
	if err != nil {
		t.Fatal(err)
	}
	if ex.Usage.Vehicle["load_kg"] != 20000.0 {
		t.Fatalf("vehicle %v", ex.Usage.Vehicle)
	}
	small := truck40
	small.MaxMassKg, small.Axles = 18000, 2
	c.FXHistory = nil
	pr, err := c.PriceUsage(context.Background(), UsagePriceRequest{Usage: *ex.Usage, Date: "2026-12-01", Truck: &small})
	if err != nil {
		t.Fatal(err)
	}
	if len(pr.Totals) == 0 {
		t.Fatalf("no totals: %+v", pr)
	}
	if pr.Usage.Vehicle["train_mass_kg"] != 18000.0 || pr.Usage.Vehicle["load_kg"] != 20000.0 {
		t.Errorf("vehicle %v", pr.Usage.Vehicle)
	}
	a, _ := json.Marshal(pr)
	pr2, _ := c.PriceUsage(context.Background(), UsagePriceRequest{Usage: *ex.Usage, Date: "2026-12-01", Truck: &small})
	if b, _ := json.Marshal(pr2); string(a) != string(b) {
		t.Error("not the same bytes twice")
	}
	_, err = c.PriceUsage(context.Background(), UsagePriceRequest{Usage: *ex.Usage, Date: "2027-11-02"})
	if !errors.Is(err, ErrNoRate) {
		t.Errorf("a date with no rates: %v", err)
	}
	c.FXHistory = func(context.Context, time.Time) (fx.Rates, error) {
		return fx.Rates{Date: "2027-11-01", PerEUR: map[string]float64{"DKK": 7.4604}}, nil
	}
	pr, err = c.PriceUsage(context.Background(), UsagePriceRequest{Usage: *ex.Usage, Date: "2027-11-02"})
	if err != nil || len(pr.Rates) != 1 || pr.Rates[0] != (UsageRate{"DKK", "7.4604", "2027-11-01"}) {
		t.Errorf("history rates %v, %v", pr.Rates, err)
	}
}

// A trip priced with more than one vehicle (each leg at its own load,
// on a fare by load) can't be one usage.
func TestUsageOneVehicle(t *testing.T) {
	r := &usageRec{}
	r.add(&orct.Usage{Vehicle: map[string]any{"load_kg": 1.0}}, nil)
	r.add(&orct.Usage{Vehicle: map[string]any{"load_kg": 1.0}}, nil)
	if r.many {
		t.Error("same vehicle: many")
	}
	r.add(&orct.Usage{Vehicle: map[string]any{"load_kg": 2.0}}, nil)
	if !r.many {
		t.Error("two loads: not many")
	}
	if !strings.Contains(ManyVehiclesError{}.Error(), "one vehicle") {
		t.Error(ManyVehiclesError{}.Error())
	}
}
