package cost

// A trip's ORCT usage, exported once and priced on any later date
// (docs/requirements/carbon-cost-usage.md of majidkabir/toll-index): the
// toll index prices the same fixed trips every month, so only a tariff
// may move its values, not a newer route or a carbon-cost change.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"time"

	"github.com/majidkabir/carbon-cost/fx"
	"github.com/majidkabir/carbon-cost/orct"
	"github.com/majidkabir/carbon-cost/rates"
	"github.com/majidkabir/carbon-cost/tariffs"
)

// UsageExport is a trip's ORCT usage (POST /v1/carbon-cost/usage).
type UsageExport struct {
	// CarbonCost is the release that exported it.
	CarbonCost string `json:"carbon_cost"`
	// Request is the request as decoded, its date filled in.
	Request Request `json:"request"`
	// Path is the route the usage came from: the one priced, legs one
	// after the other ([lon, lat]); the request's own path when given.
	Path      [][2]float64       `json:"path"`
	CountryKm map[string]float64 `json:"country_km"`
	RegionKm  map[string]float64 `json:"region_km"`
	Usage     *orct.Usage        `json:"usage"`
	// EventsMeta[i] and QuantitiesMeta[i] say which line of
	// /v1/carbon-cost Usage.Events[i] and Usage.Quantities[i] go to.
	EventsMeta     []UseMeta `json:"events_meta"`
	QuantitiesMeta []UseMeta `json:"quantities_meta"`
	// Datasets are those the usage names, by id.
	Datasets []UsageDataset `json:"datasets"`
	// OutsideUsage are the trip's charges priced without an ORCT dataset.
	OutsideUsage []OutsideCharge `json:"outside_usage"`
	// Statement is the usage priced on the trip's own date.
	Statement *orct.Statement `json:"statement"`
	// Complete is /v1/carbon-cost's for the trip.
	Complete   bool       `json:"complete"`
	Provenance Provenance `json:"provenance"`
}

// UseMeta is the line of /v1/carbon-cost a use goes to: its kind
// (road_toll, ferry_fare, area_charge or fuel_co2), country and region
// (ISO 3166-2 where its dataset is regional).
type UseMeta struct {
	Kind    string `json:"kind"`
	Country string `json:"country"`
	Region  string `json:"region"`
}

// UsageDataset is a dataset a usage names: its ORCT header's version
// (null without one), its file (GET /v1/rates/{file}) and the SHA-256 of
// the file's bytes.
type UsageDataset struct {
	ID      string  `json:"id"`
	Version *string `json:"version"`
	File    string  `json:"file"`
	SHA256  string  `json:"sha256"`
}

// OutsideCharge is a charge of the trip priced without an ORCT dataset.
type OutsideCharge struct {
	Charge  string `json:"charge"`
	Country string `json:"country,omitempty"`
	Reason  string `json:"reason"`
}

// ManyVehiclesError: the trip is priced with more than one vehicle or
// payment (a fare by the load on board, each leg of a round at its own
// load), which one ORCT usage can't hold.
type ManyVehiclesError struct{}

func (ManyVehiclesError) Error() string {
	return "this trip is priced with more than one vehicle (a fare by the load on board, each leg at its own load): one ORCT usage has one vehicle, so it can't be exported; give the trip without stops or shipments"
}

// usageRec records what the trip's pricer passes to orct.Calculate.
type usageRec struct {
	started bool
	vehicle map[string]any
	payment []string
	many    bool
	events  []orct.Event
	quants  []orct.Quantity
	tables  map[string]*tariffs.Dataset
	path    [][2]float64
}

// add records one batch's usage as priced, with the tables it names.
func (r *usageRec) add(u *orct.Usage, tables []*tariffs.Dataset) {
	if !r.started {
		r.started, r.vehicle, r.payment = true, maps.Clone(u.Vehicle), slices.Clone(u.Payment)
	} else if !reflect.DeepEqual(r.vehicle, u.Vehicle) || !slices.Equal(r.payment, u.Payment) {
		r.many = true
	}
	r.events = append(r.events, u.Events...)
	r.quants = append(r.quants, u.Quantities...)
	if r.tables == nil {
		r.tables = map[string]*tariffs.Dataset{}
	}
	for _, d := range tables {
		r.tables[d.ID] = d
	}
}

