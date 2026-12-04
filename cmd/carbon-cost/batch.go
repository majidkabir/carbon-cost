package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"regexp"
	"runtime/debug"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/majidkabir/carbon-cost/cost"
)

// batchWorkers is how many trips of a batch are priced at once: each asks
// Sootcase for a route.
const batchWorkers = 4

// MaxBatch is the most trips one batch request may hold.
const MaxBatch = 100

// batchTime is the time a batch of n trips may take, a minute a trip;
// the response may be written until a minute after it (the server's
// write timeout is shorter).
func batchTime(w http.ResponseWriter, n int) time.Duration {
	d := time.Duration(max(n, 1)) * time.Minute
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(d + time.Minute))
	return d
}

// BatchRequest is several trips to price (POST /v1/carbon-cost/batch).
type BatchRequest struct {
	// Trips are priced each on its own, as POST /v1/carbon-cost would; at
	// most 100.
	Trips []cost.Request `json:"trips"`
}

// BatchItem is one trip's result, or why it couldn't be priced.
type BatchItem struct {
	// Result is the priced trip, as POST /v1/carbon-cost answers it.
	Result *cost.Response `json:"result,omitempty"`
	// Error says why the trip wasn't priced.
	Error string `json:"error,omitempty"`
}

// BatchResponse holds the trips' results in the order asked.
type BatchResponse struct {
	// Results are the trips' results, in the order of the request's.
	Results []BatchItem `json:"results"`
}

// priceAll prices the trips, a few at a time, each result in its trip's
// place.
func priceAll(ctx context.Context, calc func(context.Context, cost.Request) (cost.Response, error), trips []cost.Request) []BatchItem {
	out := make([]BatchItem, len(trips))
	next := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < batchWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				// A trip that fails, even by a bug, is its own error, not
				// the server's: net/http recovers only its handler's
				// goroutine.
				func() {
					defer func() {
						if e := recover(); e != nil {
							log.Printf("batch trip %d: panic: %v\n%s", i, e, debug.Stack())
							out[i].Error = fmt.Sprintf("internal error: %v", e)
						}
					}()
					r, err := calc(ctx, trips[i])
					if err != nil {
						out[i].Error = err.Error()
						return
					}
					out[i].Result = &r
				}()
			}
		}()
	}
	for i := range trips {
		next <- i
	}
	close(next)
	wg.Wait()
	return out
}

// ownColumns are the result columns only this tool writes (not plain
// names a user's own file may have: distance_km, total_eur, tkm, error):
// a file with one was priced before.
var ownColumns = map[string]bool{"trip_date": true, "carbon_eur": true, "road_toll_eur": true, "fuel_co2_eur": true, "ets_eur": true, "area_charge_eur": true,
	"ferry_fare_eur": true, "eur_by_country": true, "with_fuel_eur": true, "trip_cost_eur": true, "eur_per_tkm": true, "g_co2e_per_tkm": true,
	"total_in_currency": true, "fuel_complete": true}

// minOld is the fewest result columns a pricing's block has (its
// trip_date and three more): a user's own trip_date beside one or two
// result names is no pricing.
const minOld = 4

