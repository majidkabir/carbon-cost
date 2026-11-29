#!/usr/bin/env python3
"""Checks that the conversion (convert.py) kept every price of the tables.

Usage: check_lossless.py <tables dir> <converted dir>

For each source table it looks up every priced value (rate rows, entry-exit
prices, toll points, sections, zone and fuel charges) in the ORCT file, by
the object, vehicle group and amount it should have there, and reports any
it can't find. It does not reuse the converter's code. Exit 1 on any miss.
"""
import json
import os
import sys
from decimal import Decimal

EXT = "io.github.majidkabir.carboncost"


def D(x):
    return Decimal(repr(x)) if isinstance(x, float) else Decimal(str(x))


def rows_of(ch):
    return [dict(zip(ch["columns"], r)) for r in ch["rows"]]


def agrees(r, crit):
    """Whether a vehicle class's ORCT criteria have a table row's (or a
    point class's) own bounds: its mass, axles, Euro and CO2 classes and
    energy, so a rate isn't found under another class's row."""
    crit = crit or {}
    mass = next((crit[k] for k in ("train_mass_kg", "mass_kg", "trailer_mass_kg") if k in crit), {}) or {}
    axles = next((crit[k] for k in ("train_axles", "axles", "trailer_axles") if k in crit), {}) or {}
    for k, have in (("min_kg", mass.get("min")), ("max_kg", mass.get("max")), ("min_axles", axles.get("min")), ("max_axles", axles.get("max"))):
        if (r.get(k) or None) != have:
            return False
    if set(r.get("euro") or []) != {int(e) for e in crit.get("euro_class", []) if e.isdigit() and e != "7"}:
        return False
    length = crit.get("train_length_m") or {}
    if (r.get("min_length_m") or None) != length.get("gt") or (r.get("max_length_m") or None) != length.get("max"):
        return False
    return sorted(r.get("co2_class") or []) == sorted(crit.get("co2_class") or []) and sorted(r.get("energy") or []) == sorted(crit.get("energy") or [])


