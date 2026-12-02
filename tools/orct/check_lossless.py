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


def plus_minute(hm):
    """HH:MM a minute on: a table's last minute (06:00) as the ORCT hours' end."""
    h, m = map(int, hm.split(":"))
    m += 1
    return f"{h + m // 60:02d}:{m % 60:02d}"


def times_of_all(hs):
    return [[h[0], plus_minute(h[1])] for h in hs]


def times_of(h):
    """A table's [from, to] hours (to the minute, inclusive) as ORCT times."""
    return [[h[0], plus_minute(h[1])]]


def matched(cands):
    """Whether each key gets a value of its own among its candidates
    (Hall's condition, by augmenting paths): columns of a table with equal
    values may share candidates, but not all lean on one."""
    owner = {}

    def take(k, seen):
        for c in cands[k]:
            if c in seen:
                continue
            seen.add(c)
            if c not in owner or take(owner[c], seen):
                owner[c] = k
                return True
        return False
    return all(take(k, set()) for k in cands)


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
    if r.get("trailer") != crit.get("trailer"):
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

    # Closed systems: entry and exit names, group label, payment and time
    # variant, amount. A variant is its time class's days and hours: the
    # night's from its first hour, the season's its dates, a weekday price's
    # its weekdays and hours.
    odd = d.get("extensions", {}).get(EXT, {}).get("closed_system_prices_not_mapped", {})
    tcs = {tc["id"]: tc for tc in d.get("time_classes", [])}
    for i, s in enumerate(t.get("closed_systems", []), 1):
        ch = charges.get(f"system{i}")
        have = set()
        for x in rows_of(ch) if ch else []:
            if x.get("entry") is None:
                continue
            label = classes[x["vehicle_class"]].get("label")
            variant = ("etc" if not x.get("time_class") else "etc@" + x["time_class"]) if x.get("user_class") else (x.get("time_class") or "")
            have.add((objects[x["entry"]]["name"], objects[x["exit"]]["name"], label, variant, D(x["amount"])))
        night = [k for k, tc in tcs.items() if s.get("night_hours") and not tc.get("days") and tc.get("times") == times_of(s["night_hours"])]
        # Free hours: nothing to pay then, on any trip of the system.
        if s.get("free_hours") and not any(x.get("entry") is None and D(x["amount"]) == 0 and not x.get("user_class") and not x.get("vehicle_class")
                                           and not tcs.get(x.get("time_class"), {}).get("days") and tcs.get(x.get("time_class"), {}).get("times") == times_of(s["free_hours"])
                                           for x in (rows_of(ch) if ch else [])):
            misses.append(f"system {s['name']}: free from {s['free_hours'][0]} to {s['free_hours'][1]} not kept")
        season = [k for k, tc in tcs.items() if s.get("season") and not tc.get("times") and tc.get("days") == [{"date_ranges": s["season"]}]]
        tables = [([""], s["prices"]), (["etc"], s.get("etc_prices") or {}), (night, s.get("night_prices") or {}), (season, s.get("season_prices") or {})]
        for tp in s.get("time_prices") or []:
            tables.append(([k for k, tc in tcs.items() if tc.get("days") == [{"weekdays": tp["weekdays"]}] and tc.get("times") == tp["times"]], tp["prices"]))
        for variants, table in tables:
            for key, groups in table.items():
                a, b = key.split("|")
                for g, price in groups.items():
                    if not any((a, b, g, v, D(price)) in have for v in variants) and g not in odd.get(s["name"], {}).get(key, {}):
                        misses.append(f"system {s['name']} {key} {g} {variants[:1]} {price}")

    # Toll points: the j-th point at the same place, with each of its
    # amounts; a class's rate under a class with its bounds.
    point_rows, point_classes, point_times, point_all = {}, {}, {}, {}
    tcs = {tc["id"]: tc for tc in d.get("time_classes", [])}
    # A time class's start, and whether it is a high season's (its days
    # are date ranges, not their exclusion).
    starts = {tc["id"]: (tc["times"][0][0], any(dd.get("date_ranges") for dd in tc.get("days", []))) for tc in d.get("time_classes", []) if tc.get("times")}
    for ch in d["charges"]:
        if ch["type"] == "point":
            for x in rows_of(ch):
                point_rows.setdefault(x["object"], set()).add(D(x["amount"]))
                point_all.setdefault(x["object"], []).append((D(x["amount"]), classes.get(x.get("vehicle_class"), {}).get("criteria") if x.get("vehicle_class") else None,
                                                             x.get("user_class"), x.get("time_class")))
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
        want += [p["peak_rate"]] if p.get("peak_rate") and not p.get("classes") and p.get("rush") else []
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
        # Each price of a class under that class, paid as it is (electronic
        # or not), at its time: the night's from its first hour, the high
        # season's on days, a rush hour's on days at hours.
        rows_j = point_all.get(f"pt{j}", [])

        # A rush hour's: its hours where the table gives them, else a time
        # class with neither days nor hours (hours the source hasn't).
        rush = ("rush", json.dumps([list(h) for h in times_of_all(p["rush"]["hours"])]) if p.get("rush") else None)

        def kind(tc_id):
            tc = tcs.get(tc_id) or {}
            if not tc_id:
                return ("plain",)
            if tc.get("times") and not tc.get("days"):
                return ("hours", json.dumps(tc["times"]))
            if tc.get("times"):
                return ("rush", json.dumps(tc["times"]))
            return ("days",) if tc.get("days") else ("rush", None)
        night = ("hours", json.dumps(times_of(p["night_hours"])) if p.get("night_hours") else None)
        # A point priced by its rate alone: that price under no class, paid
        # any way, at any time.
        if not p.get("classes") and not p.get("class_rates") and not p.get("schedule") and not any(
                a == D(p["rate"]) and cr is None and not uc and not tc for a, cr, uc, tc in rows_j):
            misses.append(f"point {j} {p['name']}: its rate {p['rate']} not under no class at any time")
        # A rush-hour price: under its class in the rush hours given; with
        # no hours, or for several classes, said not priced (coverage).
        said = any(c.get("scope") == f"pt{j}" and c.get("status") == "partial" and "rush-hour" in c.get("reason", "") for c in d.get("coverage", []))
        if p.get("peak_rate") and p.get("classes") and not (said or len(p["classes"]) == 1 and p.get("rush") and any(
                a == D(p["peak_rate"]) and agrees(p["classes"][0], cr) and not uc and kind(tc) == rush for a, cr, uc, tc in rows_j)):
            misses.append(f"point {j} {p['name']}: peak rate {p['peak_rate']} neither under its class at rush hours nor said not priced")
        for c in p.get("classes", []):
            for k, when, etc in (("rate", ("plain",), False), ("etc_rate", ("plain",), True), ("high_rate", ("days",), False),
                                 ("high_etc_rate", ("days",), True), ("night_rate", night, False), ("night_etc_rate", night, True)):
                # (a 0 where the class pays 0 anyway needs no row of its own)
                if c.get(k) is not None and not (k != "rate" and D(c[k]) == 0 and D(c.get("rate") or 0) == 0) and not any(a == D(c[k]) and agrees(c, cr) and bool(uc) == etc and kind(tc) == when for a, cr, uc, tc in rows_j):
                    misses.append(f"point {j} {p['name']}: {k} {c[k]} not under its class, payment and time")
        for c in p.get("class_rates", []):
            if c.get("peak_rate") is not None and not (D(c["peak_rate"]) == 0 and D(c["rate"]) == 0) and not (not p.get("rush") and any(
                    x.get("scope") == "rush-hours" and x.get("status") == "partial" for x in d.get("coverage", []))) and not any(a == D(c["peak_rate"]) and (cr or {}) == c["criteria"] and kind(tc) == rush for a, cr, uc, tc in rows_j):
                misses.append(f"point {j} {p['name']}: class peak rate {c['peak_rate']} not under its criteria at rush hours")
        unhoured = not p.get("rush") and any(c.get("scope") == "rush-hours" and c.get("status") == "partial" for c in d.get("coverage", []))
        if p.get("peak_rate") and not p.get("classes") and not unhoured and not any(a == D(p["peak_rate"]) and cr is None and kind(tc) == rush for a, cr, uc, tc in rows_j):
            misses.append(f"point {j} {p['name']}: peak rate {p['peak_rate']} not under no class at rush hours")
        # Free hours and days: nothing to pay then, for every class.
        if p.get("free_hours") and not any(a == 0 and cr is None and not uc and kind(tc) == ("hours", json.dumps(times_of(p["free_hours"]))) for a, cr, uc, tc in rows_j):
            misses.append(f"point {j} {p['name']}: free from {p['free_hours'][0]} not kept")
        if p.get("free_dates") and not any(a == 0 and cr is None and not uc and (tcs.get(tc) or {}).get("days") == [{"dates": p["free_dates"]}] for a, cr, uc, tc in rows_j):
            misses.append(f"point {j} {p['name']}: free on {p['free_dates']} not kept")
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
    # A section's value of a group's column (or a night's) is under one
    # class on every section: a value under another column's class on one
    # section leaves its column with none.
    sec_cls, col_cls = {}, {}
    for ch in d["charges"]:
        if ch["type"] == "section" and ch["unit"] == "use":
            for x in rows_of(ch):
                sec_cls.setdefault((x["object"], D(x["amount"])), set()).add((x["vehicle_class"], x.get("time_class")))
    for s in (t.get("sections") or {}).get("list", []):
        cols = [((g, k), v) for key in ("tariff", "classes") for g, vs in (s.get(key) or {}).items() for k, v in enumerate(vs)]
        cols += [(("night", k), v) for k, v in (s.get("night_kat4") or {}).items()]
        misses += [f"section {s['id']} {v}" for _, v in cols if D(v) not in sec_rows.get("sec:" + s["id"], set())]
        for col, v in cols:
            got = sec_cls.get(("sec:" + s["id"], D(v)), set())
            col_cls[col] = col_cls[col] & got if col in col_cls else set(got)
    misses += [f"section column {c}: under no one class on every section" for c, got in col_cls.items() if not got]
    # (each column a class of its own: columns equal on every section, EEV
    # and Euro VI's, may share candidates, but not all lean on one)
    if col_cls and all(col_cls.values()) and not matched({c: sorted(map(str, got)) for c, got in col_cls.items()}):
        misses.append("section columns: no class of their own for each")
    # Per-km rates: by their key's parts (class/emission/area, class/tier);
    # an area's on that area, each part's value under the same criteria for
    # every rate that has it (an emission's Euro class, a class's axles).
    for pk in (t.get("sections") or {}).get("per_km", []):
        ch = charges.get("km-" + pk["component"])
        got = rows_of(ch) if ch else []
        misses += [f"per-km {pk['component']} {k}" for k, v in pk["rates"].items() if not any(D(x["amount"]) == D(v) for x in got)]
        names = (pk.get("key") or "").split("/")
        proj = {"class": ("axles", "train_axles"), "emission": ("euro_class", "co2_class", "energy")}
        part_cls = {}
        for k, v in pk["rates"].items():
            parts = dict(zip(names, k.split("/")))
            cand = [x for x in got if D(x["amount"]) == D(v) and all(x["object"] == f"{n}:{parts[n]}" for n in ("area", "tier") if n in parts)]
            if not cand:
                misses.append(f"per-km {pk['component']} {k} {v}: not on its area")
            for name, keys in proj.items():
                if name in parts:
                    crit = [classes.get(x["vehicle_class"], {}).get("criteria") or {} for x in cand]
                    seen = {json.dumps({q: c.get(q) for q in keys}, sort_keys=True) for c in crit}
                    key = (name, parts[name])
                    part_cls[key] = part_cls[key] & seen if key in part_cls else seen
        misses += [f"per-km {pk['component']} {n}={v}: its rates under no one class" for (n, v), seen in part_cls.items() if not seen]
        # (and each value its own criteria: Euro 1's and 2's rates may be
        # equal, but Euro 2 can't take Euro 1's class for all of them)
        for n in proj:
            cands = {v: sorted(seen) for (m, v), seen in part_cls.items() if m == n}
            if cands and all(cands.values()) and not matched(cands):
                misses.append(f"per-km {pk['component']}: its {n}s have no criteria of their own each")
        # Each rate on one row with all its parts' criteria at once, where a
        # part's criteria are known (one left, once those of the values with
        # one are taken from the rest): R2 and Euro 2 together.
        for n in proj:
            keys = [key for key in part_cls if key[0] == n]
            changed = True
            while changed:
                changed = False
                for key in keys:
                    if len(part_cls[key]) == 1:
                        one = next(iter(part_cls[key]))
                        for other in keys:
                            if other != key and one in part_cls[other] and len(part_cls[other]) > 1:
                                part_cls[other] = part_cls[other] - {one}
                                changed = True
        for k, v in pk["rates"].items():
            parts = dict(zip(names, k.split("/")))
            want = {n: next(iter(part_cls[(n, parts[n])])) for n in proj if n in parts and len(part_cls.get((n, parts[n]), ())) == 1}
            ok = any(D(x["amount"]) == D(v) and all(x["object"] == f"{n}:{parts[n]}" for n in ("area", "tier") if n in parts) and
                     all(json.dumps({q: (classes.get(x["vehicle_class"], {}).get("criteria") or {}).get(q) for q in proj[n]}, sort_keys=True) == w for n, w in want.items())
                     for x in got)
            if not ok:
                misses.append(f"per-km {pk['component']} {k} {v}: on no row with all its criteria")

    # Zones and fuel.
    if "charge" in t:
        got = {D(x["amount"]) for x in rows_of(charges["zone-charge"])}
        want = [t["charge"]] + [e["charge"] for e in t.get("euro_charges", [])] + ([0] if t.get("exempt_euro") else [])
        misses += [f"zone {w}" for w in want if D(w) not in got]
        # Each Euro class's charge under a class of that Euro class.
        by_class = [(D(x["amount"]), (classes.get(x["vehicle_class"], {}).get("criteria") or {}).get("euro_class", [])) for x in rows_of(charges["zone-charge"])]
        # (its own range, whole: from its min_euro to the next charge's or the
        # exempt class's, EEV with Euro 5; the exempt class from its Euro on)
        bounds = sorted([e["min_euro"] for e in t.get("euro_charges", [])] + ([t["exempt_euro"]] if t.get("exempt_euro") else []))

        def span(lo, hi):
            r = {str(n) for n in range(lo, hi)}
            return r | ({"EEV"} if "5" in r else set())
        for e in t.get("euro_charges", []):
            hi = min([b for b in bounds if b > e["min_euro"]], default=8)
            if not any(a == D(e["charge"]) and set(ec) == span(e["min_euro"], hi) for a, ec in by_class):
                misses.append(f"zone euro {e['min_euro']}-{hi - 1} {e['charge']}")
        if t.get("exempt_euro") and not any(a == 0 and set(ec) == span(t["exempt_euro"], 8) for a, ec in by_class):
            misses.append(f"zone exempt from euro {t['exempt_euro']}")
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
        if not isinstance(t, dict):
            continue  # not a table (hu-annex1.json: the roads' annex)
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