// resultBlocks (for report) are the result columns of a priced file, one block
// per pricing, each its columns' places: every version's results start
// with trip_date, so a block runs from a trip_date to the next (or the
// end), and holds the result names in it, each once (a name again, or one
// that's no result's, is the user's own: a note column named error after
// the results). Its columns may be in any order, some deleted, but its
// trip_date; a block has at least minOld. A flag's name in it (currency,
// route) is the pricing's only beside a result column near it in
// csvColumns (currency beside g_co2e_per_tkm or total_in_currency), so
// one the user added after the results is read. Columns before the first
// trip_date are the user's.
func resultBlocks(head []string) [][]int {
	order := map[string]int{}
	for i, c := range csvColumns {
		order[c] = i
	}
	flags := calcFlagNames()
	name := func(k int) string { return strings.TrimSpace(strings.TrimPrefix(head[k], "\ufeff")) }
	var anchors []int
	for k := range head {
		if name(k) == "trip_date" {
			anchors = append(anchors, k)
		}
	}
	var out [][]int
	for n, a := range anchors {
		end := len(head)
		if n+1 < len(anchors) {
			end = anchors[n+1]
		}
		seen := map[string]bool{}
		var cols []int
		for k := a; k < end; k++ {
			if _, ok := order[name(k)]; ok && !seen[name(k)] {
				seen[name(k)] = true
				cols = append(cols, k)
			}
		}
		in := map[int]bool{}
		for _, k := range cols {
			in[k] = true
		}
		near := func(k, j int) bool {
			if !in[j] {
				return false
			}
			d := order[name(k)] - order[name(j)]
			return !flags[name(j)] && d >= -3 && d <= 3
		}
		// (route stays the pricing's wherever it is in the block: its
		// value, alt1 (a ferry), isn't a -route; a user's currency after
		// the results is the one flag people add there)
		cols = slices.DeleteFunc(cols, func(k int) bool { return name(k) == "currency" && !near(k, k-1) && !near(k, k+1) })
		if len(cols) >= minOld {
			out = append(out, cols)
		}
	}
	return out
}

// shipmentRow says whether a row is a shipment's of a file priced a row
// per shipment (blocks: the file's resultBlocks; none in a fresh file,
// whose own shipment_id and shipment_kg are labels): its pricing's
// shipment_id given (its shipment_kg may be deleted), or a shipment_id
// moved out of the results with the pricing's shipment_kg given (a trip's
// row has neither; a user's own shipment_id, an order number, no kg).
func shipmentRow(head, row []string, blocks [][]int) bool {
	in := map[int]bool{}
	for _, bl := range blocks {
		for _, k := range bl {
			in[k] = true
		}
	}
	has := func(n string, inside bool) bool {
		for k, h := range head {
			if strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")) == n && (!inside || in[k]) && k < len(row) && strings.TrimSpace(row[k]) != "" {
				return true
			}
		}
		return false
	}
	return len(blocks) > 0 && (has("shipment_id", true) || has("shipment_id", false) && has("shipment_kg", true))
}

// csvColumns are the result columns calc -csv adds after the input's.
// With -shipment-rows (rows=shipments on the server) a trip with
// shipments gives a row per shipment: shipment_id and shipment_kg set,
// the amounts its cost share, km, tonne-km and CO2e its own, and the
// litres, kWh, hours and empty km its tonne-km share (csvShipment).
var csvColumns = []string{"trip_date", "distance_km", "country_km", "total_eur", "carbon_eur", "road_toll_eur", "fuel_co2_eur", "ets_eur", "area_charge_eur", "ferry_fare_eur", "eur_by_country", "fuel_eur", "with_fuel_eur", "trip_cost_eur", "fuel_l", "kwh", "hours", "empty_km", "shipments", "shipment_id", "shipment_kg", "cargo_kg", "eur_per_tkm", "tkm", "wtw_kg", "ttw_kg", "g_co2e_per_tkm", "currency", "total_in_currency", "data_type", "route", "complete", "fuel_complete", "missing", "error"}

// calcCSV prices each row of a CSV file whose header names calc's flags
// (without the dash), each row's values on top of the command line's, and
// writes the rows back with the results added.
func calcCSV(c cost.Calculator, args []string, file string) error {
	var in io.Reader = os.Stdin
	if file != "-" {
		f, err := os.Open(file)
		if err != nil {
			return err
		}
		defer f.Close()
		in = f
	}
	base, perShipment := withoutFlag(withoutCSV(args), "shipment-rows")
	labels, err := priceCSV(context.Background(), c.Calculate, base, in, os.Stdout, calcFlagNames(), 0, perShipment)
	if len(labels) > 0 {
		fmt.Fprintf(os.Stderr, "calc -csv: columns kept as labels (no flag of that name): %s\n", strings.Join(labels, ", "))
	}
	return err
}

// webCSVFlags are the flags a CSV sent to the server may set: not those
// that read files or name servers.
func webCSVFlags() map[string]bool {
	ok := calcFlagNames()
	for _, f := range []string{"csv", "json", "path", "rfms", "vin", "sootcase"} {
		delete(ok, f)
	}
	return ok
}

