package cost

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/majidkabir/carbon-cost/fuel"
	"github.com/majidkabir/carbon-cost/rates"
	"github.com/majidkabir/carbon-cost/tariffs"
)

// FuelCost is the trip's road diesel at a price: the truck's running
// cost, not a charge.
type FuelCost struct {
	// EUR is the litres priced, at their prices, without VAT.
	EUR float64 `json:"eur"`
	// Litres is the trip's diesel (Trip.FuelL).
	Litres float64 `json:"litres"`
	// ByCountry is where the litres are bought (fuel_purchases,
	// fuel_country, or along the route by road km) and their price.
	ByCountry []FuelBought `json:"by_country"`
	// InPriceEUR is the CO2 prices on fuel (and, from 2028, ETS2) of the
	// litres priced: the diesel price already holds them, so
	// with_fuel_eur leaves them out of the charges.
	InPriceEUR float64 `json:"in_price_eur"`
	// Complete is false when some litres have no price (bought where
	// neither the Weekly Oil Bulletin, from 2024, nor the national
	// statistics read, GB, NO and CH, give one, and no price given);
	// Unpriced lists those countries.
	Complete bool     `json:"complete"`
	Unpriced []string `json:"unpriced,omitempty"`
	// RefundEUR is the hauliers' partial refunds of the excise on the
	// litres bought where the law sets one (diesel_refunds); EUR is
	// after them.
	RefundEUR float64 `json:"refund_eur,omitempty"`
}

// FuelBought is the litres bought in one country and their price.
type FuelBought struct {
	// Country is where the litres are bought, and Litres how many.
	Country string  `json:"country"`
	Litres  float64 `json:"litres"`
	// EURPerL is their price per litre without VAT (before any refund),
	// and EUR the litres' cost, less the refund; none where there is no
	// price.
	EURPerL float64 `json:"eur_per_l,omitempty"`
	EUR     float64 `json:"eur,omitempty"`
	// Price says where the price comes from: "given", "Weekly Oil
	// Bulletin <date>", or a national statistic and its date (GB, NO, CH).
	Price string `json:"price,omitempty"`
	// RefundEURPerL is the refund of the excise per litre (diesel_refunds),
	// and Refund the law it rests on.
	RefundEURPerL float64 `json:"refund_eur_per_l,omitempty"`
	Refund        string  `json:"refund,omitempty"`
}

