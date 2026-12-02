package main

import (
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// reportSums are the priced CSV's columns a report adds up.
var reportSums = []string{"distance_km", "empty_km", "fuel_l", "kwh", "cargo_kg", "tkm", "wtw_kg", "ttw_kg", "total_eur", "carbon_eur",
	"road_toll_eur", "fuel_co2_eur", "ets_eur", "area_charge_eur", "ferry_fare_eur", "fuel_eur", "with_fuel_eur", "trip_cost_eur", "hours"}

// reportColumns follow the groups' columns in a report.
var reportColumns = append([]string{"rows", "shipments"}, append(slices.Clone(reportSums),
	"g_co2e_per_tkm", "eur_per_tkm", "eur_per_100kg", "road_toll_eur_per_100kg", "carbon_eur_per_100kg", "primary_tkm_share", "incomplete", "fuel_incomplete", "errors")...)

// report sums priced CSV files (calc -csv's output, or the web page's or
// POST /v1/carbon-cost/csv's) by the columns given, for a customer's or a
// month's emissions and charges.
func report(args []string) error {
	fs := flag.NewFlagSet("report", flag.ExitOnError)
	by := fs.String("by", "", "columns to group by, separated by ,: any column of the file (a label such as customer, or shipment_id: your own column of that name if you have one, else the last pricing's), and month or year (of trip_date); blank: one total")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, `Usage: carbon-cost report [-by customer,month] priced.csv ... (or - for stdin)

Adds up priced CSV files (calc -csv, with -shipment-rows for a row per
shipment) by the columns given: tonne-km, CO2e well-to-wheel and
tank-to-wheel, g CO2e per tonne-km, the share of tonne-km with primary
data, the charges, and EUR per 100 kg carried (-by from,to on a CSV of
lanes: a lane's toll surcharge). Writes CSV, separated by ; with decimal
commas when the first file is.`)
		fs.PrintDefaults()
	}
	fs.Parse(args)
	files := fs.Args()
	if len(files) == 0 {
		files = []string{"-"}
	}
	var ins []io.Reader
	for _, name := range files {
		if name == "-" {
			ins = append(ins, os.Stdin)
			continue
		}
		f, err := os.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		ins = append(ins, f)
	}
	return summarize(ins, os.Stdout, splitList(*by))
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

type reportGroup struct {
	key       []string
	rows      int
	shipments int
	sums      map[string]float64
	have      map[string]bool // columns with a value in some row
	primary   float64         // tonne-km with primary data
	incomp    int
	fuelInc   int // rows whose fuel_eur leaves litres out
	errs      int
}

// summarize adds up priced CSVs by the columns in by (month and year are
// of trip_date).
// reportKnown are the column names a priced CSV has: calc's flags and the
// results.
var reportKnown = func() map[string]bool {
	m := calcFlagNames()
	for _, c := range csvColumns {
		m[c] = true
	}
	return m
}()