// sniffComma is a CSV's separator, a semicolon (Excel's where the decimal
// symbol is a comma) or a comma: the one that splits its header into more
// of the known column names, else the one it has more of outside quotes
// (a label such as Kunde, Ort, PLZ needs no quotes in a ; CSV); and the
// CSV to read.
func sniffComma(in io.Reader, known map[string]bool) (io.Reader, csvLocale, error) {
	b, err := io.ReadAll(in)
	if err != nil {
		return nil, 0, err
	}
	head := bytes.TrimPrefix(b, []byte("\ufeff"))
	score := func(sep byte) (names, seps int) {
		cell, quoted := []byte{}, false
		end := func() {
			if known[strings.TrimPrefix(strings.TrimSpace(string(cell)), "-")] {
				names++
			}
			cell = cell[:0]
		}
		for _, c := range head {
			switch {
			case c == '"':
				quoted = !quoted
			case quoted:
				cell = append(cell, c)
			case c == '\n':
				end()
				return
			case c == sep:
				seps++
				end()
			default:
				cell = append(cell, c)
			}
		}
		end()
		return
	}
	sn, ss := score(';')
	cn, cs := score(',')
	// (Without Excel's BOM: before a quoted first cell it is a parse error.)
	if sn > cn || sn == cn && ss > cs {
		return bytes.NewReader(head), ';', nil
	}
	return bytes.NewReader(head), ',', nil
}

// listFlags are calc's flags whose value holds numbers in a list
// (country-km DE=320,PL=410; shipments A:12000:0-2).
var listFlags = map[string]bool{"country-km": true, "fuel-bought": true, "shipments": true, "tolled-share": true, "motorway-share": true,
	"fx": true, "env-zone-km": true, "diesel-price": true}

// pointed is a list cell of a ; CSV with its decimal commas made points;
// there a decimal comma is one: 3,200 is 3.2, written 3.2000, as 3.200
// would be refused (3200 the European way, or 3.2?).
func pointed(v string) string {
	return digitComma.ReplaceAllStringFunc(v, func(m string) string {
		sm := digitComma.FindStringSubmatch(m)
		if len(sm[2]) <= 3 && len(sm[3]) == 3 {
			sm[3] += "0"
		}
		return sm[1] + sm[2] + "." + sm[3]
	})
}

// digitComma is a number with a decimal comma.
var digitComma = regexp.MustCompile(`(^|[^0-9.])([0-9]+),([0-9]+)`)

// groupedInList is a number such as 12.500 in a list.
var groupedInList = regexp.MustCompile(`(?:^|[=:,;\s])-?\d{1,3}(?:\.\d{3})+(?:$|[,;:\s])`)

// csvLocale is a CSV's separator. Excel separates by semicolons where the
// decimal symbol is a comma; there numbers have a decimal comma (28,5;
// 12.500,5) and dates the day first (03.11.2026, 03-11-2026, 03/11/2026).
type csvLocale rune

var (
	commaNumber   = regexp.MustCompile(`^-?\d+(?:\.\d{3})*,\d+$`)
	groupedNumber = regexp.MustCompile(`^-?\d{1,3}(?:\.\d{3})+$`)
	pointNumber   = regexp.MustCompile(`^-?\d+\.\d+$`)
	dayFirst      = regexp.MustCompile(`^(\d{1,2})[./-](\d{1,2})[./-](\d{4})$`)
	isoDay        = regexp.MustCompile(`^\d{4}-\d\d-\d\d`)
)