// fuelCost prices the trip's road diesel where it is bought: at the price
// given, else at the Weekly Oil Bulletin's national average of the
// trip's week, without VAT; with diesel_refunds, less the hauliers'
// refund of the excise where the law sets one (fuel.Refunds).
func fuelCost(out *Response, req Request, date time.Time, set *tariffs.Set) {
	if out.Trip == nil || out.Trip.FuelL <= 0 {
		return
	}
	b, latest, haveB := fuel.On(date)
	share := fuelShares(req, out.CountryKm)
	f := &FuelCost{Litres: out.Trip.FuelL, Complete: true}
	usedB := false
	// The litres ETS2 covers (bought in its states), and those of them at a
	// price that holds it.
	var ets2L, ets2Held float64
	var refundNotes, national []string
	priced := map[string]bool{}
	// The countries whose price is of another day than the trip's (a
	// bulletin's, a national statistic's), that day, and their litres.
	dayOf, litresOf := map[string]string{}, map[string]float64{}
	for _, cc := range sortedKeys(share) {
		l := out.Trip.FuelL * share[cc]
		if l <= 0 {
			continue
		}
		if ets2States[cc] {
			ets2L += l
		}
		fb := FuelBought{Country: cc, Litres: round2(l)}
		// The day the price is of: the trip's for a price given.
		priceDay := date.Format(time.DateOnly)
		switch {
		case req.DieselEURPerLByCountry[cc] > 0:
			fb.EURPerL, fb.Price = req.DieselEURPerLByCountry[cc], "given"
		case req.DieselEURPerL > 0:
			fb.EURPerL, fb.Price = req.DieselEURPerL, "given"
		case haveB && b.EURPerL[cc] > 0:
			fb.EURPerL, fb.Price, priceDay = b.EURPerL[cc], "Weekly Oil Bulletin "+b.Date, b.Date
			usedB = true
		default:
			// Outside the bulletin: the country's own official average.
			if n, nLatest, ok := fuel.NationalOn(cc, date); ok {
				if rate, basis, err := currencyRate(req, n.Currency, date); err == nil && rate > 0 {
					fb.EURPerL, fb.Price, priceDay = round4(n.PerLExVAT()/rate), n.Source+" "+n.Date, n.Date
					national = append(national, fmt.Sprintf("%s %s %.4f with %g%% VAT (%s), at %g %s per EUR (%s)%s", cc, n.Currency, n.PerL, n.VATPct, n.Date, rate, n.Currency, basis,
						map[bool]string{true: "; the newest there is, older than the trip", false: ""}[nLatest]))
					src := fuel.NationalSources[cc]
					addSource(out, rates.Source{Title: src[0], URL: src[1]})
				}
			}
		}
		if rf, ok := fuel.RefundOn(cc, date); ok && fb.EURPerL > 0 && refundRate(req, &rf, date, &refundNotes) {
			eligible := req.Truck.MaxMassKg >= rf.MinMassKg && req.Truck.Euro >= rf.MinEuro
			switch {
			case eligible && rf.EURPerL == 0:
				refundNotes = append(refundNotes, fmt.Sprintf("%s refunds nothing on this day (%s: %s)", cc, rf.Law, rf.Note))
			case req.DieselRefunds && eligible:
				fb.RefundEURPerL, fb.Refund = rf.EURPerL, rf.Law
				f.RefundEUR += l * rf.EURPerL
				refundNotes = append(refundNotes, fmt.Sprintf("%s refunds EUR %g per litre (%s; %s)", cc, rf.EURPerL, rf.Law, rf.Note))
				addSource(out, rates.Source{Title: rf.Title, URL: rf.URL})
				if rf.Floor > 0 {
					addSource(out, rates.Source{Title: fuel.ExciseSource, URL: fuel.URL})
				}
			case eligible:
				refundNotes = append(refundNotes, fmt.Sprintf("%s refunds hauliers EUR %g per litre of the excise (%s): set diesel_refunds to count it", cc, rf.EURPerL, rf.Law))
			}
		}
		if fb.EURPerL > 0 {
			fb.EUR = round2(l * (fb.EURPerL - fb.RefundEURPerL))
			f.EUR += l * (fb.EURPerL - fb.RefundEURPerL)
			priced[cc] = true
			// A price of a day of its own (a bulletin's, a statistic's), the
			// trip's too: its CO2 tax is that day's (a trip past midnight
			// has lines of two days).
			if fb.Price != "given" {
				dayOf[cc], litresOf[cc] = priceDay, l
			}
			// A price of a day ETS2 covers holds it.
			if ets2States[cc] && priceDay >= ETS2Start.Format(time.DateOnly) {
				ets2Held += l
			}
		} else {
			f.Complete = false
			f.Unpriced = append(f.Unpriced, cc)
		}
		f.ByCountry = append(f.ByCountry, fb)
	}
	// The CO2 prices on fuel of the litres priced, and ETS2 on the litres
	// whose price holds it, are in the diesel price already: those in
	// force on the price's day (Sweden's cut to 30 November 2026 is in a
	// bulletin of November, not December's rate).
	// Only where the charges hold a CO2 price on fuel (a line): where they
	// don't (its table ended), the diesel price's is counted once there.
	charged := map[string]bool{}
	for _, l := range out.Lines {
		if l.Charge == FuelCO2 {
			charged[l.Country] = true
		}
	}
	for _, cc := range sortedKeys(dayOf) {
		if charged[cc] {
			f.InPriceEUR += fuelCO2On(req, set, cc, dayOf[cc], litresOf[cc], date)
		}
	}
	for _, l := range out.Lines {
		switch {
		case l.Charge == FuelCO2 && priced[l.Country] && dayOf[l.Country] == "":
			f.InPriceEUR += l.AmountEUR
		case l.Charge == ETS2 && ets2L > 0:
			f.InPriceEUR += l.AmountEUR * ets2Held / ets2L
		}
	}
	f.EUR, f.InPriceEUR, f.RefundEUR = round2(f.EUR), round2(f.InPriceEUR), round2(f.RefundEUR)
	out.Fuel = f
	out.WithFuelEUR = round2(out.TotalEUR + f.EUR - f.InPriceEUR)
	note := fmt.Sprintf("Fuel: %.1f l of diesel at EUR %.2f without VAT", f.Litres, f.EUR)
	if usedB {
		note += fmt.Sprintf("; prices: the EU's Weekly Oil Bulletin of %s, national average pump prices without VAT (fleet cards and bulk deals are often lower: give diesel_eur_per_l, or diesel_eur_per_l_by_country, for yours)", b.Date)
		if latest {
			note += "; the trip's week has no bulletin in this release, so the latest is used"
		}
		addSource(out, rates.Source{Title: "European Commission: Weekly Oil Bulletin", URL: fuel.URL})
	}
	if len(national) > 0 {
		note += "; outside the bulletin, the countries' own official average pump prices, without their VAT: " + strings.Join(national, "; ")
	}
	if f.InPriceEUR > 0 {
		note += fmt.Sprintf(". The diesel price holds the CO2 prices on fuel (EUR %.2f here), so with_fuel_eur counts them once", f.InPriceEUR)
	}
	if len(refundNotes) > 0 {
		note += ". Diesel refunds: " + strings.Join(refundNotes, "; ")
	}
	if !f.Complete {
		note += fmt.Sprintf(". No price for the litres bought in %s (none in the Weekly Oil Bulletin, whose data start in 2024, nor in the national statistics read, GB, NO and CH, for that day): give diesel_eur_per_l_by_country", strings.Join(f.Unpriced, ", "))
	}
	out.Notes = append(out.Notes, note+".")
}