// metaOf is a use's line: its lineMeta, else its dataset's (as price
// takes it).
func metaOf(ref any, ds *tariffs.Dataset) UseMeta {
	if m, ok := ref.(*lineMeta); ok && m != nil {
		return UseMeta{Kind: m.charge, Country: m.country, Region: m.region}
	}
	if m, ok := ref.(*UseMeta); ok && m != nil {
		return *m
	}
	return derivedMeta(ds)
}

// derivedMeta is the line a use of ds goes to, from the dataset alone.
func derivedMeta(ds *tariffs.Dataset) UseMeta {
	if ds == nil {
		return UseMeta{Kind: RoadToll}
	}
	m := UseMeta{Kind: RoadToll, Country: ds.Country, Region: ds.Region}
	switch ds.Kind {
	case tariffs.Crossings:
		if ferry := false; ds.Ext("ferry", &ferry) && ferry {
			m.Kind = FerryFare
		}
	case tariffs.Zone:
		m.Kind = AreaCharge
	case tariffs.FuelCO2:
		m.Kind = FuelCO2
	}
	return m
}

// byDataset is uses grouped by dataset in the order each first comes,
// their own order kept within.
func byDataset[T any](xs []T, id func(T) string) []T {
	var order []string
	groups := map[string][]T{}
	for _, x := range xs {
		k := id(x)
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], x)
	}
	out := make([]T, 0, len(xs))
	for _, k := range order {
		out = append(out, groups[k]...)
	}
	return out
}

// datasetsOf lists the datasets a usage names, by id.
func (c Calculator) datasetsOf(u *orct.Usage, known map[string]*tariffs.Dataset) ([]UsageDataset, []*orct.Dataset, error) {
	ids := map[string]bool{}
	for _, e := range u.Events {
		ids[e.Dataset] = true
	}
	for _, q := range u.Quantities {
		ids[q.Dataset] = true
	}
	var list []UsageDataset
	var docs []*orct.Dataset
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		d := known[id]
		if d == nil {
			d = c.dataset(id)
		}
		if d == nil {
			return nil, nil, fmt.Errorf("dataset %s isn't in this release", id)
		}
		b, ok := c.Tariffs.Raw(d.File)
		if !ok {
			return nil, nil, fmt.Errorf("dataset %s: no file %s", id, d.File)
		}
		sum := sha256.Sum256(b)
		ud := UsageDataset{ID: id, File: d.File, SHA256: hex.EncodeToString(sum[:])}
		if v := d.Doc.Header.Version; v != "" {
			ud.Version = &v
		}
		list = append(list, ud)
		docs = append(docs, d.Dataset)
	}
	return list, docs, nil
}

// dataset is the dataset of an id, nil if none.
func (c Calculator) dataset(id string) *tariffs.Dataset {
	if c.Tariffs == nil {
		return nil
	}
	for _, d := range c.Tariffs.All {
		if d.ID == id {
			return d
		}
	}
	return nil
}

// outsideReasons are the charges priced without an ORCT dataset.
var outsideReasons = map[string]string{
	FerryETS:   "the EU ETS on the crossing, priced from EU MRV ship data or the line's surcharge, not an ORCT dataset",
	FerryUKETS: "the UK ETS on the crossing, priced from MRV ship data, not an ORCT dataset",
	ETS2:       "the EU ETS2 on the fuel, priced from the trip's CO2 and the price given, not an ORCT dataset",
}