// in is a row's value for a flag, as calc reads it: in a ; CSV a number's
// decimal comma made a point, alone or in a list, and a date YYYY-MM-DD.
// A number such as 12.500 (12500, or 12.5?) is refused.
func (l csvLocale) in(name, v string, numeric map[string]bool) (string, error) {
	if l != ';' {
		return v, nil
	}
	if m := dayFirst.FindStringSubmatch(v); m != nil && name == "date" {
		d, _ := strconv.Atoi(m[1])
		mo, _ := strconv.Atoi(m[2])
		return fmt.Sprintf("%s-%02d-%02d", m[3], mo, d), nil
	}
	if listFlags[name] {
		if groupedInList.MatchString(v) {
			return "", fmt.Errorf("%s %q: with ; between columns, 12.500 is 12500 or 12.5: write 12500 or 12,5", name, v)
		}
		// Its decimal commas (CZK=24,305; A:12000,5:0-2; ldm=2,4) made
		// points: here a comma between digits is one, but in a shipment's
		// id (A:..., or 4711,4712:...) or after a decimal point.
		if name != "shipments" {
			return pointed(v), nil
		}
		ships := strings.Split(v, ";")
		for i, sh := range ships {
			parts := strings.Split(sh, ":")
			for k := 1; k < len(parts); k++ {
				parts[k] = pointed(parts[k])
			}
			ships[i] = strings.Join(parts, ":")
		}
		return strings.Join(ships, ";"), nil
	}
	if !numeric[name] {
		return v, nil
	}
	// A whole number (mass-kg, axles).
	if calcIntFlags()[name] {
		// 40.000: a thousand grouped (40000) or 40? Refused, with the
		// way that reads one way. 5,000 has a decimal comma here: 5.
		if groupedNumber.MatchString(v) {
			return "", fmt.Errorf("%s %q: a whole number: %s", name, v, strings.ReplaceAll(v, ".", ""))
		}
		if commaNumber.MatchString(v) {
			if x, err := strconv.ParseFloat(l.point(v), 64); err == nil && x == math.Trunc(x) {
				return strconv.FormatFloat(x, 'f', -1, 64), nil
			}
		}
		if strings.ContainsAny(v, ".,") {
			return "", fmt.Errorf("%s %q: a whole number", name, v)
		}
		return v, nil
	}
	if groupedNumber.MatchString(v) {
		return "", fmt.Errorf("%s %q: with ; between columns, a decimal comma: %s or %s", name, v, strings.ReplaceAll(v, ".", ""), strings.Replace(v, ".", ",", 1))
	}
	return l.point(v), nil
}

// point is a number with a decimal point.
func (l csvLocale) point(v string) string {
	if l == ';' && commaNumber.MatchString(v) {
		return strings.Replace(strings.ReplaceAll(v, ".", ""), ",", ".", 1)
	}
	return v
}

// number reads a priced CSV's number.
func (l csvLocale) number(v string) (float64, error) {
	if l == ';' && groupedNumber.MatchString(v) {
		return 0, fmt.Errorf("12.500 is 12500 or 12.5: write 12500 or 12,5")
	}
	return strconv.ParseFloat(l.point(v), 64)
}

// out writes a result's number with the CSV's decimal symbol.
func (l csvLocale) out(v string) string {
	if l == ';' && pointNumber.MatchString(v) {
		return strings.Replace(v, ".", ",", 1)
	}
	return v
}

// csvText are the result columns that aren't numbers.
var csvText = map[string]bool{"trip_date": true, "country_km": true, "eur_by_country": true, "shipment_id": true, "currency": true, "data_type": true, "route": true, "complete": true, "fuel_complete": true, "missing": true, "error": true}

// csvLists are the result columns that are lists of key=number.
var csvLists = map[string]bool{"country_km": true, "eur_by_country": true, "shipments": true}

// outRow writes a row of results (csvColumns) with the CSV's decimal
// symbol, the lists' numbers too (DE=320,5;DK=100,0), as it reads them.
func (l csvLocale) outRow(cells []string) []string {
	for i := range cells {
		switch {
		case i >= len(csvColumns):
		case csvLists[csvColumns[i]] && cells[i] != "":
			es := strings.Split(cells[i], ";")
			for k, e := range es {
				if j := strings.LastIndex(e, "="); j >= 0 {
					es[k] = e[:j+1] + l.out(e[j+1:])
				}
			}
			cells[i] = strings.Join(es, ";")
		case !csvText[csvColumns[i]]:
			cells[i] = l.out(cells[i])
		}
	}
	return cells
}