func summarize(ins []io.Reader, out io.Writer, by []string) error {
	groups := map[string]*reportGroup{}
	var first csvLocale // the report is written as the first file is
	for n, in := range ins {
		in, comma, err := sniffComma(in, reportKnown)
		if err != nil {
			return fmt.Errorf("file %d: %w", n+1, err)
		}
		if n == 0 {
			first = comma
		}
		rd := csv.NewReader(in)
		rd.Comma, rd.FieldsPerRecord = rune(comma), -1
		rows, err := rd.ReadAll()
		if err != nil {
			return fmt.Errorf("file %d: %w", n+1, err)
		}
		if len(rows) < 1 {
			return fmt.Errorf("file %d: empty", n+1)
		}
		head := rows[0]
		if len(head) > 0 {
			head[0] = strings.TrimPrefix(head[0], "\ufeff")
		}
		// The results are the last pricing's columns (resultBlocks: from
		// its trip_date, in any order, some deleted); a group's column is
		// the user's own where the file has one by that name (a
		// shipment_id of theirs), else the result's.
		blocks := resultBlocks(head)
		if len(blocks) == 0 {
			return fmt.Errorf("file %d: no result columns from a trip_date column on: give a CSV priced by carbon-cost (v0.105 or later)", n+1)
		}
		col, own := map[string]int{}, map[string]int{}
		inBlock := map[int]bool{}
		for _, bl := range blocks {
			for _, i := range bl {
				inBlock[i] = true
			}
		}
		for _, i := range blocks[len(blocks)-1] {
			col[strings.TrimSpace(strings.TrimPrefix(head[i], "\ufeff"))] = i
		}
		for i, h := range head {
			if k := strings.TrimPrefix(strings.TrimSpace(h), "-"); !inBlock[i] { // calc -csv takes -date as date
				if _, ok := own[k]; !ok {
					own[k] = i
				}
			}
		}
		// A result column moved left of its trip_date (error first): the
		// last of that name outside the blocks.
		for i, h := range head {
			if k := strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")); !inBlock[i] && slices.Contains(csvColumns, k) && k != "trip_date" {
				if _, ok := col[k]; !ok || !inBlock[col[k]] {
					col[k] = i
				}
			}
		}
		for _, need := range []string{"total_eur", "wtw_kg", "tkm"} {
			if _, ok := col[need]; !ok {
				return fmt.Errorf("file %d: no %s column: give a CSV priced by carbon-cost (v0.105 or later)", n+1, need)
			}
		}
		for _, g := range by {
			_, ok := col[g]
			if _, mine := own[g]; !ok && !mine && g != "month" && g != "year" {
				return fmt.Errorf("file %d: no column %q to group by", n+1, g)
			}
		}
		at := func(row []string, i int, ok bool) string {
			if ok && i < len(row) {
				return strings.TrimSpace(row[i])
			}
			return ""
		}
		get := func(row []string, name string) string { i, ok := col[name]; return at(row, i, ok) }
		group := func(row []string, name string) string {
			if i, ok := own[name]; ok {
				return at(row, i, ok)
			}
			return get(row, name)
		}
		for _, row := range rows[1:] {
			// A row that failed has no trip_date: its date column, if any;
			// either day first in a ; CSV (03.11.2026, as Excel saves a
			// priced file again), as calc reads it.
			day, from := get(row, "trip_date"), "trip_date"
			if day == "" {
				day, from = group(row, "date"), "date"
			}
			day, _ = comma.in("date", day, nil)
			// A priced row's date is one (a failed row's date, as given, is
			// counted with the errors under no month).
			if from == "trip_date" && day != "" && !isoDay.MatchString(day) && (slices.Contains(by, "month") || slices.Contains(by, "year")) {
				return fmt.Errorf("file %d: trip_date %q is no date (YYYY-MM-DD; with ; between columns, day first: 03.11.2026)", n+1, get(row, "trip_date"))
			}
			if !isoDay.MatchString(day) {
				day = ""
			}
			key := make([]string, len(by))
			for i, g := range by {
				switch {
				case g == "month" && len(day) >= 7:
					key[i] = day[:7]
				case g == "year" && len(day) >= 4:
					key[i] = day[:4]
				case g == "month" || g == "year":
				default:
					key[i] = group(row, g)
				}
			}
			k := strings.Join(key, "\x00")
			gr := groups[k]
			if gr == nil {
				gr = &reportGroup{key: key, sums: map[string]float64{}, have: map[string]bool{}}
				groups[k] = gr
			}
			gr.rows++
			if get(row, "error") != "" {
				gr.errs++
				continue
			}
			if shipmentRow(head, row, blocks) {
				gr.shipments++
			}
			for _, c := range reportSums {
				if v := get(row, c); v != "" {
					x, err := comma.number(v)
					if err != nil {
						return fmt.Errorf("file %d: %s %q: %w", n+1, c, v, err)
					}
					gr.sums[c] += x
					gr.have[c] = true
				}
			}
			if get(row, "data_type") == "primary" {
				x, _ := comma.number(get(row, "tkm"))
				gr.primary += x
			}
			if get(row, "complete") == "false" {
				gr.incomp++
			}
			if get(row, "fuel_complete") == "false" {
				gr.fuelInc++
			}
		}
	}
	if len(groups) == 0 {
		return errors.New("no rows")
	}
	list := make([]*reportGroup, 0, len(groups))
	for _, g := range groups {
		list = append(list, g)
	}
	sort.Slice(list, func(i, j int) bool { return slices.Compare(list[i].key, list[j].key) < 0 })
	w := csv.NewWriter(out)
	w.Comma = rune(first)
	w.Write(append(slices.Clone(by), reportColumns...))
	f := func(v float64, d int) string { return first.out(strconv.FormatFloat(v, 'f', d, 64)) }
	for _, g := range list {
		rec := append(slices.Clone(g.key), strconv.Itoa(g.rows), strconv.Itoa(g.shipments))
		for _, c := range reportSums {
			d := 2
			if c == "cargo_kg" {
				d = 0
			} else if c == "distance_km" || c == "empty_km" || c == "tkm" || c == "wtw_kg" || c == "ttw_kg" || c == "fuel_l" || c == "kwh" {
				d = 1
			}
			if !g.have[c] {
				rec = append(rec, "") // no row gave it (litres on shipment rows)
				continue
			}
			rec = append(rec, f(g.sums[c], d))
		}
		tkm, kg := g.sums["tkm"], g.sums["cargo_kg"]
		if tkm > 0 {
			rec = append(rec, f(1000*g.sums["wtw_kg"]/tkm, 1), f(g.sums["total_eur"]/tkm, 4))
		} else {
			rec = append(rec, "", "")
		}
		// Per 100 kg carried: a lane's surcharge for groupage.
		if kg > 0 {
			rec = append(rec, f(100*g.sums["total_eur"]/kg, 3), f(100*g.sums["road_toll_eur"]/kg, 3), f(100*g.sums["carbon_eur"]/kg, 3))
		} else {
			rec = append(rec, "", "", "")
		}
		if tkm > 0 {
			rec = append(rec, f(g.primary/tkm, 3))
		} else {
			rec = append(rec, "")
		}
		rec = append(rec, strconv.Itoa(g.incomp), strconv.Itoa(g.fuelInc), strconv.Itoa(g.errs))
		w.Write(rec)
	}
	w.Flush()
	return w.Error()
}