// ElectricityCost is an electric truck's energy for the trip at the price
// given, without VAT.
type ElectricityCost struct {
	// KWh is the electricity the trip takes, and Basis how it was worked
	// out (electricity_kwh, or kwh_per_100km times the road km).
	KWh   float64 `json:"kwh"`
	Basis string  `json:"basis"`
	// EURPerKWh is its price without VAT.
	EURPerKWh float64 `json:"eur_per_kwh"`
	// Price says where the price comes from: "given", or Eurostat's
	// average for businesses where the trip runs.
	Price string `json:"price"`
	// EUR is the electricity's cost, without VAT.
	EUR float64 `json:"eur"`
}

// electricityCost prices a zero-emission truck's electricity: the kWh
// used (electricity_kwh), or kwh_per_100km over the road km (no default:
// give the truck's own), at electricity_eur_per_kwh, else at Eurostat's
// average price for businesses in the countries where it charges (as
// fuel is bought: fuel_purchases, fuel_country, else along the route).
func electricityCost(out *Response, req Request, date time.Time) {
	if out.Trip == nil || req.Truck.CO2Class != 5 && !req.noFuel {
		return
	}
	var e ElectricityCost
	switch {
	case req.ElectricityKWh > 0 && !req.noFuel:
		e.KWh, e.Basis = req.ElectricityKWh, "electricity_kwh (given)"
	case req.KWhPer100Km > 0:
		e.KWh, e.Basis = out.Trip.RoadKm*req.KWhPer100Km/100, fmt.Sprintf("kwh_per_100km: %g (given) x %.1f road km", req.KWhPer100Km, out.Trip.RoadKm)
	}
	if e.KWh <= 0 {
		if !req.noFuel {
			out.Notes = append(out.Notes, "Electricity: not priced; give electricity_kwh or kwh_per_100km for the electric truck's energy.")
		}
		return
	}
	e.EURPerKWh, e.Price = req.ElectricityEURPerKWh, "given"
	if e.EURPerKWh <= 0 {
		e.EURPerKWh, e.Price = powerPrice(out, req, date)
		if e.EURPerKWh <= 0 {
			if !req.noFuel {
				out.Notes = append(out.Notes, "Electricity: not priced; Eurostat has no price for where the truck charges: give electricity_eur_per_kwh.")
			}
			return
		}
		addSource(out, rates.Source{Title: fuel.PowerSource, URL: fuel.PowerURL})
	}
	e.KWh = round2(e.KWh)
	e.EUR = round2(e.KWh * e.EURPerKWh)
	out.Electricity = &e
	out.WithFuelEUR = round2(out.TotalEUR + e.EUR)
	if !req.noFuel {
		out.Notes = append(out.Notes, fmt.Sprintf("Electricity: %.1f kWh (%s) at EUR %g per kWh without VAT (%s): EUR %.2f.", e.KWh, e.Basis, e.EURPerKWh, e.Price, e.EUR))
	}
}

// powerPrice is Eurostat's average electricity price for businesses,
// without VAT, in the countries where the truck charges, by their shares;
// countries Eurostat has no price for are left out of the average.
func powerPrice(out *Response, req Request, date time.Time) (float64, string) {
	b, latest, ok := fuel.PowerOn(date)
	if !ok {
		return 0, ""
	}
	var p, covered float64
	var missing []string
	share := fuelShares(req, out.CountryKm)
	ccs := make([]string, 0, len(share))
	for cc := range share {
		ccs = append(ccs, cc)
	}
	sort.Strings(ccs)
	for _, cc := range ccs {
		if v := b.EURPerL[cc]; v > 0 {
			p += share[cc] * v
			covered += share[cc]
		} else {
			missing = append(missing, cc)
		}
	}
	if covered == 0 {
		return 0, ""
	}
	basis := fmt.Sprintf("Eurostat's average for businesses from %s in %s", b.Date, strings.Join(ccs, ", "))
	if latest {
		basis += ", the latest half year published"
	}
	if len(missing) > 0 {
		basis += "; none for " + strings.Join(missing, ", ")
	}
	return math.Round(p/covered*10000) / 10000, basis
}