// calcIntFlags are calc's flags that take a whole number.
var calcIntFlags = sync.OnceValue(func() map[string]bool {
	names := map[string]bool{}
	parseCalcWith(nil, flag.ContinueOnError, func(fs *flag.FlagSet) {
		fs.VisitAll(func(f *flag.Flag) {
			if g, ok := f.Value.(flag.Getter); ok {
				switch g.Get().(type) {
				case int, int64, uint, uint64:
					names[f.Name] = true
				}
			}
		})
	})
	return names
})

// calcNumberFlags are calc's flags that take a number.
func calcNumberFlags() map[string]bool {
	names := map[string]bool{}
	parseCalcWith(nil, flag.ContinueOnError, func(fs *flag.FlagSet) {
		fs.VisitAll(func(f *flag.Flag) {
			if g, ok := f.Value.(flag.Getter); ok {
				switch g.Get().(type) {
				case float64, int, int64, uint, uint64:
					names[f.Name] = true
				}
			}
		})
	})
	return names
}

// priceCSV prices each row of a CSV whose header names flags (allowed;
// other columns are kept as labels, and returned), on top of base, and
// writes the rows back with the results added. maxRows > 0 limits the
// rows; perShipment writes a row per shipment of a trip that has them.
func priceCSV(ctx context.Context, calc func(context.Context, cost.Request) (cost.Response, error), base []string, in io.Reader, out io.Writer,
	allowed map[string]bool, maxRows int, perShipment bool) ([]string, error) {
	in, comma, err := sniffComma(in, allowed)
	if err != nil {
		return nil, fmt.Errorf("csv: %w", err)
	}
	rd := csv.NewReader(in)
	rd.Comma, rd.FieldsPerRecord = rune(comma), -1
	rows, err := rd.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("csv: %w", err)
	}
	numeric := calcNumberFlags()
	if len(rows) < 2 {
		return nil, fmt.Errorf("csv: a header and at least one row are needed")
	}
	if maxRows > 0 && len(rows)-1 > maxRows {
		return nil, fmt.Errorf("csv: at most %d rows", maxRows)
	}
	head := rows[0]
	if len(head) > 0 {
		head[0] = strings.TrimPrefix(head[0], "\ufeff") // a BOM from Excel
	}
	// A file priced before: refused, not read again. Its result columns
	// can't be told from the user's once moved, deleted or added to in a
	// spreadsheet; the trips' own file is priced again instead. Known by
	// any of the tool's own result columns (trip_date, or one deleted, the
	// rest: no file of the user's has them).
	for _, h := range head {
		if h = strings.TrimSpace(h); ownColumns[h] {
			return nil, fmt.Errorf("csv: a file priced before (it has the result column %s): price the trips' own file again (if %s is a column of yours, rename it)", h, h)
		}
	}
	// Columns that name no flag (a truck, an order number) are kept as
	// they are; a typo in a flag's name shows in this list.
	var labels []string
	for _, name := range head {
		if n := strings.TrimPrefix(strings.TrimSpace(name), "-"); n != "" && !allowed[n] {
			labels = append(labels, n)
		}
	}
	trips, bad, shipped := make([]cost.Request, len(rows)-1), make([]string, len(rows)-1), make([]bool, len(rows)-1)
	for i, row := range rows[1:] {
		// More cells than the header names: a cell with the separator in
		// it, unquoted (DE=320,PL=410 in a comma CSV), not to be cut.
		if len(row) > len(head) && slices.ContainsFunc(row[len(head):], func(c string) bool { return strings.TrimSpace(c) != "" }) {
			bad[i] = fmt.Sprintf("%d cells, the header names %d: quote a cell with %q in it (\"DE=320%sPL=410\")", len(row), len(head), rune(comma), string(rune(comma)))
			continue
		}
		a := slices.Clone(base)
		for k, name := range head {
			name = strings.TrimPrefix(strings.TrimSpace(name), "-")
			cell := ""
			if k < len(row) {
				cell = strings.TrimSpace(row[k])
			}
			if cell != "" && allowed[name] {
				v, err := comma.in(name, cell, numeric)
				if err != nil {
					bad[i] = err.Error()
					break
				}
				a = append(a, "-"+name+"="+v)
			}
		}
		if bad[i] != "" {
			continue
		}
		req, _, err := parseCalc(a, flag.ContinueOnError)
		if err != nil {
			bad[i] = err.Error()
			continue
		}
		trips[i] = req
		// Shipments given (the row's, or the command line's), not the one
		// -return makes of the cargo.
		shipped[i] = slices.ContainsFunc(a, func(x string) bool {
			x = strings.TrimLeft(x, "-")
			return x == "shipments" || strings.HasPrefix(x, "shipments=")
		})
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(len(trips))*time.Minute)
	defer cancel()
	todo, at := []cost.Request{}, []int{}
	for i, r := range trips {
		if bad[i] == "" {
			todo, at = append(todo, r), append(at, i)
		}
	}
	res := priceAll(ctx, calc, todo)
	w := csv.NewWriter(out)
	w.Comma = rune(comma)
	w.Write(append(slices.Clone(head), csvColumns...))
	items := make([]BatchItem, len(trips))
	for k, i := range at {
		items[i] = res[k]
	}
	for i, row := range rows[1:] {
		for len(row) < len(head) {
			row = append(row, "")
		}
		// A row refused for more cells than the header names keeps them,
		// in its last cell (quoted), not cut off; blank ones are cut.
		if len(row) > len(head) && len(head) > 0 && slices.ContainsFunc(row[len(head):], func(c string) bool { return strings.TrimSpace(c) != "" }) {
			row = append(slices.Clone(row[:len(head)-1]), strings.Join(row[len(head)-1:], string(rune(comma))))
		}
		if bad[i] != "" {
			items[i].Error = bad[i]
		}
		// A trip with shipments given, one too (its id), or several.
		if r := items[i].Result; perShipment && r != nil && (len(r.Shipments) > 1 || shipped[i]) {
			var out [][]string
			for _, sh := range r.Shipments {
				out = append(out, csvShipment(r, sh))
			}
			sumToTrip(out, csvResult(items[i], shipped[i]))
			for _, o := range out {
				w.Write(append(slices.Clone(row[:len(head)]), comma.outRow(o)...))
			}
			continue
		}
		w.Write(append(row[:len(head)], comma.outRow(csvResult(items[i], shipped[i]))...))
	}
	w.Flush()
	return labels, w.Error()
}