// Usage prices the trip as Calculate does and exports the ORCT usage of
// its road tolls, ferry fares, area charges and CO2 prices on fuel.
func (c Calculator) Usage(ctx context.Context, req Request) (UsageExport, error) {
	req.wantUsage = true
	out, err := c.Calculate(ctx, req)
	if err != nil {
		return UsageExport{}, err
	}
	rec := out.usage
	if rec == nil {
		rec = &usageRec{}
	}
	if rec.many {
		return UsageExport{}, ManyVehiclesError{}
	}
	vehicle := rec.vehicle
	if vehicle == nil {
		vehicle = vehicleOf(req.Truck)
	}
	u := &orct.Usage{ORCTUsage: "0.3", Vehicle: vehicle, Payment: rec.payment,
		Events:     byDataset(rec.events, func(e orct.Event) string { return e.Dataset }),
		Quantities: byDataset(rec.quants, func(q orct.Quantity) string { return q.Dataset })}
	list, docs, err := c.datasetsOf(u, rec.tables)
	if err != nil {
		return UsageExport{}, err
	}
	ex := UsageExport{CarbonCost: c.Version, Request: req, Path: rec.path, CountryKm: out.CountryKm, RegionKm: out.RegionKm,
		Usage: u, EventsMeta: []UseMeta{}, QuantitiesMeta: []UseMeta{}, Datasets: list, OutsideUsage: []OutsideCharge{},
		Complete: out.Complete, Provenance: out.Provenance}
	ex.Request.Date = out.Date
	if ex.Path == nil {
		ex.Path = [][2]float64{}
	}
	if ex.RegionKm == nil {
		ex.RegionKm = map[string]float64{}
	}
	tableOf := func(id string) *tariffs.Dataset {
		if d := rec.tables[id]; d != nil {
			return d
		}
		return c.dataset(id)
	}
	for _, e := range u.Events {
		ex.EventsMeta = append(ex.EventsMeta, metaOf(e.Ref, tableOf(e.Dataset)))
	}
	for _, q := range u.Quantities {
		ex.QuantitiesMeta = append(ex.QuantitiesMeta, metaOf(q.Ref, tableOf(q.Dataset)))
	}
	for _, l := range out.Lines {
		if why, ok := outsideReasons[l.Charge]; ok && !slices.ContainsFunc(ex.OutsideUsage, func(o OutsideCharge) bool { return o.Charge == l.Charge && o.Country == l.Country }) {
			ex.OutsideUsage = append(ex.OutsideUsage, OutsideCharge{Charge: l.Charge, Country: l.Country, Reason: why})
		}
	}
	ex.Statement = orct.Calculate(docs, u)
	return ex, nil
}

// UsagePriceRequest prices a stored usage on another date (POST
// /v1/carbon-cost/usage/price).
type UsagePriceRequest struct {
	Usage orct.Usage `json:"usage"`
	// EventsMeta and QuantitiesMeta: the export's, one per event and
	// quantity; without them each use's line is its dataset's.
	EventsMeta     []UseMeta `json:"events_meta,omitempty"`
	QuantitiesMeta []UseMeta `json:"quantities_meta,omitempty"`
	Date           string    `json:"date"`
	// Truck, when given, is the vehicle (the usage's load_kg kept).
	Truck             *rates.Truck `json:"truck,omitempty"`
	IncludeQuantities bool         `json:"include_quantities,omitempty"`
}

// UsagePrice is a stored usage priced on a date.
type UsagePrice struct {
	CarbonCost string `json:"carbon_cost"`
	Date       string `json:"date"`
	// Usage is the re-dated usage exactly as priced.
	Usage     *orct.Usage     `json:"usage"`
	Datasets  []UsageDataset  `json:"datasets"`
	Statement *orct.Statement `json:"statement"`
	// Lines are the statement's, one for one.
	Lines  []UsageLine  `json:"lines"`
	Totals []orct.Total `json:"totals"`
	// Rates are the ECB's euro rates of the date for the totals'
	// currencies other than the euro.
	Rates    []UsageRate  `json:"rates"`
	Complete bool         `json:"complete"`
	Issues   []orct.Issue `json:"issues"`
	Notes    []string     `json:"notes"`
}

// UsageLine is a statement line with its kind, country and region, and
// its component as one of infrastructure, air, noise, air_noise, co2 and
// toll.
type UsageLine struct {
	Kind      string   `json:"kind"`
	Country   string   `json:"country"`
	Region    string   `json:"region"`
	Dataset   string   `json:"dataset"`
	Charge    string   `json:"charge"`
	Component string   `json:"component"`
	Currency  string   `json:"currency"`
	Amount    orct.Dec `json:"amount"`
}