// energyPriced: the truck's energy, diesel or electricity, has a price,
// so with_fuel_eur is set.
func energyPriced(out *Response) bool { return out.Fuel != nil || out.Electricity != nil }

// energyComplete: every litre or kWh has a price.
func energyComplete(out *Response) bool {
	return out.Fuel != nil && out.Fuel.Complete || out.Electricity != nil
}

// energyEUR is the truck's energy at its price.
func energyEUR(out *Response) float64 {
	switch {
	case out.Fuel != nil:
		return out.Fuel.EUR
	case out.Electricity != nil:
		return out.Electricity.EUR
	}
	return 0
}

// runningCost adds the truck's own running costs at the rates given: the
// driver per hour of the trip and the vehicle per road km.
func runningCost(out *Response, req Request) {
	if out.Trip == nil || req.DriverEURPerH <= 0 && req.VehicleEURPerKm <= 0 {
		return
	}
	out.DriverEUR = round2(out.Trip.Hours * req.DriverEURPerH)
	out.VehicleEUR = round2(out.Trip.RoadKm * req.VehicleEURPerKm)
	base := out.TotalEUR
	if energyPriced(out) {
		base = out.WithFuelEUR
	}
	out.TripCostEUR = round2(base + out.DriverEUR + out.VehicleEUR)
	var parts []string
	if req.DriverEURPerH > 0 {
		parts = append(parts, fmt.Sprintf("the driver %.2f h x EUR %g (%s)", out.Trip.Hours, req.DriverEURPerH, out.Trip.HoursBasis))
	}
	if req.VehicleEURPerKm > 0 {
		parts = append(parts, fmt.Sprintf("the vehicle %.1f road km x EUR %g", out.Trip.RoadKm, req.VehicleEURPerKm))
	}
	out.Notes = append(out.Notes, "Trip cost: the charges, the energy and the running costs given: "+strings.Join(parts, ", ")+".")
}

// refundRate converts a refund set in another currency to EUR per litre,
// at the rate the trip's amounts in that currency are converted at.
func refundRate(req Request, rf *fuel.Refund, date time.Time, notes *[]string) bool {
	if rf.LocalPerL == 0 {
		return true
	}
	v, _, err := currencyRate(req, rf.Currency, date)
	if err != nil {
		*notes = append(*notes, fmt.Sprintf("%s's refund is in %s and there's no exchange rate for it: not counted", rf.Country, rf.Currency))
		return false
	}
	rf.EURPerL = math.Round(rf.LocalPerL/v*10000) / 10000
	rf.Note += fmt.Sprintf(" (EUR %.4f at %g %s per euro)", rf.EURPerL, v, rf.Currency)
	return true
}

func round4(v float64) float64 { return math.Round(v*10000) / 10000 }

// fuelCO2On is the CO2 price on fuel of litres bought in cc at its rate
// on day (a diesel price's), in euros at the trip's exchange rate; none
// where none was in force then.
func fuelCO2On(req Request, set *tariffs.Set, cc, day string, litres float64, trip time.Time) float64 {
	d, err := time.Parse(time.DateOnly, day)
	if err != nil || set == nil || litres <= 0 {
		return 0
	}
	one := &tariffs.Set{}
	for _, ds := range set.OfKind(tariffs.FuelCO2, d) {
		if ds.Country == cc {
			one.All = append(one.All, ds)
		}
	}
	if len(one.All) == 0 {
		return 0
	}
	r := req
	r.Time, r.FuelCountry, r.FuelPurchases = "", cc, nil
	byCur := map[string]float64{}
	p := newPricer(r, d, &Response{}, func(l Line) error { byCur[l.Currency] += l.Amount; return nil })
	if p.priceFuel(one, litres) != nil {
		return 0
	}
	eur := 0.0
	for cur, v := range byCur {
		if cur == "EUR" {
			eur += round2(v)
		} else if rate, _, err := currencyRate(req, cur, trip); err == nil && rate > 0 {
			eur += round2(v / rate) // as a line's amount_eur
		}
	}
	return eur
}