// sumToTrip puts each shipment row's rounding off its trip's on the last
// row, column by column, so a report's sums over shipment rows are the
// trips' to the cent (each share rounded on its own: 3.88 + 5.43 of 9.30).
// Only a rounding's worth (half a unit a row) is moved.
func sumToTrip(rows [][]string, trip []string) {
	if len(rows) < 2 {
		return
	}
	for j, c := range csvColumns {
		if !additive[c] {
			continue
		}
		want, err := strconv.ParseFloat(trip[j], 64)
		if err != nil {
			continue
		}
		dec := 0
		if k := strings.IndexByte(trip[j], '.'); k >= 0 {
			dec = len(trip[j]) - k - 1
		}
		sum, ok := 0.0, true
		for _, r := range rows {
			v, err := strconv.ParseFloat(r[j], 64)
			ok = ok && err == nil
			sum += v
		}
		unit := math.Pow(10, -float64(dec))
		if d := want - sum; ok && math.Abs(d) > unit/10 && math.Abs(d) <= unit/2*float64(len(rows))+unit/10 {
			last, _ := strconv.ParseFloat(rows[len(rows)-1][j], 64)
			rows[len(rows)-1][j] = strconv.FormatFloat(last+d, 'f', dec, 64)
		}
	}
}

// additive are the result columns a trip's shipment rows share out.
var additive = map[string]bool{"total_eur": true, "carbon_eur": true, "road_toll_eur": true, "fuel_co2_eur": true, "ets_eur": true, "area_charge_eur": true,
	"ferry_fare_eur": true, "fuel_eur": true, "with_fuel_eur": true, "trip_cost_eur": true, "fuel_l": true, "kwh": true, "hours": true, "empty_km": true,
	"total_in_currency": true}