// UsageRate is a currency's ECB euro reference rate (units per euro, as
// the ECB publishes it) and the ECB day it is of.
type UsageRate struct {
	Currency string `json:"currency"`
	PerEUR   string `json:"per_eur"`
	RateDate string `json:"rate_date"`
}

// UsageError is a usage that can't be priced as given (the caller's).
type UsageError struct{ Msg string }

func (e *UsageError) Error() string { return e.Msg }

// partOf is a charge's part as the toll index has them: by its ORCT
// component alone (not carbon-cost's labels), toll for point, od and area
// charges and every component the law doesn't split.
func partOf(ch *orct.Charge) string {
	if ch == nil {
		return rates.Toll
	}
	switch ch.Type {
	case "point", "od", "area":
		return rates.Toll
	}
	switch ch.Component {
	case "infrastructure":
		return rates.Infrastructure
	case "air_pollution":
		return rates.Air
	case "noise":
		return rates.Noise
	case "air_pollution_noise":
		return rates.AirNoise
	case "co2", "carbon_price":
		return rates.CO2
	}
	return rates.Toll
}

// PriceUsage prices a stored usage on another date: every use moved by
// the same days (each keeping its local time), each named in the
// version of its scheme in force then, priced by ORCT, with the ECB's
// rates of the date. It never routes.
func (c Calculator) PriceUsage(ctx context.Context, in UsagePriceRequest) (UsagePrice, error) {
	day, err := time.Parse(time.DateOnly, in.Date)
	if err != nil {
		return UsagePrice{}, &UsageError{fmt.Sprintf("date %q: want YYYY-MM-DD", in.Date)}
	}
	if in.Usage.ORCTUsage != "0.3" {
		return UsagePrice{}, &UsageError{fmt.Sprintf("usage: orct_usage %q, want \"0.3\"", in.Usage.ORCTUsage)}
	}
	if in.EventsMeta != nil && len(in.EventsMeta) != len(in.Usage.Events) {
		return UsagePrice{}, &UsageError{fmt.Sprintf("events_meta: %d for %d events", len(in.EventsMeta), len(in.Usage.Events))}
	}
	if in.QuantitiesMeta != nil && len(in.QuantitiesMeta) != len(in.Usage.Quantities) {
		return UsagePrice{}, &UsageError{fmt.Sprintf("quantities_meta: %d for %d quantities", len(in.QuantitiesMeta), len(in.Usage.Quantities))}
	}
	if in.Truck != nil {
		if err := in.Truck.Validate(); err != nil {
			return UsagePrice{}, &UsageError{"truck: " + err.Error()}
		}
	}
	ans := UsagePrice{CarbonCost: c.Version, Date: in.Date, Datasets: []UsageDataset{}, Lines: []UsageLine{}, Rates: []UsageRate{},
		Issues: []orct.Issue{}, Notes: []string{}}
	issue := func(code, msg, ds string) {
		ans.Issues = append(ans.Issues, orct.Issue{Code: code, Message: msg, Dataset: ds})
	}

	// Each use with its line as its ref: an od trip's entry and exit
	// share one (versions pairs them by it, as the pricer's lineMeta).
	type use struct {
		e    *orct.Event
		q    *orct.Quantity
		ds   *tariffs.Dataset
		at   time.Time
		meta *UseMeta
	}
	var uses []use
	for i := range in.Usage.Events {
		e := in.Usage.Events[i]
		uses = append(uses, use{e: &e})
	}
	if in.IncludeQuantities {
		for i := range in.Usage.Quantities {
			q := in.Usage.Quantities[i]
			uses = append(uses, use{q: &q})
		}
	}
	for i := range uses {
		u := &uses[i]
		id, ts := "", ""
		if u.e != nil {
			id, ts = u.e.Dataset, u.e.Time
		} else {
			id, ts = u.q.Dataset, u.q.Time
		}
		if u.ds = c.dataset(id); u.ds == nil {
			return UsagePrice{}, &UsageError{fmt.Sprintf("dataset %s isn't in this release", id)}
		}
		if u.at, err = u.ds.Local(ts); err != nil {
			return UsagePrice{}, &UsageError{fmt.Sprintf("time %q: %v", ts, err)}
		}
		m := derivedMeta(u.ds)
		switch {
		case u.e != nil && in.EventsMeta != nil:
			m = in.EventsMeta[i]
		case u.q != nil && in.QuantitiesMeta != nil:
			m = in.QuantitiesMeta[i-len(in.Usage.Events)]
		}
		u.meta = &m
		// An od trip's exit shares its entry's ref.
		if u.e != nil && u.e.Role == "exit" && i > 0 && uses[i-1].e != nil && uses[i-1].e.Role == "entry" && uses[i-1].e.Dataset == u.e.Dataset {
			u.meta = uses[i-1].meta
		}
	}

	// The days moved: the earliest event's local day (the earliest
	// quantity's without events) becomes the date.
	shift := 0
	first := -1
	for i, u := range uses {
		switch {
		case first < 0:
			first = i
		case (u.e != nil) != (uses[first].e != nil):
			if u.e != nil {
				first = i // an event before any quantity
			}
		case u.at.Before(uses[first].at):
			first = i
		}
	}
	if first >= 0 {
		f := uses[first].at
		shift = int(math.Round(time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC).Sub(
			time.Date(f.Year(), f.Month(), f.Day(), 0, 0, 0, 0, time.UTC)).Hours() / 24))
	}

	// Each dataset's uses re-dated, then in the version in force on their
	// new days: the pricer's own versions.
	scratch := &Response{}
	p := &pricer{date: day, out: scratch, set: c.Tariffs}
	var events []orct.Event
	var quants []orct.Quantity
	var order []string
	groups := map[string]*batch{}
	for _, u := range uses {
		t := u.at
		moved := time.Date(t.Year(), t.Month(), t.Day()+shift, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
		b := groups[u.ds.ID]
		if b == nil {
			b = &batch{ds: u.ds}
			groups[u.ds.ID] = b
			order = append(order, u.ds.ID)
		}
		if u.e != nil {
			e := *u.e
			e.Time, e.Ref = stamp(moved), u.meta
			b.events = append(b.events, e)
		} else {
			q := *u.q
			q.Time, q.Ref = stamp(moved), u.meta
			b.quants = append(b.quants, q)
		}
	}
	known := map[string]*tariffs.Dataset{}
	for _, id := range order {
		b := groups[id]
		for k, v := range p.versions(b) {
			known[k] = v
		}
		// A use left on a day its table doesn't cover had no table then
		// (versions lists it missing, an issue below): out of the priced
		// usage (a charge that only began later, charged_from: nothing
		// owed, a note).
		inForce := func(dsID, ts string) bool {
			d := known[dsID]
			if d == nil {
				d = c.dataset(dsID)
			}
			if d == nil {
				return true
			}
			t, err := d.Local(ts)
			if err != nil {
				return true
			}
			day := t.Format(time.DateOnly)
			return d.ValidFrom <= day && (d.ValidTo == "" || day <= d.ValidTo)
		}
		drop := func(dsID, ts string) bool {
			if inForce(dsID, ts) {
				return false
			}
			d := known[dsID]
			if d == nil {
				d = c.dataset(dsID)
			}
			t, _ := d.Local(ts)
			if since := ""; t.Format(time.DateOnly) < d.ValidFrom && d.Ext("charged_from", &since) && since >= d.ValidFrom {
				if n := fmt.Sprintf("%s: not charged before %s, so nothing is owed on %s.", d.Name, d.ValidFrom, t.Format(time.DateOnly)); !slices.Contains(ans.Notes, n) {
					ans.Notes = append(ans.Notes, n)
				}
			}
			return true
		}
		b.events = slices.DeleteFunc(b.events, func(e orct.Event) bool { return drop(e.Dataset, e.Time) })
		b.quants = slices.DeleteFunc(b.quants, func(q orct.Quantity) bool { return drop(q.Dataset, q.Time) })
		events = append(events, b.events...)
		quants = append(quants, b.quants...)
	}
	for _, n := range scratch.Notes {
		if !slices.Contains(ans.Notes, n) {
			ans.Notes = append(ans.Notes, n)
		}
	}
	// The uses with no table of their scheme on their new day (an od
	// ticket's both events, versions drops them): issues.
	for _, m := range scratch.Missing {
		when := "after its last table, which ended " + m.Ended
		if m.Reason == "before_table" {
			when = "before its first table, from " + m.Starts
		}
		issue("no_dataset", fmt.Sprintf("%s (%s): no table in force on the new day, %s", m.Name, m.Area, when), "")
	}

	vehicle := maps.Clone(in.Usage.Vehicle)
	if in.Truck != nil {
		vehicle = vehicleOf(*in.Truck)
		if v, ok := in.Usage.Vehicle["load_kg"]; ok {
			vehicle["load_kg"] = v
		}
	}
	u := &orct.Usage{ORCTUsage: "0.3", Vehicle: vehicle, Payment: in.Usage.Payment, UserClasses: in.Usage.UserClasses,
		PriorUses: in.Usage.PriorUses, Events: events, Quantities: quants}
	list, docs, err := c.datasetsOf(u, known)
	if err != nil {
		return UsagePrice{}, err
	}
	ans.Usage, ans.Datasets = u, list
	if ans.Datasets == nil {
		ans.Datasets = []UsageDataset{}
	}
	st := orct.Calculate(docs, u)
	ans.Statement, ans.Totals = st, st.Totals
	if ans.Totals == nil {
		ans.Totals = []orct.Total{}
	}
	ans.Issues = append(ans.Issues, st.Issues...)
	ans.Complete = st.Complete && len(ans.Issues) == 0
	for _, l := range st.Lines {
		d := known[l.Dataset]
		if d == nil {
			d = c.dataset(l.Dataset)
		}
		var ch *orct.Charge
		if d != nil {
			ch = d.Charge(l.Charge)
		}
		m := derivedMeta(d)
		if l.Event != nil {
			if r, ok := l.Event.Ref.(*UseMeta); ok && r != nil {
				m = *r
			}
		}
		ans.Lines = append(ans.Lines, UsageLine{Kind: m.Kind, Country: m.Country, Region: m.Region, Dataset: l.Dataset, Charge: l.Charge,
			Component: partOf(ch), Currency: l.Currency, Amount: l.Amount})
	}
	for _, t := range ans.Totals {
		if t.Currency == "EUR" {
			continue
		}
		r, err := c.ecbOn(ctx, day, t.Currency)
		if err != nil {
			return UsagePrice{}, err
		}
		ans.Rates = append(ans.Rates, r)
	}
	return ans, nil
}