def check(t, d):
    misses = []
    charges = {c["id"]: c for c in d["charges"]}
    classes = {c["id"]: c for s in d["vehicle_class_sets"] for c in s["classes"]}
    objects = {o["id"]: o for o in d["charge_objects"]}

    # Rate rows: same component charge, a row with an equal amount, of a
    # class with the row's bounds, on the row's road and area.
    for r in t.get("rows", []):
        ch = charges.get(r["component"] + ("-" + r["vehicle_unit"] if r.get("vehicle_unit") else ""))
        where = [x for x in (r.get("road"), r.get("area")) if x]
        on = (lambda o: o == "op:" + r["operator"]) if r.get("operator") else (lambda o: all(w in o.split(":") for w in where))
        if not ch or not any(D(x["amount"]) == D(r["rate"]) and agrees(r, classes.get(x["vehicle_class"], {}).get("criteria")) and on(x["object"])
                             for x in rows_of(ch)):
            misses.append(f"row {r['component']} {r['rate']} {where} ({ {k: v for k, v in r.items() if k not in ('component', 'rate')} })")

    # Closed systems: entry and exit names, group label, payment and time variant, amount.
    odd = d.get("extensions", {}).get(EXT, {}).get("closed_system_prices_not_mapped", {})
    for i, s in enumerate(t.get("closed_systems", []), 1):
        ch = charges.get(f"system{i}")
        have = set()
        for x in rows_of(ch) if ch else []:
            if x.get("entry") is None:
                continue
            label = classes[x["vehicle_class"]].get("label")
            variant = "etc" if x.get("user_class") else ("night" if x.get("time_class") else "")
            have.add((objects[x["entry"]]["name"], objects[x["exit"]]["name"], label, variant, D(x["amount"])))
        for variant, table in (("", s["prices"]), ("etc", s.get("etc_prices") or {}), ("night", s.get("night_prices") or {})):
            for key, groups in table.items():
                a, b = key.split("|")
                for g, price in groups.items():
                    if (a, b, g, variant, D(price)) not in have and g not in odd.get(s["name"], {}).get(key, {}):
                        misses.append(f"system {s['name']} {key} {g} {variant} {price}")

    # Toll points: the j-th point at the same place, with each of its
    # amounts; a class's rate under a class with its bounds.
    point_rows, point_classes, point_times = {}, {}, {}
    # A time class's start, and whether it is a high season's (its days
    # are date ranges, not their exclusion).
    starts = {tc["id"]: (tc["times"][0][0], any(dd.get("date_ranges") for dd in tc.get("days", []))) for tc in d.get("time_classes", []) if tc.get("times")}
    for ch in d["charges"]:
        if ch["type"] == "point":
            for x in rows_of(ch):
                point_rows.setdefault(x["object"], set()).add(D(x["amount"]))
                if x.get("time_class") in starts:
                    point_times.setdefault(x["object"], {}).setdefault(starts[x["time_class"]], set()).add(D(x["amount"]))
                if not x.get("user_class") and not x.get("time_class"):
                    point_classes.setdefault(x["object"], []).append((D(x["amount"]), classes.get(x.get("vehicle_class"), {}).get("criteria")))
    for j, p in enumerate(t.get("toll_points", []), 1):
        o = objects.get(f"pt{j}")
        if not o or o["location"]["geometry"]["coordinates"] != [p["lon"], p["lat"]]:
            misses.append(f"point {j} {p['name']} not placed")
            continue
        want = [p["rate"]] if not p.get("classes") and not p.get("schedule") else []
        want += [c[k] for c in p.get("classes", []) for k in ("rate", "etc_rate", "high_rate", "high_etc_rate", "night_rate",
                                                              "night_etc_rate") if c.get(k)]
        want += [p["peak_rate"]] if p.get("peak_rate") and not p.get("classes") else []
        sched = (t.get("congestion") or {}).get("schedules", {}).get(p.get("schedule"), [])
        want += [ta["amount"] for ta in sched] + [ta["high"] for ta in sched if ta.get("high")]
        # Each slot's amount under a time class of its start, a high season's
        # under the high season's (when it differs).
        at = point_times.get(f"pt{j}", {})
        for ta in sched:
            if D(ta["amount"]) not in at.get((ta["from"], False), set()):
                misses.append(f"point {j} {p['name']}: {ta['from']} {ta['amount']} not at its time")
            if ta.get("high") is not None and D(ta["high"]) != D(ta["amount"]) and D(ta["high"]) not in at.get((ta["from"], True), set()):
                misses.append(f"point {j} {p['name']}: {ta['from']} high {ta['high']} not at its time")
        misses += [f"point {j} amount {w}" for w in want if D(w) not in point_rows.get(f"pt{j}", set())]
        misses += [f"point {j} {p['name']}: {c['rate']} not under its class" for c in p.get("classes", [])
                   if c.get("rate") and not any(a == D(c["rate"]) and agrees(c, cr) for a, cr in point_classes.get(f"pt{j}", []))]
        # A price for a class of vehicles (class_rates): under those criteria;
        # the point's own price under no class.
        misses += [f"point {j} {p['name']}: class rate {c['rate']} not under its criteria" for c in p.get("class_rates", [])
                   if not any(a == D(c["rate"]) and (cr or {}) == c["criteria"] for a, cr in point_classes.get(f"pt{j}", []))]
        if p.get("class_rates") and not p.get("classes") and not any(a == D(p["rate"]) and cr is None for a, cr in point_classes.get(f"pt{j}", [])):
            misses.append(f"point {j} {p['name']}: its rate {p['rate']} not under no class")
    caps = {D(r["params"]["amount"]) for r in d.get("rules", []) if r["kind"] == "cap"}
    cong = t.get("congestion") or {}
    misses += [f"congestion {k} {cong[k]}" for k in ("day_cap", "day_cap_high") if cong.get(k) and D(cong[k]) not in caps]

    # Sections: every tariff value and every Slovenian class value on its section.
    sec_rows = {}
    for ch in d["charges"]:
        if ch["type"] == "section" and ch["unit"] == "use":
            for x in rows_of(ch):
                sec_rows.setdefault(x["object"], set()).add(D(x["amount"]))
    for s in (t.get("sections") or {}).get("list", []):
        vals = [v for cols in (s.get("tariff") or {}).values() for v in cols]
        vals += [v for cols in (s.get("classes") or {}).values() for v in cols]
        vals += list((s.get("night_kat4") or {}).values())
        misses += [f"section {s['id']} {v}" for v in vals if D(v) not in sec_rows.get("sec:" + s["id"], set())]
    for pk in (t.get("sections") or {}).get("per_km", []):
        ch = charges.get("km-" + pk["component"])
        got = {D(x["amount"]) for x in rows_of(ch)} if ch else set()
        misses += [f"per-km {pk['component']} {k}" for k, v in pk["rates"].items() if D(v) not in got]

    # Zones and fuel.
    if "charge" in t:
        got = {D(x["amount"]) for x in rows_of(charges["zone-charge"])}
        want = [t["charge"]] + [e["charge"] for e in t.get("euro_charges", [])] + ([0] if t.get("exempt_euro") else [])
        misses += [f"zone {w}" for w in want if D(w) not in got]
        # Each Euro class's charge under a class of that Euro class.
        by_class = [(D(x["amount"]), (classes.get(x["vehicle_class"], {}).get("criteria") or {}).get("euro_class", [])) for x in rows_of(charges["zone-charge"])]
        # (its own range: from its min_euro, not the class below's)
        misses += [f"zone euro {e['min_euro']} {e['charge']}" for e in t.get("euro_charges", [])
                   if not any(a == D(e["charge"]) and str(e["min_euro"]) in ec and str(e["min_euro"] - 1) not in ec for a, ec in by_class)]
        if t.get("exempt_euro"):
            misses += [f"zone exempt from euro {t['exempt_euro']}" for _ in [0] if not any(a == 0 and str(t["exempt_euro"]) in ec and str(t["exempt_euro"] - 1) not in ec for a, ec in by_class)]
        misses += [f"zone {t['charge']} (no Euro class)" for _ in [0] if not any(a == D(t["charge"]) and not ec for a, ec in by_class)]
    for k, unit in (("rate_per_t", "t_co2"), ("rate_per_l", "litre")):
        if k in t and (D(rows_of(charges["fuel-co2"])[0]["amount"]) != D(t[k]) or charges["fuel-co2"]["unit"] != unit):
            misses.append("fuel rate")
    # A statement that nothing is charged: kept, with nothing priced.
    if "no_charge" in t and not name_is_zone(t):
        nc = d.get("no_charge") or {}
        if nc.get("description") != t["no_charge"] or d["charges"] or d["charge_objects"]:
            misses.append("no_charge statement")
    return misses


def name_is_zone(t):
    return "polygons" in t  # a zone table's no_charge is its free season, not this


def main():
    data, out = sys.argv[1:]
    bad = 0
    for name in sorted(os.listdir(data)):
        if not name.endswith(".json"):
            continue
        with open(os.path.join(data, name)) as fh:
            t = json.load(fh)
        with open(os.path.join(out, t["country"].lower(), name[:-5] + ".orct.json")) as fh:
            d = json.load(fh)
        misses = check(t, d)
        if misses:
            bad += 1
            print(f"{name}: {len(misses)} missing, e.g. {misses[:3]}")
    print(f"{bad} tables with missing prices")
    sys.exit(1 if bad else 0)


if __name__ == "__main__":
    main()