// csvResult is a result's columns (csvColumns); shipped: the trip's
// shipments were given (one is named in the shipments column too).
func csvResult(it BatchItem, shipped bool) []string {
	if it.Result == nil {
		out := make([]string, len(csvColumns))
		out[len(out)-1] = it.Error
		return out
	}
	r := it.Result
	by, byCC := map[string]float64{}, map[string]float64{}
	for _, l := range r.Lines {
		by[l.Charge] += l.AmountEUR
		if l.Country != "" {
			byCC[l.Country] += l.AmountEUR
		}
	}
	var cc []string
	for c, v := range byCC {
		cc = append(cc, fmt.Sprintf("%s=%.2f", c, v))
	}
	sort.Strings(cc)
	var km []string
	for cc, v := range r.CountryKm {
		km = append(km, fmt.Sprintf("%s=%.1f", cc, v))
	}
	sort.Strings(km)
	var miss []string
	for _, m := range r.Missing {
		miss = append(miss, m.Message())
	}
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }
	var fuel, empty string
	if r.Trip != nil {
		fuel, empty = f(r.Trip.FuelL), strconv.FormatFloat(r.Trip.EmptyKm, 'f', 1, 64)
	}
	// Each shipment's share: id=EUR.
	var ships []string
	if len(r.Shipments) > 1 || shipped {
		for _, s := range r.Shipments {
			ships = append(ships, s.ID+"="+f(s.TotalEUR))
		}
	}
	var cur, curTotal string
	if c := r.InCurrency; c != nil {
		cur, curTotal = c.Currency, f(c.Total)
	}
	var fuelEUR, withFuel, tripCost, hours, kwh string
	if r.Fuel != nil {
		fuelEUR, withFuel = f(r.Fuel.EUR), f(r.WithFuelEUR)
	}
	if e := r.Electricity; e != nil {
		fuelEUR, withFuel, kwh = f(e.EUR), f(r.WithFuelEUR), strconv.FormatFloat(e.KWh, 'f', 1, 64)
	}
	if r.TripCostEUR > 0 {
		tripCost = f(r.TripCostEUR)
	}
	// Whether fuel_eur prices every litre (complete is the charges').
	fuelComplete := ""
	if r.Fuel != nil {
		fuelComplete = strconv.FormatBool(r.Fuel.Complete)
	} else if r.Electricity != nil {
		fuelComplete = "true"
	}
	if r.Trip != nil {
		hours = f(r.Trip.Hours)
	}
	var tkm, kg float64
	for _, s := range r.Shipments {
		tkm += s.TKm
		kg += s.WeightKg
	}
	// The route priced, when alternatives were asked for: its id and ferries.
	var route string
	for _, o := range r.Routes {
		if o.Chosen {
			route = o.ID
			if len(o.Ferries) > 0 {
				route += " (" + strings.Join(o.Ferries, ", ") + ")"
			}
		}
	}
	return []string{r.Date, strconv.FormatFloat(r.DistanceKm, 'f', 1, 64), strings.Join(km, ";"),
		f(r.TotalEUR), f(r.CarbonEUR), f(by[cost.RoadToll]), f(by[cost.FuelCO2]), f(by[cost.FerryETS] + by[cost.FerryUKETS] + by[cost.ETS2]), f(by[cost.AreaCharge]), f(by[cost.FerryFare]), strings.Join(cc, ";"),
		fuelEUR, withFuel, tripCost, fuel, kwh, hours, empty, strings.Join(ships, ";"), "", "", strconv.FormatFloat(kg, 'f', -1, 64), strconv.FormatFloat(r.EURPerTkm, 'f', 4, 64), strconv.FormatFloat(tkm, 'f', 1, 64),
		strconv.FormatFloat(r.WTWKg, 'f', 1, 64), strconv.FormatFloat(r.TTWKg, 'f', 1, 64), f(r.IntensityG), cur, curTotal, r.DataType, route,
		strconv.FormatBool(r.Complete), fuelComplete, strings.Join(miss, "; "), ""}
}