// ErrNoRate: the ECB's rate for a currency on a date isn't known.
var ErrNoRate = errors.New("no ECB rate")

// ecbOn is a currency's ECB euro rate of day, or of the last ECB day
// before it: from this release's rates where they reach the day, else
// from the ECB's published history (never today's rate for another day).
func (c Calculator) ecbOn(ctx context.Context, day time.Time, cur string) (UsageRate, error) {
	var r fx.Rates
	ok := false
	if c.FXOn != nil {
		r, ok = c.FXOn(day)
	}
	if !ok || r.PerEUR[cur] == 0 {
		if c.FXHistory == nil {
			return UsageRate{}, fmt.Errorf("%w for %s on %s: not in this release's rates", ErrNoRate, cur, day.Format(time.DateOnly))
		}
		var err error
		if r, err = c.FXHistory(ctx, day); err != nil {
			return UsageRate{}, fmt.Errorf("%w for %s on %s: %v", ErrNoRate, cur, day.Format(time.DateOnly), err)
		}
	}
	v := r.PerEUR[cur]
	if v <= 0 {
		return UsageRate{}, fmt.Errorf("%w for %s on %s: the ECB publishes none", ErrNoRate, cur, day.Format(time.DateOnly))
	}
	return UsageRate{Currency: cur, PerEUR: strconv.FormatFloat(v, 'f', -1, 64), RateDate: r.Date}, nil
}
