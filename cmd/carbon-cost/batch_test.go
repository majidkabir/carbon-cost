package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/majidkabir/carbon-cost/cost"
	"github.com/majidkabir/carbon-cost/sootcase"
)

// fakeRoute answers Sootcase's calculate with 100 km in Germany, Hamburg
// to Berlin, a leg each the request asks for.
func fakeRoute(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/calculate" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var q struct {
			Legs []json.RawMessage `json:"legs"`
		}
		json.NewDecoder(r.Body).Decode(&q)
		leg := `{"distance_km":100,"ttw_kg":80,"wtw_kg":100,"country_km":{"DE":100},"path":[[53.55,9.99],[52.52,13.40]]}`
		legs := []string{leg}
		for len(legs) < len(q.Legs) {
			legs = append(legs, leg)
		}
		n := float64(len(legs))
		fmt.Fprintf(w, `{"legs":[%s],"ttw_kg":%g,"wtw_kg":%g}`, strings.Join(legs, ","), 80*n, 100*n)
	}))
}

func TestBatchHandler(t *testing.T) {
	fake := fakeRoute(t)
	defer fake.Close()
	c, err := calculator(&sootcase.Client{BaseURL: fake.URL})
	if err != nil {
		t.Fatal(err)
	}
	h := Handler(c, "none")
	trip := `{"from": {"code": "DEHAM"}, "to": {"code": "DEBER"}, "date": "2026-11-03", "cargo_kg": 20000, "truck": {"max_mass_kg": 40000, "axles": 5, "euro": 6, "co2_class": %d}}`
	body := `{"trips": [` + strings.Replace(trip, "%d", "1", 1) + `, ` + strings.Replace(trip, "%d", "9", 1) + `]}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/carbon-cost/batch", strings.NewReader(body)))
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	var out BatchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	// DE: 100 km x (0.155 + 0.023 + 0.012 + 0.158) EUR = 34.80 EUR of toll.
	if len(out.Results) != 2 || out.Results[0].Result == nil || out.Results[0].Result.TotalEUR < 34.8 || !out.Results[0].Result.Complete {
		t.Errorf("trip 1: %+v", out.Results)
	}
	if out.Results[1].Result != nil || !strings.Contains(out.Results[1].Error, "co2_class") {
		t.Errorf("trip 2: %+v", out.Results[1])
	}
	// A trip whose JSON is wrong has its own error; the others are priced.
	for _, bad := range []string{`{"nope": 1}`, `{"from": {"code": "DEHAM"}, "to": {"code": "DEBER"}, "cargo_kg": 20000, "truck": {"max_mass_kg": 40000, "axles": 5}}`, `{"cargo_kg": "20000"}`} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/carbon-cost/batch", strings.NewReader(`{"trips": [`+strings.Replace(trip, "%d", "1", 1)+`, `+bad+`]}`)))
		var out BatchResponse
		json.Unmarshal(rec.Body.Bytes(), &out)
		if rec.Code != 200 || len(out.Results) != 2 || out.Results[0].Result == nil || out.Results[1].Result != nil || !strings.HasPrefix(out.Results[1].Error, "bad JSON: ") {
			t.Errorf("%s: %d %s", bad, rec.Code, rec.Body.String())
		}
	}
	for _, tc := range []struct{ body, want string }{
		{`{"trips": []}`, "give 1 to 100"},
		{`{"trips": {}}`, "bad JSON"},
		{`{"trips": [], "nope": 1}`, "bad JSON"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/carbon-cost/batch", strings.NewReader(tc.body)))
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("%s: %d %s", tc.body, rec.Code, rec.Body.String())
		}
	}
}

func TestCalcCSV(t *testing.T) {
	fake := fakeRoute(t)
	defer fake.Close()
	in := filepath.Join(t.TempDir(), "trips.csv")
	os.WriteFile(in, []byte("from,to,date,co2-class,ref\nDEHAM,DEBER,2026-11-03,1,T1\nDEHAM,DEBER,2026-11-03,9,T2\nDEHAM,,2026-11-03,1,T3\n"), 0o644)
	c, err := calculator(&sootcase.Client{BaseURL: fake.URL})
	if err != nil {
		t.Fatal(err)
	}
	r, w, _ := os.Pipe()
	stdout := os.Stdout
	os.Stdout = w
	err = calcCSV(c, []string{"-cargo-kg", "20000", "-csv", in}, in)
	w.Close()
	os.Stdout = stdout
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	// ref names no flag: a label, kept as it is.
	if len(lines) != 4 || !strings.HasPrefix(lines[0], "from,to,date,co2-class,ref,trip_date,distance_km,country_km,total_eur") || !strings.HasPrefix(lines[1], "DEHAM,DEBER,2026-11-03,1,T1,") {
		t.Fatalf("output:\n%s", b)
	}
	if !strings.Contains(lines[1], ",DE=100.0,") || !strings.Contains(lines[1], ",true,") {
		t.Errorf("row 1: %s", lines[1])
	}
	if !strings.Contains(lines[2], "co2_class") {
		t.Errorf("row 2 (class 9): %s", lines[2])
	}
	if !strings.Contains(lines[3], "-to") {
		t.Errorf("row 3 (no destination): %s", lines[3])
	}
}

// POST /v1/carbon-cost/csv prices a CSV as calc -csv does, but no flag
// that reads a file or names a server.
func TestCSVHandler(t *testing.T) {
	fake := fakeRoute(t)
	defer fake.Close()
	c, err := calculator(&sootcase.Client{BaseURL: fake.URL})
	if err != nil {
		t.Fatal(err)
	}
	h := Handler(c, "none")
	body := "\ufefffrom,to,date,cargo-kg,ref,path,sootcase\nDEHAM,DEBER,2026-11-03,20000,T1,/etc/passwd,http://169.254.169.254\nDEHAM,DEBER,2026-11-03,x,T2,,\n"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/carbon-cost/csv", strings.NewReader(body)))
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "text/csv; charset=utf-8" || rec.Header().Get("X-CSV-Labels") != "ref,path,sootcase" {
		t.Fatalf("%d %v %s", rec.Code, rec.Header(), rec.Body.String())
	}
	lines := strings.Split(strings.TrimSpace(rec.Body.String()), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "from,to,date,cargo-kg,ref,path,sootcase,trip_date") ||
		!strings.Contains(lines[1], ",T1,/etc/passwd,") || !strings.HasSuffix(lines[1], "true,,") || !strings.Contains(lines[2], "cargo-kg") {
		t.Errorf("%q", lines)
	}
	big := "from,to\n" + strings.Repeat("DEHAM,DEBER\n", MaxBatch+1)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/carbon-cost/csv", strings.NewReader(big)))
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "at most 100 rows") {
		t.Errorf("%d rows: %d %s", MaxBatch+1, rec.Code, rec.Body.String())
	}
	// Its own output sent back: refused, 400 (a file priced before).
	for _, q := range []string{"", "?rows=shipments"} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/carbon-cost/csv"+q, strings.NewReader(strings.Join(lines, "\n")+"\n")))
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), "a file priced before") {
			t.Errorf("a priced file sent back%s: %d %s", q, rec.Code, rec.Body.String())
		}
	}
}

// -shipment-rows gives a row per shipment, and report adds rows up by
// customer and month.
func TestShipmentRowsAndReport(t *testing.T) {
	fake := fakeRoute(t)
	defer fake.Close()
	c, err := calculator(&sootcase.Client{BaseURL: fake.URL})
	if err != nil {
		t.Fatal(err)
	}
	in := "from,to,date,shipments,customer\n" +
		"DEHAM,DEBER,2026-11-03,A:12000:0-1;B:6000:0-1,Acme\n" +
		"DEHAM,DEBER,2026-12-01,,Acme\n" +
		"DEHAM,DEBER,2026-11-20,,Bolt\n"
	var priced bytes.Buffer
	if _, err := priceCSV(context.Background(), c.Calculate, []string{"-cargo-kg", "10000"}, strings.NewReader(in), &priced, calcFlagNames(), 0, true); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(strings.NewReader(priced.String())).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	col := map[string]int{}
	for i, h := range rows[0] {
		col[h] = i
	}
	if len(rows) != 5 || rows[1][col["shipment_id"]] != "A" || rows[2][col["shipment_id"]] != "B" || rows[3][col["shipment_id"]] != "" {
		t.Fatalf("rows:\n%s", priced.String())
	}
	num := func(r []string, c string) float64 { v, _ := strconv.ParseFloat(r[col[c]], 64); return v }
	// A carries twice B's weight over the same km: twice its tonne-km, CO2e and charges.
	if a, b := num(rows[1], "tkm"), num(rows[2], "tkm"); a == 0 || math.Abs(a-2*b) > 0.2 {
		t.Errorf("tkm A %v, B %v", a, b)
	}
	if a, b := num(rows[1], "total_eur"), num(rows[2], "total_eur"); a == 0 || math.Abs(a-2*b) > 0.02 {
		t.Errorf("EUR A %v, B %v", a, b)
	}
	if rows[1][col["eur_by_country"]] == "" || rows[3][col["eur_by_country"]] == "" {
		t.Errorf("eur_by_country: %q, %q", rows[1][col["eur_by_country"]], rows[3][col["eur_by_country"]])
	}
	var rep bytes.Buffer
	if err := summarize([]io.Reader{strings.NewReader(priced.String())}, &rep, []string{"customer", "month"}); err != nil {
		t.Fatal(err)
	}
	r, _ := csv.NewReader(strings.NewReader(rep.String())).ReadAll()
	rc := map[string]int{}
	for i, h := range r[0] {
		rc[h] = i
	}
	if len(r) != 4 || r[1][0] != "Acme" || r[1][1] != "2026-11" || r[1][rc["rows"]] != "2" || r[1][rc["shipments"]] != "2" || r[3][0] != "Bolt" {
		t.Fatalf("report:\n%s", rep.String())
	}
	sum := num(rows[1], "wtw_kg") + num(rows[2], "wtw_kg")
	if got, _ := strconv.ParseFloat(r[1][rc["wtw_kg"]], 64); math.Abs(got-sum) > 0.2 {
		t.Errorf("Acme 2026-11 wtw %v, want %v", got, sum)
	}
	// 18,000 kg carried by Acme in November: EUR per 100 kg.
	if got, _ := strconv.ParseFloat(r[1][rc["eur_per_100kg"]], 64); math.Abs(got-100*(num(rows[1], "total_eur")+num(rows[2], "total_eur"))/18000) > 0.001 || r[1][rc["cargo_kg"]] != "18000" {
		t.Errorf("Acme 2026-11 per 100 kg %v of %v kg", got, r[1][rc["cargo_kg"]])
	}
	if r[1][rc["g_co2e_per_tkm"]] == "" || r[1][rc["primary_tkm_share"]] != "0.000" {
		t.Errorf("Acme 2026-11: %v", r[1])
	}
	if err := summarize([]io.Reader{strings.NewReader(priced.String())}, &rep, []string{"depot"}); err == nil || !strings.Contains(err.Error(), "depot") {
		t.Errorf("unknown column: %v", err)
	}
	if err := summarize([]io.Reader{strings.NewReader("from,to\nA,B\n")}, &rep, nil); err == nil {
		t.Error("an unpriced CSV: want an error")
	}

	// One shipment given keeps its id; a group of trip and shipment rows
	// sums the trips' litres and hours (shipment rows had them blank).
	in = "from,to,date,shipments,customer\n" +
		"DEHAM,DEBER,2026-11-03,A1:12000:0-1,Acme\n" +
		"DEHAM,DEBER,2026-11-04,B1:12000:0-1;B2:6000:0-1,Acme\n" +
		"DEHAM,DEBER,2026-11-05,,Acme\n"
	priced.Reset()
	if _, err := priceCSV(context.Background(), c.Calculate, []string{"-cargo-kg", "10000", "-l-per-100km", "30"}, strings.NewReader(in), &priced, calcFlagNames(), 0, true); err != nil {
		t.Fatal(err)
	}
	rows, _ = csv.NewReader(strings.NewReader(priced.String())).ReadAll()
	if len(rows) != 5 || rows[1][col["shipment_id"]] != "A1" || rows[1][col["shipments"]] != "" || rows[4][col["shipment_id"]] != "" {
		t.Fatalf("one shipment given:\n%s", priced.String())
	}
	var litres, hours float64
	for _, r := range rows[1:] {
		litres, hours = litres+num(r, "fuel_l"), hours+num(r, "hours")
	}
	rep.Reset()
	if err := summarize([]io.Reader{strings.NewReader(priced.String())}, &rep, []string{"customer"}); err != nil {
		t.Fatal(err)
	}
	r, _ = csv.NewReader(strings.NewReader(rep.String())).ReadAll()
	rc = map[string]int{}
	for i, h := range r[0] {
		rc[h] = i
	}
	gotL, _ := strconv.ParseFloat(r[1][rc["fuel_l"]], 64)
	gotH, _ := strconv.ParseFloat(r[1][rc["hours"]], 64)
	// Three trips of 30 l/100 km each: the shipment rows' shares add up to theirs.
	if trips := 3 * 0.3 * num(rows[4], "distance_km"); litres == 0 || math.Abs(litres-trips) > 0.05 || math.Abs(gotL-litres) > 0.1 || math.Abs(gotH-3*num(rows[4], "hours")) > 0.05 {
		t.Errorf("Acme: fuel_l %v (rows %v, want %v), hours %v (want %v):\n%s", gotL, litres, trips, gotH, 3*num(rows[4], "hours"), rep.String())
	}
	// A file priced before is refused, whatever was done to it in a
	// spreadsheet (2 December 2026: its result columns can't be told from
	// the user's once moved, deleted or added to); the trips' own file is
	// priced again. report reads priced files, edited as people do.
	var once, again bytes.Buffer
	if _, err := priceCSV(context.Background(), c.Calculate, []string{"-cargo-kg", "10000", "-l-per-100km", "30"}, strings.NewReader(in), &once, calcFlagNames(), 0, false); err != nil {
		t.Fatal(err)
	}
	edit := func(text string, f func(r []string) []string) string {
		rs, _ := csv.NewReader(strings.NewReader(text)).ReadAll()
		var b strings.Builder
		w := csv.NewWriter(&b)
		for _, r := range rs {
			w.Write(f(slices.Clone(r)))
		}
		w.Flush()
		return b.String()
	}
	pos := func(text, name string) int {
		h, _ := csv.NewReader(strings.NewReader(text)).Read()
		return slices.Index(h, name)
	}
	moveFirst := func(text, name string) string {
		k := pos(text, name)
		return edit(text, func(r []string) []string { v := r[k]; return append([]string{v}, slices.Delete(r, k, k+1)...) })
	}
	drop := func(text, name string) string {
		return edit(text, func(r []string) []string { k := pos(text, name); return slices.Delete(r, k, k+1) })
	}
	for name, text := range map[string]string{
		"trips priced": once.String(), "shipment rows": priced.String(), "shipment_id moved first": moveFirst(priced.String(), "shipment_id"),
		"error deleted": drop(once.String(), "error"), "shipment_kg deleted": drop(priced.String(), "shipment_kg"),
		"a user's own trip_date": "from,to,date,trip_date,currency\nDEHAM,DEBER,2026-11-03,x,DKK\n",
		"trip_date deleted":      drop(priced.String(), "trip_date"), "trip_date deleted, trips": drop(once.String(), "trip_date"),
	} {
		again.Reset()
		if _, err := priceCSV(context.Background(), c.Calculate, []string{"-cargo-kg", "10000"}, strings.NewReader(text), &again, calcFlagNames(), 0, true); err == nil || !strings.Contains(err.Error(), "a file priced before") || again.Len() != 0 {
			t.Errorf("%s: %v\n%s", name, err, again.String())
		}
	}
	// The same trips priced a row per shipment: report's sums the trips', to
	// the cent (each share rounded on its own was a cent off).
	var trips, ships, rt, rs bytes.Buffer
	for _, x := range []struct {
		out  *bytes.Buffer
		rows bool
	}{{&trips, false}, {&ships, true}} {
		if _, err := priceCSV(context.Background(), c.Calculate, []string{"-cargo-kg", "10000", "-l-per-100km", "30"}, strings.NewReader(in), x.out, calcFlagNames(), 0, x.rows); err != nil {
			t.Fatal(err)
		}
	}
	if err := summarize([]io.Reader{strings.NewReader(trips.String())}, &rt, nil); err != nil {
		t.Fatal(err)
	}
	if err := summarize([]io.Reader{strings.NewReader(ships.String())}, &rs, nil); err != nil {
		t.Fatal(err)
	}
	sums := func(rep string) map[string]string {
		rr, _ := csv.NewReader(strings.NewReader(rep)).ReadAll()
		m := map[string]string{}
		for j, h := range rr[0] {
			m[h] = rr[1][j]
		}
		return m
	}
	a, b := sums(rt.String()), sums(rs.String())
	for _, k := range []string{"total_eur", "with_fuel_eur", "fuel_l", "hours", "tkm", "wtw_kg"} {
		if a[k] != b[k] {
			t.Errorf("report %s: trips %s, shipment rows %s", k, a[k], b[k])
		}
	}
	// report: its error column deleted, columns moved left of trip_date,
	// the user's own error note and shipment_id label, a trimmed file.
	var base, moved bytes.Buffer
	if err := summarize([]io.Reader{strings.NewReader(priced.String())}, &base, []string{"customer"}); err != nil {
		t.Fatal(err)
	}
	notes := edit(priced.String(), func(r []string) []string {
		if r[0] == "from" {
			return append([]string{"shipment_id"}, append(r, "error")...)
		}
		return append([]string{"S" + r[2]}, append(r, "checked by ops")...)
	})
	for name, text := range map[string]string{"error deleted": drop(priced.String(), "error"), "the user's error notes": notes,
		"shipment_id first": moveFirst(priced.String(), "shipment_id"), "error first": moveFirst(priced.String(), "error"),
		"road_toll_eur first": moveFirst(priced.String(), "road_toll_eur"), "shipment_kg deleted": drop(priced.String(), "shipment_kg")} {
		moved.Reset()
		if err := summarize([]io.Reader{strings.NewReader(text)}, &moved, []string{"customer"}); err != nil || moved.String() != base.String() {
			t.Errorf("report, %s: %v\n%s\nwant\n%s", name, err, moved.String(), base.String())
		}
	}
	rep.Reset()
	if err := summarize([]io.Reader{strings.NewReader(notes)}, &rep, []string{"shipment_id"}); err != nil || !strings.Contains(rep.String(), "\nS2026-11-03,") {
		t.Errorf("report by the user's own shipment_id: %v\n%s", err, rep.String())
	}
	trimmed := edit(priced.String(), func(r []string) []string {
		h := strings.Split(strings.SplitN(priced.String(), "\n", 2)[0], ",")
		var out []string
		for k, v := range r {
			if !slices.Contains(csvColumns, h[k]) || slices.Contains([]string{"trip_date", "total_eur", "shipments", "shipment_id", "shipment_kg", "tkm", "wtw_kg"}, h[k]) {
				out = append(out, v)
			}
		}
		return out
	})
	moved.Reset()
	if err := summarize([]io.Reader{strings.NewReader(trimmed)}, &moved, []string{"customer"}); err != nil || !strings.Contains(moved.String(), "Acme") {
		t.Errorf("report on a trimmed file: %v\n%s", err, moved.String())
	}
	// Fresh files with columns named as results: theirs, read (labels or
	// flags); report on them priced.
	for _, in := range []string{
		"from,to,date,cargo-kg,shipment_id\nDEHAM,DEBER,2026-11-03,10000,S-100\n",
		"shipment_id,shipment_kg,from,to,date,cargo-kg\nORD-1,18000,DEHAM,DEBER,2026-11-03,18000\n",
		"from,to,date,cargo-kg,shipments,route\nDEHAM,DEBER,2026-11-03,10000,A1:6000:0-1;A2:4000:0-1,\n",
		"customer,from,to,date,cargo-kg,distance_km,total_eur,tkm,wtw_kg,ttw_kg,fuel_l,hours,shipments\nAcme,DEHAM,DEBER,2026-11-03,10000,,,,,,,,A1:6000:0-1;A2:4000:0-1\n",
	} {
		var p1, r2 bytes.Buffer
		if _, err := priceCSV(context.Background(), c.Calculate, nil, strings.NewReader(in), &p1, calcFlagNames(), 0, false); err != nil {
			t.Fatal(err)
		}
		rs, _ := csv.NewReader(strings.NewReader(p1.String())).ReadAll()
		h := rs[0]
		res := map[string]string{} // the results: the last len(csvColumns) columns
		for j := len(h) - len(csvColumns); j < len(h); j++ {
			res[h[j]] = rs[1][j]
		}
		if res["error"] != "" || res["total_eur"] == "" || strings.Contains(in, "A1:") && !strings.Contains(res["shipments"], "A1=") {
			t.Errorf("%q: error %q, total %q, shipments %q", strings.SplitN(in, "\n", 2)[0], res["error"], res["total_eur"], res["shipments"])
		}
		if err := summarize([]io.Reader{strings.NewReader(p1.String())}, &r2, []string{"month"}); err != nil || !strings.Contains(r2.String(), "\n2026-11,1,0,100.0") {
			t.Errorf("%q: report: %v\n%s", strings.SplitN(in, "\n", 2)[0], err, r2.String())
		}
	}
	var typo bytes.Buffer
	if _, err := priceCSV(context.Background(), c.Calculate, []string{"-cargo-kg", "10000"}, strings.NewReader("from,to,date,shipments\nDEHAM,DEBER,2026-11-03,A=12000;B=6000\n"), &typo, calcFlagNames(), 0, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(typo.String(), "-shipments") {
		t.Errorf("a typo A=12000 in shipments: not said:\n%s", typo.String())
	}
	// A row priced keeps its cells; blank cells past the header aren't glued to its last.
	var trail bytes.Buffer
	if _, err := priceCSV(context.Background(), c.Calculate, nil, strings.NewReader("from,to,date,order,cargo-kg\nDEHAM,DEBER,2026-11-03,A-1,10000,\n"), &trail, calcFlagNames(), 0, false); err != nil {
		t.Fatal(err)
	}
	if rt, _ := csv.NewReader(strings.NewReader(trail.String())).ReadAll(); len(rt) != 2 || rt[1][4] != "10000" || rt[1][len(rt[0])-1] != "" {
		t.Errorf("a row with a blank cell past the header:\n%s", trail.String())
	}
	var back bytes.Buffer
	if _, err := priceCSV(context.Background(), c.Calculate, []string{"-cargo-kg", "10000"}, strings.NewReader("from,to,date,return\nDEHAM,DEBER,2026-11-03,true\n"), &back, calcFlagNames(), 0, true); err != nil {
		t.Fatal(err)
	}
	rb, _ := csv.NewReader(strings.NewReader(back.String())).ReadAll()
	bc := map[string]int{}
	for i, h := range rb[0] {
		bc[h] = i // the result's, the last of a name
	}
	if len(rb) != 2 || rb[1][bc["error"]] != "" || rb[1][bc["shipment_id"]] != "" || rb[1][bc["shipments"]] != "" {
		t.Errorf("a trip back with its cargo:\n%s", back.String())
	}
	// A failed row whose date is no date doesn't stop a report by month.
	rep.Reset()
	bad := strings.Replace(priced.String(), "\n", "\nDEHAM,DEBER,tomorrow,,Acme"+strings.Repeat(",", len(csvColumns)-1)+",-date: no date\n", 1)
	if err := summarize([]io.Reader{strings.NewReader(bad)}, &rep, []string{"customer", "month"}); err != nil {
		t.Errorf("a failed row with date tomorrow: %v", err)
	}
	// Saved again by Excel with ; between columns: trip_date day first.
	var semi strings.Builder
	sw := csv.NewWriter(&semi)
	sw.Comma = ';'
	for _, r := range rows {
		for i, v := range r {
			if t, err := time.Parse(time.DateOnly, v); err == nil {
				r[i] = t.Format("02.01.2006")
			}
		}
		sw.Write(r)
	}
	sw.Flush()
	rep.Reset()
	if err := summarize([]io.Reader{strings.NewReader(semi.String())}, &rep, []string{"month"}); err != nil || !strings.Contains(rep.String(), "\n2026-11;") || strings.Contains(rep.String(), ".11.2") {
		t.Errorf("day-first trip_date by month: %v\n%s", err, rep.String())
	}
}

// A batch or CSV that takes longer than the server's write timeout still
// gets its answer.
func TestBatchPastWriteTimeout(t *testing.T) {
	route := fakeRoute(t)
	defer route.Close()
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(700 * time.Millisecond)
		route.Config.Handler.ServeHTTP(w, r)
	}))
	defer slow.Close()
	c, err := calculator(&sootcase.Client{BaseURL: slow.URL})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(Handler(c, "none"))
	srv.Config.WriteTimeout = 300 * time.Millisecond
	srv.Start()
	defer srv.Close()
	trip := `{"from": {"code": "DEHAM"}, "to": {"code": "DEBER"}, "date": "2026-11-03", "cargo_kg": 20000, "truck": {"max_mass_kg": 40000, "axles": 5, "euro": 6, "co2_class": 1}}`
	for path, body := range map[string]string{
		"/v1/carbon-cost/batch": `{"trips": [` + trip + `]}`,
		"/v1/carbon-cost/csv":   "from,to,date,cargo-kg\nDEHAM,DEBER,2026-11-03,20000\n",
		"/v1/carbon-cost":       trip,
	} {
		resp, err := http.Post(srv.URL+path, "text/plain", strings.NewReader(body))
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || !strings.Contains(string(b), "DE") {
			t.Errorf("%s: %d %s", path, resp.StatusCode, b)
		}
	}
}

// A trip past its time gets a 504 saying so, not an empty reply (276
// shipments, 29 November 2026).
func TestTripPastItsTime(t *testing.T) {
	route := fakeRoute(t)
	defer route.Close()
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(700 * time.Millisecond)
		route.Config.Handler.ServeHTTP(w, r)
	}))
	defer slow.Close()
	c, err := calculator(&sootcase.Client{BaseURL: slow.URL})
	if err != nil {
		t.Fatal(err)
	}
	keep := tripTime
	tripTime = func(int) time.Duration { return 300 * time.Millisecond }
	defer func() { tripTime = keep }()
	truck := `"date": "2026-11-03", "truck": {"max_mass_kg": 40000, "axles": 5, "euro": 6, "co2_class": 1}`
	for body, want := range map[string]string{
		`{"from": {"code": "DEHAM"}, "to": {"code": "DEBER"}, "cargo_kg": 20000, ` + truck + `}`:                                                                                                                     "try again later",
		`{"stops": [{"code": "DEHAM"}, {"code": "DEHAN"}, {"code": "DEBER"}], "shipments": [{"id": "A", "weight_kg": 1000, "from": 0, "to": 2}, {"id": "B", "weight_kg": 1000, "from": 1, "to": 2}], ` + truck + `}`: "give fewer shipments",
	} {
		rec := httptest.NewRecorder()
		Handler(c, "none").ServeHTTP(rec, httptest.NewRequest("POST", "/v1/carbon-cost", strings.NewReader(body)))
		if rec.Code != 504 || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%d %s, want %q", rec.Code, rec.Body.String(), want)
		}
	}
}

// A shipment row's litres are its tonne-km share of the trip's: the CO2e
// of a ferry one shipment rides doesn't take the truck's road litres with
// it (fourth review: by CO2e, B with 1,000 tkm got 16.93 of 60 l).
func TestShipmentLitresByTonneKm(t *testing.T) {
	r := &cost.Response{Trip: &cost.Trip{FuelL: 60, EmptyKm: 10}, Shipments: []cost.ShipmentCost{
		{ID: "A", WeightKg: 10000, TKm: 1000, WTWKg: 247.2, Share: 0.5},
		{ID: "B", WeightKg: 10000, TKm: 1000, WTWKg: 97.2, Share: 0.5},
	}}
	litres := func(s cost.ShipmentCost) string { return csvShipment(r, s)[slices.Index(csvColumns, "fuel_l")] }
	if a, b := litres(r.Shipments[0]), litres(r.Shipments[1]); a != "30.00" || b != "30.00" {
		t.Errorf("fuel_l A %s, B %s; want 30.00 each", a, b)
	}
	// No tonne-km: the cost share.
	r.Shipments[0].TKm, r.Shipments[1].TKm, r.Shipments[0].Share, r.Shipments[1].Share = 0, 0, 0.75, 0.25
	if a := litres(r.Shipments[0]); a != "45.00" {
		t.Errorf("no tonne-km: fuel_l A %s, want 45.00", a)
	}
}

// A row with more cells than the header names is refused and keeps them,
// in its last cell, quoted (fifth review: they were cut off).
func TestCSVExtraCellsKept(t *testing.T) {
	none := func(context.Context, cost.Request) (cost.Response, error) { return cost.Response{}, nil }
	var out bytes.Buffer
	if _, err := priceCSV(context.Background(), none, nil, strings.NewReader("from,to,country-km\nDEHAM,DEBER,DE=320,PL=410\n"), &out, calcFlagNames(), 0, false); err != nil {
		t.Fatal(err)
	}
	rs, err := csv.NewReader(strings.NewReader(out.String())).ReadAll()
	if err != nil || len(rs) != 2 || rs[1][2] != "DE=320,PL=410" || !strings.Contains(rs[1][len(rs[0])-1], "cells, the header names") {
		t.Errorf("%v\n%s", err, out.String())
	}
}

// A trip's shipment rows add up to it to the cent: 9.30 EUR shared as
// 3.88 and 5.43 (each rounded on its own) is 3.88 and 5.42; a column whose
// rows differ by more than rounding is left as it is.
func TestSumToTrip(t *testing.T) {
	col := func(name string) int { return slices.Index(csvColumns, name) }
	row := func(eur, km string) []string {
		r := make([]string, len(csvColumns))
		r[col("total_eur")], r[col("distance_km")] = eur, km
		return r
	}
	rows := [][]string{row("3.88", "40.0"), row("5.43", "40.0")}
	sumToTrip(rows, row("9.30", "40.0"))
	if rows[0][col("total_eur")] != "3.88" || rows[1][col("total_eur")] != "5.42" || rows[1][col("distance_km")] != "40.0" {
		t.Errorf("%v %v", rows[0][col("total_eur")], rows[1][col("total_eur")])
	}
	rows = [][]string{row("3.00", ""), row("5.00", "")}
	sumToTrip(rows, row("9.30", ""))
	if rows[1][col("total_eur")] != "5.00" {
		t.Errorf("more than rounding moved: %v", rows[1][col("total_eur")])
	}
}