// csvShipment is a shipment's columns (csvColumns): its share of the
// trip's amounts and CO2e, its own km and tonne-km.
func csvShipment(r *cost.Response, s cost.ShipmentCost) []string {
	out := csvResult(BatchItem{Result: r}, true)
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }
	set := func(col, v string) { out[slices.Index(csvColumns, col)] = v }
	set("distance_km", strconv.FormatFloat(s.DistanceKm, 'f', 1, 64))
	var cc []string
	for c, v := range s.ByCountry {
		cc = append(cc, fmt.Sprintf("%s=%.2f", c, v))
	}
	sort.Strings(cc)
	set("country_km", "")
	set("total_eur", f(s.TotalEUR))
	set("carbon_eur", f(s.CarbonEUR))
	set("road_toll_eur", f(s.ByCharge[cost.RoadToll]))
	set("fuel_co2_eur", f(s.ByCharge[cost.FuelCO2]))
	set("ets_eur", f(s.ByCharge[cost.FerryETS]+s.ByCharge[cost.FerryUKETS]+s.ByCharge[cost.ETS2]))
	set("area_charge_eur", f(s.ByCharge[cost.AreaCharge]))
	set("ferry_fare_eur", f(s.ByCharge[cost.FerryFare]))
	set("fuel_eur", "")
	set("with_fuel_eur", "")
	if r.Fuel != nil || r.Electricity != nil {
		set("fuel_eur", f(s.FuelEUR))
		set("with_fuel_eur", f(s.WithFuelEUR))
	}
	if r.InCurrency != nil {
		set("total_in_currency", f(s.TotalInCurrency))
	}
	set("trip_cost_eur", "")
	if r.TripCostEUR > 0 {
		set("trip_cost_eur", f(s.TripCostEUR))
	}
	// The trip's litres, kWh, hours and empty km by the shipment's share of
	// its tonne-km (its costs go by cost_share_by): a report's sums over
	// shipment rows are the trip's, and the road litres go as the road
	// CO2e does; by CO2e, a ferry's would move the truck's litres to the
	// shipment on board (29 November 2026).
	var tkm float64
	for _, sh := range r.Shipments {
		tkm += sh.TKm
	}
	part := s.Share
	if tkm > 0 {
		part = s.TKm / tkm
	}
	share := func(col string) {
		if v, err := strconv.ParseFloat(out[slices.Index(csvColumns, col)], 64); err == nil {
			out[slices.Index(csvColumns, col)] = strconv.FormatFloat(v*part, 'f', 2, 64)
		}
	}
	for _, col := range []string{"fuel_l", "kwh", "hours", "empty_km"} {
		share(col)
	}
	set("eur_by_country", strings.Join(cc, ";"))
	set("shipments", "")
	set("shipment_id", s.ID)
	set("shipment_kg", strconv.FormatFloat(s.WeightKg, 'f', -1, 64))
	set("cargo_kg", strconv.FormatFloat(s.WeightKg, 'f', -1, 64))
	set("eur_per_tkm", "")
	if s.TKm > 0 {
		set("eur_per_tkm", strconv.FormatFloat(s.TotalEUR/s.TKm, 'f', 4, 64))
	}
	set("tkm", strconv.FormatFloat(s.TKm, 'f', 1, 64))
	set("wtw_kg", strconv.FormatFloat(s.WTWKg, 'f', 1, 64))
	set("ttw_kg", strconv.FormatFloat(s.TTWKg, 'f', 1, 64))
	set("g_co2e_per_tkm", f(s.IntensityG))
	return out
}

// withoutFlag drops a bool flag from the arguments, and says whether it
// was there (as -name, --name or -name=true).
func withoutFlag(args []string, name string) ([]string, bool) {
	var out []string
	on := false
	for _, a := range args {
		f := strings.TrimLeft(a, "-")
		if f == name {
			on = true
			continue
		}
		// Each of the flag package's spellings (=TRUE, =t, =0, ...).
		if v, ok := strings.CutPrefix(f, name+"="); ok {
			if b, err := strconv.ParseBool(v); err == nil {
				on = b
				continue
			}
		}
		out = append(out, a)
	}
	return out, on
}

// withoutCSV drops -csv and its value from calc's arguments.
func withoutCSV(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-csv" || a == "--csv":
			i++
		case strings.HasPrefix(a, "-csv=") || strings.HasPrefix(a, "--csv="):
		default:
			out = append(out, a)
		}
	}
	return out
}
